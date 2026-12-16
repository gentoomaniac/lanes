package api_test

import (
	"bytes"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// lockedBuffer is a log sink the server's goroutines may write to.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Not parallel: it swaps the global logger, which the tests that run in parallel would share.
func TestLogsNeverHoldTheRequestPath(t *testing.T) {
	e := newEnv(t)
	e.vetoAtCommit("comments")
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Plan")
	token := createToken(t, f.owner, "ci", 1)

	var out lockedBuffer
	previous, previousLevel := log.Logger, zerolog.GlobalLevel()
	log.Logger = zerolog.New(&out)
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	t.Cleanup(func() {
		log.Logger = previous
		zerolog.SetGlobalLevel(previousLevel)
	})

	// The card id stands for a secret in a path. This request logs as a token request, as a
	// request and, because the commit fails, as an unexpected error.
	status, _ := e.withToken(token, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "veto"})
	if status != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", status)
	}
	logged := out.String()
	for _, message := range []string{"api token request", "request failed", `"request"`} {
		if !strings.Contains(logged, message) {
			t.Errorf("no %s entry in %s", message, logged)
		}
	}
	if strings.Contains(logged, cardID) {
		t.Errorf("the path leaked into the log: %s", logged)
	}
}
