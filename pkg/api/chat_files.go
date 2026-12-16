package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// maxChatFilesPerMessage caps the files of one message. Drafts are capped by the same number per
// uploader and channel, which is all one message can take.
const maxChatFilesPerMessage = 10

// chatFile is a file of a message, or of the uploader's next message while it is a draft.
type chatFile struct {
	ID          string    `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
	IsDeleted   bool      `json:"is_deleted" doc:"A file its uploader cleaned up: only the name and type are left, as a placeholder; there is nothing to download."`
}

const chatFileColumns = `id, filename, content_type, size_bytes, created_at, deleted_at IS NOT NULL`

func (s *Server) registerChatFileRoutes() {
	s.routeUpload("POST /api/chat/channels/{id}/files", s.uploadChatFile)
	s.routeAuthed("GET /api/chat/files/{id}", s.downloadChatFile)
	s.routeAuthed("DELETE /api/chat/files/{id}", s.deleteChatFile)
}

// uploadChatFile stores a draft in the channel: the file belongs to the uploader until a message
// takes it (file_ids of a new or edited message). Whoever may post may upload.
func (s *Server) uploadChatFile(w http.ResponseWriter, r *http.Request, me *user) error {
	channelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	// Refused before the body is read, so that no one fills the store only to be turned away.
	if err := s.requireChannel(r.Context(), me, channelID, true); err != nil {
		return err
	}
	upload, err := s.storeUpload(r, false)
	if err != nil {
		return err
	}
	var created chatFile
	// The uploader's row is locked FOR NO KEY UPDATE so that their uploads take turns, which the
	// quota check relies on (see "Storage quota").
	users := rowLocks{me.ID: lockNoKeyUpdate}
	err = s.inChannelTxLocking(r.Context(), me, channelID, true, users, func(tx pgx.Tx) error {
		if err := requireStorageFor(r.Context(), tx, me.ID, upload.Size); err != nil {
			return err
		}
		err := requireRoom(r.Context(), tx, "unsent files", maxChatFilesPerMessage,
			`SELECT count(*) FROM chat_files WHERE channel_id = $1 AND uploaded_by = $2 AND message_id IS NULL`, channelID, me.ID)
		if err != nil {
			return err
		}
		return tx.QueryRow(r.Context(),
			`INSERT INTO chat_files (channel_id, filename, content_type, size_bytes, storage_key, uploaded_by)
			 VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+chatFileColumns,
			channelID, upload.Filename, upload.ContentType, upload.Size, upload.Key, me.ID).
			Scan(&created.ID, &created.Filename, &created.ContentType, &created.SizeBytes, &created.CreatedAt, &created.IsDeleted)
	})
	if err != nil {
		s.removeFiles(r.Context(), []string{upload.Key})
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// chatFileRow is what the download and delete handlers decide on.
type chatFileRow struct {
	channelID, filename, contentType, uploaderID string
	key                                          *string // nil for a file that was cleaned up
	messageID                                    *string
}

func (s *Server) loadChatFileRow(r *http.Request, fileID string) (chatFileRow, error) {
	var row chatFileRow
	err := s.db.QueryRow(r.Context(),
		`SELECT f.channel_id, f.message_id, f.filename, f.content_type, f.storage_key, f.uploaded_by
		 FROM chat_files f LEFT JOIN chat_messages m ON m.id = f.message_id
		 WHERE f.id = $1 AND m.deleted_at IS NULL`, fileID).
		Scan(&row.channelID, &row.messageID, &row.filename, &row.contentType, &row.key, &row.uploaderID)
	return row, err
}

// downloadChatFile needs read access to the channel, checked on every request, so a user who
// left the team or board loses their files at once. A draft is its uploader's alone.
func (s *Server) downloadChatFile(w http.ResponseWriter, r *http.Request, me *user) error {
	fileID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	row, err := s.loadChatFileRow(r, fileID)
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, row.channelID, false); err != nil {
		return err
	}
	if row.messageID == nil {
		if row.uploaderID != me.ID {
			return errNotFound
		}
		w.Header().Set("Cache-Control", "no-store")
	}
	if row.key == nil {
		return errFileDeleted
	}
	return s.serveStoredFile(w, r, fileID, row.filename, row.contentType, *row.key, false)
}

