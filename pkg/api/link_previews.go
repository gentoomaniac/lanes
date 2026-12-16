package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/linkpreview"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

const (
	// maxCardPreviews is how many addresses of a card get a preview.
	maxCardPreviews = 3

	linkPreviewTTL        = 7 * 24 * time.Hour
	linkPreviewFailureTTL = 24 * time.Hour
	// unusedPreviewGrace is how long a preview nobody links to any more is kept.
	unusedPreviewGrace = 24 * time.Hour

	linkPreviewWorkers = 2
	// linkPreviewQueueSize bounds the addresses waiting for a worker; the sweep finds what was
	// dropped when the queue was full.
	linkPreviewQueueSize = 256
	// linkPreviewFetchesPerMinute caps how many pages this instance fetches, so that a flood of
	// cards cannot make it a crawler; a job over the limit waits for its turn.
	linkPreviewFetchesPerMinute = 60
	linkPreviewFetchTimeout     = 30 * time.Second
	linkPreviewSweepInterval    = 10 * time.Minute
	// linkPreviewSweepBatch is how many cards or addresses one sweep step handles.
	linkPreviewSweepBatch = 200

	// maxStoredPreviewImage is the limit for the file store; the fetcher already limits images.
	maxStoredPreviewImage = 5 << 20

	defaultLinkPreviewCacheMB = 1024
	// minLinkPreviewCacheMB and maxLinkPreviewCacheMB bound the cache size setting.
	minLinkPreviewCacheMB = 1
	maxLinkPreviewCacheMB = 1 << 20
	// evictionBatch is how many cache entries one eviction step deletes.
	evictionBatch = 50
	// previewUseGrace keeps the last-use time from being written on every image request.
	previewUseGrace = time.Hour
)

// defaultLinkPreviewFetchesPerBoardHour caps the addresses first fetched or refreshed for one
// board per hour, so that one board cannot use up the instance limit.
const defaultLinkPreviewFetchesPerBoardHour = 100

// previewJob is an address to fetch for a board. Previews are cached per board: what one board
// fetched is never shown on another.
type previewJob struct {
	BoardID string
	URL     string
}

// linkPreviewJobs holds the jobs that wait for a worker.
type linkPreviewJobs struct {
	fetcher *linkpreview.Fetcher
	queue   chan previewJob
	// instanceLimit paces all fetches of this instance, boardLimit those of one board.
	instanceLimit, boardLimit *rateLimiter

	mu     sync.Mutex
	queued map[previewJob]bool
}

func newLinkPreviewJobs(fetcher *linkpreview.Fetcher, fetchesPerBoardHour int) *linkPreviewJobs {
	return &linkPreviewJobs{
		fetcher:       fetcher,
		queue:         make(chan previewJob, linkPreviewQueueSize),
		instanceLimit: newRateLimiter(linkPreviewFetchesPerMinute, time.Minute),
		boardLimit:    newRateLimiter(fetchesPerBoardHour, time.Hour),
		queued:        map[previewJob]bool{},
	}
}

// fetcherOptions change how the server's fetcher connects. It is empty in every normal build; the
// e2e build tag (link_previews_e2e.go) adds the address of the browser test's page server.
var fetcherOptions []linkpreview.Option

// linkPreview is what a card shows for one address. The picture and the icon are served by
// GET /api/cards/{id}/link-preview-image. The content is that of a public page fetched without
// credentials, once per board.
type linkPreview struct {
	// URL is the normalised address.
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	SiteName    string `json:"site_name"`
	HasImage    bool   `json:"has_image"`
	HasFavicon  bool   `json:"has_favicon"`
	// IsTitle tells that the card's title is just this address.
	IsTitle bool `json:"is_title" db:"-"`
}

const (
	linkPreviewColumns = `p.url, p.title, p.description, p.site_name, p.image_key IS NOT NULL AS has_image,
		p.favicon_key IS NOT NULL AS has_favicon`
	// linkPreviewMatch picks the previews of card c that can be shown: fetched for its own board,
	// not expired, and with something to show (a failed fetch has neither title nor picture).
	linkPreviewMatch = `p.board_id = c.board_id AND p.url = ANY(c.link_urls) AND p.expires_at > now()
		AND (p.title <> '' OR p.image_key IS NOT NULL)`
	// firstLinkPreviewSQL is a column of queryCards: the first preview of the card as JSON, or NULL.
	firstLinkPreviewSQL = `(SELECT to_json(q) FROM (SELECT ` + linkPreviewColumns + ` FROM link_previews p
		WHERE ` + linkPreviewMatch + ` ORDER BY array_position(c.link_urls, p.url) LIMIT 1) q)`
)

