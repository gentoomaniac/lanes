package api

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

func TestAvatarSlotsGiveUpWithServiceUnavailableWhenFull(t *testing.T) {
	t.Parallel()
	s := &Server{avatarSlots: make(chan struct{}, 1), avatarSlotWait: 20 * time.Millisecond}
	release, err := s.acquireAvatarSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.acquireAvatarSlot(t.Context()); !errors.Is(err, errAvatarBusy) {
		t.Errorf("full slots: %v, want errAvatarBusy", err)
	}
	release()
	release, err = s.acquireAvatarSlot(t.Context())
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	release()
}

// The tests below call replaceAvatar as a request does that was authenticated before its
// credentials were revoked, a window that HTTP tests cannot hit reliably.
func TestReplaceAvatarRechecksTheCallerInsideTheTransaction(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{db: pool, store: store}
	ctx := t.Context()
	newUser := func(email string) *user {
		var u user
		err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $1, 'x') RETURNING id`, email).Scan(&u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return &u
	}
	withSession := func(u *user, secret string) *http.Request {
		if _, err := pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`,
			hashToken(secret), u.ID); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("DELETE", "/api/me/avatar", nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: secret})
		return r
	}
	remove := func(r *http.Request, caller *user, targetID string) error {
		return s.replaceAvatar(httptest.NewRecorder(), r, caller, targetID, nil)
	}

	live := newUser("live@example.com")
	if err := remove(withSession(live, "live"), live, live.ID); err != nil {
		t.Fatalf("live session: %v", err)
	}

	disabled := newUser("disabled@example.com")
	r := withSession(disabled, "disabled")
	if _, err := pool.Exec(ctx, `UPDATE users SET deactivated = true WHERE id = $1`, disabled.ID); err != nil {
		t.Fatal(err)
	}
	if err := remove(r, disabled, disabled.ID); err != errForbidden {
		t.Errorf("disabled account: %v, want errForbidden", err)
	}

	loggedOut := newUser("out@example.com")
	r = withSession(loggedOut, "out")
	if _, err := pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, loggedOut.ID); err != nil {
		t.Fatal(err)
	}
	if err := remove(r, loggedOut, loggedOut.ID); err != errUnauthorized {
		t.Errorf("ended session: %v, want errUnauthorized", err)
	}

	tokenUser := newUser("token@example.com")
	var tokenID string
	err = pool.QueryRow(ctx,
		`INSERT INTO api_tokens (user_id, name, token_hash, prefix) VALUES ($1, 't', $2, 'lanes_x') RETURNING id`,
		tokenUser.ID, hashToken("secret")).Scan(&tokenID)
	if err != nil {
		t.Fatal(err)
	}
	r = withAuth(httptest.NewRequest("DELETE", "/api/me/avatar", nil), authResult{user: tokenUser, tokenID: tokenID})
	if err := remove(r, tokenUser, tokenUser.ID); err != nil {
		t.Fatalf("live token: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, tokenID); err != nil {
		t.Fatal(err)
	}
	if err := remove(r, tokenUser, tokenUser.ID); err != errUnauthorized {
		t.Errorf("revoked token: %v, want errUnauthorized", err)
	}

	if err := remove(withSession(live, "live2"), live, tokenUser.ID); err != errForbidden {
		t.Errorf("a non-admin removing another user's avatar: %v, want errForbidden", err)
	}
}

func TestStalledUploadsDoNotBlockOtherUsers(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	// The server's own short deadline; a package variable would race with the parallel tests.
	lim := defaultLimits()
	lim.AvatarUploadTimeout = 500 * time.Millisecond
	server := httptest.NewServer(newHandler(t.Context(), pool, config.Config{MaxUploadMB: 1}, store, Options{Limits: lim}))
	t.Cleanup(server.Close)

	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	part, _ := writer.CreateFormFile("file", "me.png")
	part.Write(picture.Bytes())
	writer.Close()
	newRequest := func(secret string, body io.Reader) *http.Request {
		var id string
		err := pool.QueryRow(t.Context(),
			`INSERT INTO users (email, name, password_hash) VALUES ($1, 'u', 'x') RETURNING id`, secret+"@example.com").Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`,
			hashToken(secret), id); err != nil {
			t.Fatal(err)
		}
		r, _ := http.NewRequest("PUT", server.URL+"/api/me/avatar", body)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: secret})
		r.Header.Set(csrfHeader, csrfValue)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		return r
	}

	// Three stalled senders: more than there are decoding slots.
	stalledDone := make(chan error, 3)
	for i := range 3 {
		pipeReader, pipeWriter := io.Pipe()
		t.Cleanup(func() { pipeWriter.Close() })
		go pipeWriter.Write(form.Bytes()[:40])
		request := newRequest(fmt.Sprintf("stalled%d", i), pipeReader)
		go func() {
			resp, err := http.DefaultClient.Do(request)
			if err == nil {
				resp.Body.Close()
			}
			stalledDone <- err
		}()
	}
	time.Sleep(100 * time.Millisecond)

	start := time.Now()
	resp, err := http.DefaultClient.Do(newRequest("fast", bytes.NewReader(form.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || time.Since(start) > 400*time.Millisecond {
		t.Errorf("upload next to stalled ones: %d after %v", resp.StatusCode, time.Since(start))
	}
	for range 3 {
		select {
		case <-stalledDone:
		case <-time.After(5 * time.Second):
			t.Fatal("a stalled upload was not ended by the deadline")
		}
	}
}
