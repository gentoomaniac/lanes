package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// myFile is a file the user uploaded that counts against their storage quota, with where it
// lives. Where the user can no longer read that place (they left the board, team or channel)
// the row has only the file's own facts: no id and no title of the place, and is_readable is
// false (see "My files" in docs/design.md).
type myFile struct {
	Source      string    `json:"source" doc:"Which table holds the file: attachment, chat_file or background_photo. Together with the id it names the file."`
	ID          string    `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
	Kind        string    `json:"kind" doc:"card (a card attachment), comment (a file of a comment), chat (a file of a chat message), board_photo (a board background photo) or draft (uploaded for a comment or message that was never sent)."`
	IsReadable  bool      `json:"is_readable" doc:"Whether the user can still read the place of the file. When false, the board, card, channel and team fields are null."`
	BoardID     *string   `json:"board_id"`
	BoardTitle  *string   `json:"board_title"`
	CardID      *string   `json:"card_id"`
	CardTitle   *string   `json:"card_title"`
	ChannelID   *string   `json:"channel_id"`
	ChannelName *string   `json:"channel_name"`
	TeamID      *string   `json:"team_id" doc:"The team whose photo library holds a board photo, when the user is in that team."`
	TeamName    *string   `json:"team_name"`
	CanDelete   bool      `json:"can_delete" doc:"Whether DELETE /api/me/files/{source}/{id} will most likely succeed: the delete rules of the file's own endpoint, or, where the place is not readable, that the user uploaded it."`
	InInbox     bool      `json:"in_inbox" doc:"The file is on a card of the user's personal inbox: its place is not readable (no ids or titles), but the page can name it."`
}

type myFilesPage struct {
	Items            []myFile `json:"items"`
	NextCursor       *string  `json:"next_cursor" doc:"Pass as cursor for the next page; null on the last page."`
	StorageUsedBytes int64    `json:"storage_used_bytes" doc:"The total of all the user's files, as GET /api/me has it."`
	StorageLimitMB   int      `json:"storage_limit_mb" doc:"The user's quota in MiB, 0 for none."`
}

// myFilesSort is how the list is ordered: by this column (largest or newest first), then by id.
type myFilesSort struct {
	column string
	// cursorType is the SQL type of the column, to read the cursor's value as.
	cursorType  string
	parseCursor func(string) (any, error)
}

var myFilesSorts = map[string]myFilesSort{
	"size": {column: "size_bytes", cursorType: "bigint", parseCursor: func(v string) (any, error) { return strconv.ParseInt(v, 10, 64) }},
	"date": {column: "created_at", cursorType: "timestamptz", parseCursor: func(v string) (any, error) { return time.Parse(time.RFC3339Nano, v) }},
}

var errBadCursor = badRequest("cursor is not one this list gave")

func (s *Server) registerMyFileRoutes() {
	s.routeAuthed("GET /api/me/files", s.listMyFiles)
	s.routeAuthed("DELETE /api/me/files/{source}/{id}", s.deleteMyFile)
	s.routeAuthed("GET /api/me/files/cleanup", s.previewCleanup)
	s.routeAuthed("POST /api/me/files/cleanup", s.cleanUpOldFiles)
}

// myFilesColumns names the columns of myFilesSQL.
const myFilesColumns = `(source, id, filename, content_type, size_bytes, created_at, kind, is_readable,
	board_id, board_title, card_id, card_title, channel_id, channel_name, team_id, team_name, can_delete, in_inbox)`

// myFilesSQL selects the user's ($1) files of the three tables that count toward the quota.
// A place that the user cannot read gets no ids and titles, and the file is deletable by its
// uploader there; where they can read it, can_delete follows the rules of the file's own delete
// endpoint (deleteAttachment, deleteChatFile, deleteBackgroundPhoto), except that a photo in use
// may go too (its boards get the default background); deleteMyFile checks it again.
var myFilesSQL = fmt.Sprintf(`
SELECT 'attachment' AS source, a.id, a.filename, a.content_type, a.size_bytes, a.created_at,
       CASE WHEN a.is_draft THEN 'draft' WHEN a.comment_id IS NOT NULL THEN 'comment' ELSE 'card' END AS kind,
       r.role >= %[1]d AS is_readable,
       CASE WHEN r.role >= %[1]d THEN a.board_id END, CASE WHEN r.role >= %[1]d THEN b.title END,
       CASE WHEN r.role >= %[1]d THEN a.card_id END, CASE WHEN r.role >= %[1]d THEN c.title END,
       NULL::uuid, NULL::text, NULL::uuid, NULL::text,
       CASE WHEN r.role >= %[1]d THEN r.role >= %[2]d AND (a.comment_id IS NULL OR co.user_id = $1) ELSE true END,
       b.kind = 'inbox'
FROM attachments a
JOIN boards b ON b.id = a.board_id
JOIN cards c ON c.id = a.card_id
LEFT JOIN comments co ON co.id = a.comment_id
CROSS JOIN LATERAL (SELECT board_access_level(a.board_id, $1::uuid) AS role) r
WHERE a.uploaded_by = $1 AND a.deleted_at IS NULL
UNION ALL
SELECT 'chat_file', f.id, f.filename, f.content_type, f.size_bytes, f.created_at,
       CASE WHEN f.message_id IS NULL THEN 'draft' ELSE 'chat' END,
       ch.id IS NOT NULL,
       NULL::uuid, NULL::text, NULL::uuid, NULL::text,
       ch.id, ch.name, NULL::uuid, NULL::text,
       coalesce(ch.can_write, true), false
FROM chat_files f
LEFT JOIN LATERAL (%[3]s) ch ON true
WHERE f.uploaded_by = $1 AND f.deleted_at IS NULL
UNION ALL
SELECT 'background_photo', p.id, p.filename, p.content_type, p.size_bytes, p.created_at, 'board_photo',
       v.manages OR v.needed,
       NULL::uuid, NULL::text, NULL::uuid, NULL::text, NULL::uuid, NULL::text,
       CASE WHEN v.manages OR v.needed THEN tm.team_id END, CASE WHEN v.manages OR v.needed THEN t.name END,
       v.manages OR NOT v.needed, false
FROM background_photos p
CROSS JOIN LATERAL (SELECT %[4]s AS manages, %[5]s AS needed) v
LEFT JOIN team_members tm ON tm.team_id = p.owner_team_id AND tm.user_id = $1
LEFT JOIN teams t ON t.id = tm.team_id
WHERE p.uploaded_by = $1`,
	roleReader, roleEditor, channelsSQL("$1::uuid", "f.channel_id"),
	libraryManagerSQL("$1::uuid"), photoNeededSQL("$1::uuid"))

// listMyFiles returns the user's own uploads, largest first or newest first, with the totals of
// the quota. It never lists anybody else's file, and it names a board, card, channel or team
// only where the user can read it.
func (s *Server) listMyFiles(w http.ResponseWriter, r *http.Request, me *user) error {
	limit, err := pageLimit(r, 50, 100)
	if err != nil {
		return err
	}
	sortName := r.URL.Query().Get("sort")
	if sortName == "" {
		sortName = "size"
	}
	order, ok := myFilesSorts[sortName]
	if !ok {
		return badRequest("sort must be size or date")
	}
	var afterValue any
	var afterID *string
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		value, fileID, found := strings.Cut(raw, "_")
		if !found {
			return errBadCursor
		}
		if fileID, err = parseID(fileID); err != nil {
			return errBadCursor
		}
		if afterValue, err = order.parseCursor(value); err != nil {
			return errBadCursor
		}
		afterID = &fileID
	}
	rows, err := s.db.Query(r.Context(), `
		SELECT f.source, f.id::text, f.filename, f.content_type, f.size_bytes, f.created_at, f.kind, f.is_readable,
		       f.board_id::text, f.board_title, f.card_id::text, f.card_title, f.channel_id::text, f.channel_name,
		       f.team_id::text, f.team_name, f.can_delete, f.in_inbox
		FROM (`+myFilesSQL+`) AS f`+myFilesColumns+`
		WHERE $2::`+order.cursorType+` IS NULL OR (f.`+order.column+`, f.id) < ($2::`+order.cursorType+`, $3::uuid)
		ORDER BY f.`+order.column+` DESC, f.id DESC LIMIT $4`, me.ID, afterValue, afterID, limit+1)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[myFile])
	if err != nil {
		return err
	}
	page := myFilesPage{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[limit-1]
		next := last.cursorValue(sortName) + "_" + last.ID
		page.NextCursor = &next
	}
	if page.StorageUsedBytes, page.StorageLimitMB, err = storageUsage(r.Context(), s.db, me.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// cursorValue is the value of the sort column that the cursor after this file carries.
func (f myFile) cursorValue(sortName string) string {
	if sortName == "date" {
		return f.CreatedAt.Format(time.RFC3339Nano)
	}
	return strconv.FormatInt(f.SizeBytes, 10)
}

// requireMyFileDeletable fails unless the user's file is listed for them with can_delete, so
// that the page's delete never allows more than the list offers. A file of somebody else is
// not listed for the user, which makes it a 404 like an unknown id.
func requireMyFileDeletable(ctx context.Context, tx pgx.Tx, userID, source, fileID string) error {
	var canDelete bool
	err := tx.QueryRow(ctx,
		`SELECT f.can_delete FROM (`+myFilesSQL+`) AS f`+myFilesColumns+` WHERE f.source = $2 AND f.id = $3::uuid`,
		userID, source, fileID).Scan(&canDelete)
	switch {
	case err != nil:
		return err
	case !canDelete:
		return newError(http.StatusForbidden, "you may not delete this file")
	}
	return nil
}

// maxPlaceholdersPerParent bounds the placeholders of one card, comment or message: placeholders
// count toward no file limit and no quota, so without a bound somebody who uploads and deletes
// over and over would grow the rows that every read of that card or message collects.
const maxPlaceholdersPerParent = 20

// placeholderParents is, per table, what a placeholder belongs to: the comment (else the card) of
// an attachment, the message of a chat file.
var placeholderParents = map[string]string{
	"attachments": "coalesce(comment_id, card_id)",
	"chat_files":  "message_id",
}

// tombstoneFile removes the stored file of the rows of table that match where (arguments as
// $1...), but keeps the rows as placeholders ("Deleted file") that count for no bytes, and
// returns the storage keys to pass to removeFiles once the transaction has committed. The oldest
// placeholders of the same parent beyond maxPlaceholdersPerParent are removed. table is a code
// constant.
func tombstoneFile(ctx context.Context, tx pgx.Tx, table, where string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx,
		`WITH old AS (SELECT id, storage_key FROM `+table+` WHERE `+where+` AND deleted_at IS NULL FOR UPDATE)
		 UPDATE `+table+` t SET deleted_at = now(), size_bytes = 0, storage_key = NULL
		 FROM old WHERE t.id = old.id RETURNING old.storage_key`, args...)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(keys) == 0 {
		return keys, err
	}
	parent := placeholderParents[table]
	_, err = tx.Exec(ctx, fmt.Sprintf(
		`DELETE FROM %[1]s WHERE id IN (
		   SELECT id FROM (
		     SELECT id, row_number() OVER (PARTITION BY %[2]s ORDER BY deleted_at DESC, id DESC) AS place
		     FROM %[1]s
		     WHERE deleted_at IS NOT NULL AND %[2]s IN (SELECT %[2]s FROM %[1]s WHERE %[3]s)) ranked
		   WHERE place > %[4]d)`,
		table, parent, where, maxPlaceholdersPerParent), args...)
	return keys, err
}

// deleteMyFile deletes one of the caller's own files with the rules of the list (can_delete).
// A file that is shown somewhere (a card attachment, a comment's or message's file) stays as a
// placeholder; a draft nobody has seen and a photo are removed.
func (s *Server) deleteMyFile(w http.ResponseWriter, r *http.Request, me *user) error {
	fileID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	keys, err := s.deleteMyFileOf(r, me, r.PathValue("source"), fileID)
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteMyFileOf deletes the file and returns the stored files to remove after the commit.
func (s *Server) deleteMyFileOf(r *http.Request, me *user, source, fileID string) ([]string, error) {
	switch source {
	case "attachment":
		return s.deleteMyAttachment(r, me, fileID)
	case "chat_file":
		return s.deleteMyChatFile(r, me, fileID)
	case "background_photo":
		return s.deleteMyPhoto(r, me, fileID)
	}
	return nil, errNotFound
}

// cleanupSummary is what a cleanup of old files would delete, or has deleted.
type cleanupSummary struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

// cleanupResult is the answer of one run of the cleanup, which stops after maxCleanupFilesPerRun
// files: the client asks again while Remaining is above 0 and the run deleted something.
type cleanupResult struct {
	cleanupSummary
	Remaining int `json:"remaining" doc:"How many files the cleanup would still delete."`
}

// maxCleanupFilesPerRun bounds one request of the cleanup, so that a user with very many files
// does not hold a request open for minutes. Every file is its own transaction, so a client that
// goes away in between leaves a consistent state.
const maxCleanupFilesPerRun = 200

// cleanupCandidatesSQL selects, from the user's files ($1) uploaded before $2, the ones a cleanup
// deletes: those the user may delete, except photos that a board uses. A time-based cleanup must
// not quietly give other people's boards the default background; such a photo goes one by one
// from the list.
const cleanupCandidatesSQL = `FROM (` + `%s` + `) AS f` + myFilesColumns + `
	WHERE f.can_delete AND f.created_at < $2
	  AND NOT (f.source = 'background_photo' AND EXISTS (SELECT 1 FROM boards u WHERE u.background = '` + photoPrefix + `' || f.id::text))`

// countCleanupCandidates counts the files, and their bytes, that a cleanup before the time would delete.
func (s *Server) countCleanupCandidates(ctx context.Context, userID string, before time.Time) (cleanupSummary, error) {
	var summary cleanupSummary
	err := s.db.QueryRow(ctx,
		`SELECT count(*), coalesce(sum(f.size_bytes), 0) `+fmt.Sprintf(cleanupCandidatesSQL, myFilesSQL), userID, before).
		Scan(&summary.Count, &summary.Bytes)
	return summary, err
}

func cleanupBefore(r *http.Request) (time.Time, error) {
	before, err := time.Parse(time.RFC3339, r.URL.Query().Get("before"))
	if err != nil {
		return before, badRequest("before must be an RFC 3339 time")
	}
	return before, nil
}

// previewCleanup says how many files and bytes a cleanup before the time would delete, for the
// confirmation the page asks first.
func (s *Server) previewCleanup(w http.ResponseWriter, r *http.Request, me *user) error {
	before, err := cleanupBefore(r)
	if err != nil {
		return err
	}
	summary, err := s.countCleanupCandidates(r.Context(), me.ID, before)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, summary)
	return nil
}

// cleanUpOldFiles deletes up to maxCleanupFilesPerRun of the files that a cleanup before the time
// covers, oldest first, one by one with the rules of deleteMyFile. A file that cannot be deleted
// any more (a role changed since the list was read) is skipped; the answer counts what went and
// what is left.
func (s *Server) cleanUpOldFiles(w http.ResponseWriter, r *http.Request, me *user) error {
	before, err := cleanupBefore(r)
	if err != nil {
		return err
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT f.source, f.id::text, f.size_bytes `+fmt.Sprintf(cleanupCandidatesSQL, myFilesSQL)+`
		 ORDER BY f.created_at, f.id LIMIT $3`, me.ID, before, maxCleanupFilesPerRun)
	if err != nil {
		return err
	}
	type candidate struct {
		source, id string
		sizeBytes  int64
	}
	candidates, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (candidate, error) {
		var c candidate
		err := row.Scan(&c.source, &c.id, &c.sizeBytes)
		return c, err
	})
	if err != nil {
		return err
	}
	var result cleanupResult
	for _, file := range candidates {
		keys, err := s.deleteMyFileOf(r, me, file.source, file.id)
		var apiErr *apiError
		if errors.As(err, &apiErr) && slices.Contains([]int{http.StatusNotFound, http.StatusForbidden, http.StatusConflict}, apiErr.status) {
			continue
		}
		if err != nil {
			return err
		}
		s.removeFiles(r.Context(), keys)
		result.Count++
		result.Bytes += file.sizeBytes
	}
	left, err := s.countCleanupCandidates(r.Context(), me.ID, before)
	if err != nil {
		return err
	}
	result.Remaining = left.Count
	writeJSON(w, http.StatusOK, result)
	return nil
}