// defaultLinkPreviewsEnabled is the value of the setting until one is stored.
const defaultLinkPreviewsEnabled = true

// linkPreviewsEnabled is the server setting; it defaults to on. It has no Server, so it reads
// the setting with the default of its row in scalarSettings by name.
func linkPreviewsEnabled(ctx context.Context, db querier) (bool, error) {
	return getSetting(ctx, db, settingLinkPreviews, defaultLinkPreviewsEnabled)
}

// cardLinkPreviews returns the previews of the card's addresses, in the order of the addresses.
func cardLinkPreviews(ctx context.Context, db querier, cardID, title string) ([]linkPreview, error) {
	enabled, err := linkPreviewsEnabled(ctx, db)
	if err != nil || !enabled {
		return []linkPreview{}, err
	}
	rows, err := db.Query(ctx,
		`SELECT `+linkPreviewColumns+` FROM cards c, link_previews p WHERE c.id = $1 AND `+linkPreviewMatch+`
		 ORDER BY array_position(c.link_urls, p.url)`, cardID)
	if err != nil {
		return nil, err
	}
	previews, err := pgx.CollectRows(rows, pgx.RowToStructByPos[linkPreview])
	if previews == nil {
		previews = []linkPreview{}
	}
	for i := range previews {
		markTitleLink(title, &previews[i])
	}
	return previews, err
}

// markTitleLink sets IsTitle when the card's title is just the address of the preview.
func markTitleLink(title string, preview *linkPreview) {
	titleLinks := extractLinkURLs(title, "")
	preview.IsTitle = len(titleLinks) == 1 && titleLinks[0] == preview.URL
}

var linkPattern = regexp.MustCompile(`https?://[^\s<>"'\x60\[\]()]+`)

// extractLinkURLs finds the addresses a card gets previews for: its title when that is one
// address, then the addresses in its description. Parentheses end an address, so the closing
// bracket of a Markdown link is not taken along (and addresses that contain parentheses are cut).
func extractLinkURLs(title, description string) []string {
	candidates := []string{strings.TrimSpace(title)}
	if strings.ContainsAny(candidates[0], " \t\r\n") {
		candidates = nil
	}
	candidates = append(candidates, linkPattern.FindAllString(description, 50)...)
	urls := []string{}
	for _, candidate := range candidates {
		address, err := linkpreview.Normalize(strings.TrimRight(candidate, ".,;:!?*_"))
		if err != nil || slices.Contains(urls, address) {
			continue
		}
		if urls = append(urls, address); len(urls) == maxCardPreviews {
			break
		}
	}
	return urls
}

