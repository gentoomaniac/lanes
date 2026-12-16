package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

// The fake Trello knows one account: the key and token below.
const (
	fakeTrelloKey   = "fakekey"
	fakeTrelloToken = "fake-good-token"
)

// fakeTrello is a stand-in for api.trello.com. It checks the credentials like Trello does and
// counts the requests it served.
type fakeTrello struct {
	server *httptest.Server

	mu       sync.Mutex
	requests []string
	// handlers answer by request path; the credentials are checked before.
	handlers map[string]http.HandlerFunc
	// publicHandlers answer without credentials, like the hosts of background photos.
	publicHandlers map[string]http.HandlerFunc
}

func (f *fakeTrello) handlePublic(path string, handler http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.publicHandlers[path] = handler
}

func newFakeTrello(t *testing.T) *fakeTrello {
	t.Helper()
	f := &fakeTrello{handlers: map[string]http.HandlerFunc{}, publicHandlers: map[string]http.HandlerFunc{}}
	f.handle("/1/members/me", func(w http.ResponseWriter, r *http.Request) {
		writeFakeJSON(w, obj{"id": "5f0000000000000000000099", "username": "trellouser", "fullName": "Trello User"})
	})
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.Path)
		handler := f.handlers[r.URL.Path]
		public := f.publicHandlers[r.URL.Path]
		f.mu.Unlock()
		if public != nil { // public files are fetched without credentials, which must not be sent
			if r.Header.Get("Authorization") != "" {
				t.Errorf("credentials sent to a public file: %s", r.URL.Path)
			}
			public(w, r)
			return
		}
		wanted := `OAuth oauth_consumer_key="` + fakeTrelloKey + `", oauth_token="` + fakeTrelloToken + `"`
		if r.Header.Get("Authorization") != wanted {
			http.Error(w, "invalid key", http.StatusUnauthorized)
			return
		}
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeTrello) handle(path string, handler http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[path] = handler
}

// served counts the requests whose path starts with the prefix.
func (f *fakeTrello) served(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, path := range f.requests {
		if strings.HasPrefix(path, prefix) {
			count++
		}
	}
	return count
}

// config is a server configuration that talks to the fake and has its API key set.
func (f *fakeTrello) config() config.Config {
	return config.Config{
		RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1,
		TrelloAPIKey: fakeTrelloKey, TrelloBaseURL: f.server.URL,
	}
}

// newTrelloState asks for the single-use value that goes through Trello's authorize page.
func (c *client) newTrelloState() string {
	c.t.Helper()
	return strOf(c.t, c.expect(http.StatusOK, "POST", "/api/import/trello/connect-state", nil), "state")
}

// connectTrello connects like the authorize flow does: a fresh state, then the token.
func (c *client) connectTrello() obj {
	c.t.Helper()
	return c.expect(http.StatusOK, "PUT", "/api/import/trello/connection", obj{"token": fakeTrelloToken, "state": c.newTrelloState()})
}

func writeFakeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