func (s *Server) deleteMyAttachment(r *http.Request, me *user, fileID string) (keys []string, err error) {
	var boardID, cardID string
	err = s.db.QueryRow(r.Context(),
		`SELECT board_id, card_id FROM attachments WHERE id = $1 AND uploaded_by = $2 AND deleted_at IS NULL`, fileID, me.ID).
		Scan(&boardID, &cardID)
	if err != nil {
		return nil, err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		keys = nil // set only below, and only for the last run
		if err := requireMyFileDeletable(r.Context(), tx, me.ID, "attachment", fileID); err != nil {
			return err
		}
		var isDraft bool
		if err := tx.QueryRow(r.Context(), `SELECT is_draft FROM attachments WHERE id = $1 FOR UPDATE`, fileID).Scan(&isDraft); err != nil {
			return err
		}
		var err error
		if isDraft {
			keys, err = deleteAttachmentRows(r.Context(), tx, `id = $1`, fileID)
		} else {
			keys, err = tombstoneFile(r.Context(), tx, "attachments", `id = $1`, fileID)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE cards SET cover_attachment_id = NULL WHERE cover_attachment_id = $1`, fileID); err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
	})
	return keys, err
}

func (s *Server) deleteMyChatFile(r *http.Request, me *user, fileID string) (keys []string, err error) {
	var channelID string
	err = s.db.QueryRow(r.Context(),
		`SELECT channel_id FROM chat_files WHERE id = $1 AND uploaded_by = $2 AND deleted_at IS NULL`, fileID, me.ID).Scan(&channelID)
	if err != nil {
		return nil, err
	}
	plan, err := s.channelLockPlan(r.Context(), channelID, rowLocks{me.ID: lockKeyShare})
	if err != nil {
		return nil, err
	}
	err = s.inTxPlanned(r.Context(), plan, func(tx pgx.Tx) error {
		keys = nil
		if err := requireMyFileDeletable(r.Context(), tx, me.ID, "chat_file", fileID); err != nil {
			return err
		}
		var messageID, parentID *string
		if err := tx.QueryRow(r.Context(), `SELECT message_id FROM chat_files WHERE id = $1`, fileID).Scan(&messageID); err != nil {
			return err
		}
		var err error
		if messageID == nil {
			keys, err = deleteChatFileRows(r.Context(), tx, `id = $1 AND message_id IS NULL`, fileID)
		} else {
			// The message is locked before its file, like the edit and the deletion of the message do.
			err = tx.QueryRow(r.Context(), `SELECT parent_id FROM chat_messages WHERE id = $1 FOR UPDATE`, *messageID).Scan(&parentID)
			if err == nil {
				keys, err = tombstoneFile(r.Context(), tx, "chat_files", `id = $1 AND message_id = $2`, fileID, *messageID)
			}
		}
		switch {
		case err != nil:
			return err
		case len(keys) == 0:
			return errNotFound // a message took the draft or deleted the file meanwhile
		case messageID == nil:
			return nil
		}
		return notifyChat(r, tx, chatEvent{Type: eventMessageUpdated, ChannelID: channelID, MessageID: *messageID, ParentID: deref(parentID)})
	})
	return keys, err
}

// deleteMyPhoto removes the photo; the boards that use it get the default background, so they
// are locked with the plan, and a board that took the photo since is a conflict.
func (s *Server) deleteMyPhoto(r *http.Request, me *user, fileID string) (keys []string, err error) {
	var ownerTeamID *string
	err = s.db.QueryRow(r.Context(),
		`SELECT owner_team_id FROM background_photos WHERE id = $1 AND uploaded_by = $2`, fileID, me.ID).Scan(&ownerTeamID)
	if err != nil {
		return nil, err
	}
	boardIDs, err := boardsUsingPhoto(r.Context(), s.db, fileID)
	if err != nil {
		return nil, err
	}
	plan := txPlan{Users: rowLocks{me.ID: lockKeyShare}, Teams: rowLocks{}}.readBoards(boardIDs...)
	if ownerTeamID != nil {
		plan.Teams.raise(*ownerTeamID, lockShare)
	}
	err = s.inTxPlanned(r.Context(), plan, func(tx pgx.Tx) error {
		keys = nil
		if err := lockRow(r.Context(), tx, `SELECT 1 FROM background_photos WHERE id = $1 FOR UPDATE`, fileID); err != nil {
			return err
		}
		if err := requireMyFileDeletable(r.Context(), tx, me.ID, "background_photo", fileID); err != nil {
			return err
		}
		using, err := boardsUsingPhoto(r.Context(), tx, fileID)
		if err != nil {
			return err
		}
		if !slices.Equal(using, boardIDs) {
			return newError(http.StatusConflict, "a board started using the photo, try again")
		}
		if _, err := tx.Exec(r.Context(), `UPDATE boards SET background = $2 WHERE background = $3 || $1::text`, fileID, defaultBackground, photoPrefix); err != nil {
			return err
		}
		for _, boardID := range using {
			if err := notify(r, tx, event{BoardID: boardID, Type: eventBoardUpdated}); err != nil {
				return err
			}
		}
		keys, err = deletePhotoRows(r.Context(), tx, `id = $1`, fileID)
		return err
	})
	return keys, err
}

func boardsUsingPhoto(ctx context.Context, q querier, photoID string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT id FROM boards WHERE background = $2 || $1::text ORDER BY id`, photoID, photoPrefix)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