// refreshCardLinks stores the addresses of the card's title and description; call it in the
// transaction that changed them.
func refreshCardLinks(ctx context.Context, tx pgx.Tx, cardID string) error {
	var title, description string
	if err := tx.QueryRow(ctx, `SELECT title, description FROM cards WHERE id = $1`, cardID).Scan(&title, &description); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE cards SET link_urls = $2 WHERE id = $1`, cardID, extractLinkURLs(title, description))
	return err
}

// queueCardPreviews queues the card's addresses that have no fresh preview. Call it after the
// change is committed; it never blocks and a failure only delays the previews to the next sweep.
func (s *Server) queueCardPreviews(ctx context.Context, cardID string) {
	s.queueJobs(ctx,
		`SELECT DISTINCT c.board_id, u.url FROM cards c CROSS JOIN LATERAL unnest(c.link_urls) AS u(url)
		 LEFT JOIN link_previews p ON p.board_id = c.board_id AND p.url = u.url
		 WHERE c.id = $1 AND (p.url IS NULL OR p.expires_at < now())`, cardID)
}

// queueJobs queues the (board, address) pairs the query returns.
func (s *Server) queueJobs(ctx context.Context, query string, args ...any) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		log.Error().Err(err).Msg("find link previews to fetch")
		return
	}
	jobs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[previewJob])
	if err != nil {
		log.Error().Err(err).Msg("find link previews to fetch")
		return
	}
	for _, job := range jobs {
		s.previews.enqueue(job)
	}
}

// enqueue adds a job unless it waits already or the queue is full.
func (j *linkPreviewJobs) enqueue(job previewJob) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.queued[job] {
		return
	}
	select {
	case j.queue <- job:
		j.queued[job] = true
	default:
	}
}

func (j *linkPreviewJobs) done(job previewJob) {
	j.mu.Lock()
	delete(j.queued, job)
	j.mu.Unlock()
}

// waitForInstanceSlot waits until this instance may fetch another page; false when ctx ended.
func (j *linkPreviewJobs) waitForInstanceSlot(ctx context.Context) bool {
	for !j.instanceLimit.allow("fetch", 1) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return true
}

// startLinkPreviewWorkers runs the workers that fetch queued addresses and the sweep, until ctx ends.
func (s *Server) startLinkPreviewWorkers(ctx context.Context) {
	for range linkPreviewWorkers {
		s.workers.start("link preview fetch", func() {
			for {
				select {
				case <-ctx.Done():
					return
				case job := <-s.previews.queue:
					s.fetchLinkPreview(ctx, job)
					s.previews.done(job)
				}
			}
		})
	}
	s.workers.start("link preview sweep", func() {
		for {
			s.sweepLinkPreviews(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(linkPreviewSweepInterval):
			}
		}
	})
}

// sweepLinkPreviews catches up with what the immediate queueing misses: cards that existed before
// previews did, imported cards, expired previews and previews that were dropped from a full
// queue (archived cards and boards are skipped); it also deletes previews that no card links to
// any more.
func (s *Server) sweepLinkPreviews(ctx context.Context) {
	if !s.workOutCardLinks(ctx) {
		return
	}
	if enabled, err := linkPreviewsEnabled(ctx, s.db); err != nil || !enabled {
		return
	}
	const liveCard = `EXISTS (SELECT 1 FROM boards b WHERE b.id = c.board_id AND NOT b.archived) AND NOT c.archived`
	s.queueJobs(ctx,
		`SELECT DISTINCT c.board_id, u.url FROM cards c CROSS JOIN LATERAL unnest(c.link_urls) AS u(url)
		 LEFT JOIN link_previews p ON p.board_id = c.board_id AND p.url = u.url
		 WHERE p.url IS NULL AND `+liveCard+` LIMIT `+strconv.Itoa(linkPreviewSweepBatch))
	// The index on expires_at finds the expired ones.
	s.queueJobs(ctx,
		`SELECT p.board_id, p.url FROM link_previews p WHERE p.expires_at < now()
		   AND EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url] AND `+liveCard+`)
		 ORDER BY p.expires_at LIMIT `+strconv.Itoa(linkPreviewSweepBatch))

	rows, err := s.db.Query(ctx,
		`DELETE FROM link_previews p WHERE p.fetched_at < $1
		   AND NOT EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url])
		 RETURNING coalesce(p.image_key, ''), coalesce(p.favicon_key, '')`, time.Now().Add(-unusedPreviewGrace))
	if err != nil {
		log.Error().Err(err).Msg("delete unused link previews")
		return
	}
	var keys []string
	for rows.Next() {
		var imageKey, faviconKey string
		if err := rows.Scan(&imageKey, &faviconKey); err == nil {
			keys = append(keys, imageKey, faviconKey)
		}
	}
	rows.Close()
	s.removeFiles(ctx, nonEmpty(keys))
}

// workOutCardLinks fills link_urls of the cards that have none yet. It returns false when the
// database failed; a card deleted meanwhile is skipped.
func (s *Server) workOutCardLinks(ctx context.Context) bool {
	for {
		rows, err := s.db.Query(ctx, `SELECT id FROM cards WHERE link_urls IS NULL LIMIT $1`, linkPreviewSweepBatch)
		if err != nil {
			log.Error().Err(err).Msg("find cards without link addresses")
			return false
		}
		cardIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(cardIDs) == 0 {
			return err == nil
		}
		for _, cardID := range cardIDs {
			err := s.inTx(ctx, func(tx pgx.Tx) error { return refreshCardLinks(ctx, tx, cardID) })
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				log.Error().Err(err).Str("card", cardID).Msg("work out link addresses")
				return false
			}
		}
	}
}

func nonEmpty(values []string) []string {
	kept := values[:0]
	for _, value := range values {
		if value != "" {
			kept = append(kept, value)
		}
	}
	return kept
}

// fetchLinkPreview fetches one page and caches the result, a failure as well (for a shorter time).
func (s *Server) fetchLinkPreview(ctx context.Context, job previewJob) {
	if enabled, err := linkPreviewsEnabled(ctx, s.db); err != nil || !enabled {
		return
	}
	// Over the quota of its board the job is dropped: waiting would hold a worker, and the
	// sweep queues it again later.
	if !s.previews.boardLimit.allow(job.BoardID, 1) || !s.previews.waitForInstanceSlot(ctx) {
		return
	}
	fetchCtx, cancel := context.WithTimeout(ctx, linkPreviewFetchTimeout)
	defer cancel()
	preview, err := s.previews.fetcher.Fetch(fetchCtx, job.URL)
	s.metrics.jobRan("link preview fetch", resultOf(err))
	if err != nil {
		s.recordFailedLinkPreview(ctx, job, err)
		return
	}

	imageKey, imageSize := s.storePreviewImage(ctx, preview.Image)
	faviconKey, faviconSize := s.storePreviewImage(ctx, preview.Favicon)
	var oldImageKey, oldFaviconKey *string
	// The row and the event are one transaction: the viewers hear of the preview exactly when it
	// is stored. The old files go after the commit, the new ones if it fails.
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		oldImageKey, oldFaviconKey = nil, nil
		err := tx.QueryRow(ctx, `SELECT image_key, favicon_key FROM link_previews WHERE board_id = $1 AND url = $2`, job.BoardID, job.URL).
			Scan(&oldImageKey, &oldFaviconKey)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO link_previews (board_id, url, expires_at, title, description, site_name, image_key, favicon_key, size_bytes)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			 ON CONFLICT (board_id, url) DO UPDATE SET fetched_at = now(), last_used_at = now(), expires_at = $3, error = NULL,
			   title = $4, description = $5, site_name = $6, image_key = $7, favicon_key = $8, size_bytes = $9`,
			job.BoardID, job.URL, time.Now().Add(linkPreviewTTL), preview.Title, preview.Description, preview.SiteName,
			imageKey, faviconKey, imageSize+faviconSize)
		if err != nil {
			return err
		}
		// One event for the board: its viewers refetch the board, and an open card with it.
		return emitBoardEvent(ctx, tx, "", event{BoardID: job.BoardID, Type: eventBoardUpdated})
	})
	if err != nil {
		log.Error().Err(err).Str("host", hostOf(job.URL)).Msg("store link preview")
		s.removeFiles(ctx, nonEmpty([]string{deref(imageKey), deref(faviconKey)}))
		return
	}
	s.removeFiles(ctx, nonEmpty([]string{deref(oldImageKey), deref(oldFaviconKey)}))
	s.evictLinkPreviews(ctx)
}

