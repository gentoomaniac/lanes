package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/storage"
)

const (
	// sniffLength is how much of a file http.DetectContentType looks at.
	sniffLength = 512
	// maxFilenameRunes keeps absurd names out of the database and the headers.
	maxFilenameRunes = 200
)

// inlineTypes are the only types the browser may show in a page. SVG and HTML can run scripts
// and are always downloaded instead.
var inlineTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// inlineTypeList is inlineTypes as a query argument.
func inlineTypeList() []string {
	types := make([]string, 0, len(inlineTypes))
	for contentType := range inlineTypes {
		types = append(types, contentType)
	}
	return types
}

type attachment struct {
	ID          string    `json:"id"`
	CardID      *string   `json:"card_id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	UploadedBy  *string   `json:"uploaded_by"`
	CreatedAt   time.Time `json:"created_at"`
}

const attachmentColumns = `id, card_id, filename, content_type, size_bytes, uploaded_by, created_at`

func (s *Server) registerAttachmentRoutes() {
	s.routeUpload("POST /api/cards/{id}/attachments", s.uploadAttachment)
	s.routePublicRead("GET /api/attachments/{id}", s.downloadAttachment)
	s.routeAuthed("DELETE /api/attachments/{id}", s.deleteAttachment)
	s.registerBackgroundPhotoRoutes()
}

// maxUploadBytes is the current upload limit: the server setting, or MAX_UPLOAD_MB until one is stored.
func (s *Server) maxUploadBytes(ctx context.Context, q rowQuerier) (int64, error) {
	megabytes, err := getSetting(ctx, q, settingMaxUploadMB, s.cfg.MaxUploadMB)
	return int64(megabytes) << 20, err
}

// cardAttachments returns the files of a card, oldest first.
func (s *Server) cardAttachments(ctx context.Context, cardID string) ([]attachment, error) {
	rows, err := s.db.Query(ctx,
		`SELECT `+attachmentColumns+` FROM attachments WHERE card_id = $1 ORDER BY created_at, id`, cardID)
	if err != nil {
		return nil, err
	}
	attachments, err := pgx.CollectRows(rows, pgx.RowToStructByPos[attachment])
	if attachments == nil {
		attachments = []attachment{}
	}
	return attachments, err
}

func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	created, err := s.receiveAttachment(r, me, boardID, cardID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// uploadedFile is an upload that is in the file store but not recorded yet.
type uploadedFile struct {
	Filename    string
	ContentType string
	Key         string
	Size        int64
}

// storeUpload stores the "file" part of the multipart request. The type comes from the file's
// first bytes: the client's claim is not trusted. With imageOnly, other types are refused before
// anything is stored. The caller records the file and removes it again if that fails.
func (s *Server) storeUpload(r *http.Request, imageOnly bool) (uploadedFile, error) {
	maxFileBytes, err := s.maxUploadBytes(r.Context(), s.db)
	if err != nil {
		return uploadedFile{}, err
	}
	part, err := filePart(r)
	if err != nil {
		return uploadedFile{}, err
	}
	head := make([]byte, sniffLength)
	n, err := io.ReadFull(part, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return uploadedFile{}, uploadError(err, maxFileBytes)
	}
	head = head[:n]
	contentType, _, _ := strings.Cut(http.DetectContentType(head), ";")
	if imageOnly && !inlineTypes[contentType] {
		return uploadedFile{}, badRequest("the file must be a PNG, JPEG, GIF or WebP image")
	}
	stored, err := s.store.Put(r.Context(), io.MultiReader(bytes.NewReader(head), part), maxFileBytes, contentType)
	if err != nil {
		return uploadedFile{}, uploadError(err, maxFileBytes)
	}
	return uploadedFile{Filename: cleanFilename(part.FileName()), ContentType: contentType, Key: stored.Key, Size: stored.Size}, nil
}

// receiveAttachment stores the upload and records it as a file of the card.
//
// The quota is checked in the same transaction, with the uploader's row locked so that their
// parallel uploads take turns. Recording happens under the board's row lock, like every deletion of attachments, so an
// upload cannot slip in between a deleter collecting the file keys and deleting the parent
// (which would orphan the file).
func (s *Server) receiveAttachment(r *http.Request, me *user, boardID, cardID string) (attachment, error) {
	upload, err := s.storeUpload(r, false)
	if err != nil {
		return attachment{}, err
	}
	var created attachment
	err = s.inBoardTxWithLocks(r.Context(), boardID, userLocks{me.ID: lockNoKeyUpdate}, func(tx pgx.Tx) error {
		if err := requireStorageFor(r.Context(), tx, me.ID, upload.Size); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(),
			`INSERT INTO attachments (board_id, card_id, filename, content_type, size_bytes, storage_key, uploaded_by)
			 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+attachmentColumns,
			boardID, cardID, upload.Filename, upload.ContentType, upload.Size, upload.Key, me.ID).
			Scan(&created.ID, &created.CardID, &created.Filename, &created.ContentType, &created.SizeBytes, &created.UploadedBy, &created.CreatedAt)
		if err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: "attachment_added",
			Data: map[string]any{"filename": created.Filename},
		})
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: "card.detail", CardID: cardID})
	})
	if err != nil {
		s.removeFiles(r.Context(), []string{upload.Key})
		return attachment{}, err
	}
	return created, nil
}

