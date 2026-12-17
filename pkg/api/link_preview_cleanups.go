package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// linkPreviewCleanupBatch is how many cache entries one cleanup request handles, so that a big
// cache cannot make a request run into its timeout; the admin page repeats the request until
// the answer says it is done.
const linkPreviewCleanupBatch = 500

// Actions of the cache cleanup, see cleanLinkPreviewCache.
const (
	cleanUnusedPreviews = "unused"
	cleanPreviewImages  = "images"
	cleanAllPreviews    = "all"
)

const auditLinkPreviewsCleaned = "link_previews.cleaned"

func (s *Server) registerLinkPreviewAdminRoutes() {
	s.routeAuthed("GET /api/admin/link-previews/cache", s.getLinkPreviewCache)
	s.routeAuthed("POST /api/admin/link-previews/cache/cleanup", s.cleanLinkPreviewCache)
}

type linkPreviewCacheStats struct {
	Entries int64 `json:"entries"`
	// ImageFiles counts the stored pictures and icons.
	ImageFiles int64 `json:"image_files"`
	SizeBytes  int64 `json:"size_bytes"`
}

// getLinkPreviewCache sums up the whole cache in one scan of link_previews. That is cheap enough
// for a page only instance admins open: the table has one row per board and address, and the
// cache size setting bounds the pictures, not the rows, so a very large cache makes it slower.
func (s *Server) getLinkPreviewCache(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var stats linkPreviewCacheStats
	err := s.db.QueryRow(r.Context(),
		`SELECT count(*), count(image_key) + count(favicon_key), coalesce(sum(size_bytes), 0) FROM link_previews`).
		Scan(&stats.Entries, &stats.ImageFiles, &stats.SizeBytes)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stats)
	return nil
}

type cleanLinkPreviewCacheRequest struct {
	Action string `json:"action" enum:"unused,images,all" doc:"unused: previews no card links to; images: the pictures and icons of all previews, keeping their texts; all: the whole cache."`
}

type cleanLinkPreviewCacheResponse struct {
	Handled int `json:"handled" doc:"Entries deleted, or entries that lost their pictures, by this request."`
	// IsDone is false when the request stopped at its batch limit: send it again.
	IsDone bool `json:"is_done"`
}

// cleanLinkPreviewCache handles one batch of a cache cleanup (instance admins, with the password
// confirmed): previews that nobody links to, all pictures, or everything. What is deleted is
// fetched again as needed, within the usual limits. The pictures of the cache belong to no user,
// so nobody's storage quota changes.
func (s *Server) cleanLinkPreviewCache(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var body cleanLinkPreviewCacheRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	var keys []string
	var handled int
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		// The request was authenticated before the transaction: the admin may have been demoted since.
		if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		var err error
		switch body.Action {
		case cleanUnusedPreviews:
			keys, handled, err = deletePreviews(r.Context(), tx, `NOT EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url])`)
		case cleanAllPreviews:
			keys, handled, err = deletePreviews(r.Context(), tx, `true`)
		case cleanPreviewImages:
			keys, handled, err = dropPreviewImages(r.Context(), tx)
		default:
			return badRequest("action must be unused, images or all")
		}
		if err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditLinkPreviewsCleaned, TargetType: auditTargetSetting, TargetID: settingLinkPreviews,
			Details: map[string]any{"action": body.Action, "handled": handled, "files": len(keys)},
		})
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	writeJSON(w, http.StatusOK, cleanLinkPreviewCacheResponse{Handled: handled, IsDone: handled < linkPreviewCleanupBatch})
	return nil
}

// deletePreviews deletes up to a batch of the entries p that match the condition and returns the
// keys of their files and how many entries it deleted.
func deletePreviews(ctx context.Context, tx pgx.Tx, condition string) ([]string, int, error) {
	rows, err := tx.Query(ctx,
		`DELETE FROM link_previews WHERE (board_id, url) IN (
		   SELECT p.board_id, p.url FROM link_previews p WHERE `+condition+` LIMIT `+strconv.Itoa(linkPreviewCleanupBatch)+`)
		 RETURNING coalesce(image_key, ''), coalesce(favicon_key, '')`)
	if err != nil {
		return nil, 0, err
	}
	return collectCounted(rows)
}

// dropPreviewImages takes the pictures and icons away from up to a batch of entries; their texts
// stay and show on, and the pictures come back when an entry is fetched again.
func dropPreviewImages(ctx context.Context, tx pgx.Tx) ([]string, int, error) {
	rows, err := tx.Query(ctx,
		`WITH old AS (
		   SELECT board_id, url, image_key, favicon_key FROM link_previews
		   WHERE image_key IS NOT NULL OR favicon_key IS NOT NULL LIMIT `+strconv.Itoa(linkPreviewCleanupBatch)+` FOR UPDATE)
		 UPDATE link_previews p SET image_key = NULL, favicon_key = NULL, size_bytes = 0
		 FROM old WHERE p.board_id = old.board_id AND p.url = old.url
		 RETURNING coalesce(old.image_key, ''), coalesce(old.favicon_key, '')`)
	if err != nil {
		return nil, 0, err
	}
	return collectCounted(rows)
}

// collectCounted is collectFileKeys that also says how many rows there were.
func collectCounted(rows pgx.Rows) ([]string, int, error) {
	keyPairs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ImageKey, FaviconKey string }])
	var keys []string
	for _, pair := range keyPairs {
		keys = append(keys, pair.ImageKey, pair.FaviconKey)
	}
	return nonEmpty(keys), len(keyPairs), err
}