// deleteChatFile removes the uploader's draft, or a file of their own message, which stays as a
// placeholder (see tombstoneFile); deleting the placeholder removes it for good. A message that
// has no text keeps at least one file or placeholder: deleting the message is how it goes away. With
// ?draft=true it removes only a draft and answers 204 whether or not there was one, which is
// what a composer cleaning up after itself uses: it may not know that its message was created
// (the response got lost) and must never take a published file away.
func (s *Server) deleteChatFile(w http.ResponseWriter, r *http.Request, me *user) error {
	fileID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	row, err := s.loadChatFileRow(r, fileID)
	if err != nil {
		return err
	}
	// Somebody else's file is answered like an unknown id, so that ids are not confirmed; this
	// comes before the access check, which would tell a viewer apart from a stranger.
	if row.uploaderID != me.ID {
		return errNotFound
	}
	if err := s.requireChannel(r.Context(), me, row.channelID, true); err != nil {
		return err
	}
	isDraftOnly := r.URL.Query().Get("draft") == "true"
	var keys []string
	err = s.inChannelTx(r.Context(), me, row.channelID, true, func(tx pgx.Tx) error {
		if isDraftOnly {
			// The cleanup of a composer: a file that a message has taken since stays, atomically.
			var err error
			keys, err = deleteChatFileRows(r.Context(), tx, `id = $1 AND message_id IS NULL`, fileID)
			return err
		}
		// A draft may have been taken by a message since it was read above. The message is locked
		// before the file, like the edit and the deletion of the message lock them.
		var messageID *string
		var isTombstone bool
		if err := tx.QueryRow(r.Context(), `SELECT message_id, deleted_at IS NOT NULL FROM chat_files WHERE id = $1`, fileID).Scan(&messageID, &isTombstone); err != nil {
			return err
		}
		var parentID *string
		if messageID != nil {
			var body string
			err := tx.QueryRow(r.Context(), `SELECT body, parent_id FROM chat_messages WHERE id = $1 FOR UPDATE`, *messageID).
				Scan(&body, &parentID)
			if err != nil {
				return err
			}
			var remaining int
			err = tx.QueryRow(r.Context(), `SELECT count(*) FROM chat_files WHERE message_id = $1 AND id <> $2`, *messageID, fileID).Scan(&remaining)
			if err != nil {
				return err
			}
			if isTombstone && body == "" && remaining == 0 {
				return badRequest("a message without text needs a file; delete the message instead")
			}
		}
		var err error
		if messageID != nil && !isTombstone {
			keys, err = tombstoneFile(r.Context(), tx, "chat_files", `id = $1 AND message_id = $2`, fileID, *messageID)
		} else {
			keys, err = deleteChatFileRows(r.Context(), tx, `id = $1 AND message_id IS NOT DISTINCT FROM $2`, fileID, messageID)
		}
		if err != nil {
			return err
		}
		if len(keys) == 0 && !isTombstone {
			return errNotFound
		}
		if messageID == nil {
			return nil
		}
		return notifyChat(r, tx, chatEvent{Type: eventMessageUpdated, ChannelID: row.channelID, MessageID: *messageID, ParentID: deref(parentID)})
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteChatFileRows deletes the files matching the constant SQL condition (arguments as $1...)
// and returns their storage keys, to pass to removeFiles once the transaction has committed.
func deleteChatFileRows(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx,
		`WITH gone AS (DELETE FROM chat_files WHERE `+where+` RETURNING storage_key) SELECT storage_key FROM gone WHERE storage_key IS NOT NULL`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// claimChatFiles makes the author's drafts of the channel files of the message. The update
// matches on all of that, so somebody else's draft, a draft of another channel, a file that a
// message has already taken and an unknown id all fail the same way; the row locks make a draft
// go to one message only. A message holds at most maxChatFilesPerMessage files.
func claimChatFiles(ctx context.Context, tx pgx.Tx, messageID, channelID, authorID string, fileIDs []string) error {
	if len(fileIDs) == 0 {
		return nil
	}
	invalid := badRequest("file_ids must be your own uploads in this channel that no message has taken yet")
	parsed := make([]string, len(fileIDs))
	for i, fileID := range fileIDs {
		var err error
		if parsed[i], err = parseID(fileID); err != nil {
			return invalid
		}
	}
	// The same file named twice, whatever the case, counts once.
	fileIDs = slices.Compact(slices.Sorted(slices.Values(parsed)))
	tag, err := tx.Exec(ctx,
		`UPDATE chat_files SET message_id = $1
		 WHERE id = ANY($2::uuid[]) AND message_id IS NULL AND channel_id = $3 AND uploaded_by = $4`,
		messageID, fileIDs, channelID, authorID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(fileIDs)) {
		return invalid
	}
	var total int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM chat_files WHERE message_id = $1 AND deleted_at IS NULL`, messageID).Scan(&total); err != nil {
		return err
	}
	if total > maxChatFilesPerMessage {
		return badRequest("a message has at most 10 files")
	}
	return nil
}

// fillChatFiles sets Files of each message to its files, [] for none.
func fillChatFiles(ctx context.Context, db querier, messages []chatMessage) error {
	if len(messages) == 0 {
		return nil
	}
	ids := make([]string, len(messages))
	for i, m := range messages {
		ids[i] = m.ID
	}
	rows, err := db.Query(ctx,
		`SELECT f.message_id, f.id, f.filename, f.content_type, f.size_bytes, f.created_at, f.deleted_at IS NOT NULL
		 FROM chat_files f JOIN chat_messages m ON m.id = f.message_id AND m.deleted_at IS NULL
		 WHERE f.message_id = ANY($1::uuid[]) ORDER BY f.created_at, f.id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	byMessage := map[string][]chatFile{}
	for rows.Next() {
		var messageID string
		var f chatFile
		if err := rows.Scan(&messageID, &f.ID, &f.Filename, &f.ContentType, &f.SizeBytes, &f.CreatedAt, &f.IsDeleted); err != nil {
			return err
		}
		byMessage[messageID] = append(byMessage[messageID], f)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range messages {
		messages[i].Files = byMessage[messages[i].ID]
		if messages[i].Files == nil {
			messages[i].Files = []chatFile{}
		}
	}
	return nil
}
