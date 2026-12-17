package api

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	_ "image/gif" // decoders for the upload types; image.Decode picks one by the magic bytes
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/gentoomaniac/lanes/pkg/safeimage"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

const (
	// maxAvatarUploadBytes is the largest avatar file accepted, whatever the attachment limit is.
	maxAvatarUploadBytes = 5 << 20
	// maxAvatarSidePixels bounds the decoded size: a small file can hold a huge image
	// (decompression bomb), so the dimensions are read from the header before decoding.
	maxAvatarSidePixels = 4096
	// avatarSidePixels is the size of the stored square. It is sharp at 32 px on a 4x display.
	avatarSidePixels = 256

	// Decoding a 4096 x 4096 picture takes about 64 MB, so only a few run at once; the others
	// wait for avatarSlotWait and then get a 503.
	maxConcurrentAvatarUploads = 2
	avatarSlotWait             = 5 * time.Second
	// avatarUploadsPerWindow bounds how often one user can make the server decode pictures.
	avatarUploadsPerWindow = 10
	avatarUploadWindow     = 10 * time.Minute
)

// avatarProcessingTimeout bounds the wait for a slot and the decode; a decode that is given up
// on keeps its slot in safeimage until it ends.
const avatarProcessingTimeout = 30 * time.Second

var (
	errAvatarBusy        = newError(http.StatusServiceUnavailable, "busy, try again")
	errTooManyAvatars    = newError(http.StatusTooManyRequests, "too many avatar uploads, try again later")
	errAnimatedWebP      = badRequest("animated WebP is not supported, use a still picture")
	errAvatarNotAPicture = badRequest("the file must be a PNG, JPEG, GIF or WebP image")
)

// avatarURLColumn is a SQL expression for the "avatar_url" of a user: the versioned URL of the
// avatar, or NULL without one. prefix is the table alias of users with its dot, or empty.
// The version (microseconds since the epoch) changes with every upload.
func avatarURLColumn(prefix string) string {
	return `CASE WHEN ` + prefix + `avatar_key IS NULL THEN NULL ELSE '/api/users/' || ` + prefix + `id || '/avatar?v=' || ` +
		`(extract(epoch FROM ` + prefix + `avatar_updated_at) * 1000000)::bigint END`
}

func (s *Server) registerAvatarRoutes() {
	s.routeUploadUpTo("PUT /api/me/avatar", s.uploadAvatar, maxAvatarUploadBytes)
	s.routeAuthed("DELETE /api/me/avatar", s.deleteAvatar)
	s.routePublicRead("GET /api/users/{id}/avatar", s.serveAvatar)
	s.routeAuthed("DELETE /api/admin/users/{id}/avatar", s.removeUserAvatar)
}

// acquireAvatarSlot waits for one of the few decoding slots; the caller releases it with the
// returned function.
func (s *Server) acquireAvatarSlot(ctx context.Context) (release func(), err error) {
	timeout := time.NewTimer(s.avatarSlotWait)
	defer timeout.Stop()
	select {
	case s.avatarSlots <- struct{}{}:
		return func() { <-s.avatarSlots }, nil
	case <-timeout.C:
		return nil, errAvatarBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) uploadAvatar(w http.ResponseWriter, r *http.Request, me *user) error {
	key, err := s.storeUploadedAvatar(w, r, me)
	if err != nil {
		return err
	}
	return s.replaceAvatar(w, r, me, me.ID, &key)
}

// storeUploadedAvatar reads the picture of the request, which counts against the upload limit of
// me, and stores it as a 256 px PNG. It returns the storage key; whoever asked for the upload
// owns the file from then on and removes it again when the change it was for fails.
func (s *Server) storeUploadedAvatar(w http.ResponseWriter, r *http.Request, me *user) (string, error) {
	if !s.avatarLimit.allow(me.ID, 1) {
		return "", errTooManyAvatars
	}
	// A sender that stalls must not hold a decoding slot, so the body is read first, under a
	// deadline for the whole request.
	err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.avatarUploadTimeout))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return "", err
	}
	part, err := filePart(r)
	if err != nil {
		return "", err
	}
	upload, err := io.ReadAll(io.LimitReader(part, maxAvatarUploadBytes+1))
	if err != nil {
		return "", uploadError(err, maxAvatarUploadBytes)
	}
	if len(upload) > maxAvatarUploadBytes {
		return "", newError(http.StatusRequestEntityTooLarge, "the picture is larger than the limit of "+formatMB(maxAvatarUploadBytes))
	}
	encoded, err := s.reencodeAvatar(r.Context(), upload)
	if err != nil {
		return "", err
	}
	stored, err := s.store.Put(r.Context(), encoded, int64(encoded.Len()), "image/png")
	if err != nil {
		return "", err
	}
	return stored.Key, nil
}