// filePart finds the multipart field named "file" without buffering the request.
func filePart(r *http.Request) (*multipart.Part, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, badRequest("expected a multipart/form-data upload")
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, badRequest(`the upload has no "file" field`)
		}
		if err != nil {
			return nil, badRequest("invalid upload: " + err.Error())
		}
		if part.FormName() == "file" {
			return part, nil
		}
	}
}

// uploadError turns a failure while reading or storing an upload into the API error.
func uploadError(err error, limit int64) error {
	var tooBig *http.MaxBytesError
	if errors.Is(err, storage.ErrTooLarge) || errors.As(err, &tooBig) {
		return newError(http.StatusRequestEntityTooLarge, "the file is larger than the limit of "+formatMB(limit))
	}
	return err
}

func formatMB(bytes int64) string { return fmt.Sprintf("%d MB", bytes>>20) }

// cleanFilename drops control characters and overlong names; the browser also sends no path.
func cleanFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if runes := []rune(name); len(runes) > maxFilenameRunes {
		name = string(runes[:maxFilenameRunes])
	}
	if name = strings.TrimSpace(name); name == "" {
		return "file"
	}
	return name
}

func (s *Server) downloadAttachment(w http.ResponseWriter, r *http.Request, me *user) error {
	attachmentID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireRoleFor(r.Context(), me, kindAttachment, attachmentID, roleReader); err != nil {
		return err
	}
	var filename, contentType, key string
	var isWorldReadable bool
	err = s.db.QueryRow(r.Context(),
		`SELECT a.filename, a.content_type, a.storage_key, b.visibility = 'world'
		 FROM attachments a JOIN boards b ON b.id = a.board_id WHERE a.id = $1`, attachmentID).
		Scan(&filename, &contentType, &key, &isWorldReadable)
	if err != nil {
		return err
	}
	return s.serveStoredFile(w, r, attachmentID, filename, contentType, key, isWorldReadable)
}

// serveStoredFile sends a stored file whose access the caller has checked. The file never
// changes, so its id is a good ETag; revalidating on every use keeps lost access effective.
func (s *Server) serveStoredFile(w http.ResponseWriter, r *http.Request, id, filename, contentType, key string, isWorldReadable bool) error {
	file, err := s.store.Open(r.Context(), key)
	if errors.Is(err, storage.ErrNotFound) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	defer file.Close()

	disposition := "attachment"
	if inlineTypes[contentType] {
		disposition = "inline"
	}
	header := w.Header()
	header.Set("Content-Type", contentType)
	header.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filename}))
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "sandbox")
	header.Set("ETag", `"`+id+`"`)
	if isWorldReadable {
		// Anybody may read it, so the browser may keep it as long as it revalidates.
		header.Set("Cache-Control", "private, no-cache")
	}
	http.ServeContent(w, r, filename, file.ModTime(), file)
	return nil
}

// deleteAttachment is allowed for every editor, not only the uploader.
func (s *Server) deleteAttachment(w http.ResponseWriter, r *http.Request, me *user) error {
	attachmentID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var boardID, cardID string
	err = s.db.QueryRow(r.Context(), `SELECT board_id, card_id FROM attachments WHERE id = $1`, attachmentID).Scan(&boardID, &cardID)
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var keys []string
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var err error
		keys, err = deleteAttachmentRows(r.Context(), tx, `id = $1`, attachmentID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: "card.detail", CardID: cardID})
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteAttachmentRows deletes the attachments matching the constant SQL condition (arguments
// as $1...) and returns their storage keys. Callers hold the board's row lock (lockBoard). Pass the keys to removeFiles once the transaction
// has committed: a file is never removed for a change that was rolled back.
func deleteAttachmentRows(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, `DELETE FROM attachments WHERE `+where+` RETURNING storage_key`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// removeFiles deletes stored files. A failure only leaves an orphan file behind, so it is logged.
func (s *Server) removeFiles(ctx context.Context, keys []string) {
	for _, key := range keys {
		if err := s.store.Delete(ctx, key); err != nil {
			log.Error().Err(err).Str("key", key).Msg("delete stored file")
		}
	}
}
