package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// photoPrefix is how boards.background refers to a photo of the owner's library.
	photoPrefix = "image:"
	// maxPhotosPerOwner bounds a library; uploads beyond it are refused. The rows hold the sizes,
	// so a storage quota per owner can be added without changing the model.
	maxPhotosPerOwner = 50
)

// Background photos belong to the owner of a board (an account or a team), not to one board:
// every board of that owner can use them (docs/design.md, "Board photos").
func (s *Server) registerBackgroundPhotoRoutes() {
	s.routeUpload("POST /api/boards/{id}/background-image", s.uploadBackgroundImage)
	s.routeAuthed("GET /api/boards/{id}/background-photos", s.listBackgroundPhotos)
	s.routePublicRead("GET /api/background-photos/{id}", s.downloadBackgroundPhoto)
	s.routeAuthed("DELETE /api/background-photos/{id}", s.deleteBackgroundPhoto)
}

type backgroundPhoto struct {
	ID          string    `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	UploadedBy  *string   `json:"uploaded_by"`
	CreatedAt   time.Time `json:"created_at"`
	InUseBy     int       `json:"in_use_by" doc:"How many boards have the photo as their background."`
	CanDelete   bool      `json:"can_delete" doc:"Whether the caller manages the library and no board uses the photo."`
}

// libraryManagerSQL holds when the user ($userParam) manages the library of the photo p: the
// owning account, or an owner or admin of the owning team.
func libraryManagerSQL(userParam string) string {
	return fmt.Sprintf(
		`(coalesce(p.owner_user_id = %[1]s, false) OR EXISTS (SELECT 1 FROM team_members tm
		   WHERE tm.team_id = p.owner_team_id AND tm.user_id = %[1]s AND tm.role IN ('owner', 'admin')))`, userParam)
}

// photoNeededSQL holds when the user (a SQL expression) needs the photo p without managing it:
// they read a board that uses it, or edit a board of its owner and so choose from the library.
func photoNeededSQL(user string) string {
	return fmt.Sprintf(
		`(EXISTS (SELECT 1 FROM boards b WHERE b.background = '%[1]s' || p.id::text AND board_access_level(b.id, %[2]s) >= %[3]d)
		  OR EXISTS (SELECT 1 FROM boards b WHERE (b.owner_user_id = p.owner_user_id OR b.owner_team_id = p.owner_team_id)
		             AND board_access_level(b.id, %[2]s) >= %[4]d))`, photoPrefix, user, roleReader, roleEditor)
}

// uploadBackgroundImage stores a photo in the library of the board's owner and makes it the
// background. Any editor of the board may upload.
func (s *Server) uploadBackgroundImage(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	upload, err := s.storeUpload(r, true)
	if err != nil {
		return err
	}
	var updated board
	err = s.inBoardLibraryTx(r.Context(), me, boardID, func(tx pgx.Tx, owner boardOwner) error {
		if err := requireStorageFor(r.Context(), tx, me.ID, upload.Size); err != nil {
			return err
		}
		var photos int
		err := tx.QueryRow(r.Context(),
			`SELECT count(*) FROM background_photos WHERE owner_user_id IS NOT DISTINCT FROM $1 AND owner_team_id IS NOT DISTINCT FROM $2`,
			owner.UserID, owner.TeamID).Scan(&photos)
		if err != nil {
			return err
		}
		if photos >= maxPhotosPerOwner {
			return newError(http.StatusConflict, fmt.Sprintf("the photo library is full (%d photos): delete one first", maxPhotosPerOwner))
		}
		var photoID string
		err = tx.QueryRow(r.Context(),
			`INSERT INTO background_photos (owner_user_id, owner_team_id, filename, content_type, size_bytes, storage_key, uploaded_by)
			 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			owner.UserID, owner.TeamID, upload.Filename, upload.ContentType, upload.Size, upload.Key, me.ID).Scan(&photoID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `UPDATE boards SET background = $2 WHERE id = $1`, boardID, photoPrefix+photoID)
		if err != nil {
			return err
		}
		if updated, err = s.loadBoard(r.Context(), tx, me.ID, boardID); err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventBoardUpdated})
	})
	if err != nil {
		s.removeFiles(r.Context(), []string{upload.Key})
		return err
	}
	writeJSON(w, http.StatusCreated, updated)
	return nil
}