// reencodeAvatar decodes and scales the upload and encodes the PNG to store, holding a decoding
// slot meanwhile. Encoding anew keeps nothing of the original, EXIF location data included.
func (s *Server) reencodeAvatar(ctx context.Context, upload []byte) (*bytes.Buffer, error) {
	ctx, cancel := context.WithTimeout(ctx, avatarProcessingTimeout)
	defer cancel()
	release, err := s.acquireAvatarSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	square, err := decodeAvatar(ctx, upload)
	if err != nil {
		return nil, err
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, square); err != nil {
		return nil, err
	}
	return &encoded, nil
}

func (s *Server) deleteAvatar(w http.ResponseWriter, r *http.Request, me *user) error {
	return s.replaceAvatar(w, r, me, me.ID, nil)
}

// removeUserAvatar lets an instance admin take down an avatar, for abuse.
func (s *Server) removeUserAvatar(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	targetID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.replaceAvatar(w, r, me, targetID, nil)
}

// replaceAvatar makes newKey (or none) the avatar of the target user on behalf of caller, answers
// with the updated user and deletes the previous file once the change is committed. A new file
// whose change failed is deleted instead.
//
// The caller's rights are checked again inside the transaction: the check before the body was
// read may be outdated. Caller and target are locked in one statement in id order, like
// patchUser does, so that concurrent user changes cannot deadlock.
func (s *Server) replaceAvatar(w http.ResponseWriter, r *http.Request, caller *user, targetID string, newKey *string) error {
	var oldKey *string
	var updated *user
	err := s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{caller.ID: lockUpdate, targetID: lockUpdate}}, func(tx pgx.Tx) error {
		// inTx retries on a deadlock: nothing may be left over from the failed attempt.
		oldKey, updated = nil, nil
		rows, err := tx.Query(r.Context(),
			`SELECT id, is_admin, admin_from_groups, deactivated, avatar_key FROM users WHERE id IN ($1, $2) ORDER BY id`,
			caller.ID, targetID)
		if err != nil {
			return err
		}
		var isCallerActive, isCallerAdmin, isCallerFromGroups, isTargetFound bool
		for rows.Next() {
			var rowID string
			var isAdmin, isFromGroups, isDeactivated bool
			var key *string
			if err := rows.Scan(&rowID, &isAdmin, &isFromGroups, &isDeactivated, &key); err != nil {
				return err
			}
			if rowID == caller.ID {
				isCallerActive, isCallerAdmin, isCallerFromGroups = !isDeactivated, isAdmin, isFromGroups
			}
			if rowID == targetID {
				oldKey, isTargetFound = key, true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !isTargetFound {
			return pgx.ErrNoRows
		}
		isCallerAdmin, err = s.adminRightApplies(r, tx, caller.ID, isCallerAdmin, isCallerFromGroups)
		if err != nil {
			return err
		}
		if !isCallerActive || (targetID != caller.ID && !isCallerAdmin) {
			return errForbidden
		}
		isLive, err := isCredentialLive(r, tx, caller.ID)
		if err != nil {
			return err
		}
		if !isLive {
			return errUnauthorized
		}
		updated, err = scanUser(tx.QueryRow(r.Context(),
			`UPDATE users SET avatar_key = $2::text, avatar_updated_at = CASE WHEN $2::text IS NULL THEN NULL ELSE now() END
			 WHERE id = $1 RETURNING `+userColumns, targetID, newKey))
		if err != nil {
			return err
		}
		if targetID == caller.ID {
			// The caller's own answer shows the right as this session has it.
			updated.IsAdmin, updated.IsAdminViaSSO = isCallerAdmin, caller.IsAdminViaSSO
		}
		if oldKey == nil || newKey != nil || targetID == caller.ID {
			return nil
		}
		return recordAudit(r.Context(), tx, auditEntry{Kind: auditUserAvatarRemoved, TargetType: auditTargetUser, TargetID: targetID})
	})
	if err != nil {
		if newKey != nil {
			s.removeFiles(r.Context(), []string{*newKey})
		}
		return err
	}
	if oldKey != nil {
		s.removeFiles(r.Context(), []string{*oldKey})
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// isCredentialLive tells whether the session or API token that authenticated the request still
// exists; revoking it after authentication must stop the request.
func isCredentialLive(r *http.Request, q querier, userID string) (bool, error) {
	tokenID := tokenIDOf(r)
	if tokenID == "" {
		return hasSession(r, q, userID)
	}
	var isLive bool
	err := q.QueryRow(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM api_tokens WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL
		                AND (expires_at IS NULL OR expires_at > now()))`, tokenID, userID).Scan(&isLive)
	return isLive, err
}

// decodeAvatar turns an uploaded picture into the square that is stored: the centre of the
// picture, scaled to avatarSidePixels.
func decodeAvatar(ctx context.Context, upload []byte) (*image.RGBA, error) {
	if isAnimatedWebP(upload) {
		return nil, errAnimatedWebP
	}
	// The pipeline shared with the link previews checks the header and the JPEG scans before decoding,
	// and keeps its decode slot until abandoned work really ends.
	picture, err := safeimage.Decode(ctx, upload, safeimage.DecodeLimits{MaxSide: maxAvatarSidePixels, MaxPixels: maxAvatarSidePixels * maxAvatarSidePixels})
	switch {
	case errors.Is(err, safeimage.ErrNotAnImage):
		return nil, errAvatarNotAPicture
	case errors.Is(err, safeimage.ErrImageTooLarge):
		return nil, badRequest("the picture is larger than 4096 x 4096 pixels")
	case errors.Is(err, safeimage.ErrImageRefused):
		return nil, badRequest("the picture is too complex to process")
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, badRequest("the picture is damaged")
	}
	bounds := picture.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	centre := image.Rect(0, 0, side, side).Add(image.Pt(
		bounds.Min.X+(bounds.Dx()-side)/2, bounds.Min.Y+(bounds.Dy()-side)/2))
	square := image.NewRGBA(image.Rect(0, 0, avatarSidePixels, avatarSidePixels))
	xdraw.CatmullRom.Scale(square, square.Bounds(), picture, centre, draw.Src, nil)
	return square, nil
}

// isAnimatedWebP looks for the animation flag of the extended WebP header; the decoder only
// handles still pictures.
func isAnimatedWebP(file []byte) bool {
	const flagsOffset, animationFlag = 20, 0x02
	return len(file) > flagsOffset && string(file[0:4]) == "RIFF" && string(file[8:16]) == "WEBPVP8X" && file[flagsOffset]&animationFlag != 0
}

// boardsWithRoleSQL selects the boards on which the user $1 has a role (viewer or more), the
// sources of board_access_level that are not a board's visibility. It starts from the user's
// own rows, which are indexed, so it costs what the user is a member of and not the number of
// world boards on the instance.
const boardsWithRoleSQL = `
	SELECT id FROM boards WHERE owner_user_id = $1
	UNION SELECT b.id FROM boards b JOIN team_members tm ON tm.team_id = b.owner_team_id WHERE tm.user_id = $1
	UNION SELECT board_id FROM board_members WHERE user_id = $1
	UNION SELECT bt.board_id FROM board_member_teams bt JOIN team_members tm ON tm.team_id = bt.team_id WHERE tm.user_id = $1`

// serveAvatar is open to every logged-in user. A logged-out visitor may see the avatars of the
// people with a role on a world board (owner, members, people of the owning and member teams);
// for everybody else it is a 404 and the page shows initials.
func (s *Server) serveAvatar(w http.ResponseWriter, r *http.Request, me *user) error {
	userID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var key *string
	var version int64
	err = s.db.QueryRow(r.Context(),
		`SELECT avatar_key, coalesce((extract(epoch FROM avatar_updated_at) * 1000000)::bigint, 0) FROM users u
		 WHERE id = $1 AND ($2 OR EXISTS (
		   SELECT 1 FROM boards b
		   WHERE b.visibility = 'world' AND NOT b.archived AND b.id IN (`+boardsWithRoleSQL+`)))`,
		userID, me != nil).Scan(&key, &version)
	if err != nil {
		return err
	}
	if key == nil {
		return errNotFound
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
	header.Set("Content-Type", "image/png")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'")
	// Revalidating on every use (a cheap 304) keeps lost access effective; the "v" in the URL
	// only tells a replaced picture from the old one.
	header.Set("ETag", `"`+strconv.FormatInt(version, 10)+`"`)
	header.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "avatar.png", file.ModTime(), file)
	return nil
}