// recordFailedLinkPreview stores the failure entry of a page. It clears what an earlier fetch
// found, so that retries cannot keep old content alive; the entry itself stops new fetches for
// a day. If a preview was showing, the viewers hear of it going away in the same transaction.
func (s *Server) recordFailedLinkPreview(ctx context.Context, job previewJob, fetchErr error) {
	var imageKey, faviconKey string
	var wasShowing bool
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO link_previews AS p (board_id, url, expires_at, error) VALUES ($1, $2, $3, $4)
			 ON CONFLICT (board_id, url) DO UPDATE SET fetched_at = now(), expires_at = $3, error = $4,
			   title = '', description = '', site_name = '', image_key = NULL, favicon_key = NULL, size_bytes = 0
			 RETURNING coalesce((SELECT o.image_key FROM link_previews o WHERE o.board_id = $1 AND o.url = $2), ''),
			           coalesce((SELECT o.favicon_key FROM link_previews o WHERE o.board_id = $1 AND o.url = $2), ''),
			           coalesce((SELECT o.error IS NULL FROM link_previews o WHERE o.board_id = $1 AND o.url = $2), false)`,
			job.BoardID, job.URL, time.Now().Add(linkPreviewFailureTTL), clipText(fetchErr.Error(), 300)).Scan(&imageKey, &faviconKey, &wasShowing)
		if err != nil || !wasShowing {
			return err
		}
		return emitBoardEvent(ctx, tx, "", event{BoardID: job.BoardID, Type: eventBoardUpdated})
	})
	if err != nil {
		log.Error().Err(err).Str("host", hostOf(job.URL)).Msg("record failed link preview")
		return
	}
	s.removeFiles(ctx, nonEmpty([]string{imageKey, faviconKey}))
}

// storePreviewImage puts a downloaded picture in the file store and returns its key and size, or nil.
func (s *Server) storePreviewImage(ctx context.Context, image *linkpreview.Image) (*string, int64) {
	if image == nil {
		return nil, 0
	}
	stored, err := s.store.Put(ctx, bytes.NewReader(image.Data), maxStoredPreviewImage, image.ContentType)
	if err != nil {
		log.Error().Err(err).Msg("store link preview image")
		return nil, 0
	}
	return &stored.Key, stored.Size
}

// evictLinkPreviews deletes the least recently used entries with pictures while the cache holds
// more than the size setting allows.
func (s *Server) evictLinkPreviews(ctx context.Context) {
	limitMB, err := readSetting[int](ctx, s, s.db, settingLinkPreviewCacheMB)
	if err != nil {
		log.Error().Err(err).Msg("read the link preview cache size")
		return
	}
	var total int64
	if err := s.db.QueryRow(ctx, `SELECT coalesce(sum(size_bytes), 0) FROM link_previews`).Scan(&total); err != nil {
		log.Error().Err(err).Msg("measure the link preview cache")
		return
	}
	for total > int64(limitMB)<<20 {
		rows, err := s.db.Query(ctx,
			`SELECT board_id, url, size_bytes FROM link_previews WHERE size_bytes > 0 ORDER BY last_used_at LIMIT $1`, evictionBatch)
		if err != nil {
			log.Error().Err(err).Msg("evict link previews")
			return
		}
		candidates, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
			BoardID, URL string
			Size         int64
		}])
		if err != nil || len(candidates) == 0 {
			return
		}
		for _, candidate := range candidates {
			if total <= int64(limitMB)<<20 {
				return
			}
			var imageKey, faviconKey string
			err := s.db.QueryRow(ctx,
				`DELETE FROM link_previews WHERE board_id = $1 AND url = $2
				 RETURNING coalesce(image_key, ''), coalesce(favicon_key, '')`, candidate.BoardID, candidate.URL).Scan(&imageKey, &faviconKey)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				log.Error().Err(err).Msg("evict a link preview")
				return
			}
			total -= candidate.Size
			s.removeFiles(ctx, nonEmpty([]string{imageKey, faviconKey}))
		}
	}
}

func (s *Server) registerLinkPreviewRoutes() {
	s.routePublicRead("GET /api/cards/{id}/link-preview-image", s.linkPreviewImage)
}

// previewImageTypes names the column of each kind of picture and the type it was encoded as.
var previewImageTypes = map[string]struct{ column, contentType string }{
	"image":   {"image_key", "image/jpeg"},
	"favicon": {"favicon_key", "image/png"},
}

// linkPreviewImage serves a picture of a preview to whoever can read the card, and only for the
// addresses the card has now, fetched for its own board. The files are our own re-encoded
// copies; the headers keep them harmless like attachments.
func (s *Server) linkPreviewImage(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleReader); err != nil {
		return err
	}
	kind, ok := previewImageTypes[r.URL.Query().Get("kind")]
	if !ok {
		return badRequest("kind must be image or favicon")
	}
	enabled, err := linkPreviewsEnabled(r.Context(), s.db)
	if err != nil {
		return err
	}
	if !enabled {
		return errNotFound
	}
	var key *string
	err = s.db.QueryRow(r.Context(),
		`UPDATE link_previews p SET last_used_at = CASE WHEN p.last_used_at < $3 THEN now() ELSE p.last_used_at END
		 FROM cards c WHERE c.id = $1 AND c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url]
		   AND p.url = $2 AND p.expires_at > now()
		 RETURNING p.`+kind.column, cardID, r.URL.Query().Get("url"), time.Now().Add(-previewUseGrace)).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && key == nil) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	file, err := s.store.Open(r.Context(), *key)
	if errors.Is(err, storage.ErrNotFound) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	defer file.Close()

	header := w.Header()
	header.Set("Content-Type", kind.contentType)
	header.Set("Content-Disposition", "inline")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "sandbox")
	header.Set("ETag", `"`+*key+`"`)
	header.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", file.ModTime(), file)
	return nil
}

// hostOf is what the logs say about a link: its address can carry a signed query or a secret
// path, and the host is enough to tell which site misbehaves.
func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