// inBoardLibraryTx runs fn in a transaction that, in the lock order (users, teams, boards), holds
// the owner of the board, the board and the owner's library, whose size it may then count and
// extend. The owner is read first to know what to lock, and checked again under the board lock.
func (s *Server) inBoardLibraryTx(ctx context.Context, me *user, boardID string, fn func(tx pgx.Tx, owner boardOwner) error) error {
	var owner boardOwner
	plan := func() (txPlan, error) {
		var err error
		if owner, err = readBoardOwner(ctx, s.db, boardID); err != nil {
			return txPlan{}, err
		}
		// The uploader is locked FOR NO KEY UPDATE for the quota check, see requireStorageFor.
		plan := txPlan{Users: rowLocks{}, Teams: rowLocks{}}.readBoards(boardID)
		plan.Users.raise(me.ID, lockNoKeyUpdate)
		if owner.UserID != nil {
			plan.Users.raise(*owner.UserID, lockKeyShare)
		}
		if owner.TeamID != nil {
			plan.Teams.raise(*owner.TeamID, lockShare)
		}
		return plan, nil
	}
	return s.inTxReplanned(ctx, plan, func(tx pgx.Tx) error {
		current, err := readBoardOwner(ctx, tx, boardID)
		if err != nil {
			return err
		}
		if !current.equals(owner) {
			return errPlanStale
		}
		if err := lockLibrary(ctx, tx, owner); err != nil {
			return err
		}
		return fn(tx, owner)
	})
}

// lockLibrary serialises what changes the size of an owner's library: uploads through different
// boards of one owner, and transfers into it, meet here so that the limit holds. It comes after
// the board lock in the lock order.
func lockLibrary(ctx context.Context, tx pgx.Tx, owner boardOwner) error {
	libraryID := "background photos of "
	if owner.UserID != nil {
		libraryID += *owner.UserID
	} else {
		libraryID += *owner.TeamID
	}
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, libraryID)
	return err
}

// listBackgroundPhotos returns the library of the board's owner, newest first, for the editors
// of the board who choose from it.
func (s *Server) listBackgroundPhotos(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	// The access is part of the query: an editor who lost it (or a board that changed owner)
	// between the check above and the read gets no other owner's library.
	rows, err := s.db.Query(r.Context(),
		`SELECT p.id, p.filename, p.content_type, p.size_bytes, p.uploaded_by, p.created_at,
		        (SELECT count(*) FROM boards u WHERE u.background = $3 || p.id::text),
		        `+libraryManagerSQL("$2::uuid")+`
		 FROM boards b JOIN background_photos p ON p.owner_user_id = b.owner_user_id OR p.owner_team_id = b.owner_team_id
		 WHERE b.id = $1 AND `+boardRoleAtLeastSQL("b.id", "$2::uuid", roleEditor)+`
		 ORDER BY p.created_at DESC, p.id DESC`, boardID, me.ID, photoPrefix)
	if err != nil {
		return err
	}
	photos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[backgroundPhoto])
	if err != nil {
		return err
	}
	if photos == nil {
		photos = []backgroundPhoto{}
	}
	for i := range photos {
		photos[i].CanDelete = photos[i].CanDelete && photos[i].InUseBy == 0 // the query holds the manager flag
	}
	writeJSON(w, http.StatusOK, photos)
	return nil
}

// photoAccess is a photo with what the user may do with it.
type photoAccess struct {
	Filename, ContentType, StorageKey string
	// IsWorldReadable is true when a world-readable board uses the photo.
	IsWorldReadable bool
	// CanManage is true for the library's managers: the owning account, or the owners and admins
	// of the owning team.
	CanManage bool
	// CanView adds those who need the photo without managing it: everybody who reads a board that
	// uses it, and the editors of boards of the same owner, who choose from the library.
	CanView bool
}

