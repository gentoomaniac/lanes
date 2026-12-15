package trello_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/trello"
)

const (
	boardID      = "5f0000000000000000000001"
	cardID       = "5f0000000000000000000002"
	attachmentID = "5f0000000000000000000003"
)

func newClient(t *testing.T, handler http.Handler) *trello.Client {
	t.Helper()
	client, _ := newClientAt(t, handler)
	return client
}

// newClientAt is newClient that also returns the address of the fake server.
func newClientAt(t *testing.T, handler http.Handler) (*trello.Client, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := trello.New(server.URL, "the-key", "the-token")
	if err != nil {
		t.Fatal(err)
	}
	return client, server.URL
}

func TestCredentialsGoInTheHeaderNotTheAddress(t *testing.T) {
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != `OAuth oauth_consumer_key="the-key", oauth_token="the-token"` {
			t.Errorf("authorization header: %q", got)
		}
		if strings.Contains(r.URL.String(), "the-token") || strings.Contains(r.URL.String(), "the-key") {
			t.Errorf("credentials in the address: %s", r.URL)
		}
		io.WriteString(w, `{"id":"`+boardID+`","username":"ada","fullName":"Ada"}`)
	}))
	me, err := client.Me(t.Context())
	if err != nil || me.Username != "ada" {
		t.Fatalf("me: %+v, %v", me, err)
	}
}

func TestUnauthorizedAndNotFound(t *testing.T) {
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/1/boards/") {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "invalid token", http.StatusUnauthorized)
	}))
	_, err := client.Boards(t.Context())
	var refused *trello.RefusedError
	if !errors.Is(err, trello.ErrUnauthorized) || !errors.As(err, &refused) || refused.Reason != "invalid token" {
		t.Errorf("boards: want a refusal with Trello's reason, got %v", err)
	}
	if _, err := client.Export(t.Context(), boardID); !errors.Is(err, trello.ErrNotFound) {
		t.Errorf("export: %v", err)
	}
	if _, err := client.Export(t.Context(), "../../members/me"); !errors.Is(err, trello.ErrNotFound) {
		t.Errorf("a board id that is not a Trello id must not reach the server: %v", err)
	}
}

func TestRateLimitIsRetriedThenGivenUp(t *testing.T) {
	var calls atomic.Int32
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, `[{"id":"`+boardID+`","name":"Roadmap","organization":{"id":"o","displayName":"Team"}}]`)
	}))
	boards, err := client.Boards(t.Context())
	if err != nil || len(boards) != 1 || boards[0].Workspace.DisplayName != "Team" || calls.Load() != 3 {
		t.Fatalf("boards %+v after %d calls: %v", boards, calls.Load(), err)
	}

	calls.Store(-100) // always 429
	if _, err := client.Boards(t.Context()); err == nil {
		t.Error("an endless 429 must end in an error")
	}
}

func TestExportIsParsedWithTheImportersBudgets(t *testing.T) {
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("card_attachments") != "true" || r.URL.Query().Get("actions") != "commentCard" {
			t.Errorf("the board request lacks attachments or comments: %s", r.URL.RawQuery)
		}
		io.WriteString(w, `{"id":"`+boardID+`","name":"Roadmap","lists":[{"id":"l1","name":"Todo"}],"cards":[{"id":"`+cardID+`","name":"A","idList":"l1"}]}`)
	}))
	export, err := client.Export(t.Context(), boardID)
	if err != nil || export.Name != "Roadmap" || len(export.Cards) != 1 {
		t.Fatalf("export: %+v, %v", export, err)
	}

	notABoard := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `[]`) }))
	if _, err := notABoard.Export(t.Context(), boardID); err == nil {
		t.Error("an answer that is not a board must be refused")
	}
}

func TestDownloadRefusesFilesAboveTheLimit(t *testing.T) {
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/1/cards/"+cardID+"/attachments/"+attachmentID+"/download/my%20file.txt" {
			t.Errorf("download path: %s", r.URL.EscapedPath())
		}
		io.WriteString(w, "0123456789")
	}))
	body, err := client.Download(t.Context(), cardID, attachmentID, "my file.txt", 10)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(body)
	body.Close()
	if string(content) != "0123456789" {
		t.Errorf("content: %q", content)
	}
	if _, err := client.Download(t.Context(), cardID, attachmentID, "my file.txt", 9); !errors.Is(err, trello.ErrTooLarge) {
		t.Errorf("a file above the limit: %v", err)
	}
}

func TestRedirectsStayOnTrelloHosts(t *testing.T) {
	// Both servers listen on 127.0.0.1 with different ports, which makes them different hosts.
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the client followed a redirect to another host, with header %q", r.Header.Get("Authorization"))
	}))
	defer elsewhere.Close()
	client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/steal", http.StatusFound)
	}))
	_, err := client.Download(t.Context(), cardID, attachmentID, "a.txt", 100)
	if err == nil || !strings.Contains(err.Error(), "refusing to follow a redirect") {
		t.Fatalf("redirect to another host: %v", err)
	}
}

func TestDownloadPhotoSendsNoCredentialsAndOnlyReachesPhotoHosts(t *testing.T) {
	var requests atomic.Int32
	client, base := newClientAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Errorf("credentials sent with a photo request")
		}
		io.WriteString(w, "photo")
	}))
	// The test client only reaches its fake server, which stands in for a photo host.
	body, err := client.DownloadPhoto(t.Context(), base+"/photo.jpg", 100)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()

	// The real client refuses every address that is not https on a photo host, before any request.
	real, err := trello.New(trello.APIBase, "k", "t")
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{
		"https://evil.example/photo.jpg",
		"http://images.unsplash.com/photo.jpg",
		"https://images.unsplash.com:8443/photo.jpg",
		"https://api.trello.com/1/members/me",
		"https://images.unsplash.com.evil.example/photo.jpg",
		"https://u:p@images.unsplash.com/x",
	} {
		if _, err := real.DownloadPhoto(t.Context(), address, 100); !errors.Is(err, trello.ErrHostNotAllowed) {
			t.Errorf("%s: want a refused host, got %v", address, err)
		}
	}
	if requests.Load() != 1 {
		t.Errorf("%d requests", requests.Load())
	}
}

func TestDownloadPhotoRefusesTooLargeAndFailedAnswers(t *testing.T) {
	client, base := newClientAt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing.jpg" {
			http.NotFound(w, r)
			return
		}
		w.Write(make([]byte, 200))
	}))
	if _, err := client.DownloadPhoto(t.Context(), base+"/big.jpg", 100); !errors.Is(err, trello.ErrTooLarge) {
		t.Errorf("large photo: %v", err)
	}
	if _, err := client.DownloadPhoto(t.Context(), base+"/missing.jpg", 100); err == nil {
		t.Error("a 404 must fail")
	}
}

func TestRefusalReasonKeepsOnlyShortPlainText(t *testing.T) {
	for body, want := range map[string]string{
		"invalid key":                      "invalid key",
		"  invalid\ntoken  ":               "invalid token",
		"<html><body>denied</body></html>": "",
		`{"message":"no"}`:                 "",
		strings.Repeat("x", 150):           "",
		"":                                 "",
	} {
		client := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(body))
		}))
		_, err := client.Boards(t.Context())
		var refused *trello.RefusedError
		if !errors.As(err, &refused) || refused.Reason != want {
			t.Errorf("body %q: want reason %q, got %v", body, want, err)
		}
	}
}
