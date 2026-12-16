package api

import (
	"fmt"
	"net/http"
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
}

// myFilesSQL selects the user's ($1) files of the three tables that count toward the quota.
// A place that the user cannot read gets no ids and titles, and the file is deletable by its
// uploader there; where they can read it, can_delete follows the rules of the file's own delete
// endpoint (deleteAttachment, deleteChatFile, deleteBackgroundPhoto), which the delete of
// /api/me/files runs.
var myFilesSQL = fmt.Sprintf(`
SELECT 'attachment' AS source, a.id, a.filename, a.content_type, a.size_bytes, a.created_at,
       CASE WHEN a.is_draft THEN 'draft' WHEN a.comment_id IS NOT NULL THEN 'comment' ELSE 'card' END AS kind,
       r.role >= %[1]d AS is_readable,
       CASE WHEN r.role >= %[1]d THEN a.board_id END, CASE WHEN r.role >= %[1]d THEN b.title END,
       CASE WHEN r.role >= %[1]d THEN a.card_id END, CASE WHEN r.role >= %[1]d THEN c.title END,
       NULL::uuid, NULL::text, NULL::uuid, NULL::text,
       CASE WHEN r.role >= %[1]d THEN r.role >= %[2]d AND (a.comment_id IS NULL OR co.user_id = $1) ELSE true END
FROM attachments a
JOIN boards b ON b.id = a.board_id
JOIN cards c ON c.id = a.card_id
LEFT JOIN comments co ON co.id = a.comment_id
CROSS JOIN LATERAL (SELECT board_access_level(a.board_id, $1::uuid) AS role) r
WHERE a.uploaded_by = $1
UNION ALL
SELECT 'chat_file', f.id, f.filename, f.content_type, f.size_bytes, f.created_at,
       CASE WHEN f.message_id IS NULL THEN 'draft' ELSE 'chat' END,
       ch.id IS NOT NULL,
       NULL::uuid, NULL::text, NULL::uuid, NULL::text,
       ch.id, ch.name, NULL::uuid, NULL::text,
       coalesce(ch.can_write, true)
FROM chat_files f
LEFT JOIN LATERAL (%[3]s) ch ON true
WHERE f.uploaded_by = $1
UNION ALL
SELECT 'background_photo', p.id, p.filename, p.content_type, p.size_bytes, p.created_at, 'board_photo',
       v.manages OR v.needed,
       NULL::uuid, NULL::text, NULL::uuid, NULL::text, NULL::uuid, NULL::text,
       tm.team_id, t.name,
       (v.manages OR NOT v.needed) AND NOT EXISTS (SELECT 1 FROM boards u WHERE u.background = '%[4]s' || p.id::text)
FROM background_photos p
CROSS JOIN LATERAL (SELECT %[5]s AS manages, %[6]s AS needed) v
LEFT JOIN team_members tm ON tm.team_id = p.owner_team_id AND tm.user_id = $1
LEFT JOIN teams t ON t.id = tm.team_id
WHERE p.uploaded_by = $1`,
	roleReader, roleEditor, channelsSQL("$1::uuid", "f.channel_id"), photoPrefix,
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
		       f.team_id::text, f.team_name, f.can_delete
		FROM (`+myFilesSQL+`) AS f(source, id, filename, content_type, size_bytes, created_at, kind, is_readable,
		       board_id, board_title, card_id, card_title, channel_id, channel_name, team_id, team_name, can_delete)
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