// readPhotoAccess reads the photo and the user's access to it (userID is empty for visitors who
// are not logged in); a photo that is gone is errNotFound.
func readPhotoAccess(ctx context.Context, q querier, userID, photoID string) (photoAccess, error) {
	var userParam *string
	if userID != "" {
		userParam = &userID
	}
	var access photoAccess
	var canViewOther bool
	err := q.QueryRow(ctx,
		`SELECT p.filename, p.content_type, p.storage_key,
		        EXISTS (SELECT 1 FROM boards b WHERE b.background = $3 || p.id::text AND b.visibility = 'world'),
		        `+libraryManagerSQL("$2::uuid")+`,
		        `+photoNeededSQL("$2::uuid")+`
		 FROM background_photos p WHERE p.id = $1`,
		photoID, userParam, photoPrefix).
		Scan(&access.Filename, &access.ContentType, &access.StorageKey, &access.IsWorldReadable, &access.CanManage, &canViewOther)
	if errors.Is(err, pgx.ErrNoRows) {
		return access, errNotFound
	}
	access.CanView = access.CanManage || canViewOther
	return access, err
}

func (s *Server) downloadBackgroundPhoto(w http.ResponseWriter, r *http.Request, me *user) error {
	photoID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	access, err := readPhotoAccess(r.Context(), s.db, userIDOf(me), photoID)
	if err == nil && !access.CanView {
		err = errNotFound
	}
	if errors.Is(err, errNotFound) && me == nil {
		// The same answer as for a photo on a board that needs a login, so that ids cannot be probed.
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	return s.serveStoredFile(w, r, photoID, access.Filename, access.ContentType, access.StorageKey, access.IsWorldReadable)
}

// deleteBackgroundPhoto removes a photo from the library, for the library's managers; the photo
// of a board in use cannot go. The team lock keeps a team that is deleted or whose roles change
// from racing the check.
func (s *Server) deleteBackgroundPhoto(w http.ResponseWriter, r *http.Request, me *user) error {
	photoID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var ownerTeamID *string
	err = s.db.QueryRow(r.Context(), `SELECT owner_team_id FROM background_photos WHERE id = $1`, photoID).Scan(&ownerTeamID)
	if err != nil {
		return err
	}
	var keys []string
	plan := txPlan{Users: rowLocks{me.ID: lockKeyShare}, Teams: rowLocks{}}
	if ownerTeamID != nil {
		plan.Teams.raise(*ownerTeamID, lockShare)
	}
	err = s.inTxPlanned(r.Context(), plan, func(tx pgx.Tx) error {
		keys = nil // set only below, and only for the last run
		if err := lockRow(r.Context(), tx, `SELECT 1 FROM background_photos WHERE id = $1 FOR UPDATE`, photoID); err != nil {
			return err
		}
		access, err := readPhotoAccess(r.Context(), tx, me.ID, photoID)
		switch {
		case err != nil:
			return err
		case !access.CanView:
			return errNotFound
		case !access.CanManage:
			return newError(http.StatusForbidden, "Only the owner of the photos, or the owners and admins of the owning team, can delete them")
		}
		var boards int
		err = tx.QueryRow(r.Context(),
			`SELECT count(*) FROM boards b JOIN background_photos p ON b.background = $2 || p.id::text WHERE p.id = $1`,
			photoID, photoPrefix).Scan(&boards)
		if err != nil {
			return err
		}
		if boards > 0 {
			return newError(http.StatusConflict, fmt.Sprintf("the photo is the background of %d %s", boards, pluralBoards(boards)))
		}
		keys, err = deletePhotoRows(r.Context(), tx, `id = $1`, photoID)
		return err
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func pluralBoards(count int) string {
	if count == 1 {
		return "board"
	}
	return "boards"
}

// lockFile serialises the transactions that delete or add rows for the same file, so that of two
// rows that share a file deleted at the same time the last to commit sees the other gone and
// removes the file. Last in the lock order (users, teams, boards, photo rows, files); several
// files are locked in key order.
func lockFiles(ctx context.Context, tx pgx.Tx, keys ...string) error {
	for _, key := range sortedUnique(keys...) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "background photo file "+key); err != nil {
			return err
		}
	}
	return nil
}

// deletePhotoRows deletes the photos matching the constant SQL condition (arguments as $1...)
// and returns the files to remove once the transaction has committed: those that no other row
// uses, because a transferred board's photo shares its file with the copy in the new owner's
// library.
func deletePhotoRows(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, `DELETE FROM background_photos WHERE `+where+` RETURNING storage_key`, args...)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(keys) == 0 {
		return nil, err
	}
	if err := lockFiles(ctx, tx, keys...); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx,
		`SELECT k FROM unnest($1::text[]) k WHERE NOT EXISTS (SELECT 1 FROM background_photos WHERE storage_key = k)`, keys)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// movePhotoToOwner gives the board's photo background a home in the library of its new owner
// (the caller holds the board lock): the board then uses a row of that library, which shares the
// file with the original; the previous owner keeps the original. A copy that already exists in
// the library (the same file, from an earlier transfer) is reused instead of adding another. A
// full library takes no new copy: the transfer still succeeds, and the board falls back to the
// default background (the photo stays in the previous owner's library). A new copy has no
// uploader. Boards without a photo background are left alone.
func movePhotoToOwner(ctx context.Context, tx pgx.Tx, boardID string, owner boardOwner) error {
	var storageKey string
	err := tx.QueryRow(ctx,
		`SELECT p.storage_key FROM boards b JOIN background_photos p ON b.background = $2 || p.id::text WHERE b.id = $1`,
		boardID, photoPrefix).Scan(&storageKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	useBackground := func(photoID string) error {
		_, err := tx.Exec(ctx, `UPDATE boards SET background = $2 WHERE id = $1`, boardID, photoPrefix+photoID)
		return err
	}
	// The photo to reuse is share-locked: until this transaction ends it cannot be deleted, so
	// the board never points at a deleted photo. That lock is taken before the library and file
	// locks (a deleter holds the row lock and then waits for the file lock), and not again after
	// the file lock.
	reusable := func() (photoID string, err error) {
		err = tx.QueryRow(ctx,
			`SELECT id::text FROM background_photos
			 WHERE storage_key = $1 AND owner_user_id IS NOT DISTINCT FROM $2 AND owner_team_id IS NOT DISTINCT FROM $3
			 ORDER BY created_at, id LIMIT 1 FOR SHARE`, storageKey, owner.UserID, owner.TeamID).Scan(&photoID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return photoID, err
	}
	photoID, err := reusable()
	if err != nil {
		return err
	}
	if photoID != "" {
		return useBackground(photoID)
	}

	// No copy yet: add one, under the library lock, where a transfer that was ahead of us may
	// have made one meanwhile.
	if err := lockLibrary(ctx, tx, owner); err != nil {
		return err
	}
	if photoID, err = reusable(); err != nil {
		return err
	}
	if photoID != "" {
		return useBackground(photoID)
	}
	if err := lockFiles(ctx, tx, storageKey); err != nil {
		return err
	}
	var photos int
	err = tx.QueryRow(ctx,
		`SELECT count(*) FROM background_photos WHERE owner_user_id IS NOT DISTINCT FROM $1 AND owner_team_id IS NOT DISTINCT FROM $2`,
		owner.UserID, owner.TeamID).Scan(&photos)
	if err != nil {
		return err
	}
	if photos >= maxPhotosPerOwner {
		_, err = tx.Exec(ctx, `UPDATE boards SET background = $2 WHERE id = $1`, boardID, defaultBackground)
		return err
	}
	err = tx.QueryRow(ctx,
		`INSERT INTO background_photos (owner_user_id, owner_team_id, filename, content_type, size_bytes, storage_key, created_at)
		 SELECT $2, $3, p.filename, p.content_type, p.size_bytes, p.storage_key, p.created_at
		 FROM boards b JOIN background_photos p ON b.background = $4 || p.id::text
		 WHERE b.id = $1
		 RETURNING id::text`, boardID, owner.UserID, owner.TeamID, photoPrefix).Scan(&photoID)
	if err != nil {
		return err
	}
	return useBackground(photoID)
}
