package mcp_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

func buildLanes(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "lanes")
	if output, err := exec.Command("go", "build", "-o", binary, "../../cmd/lanes").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	return binary
}

// TestLanesMCPCommand runs the real `lanes mcp` binary against the API, as an agent would.
func TestLanesMCPCommand(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")

	binary := buildLanes(t)
	command := exec.Command(binary, "mcp", "--url", s.url, "--token", ada.token)
	command.Env = []string{} // no DATABASE_URL: the command must not need a database
	tools := startSession(t, &mcp.CommandTransport{Command: command})

	tools.call("create_board", obj{"title": "From stdio"})
	if got := list(tools.call("list_boards", nil), "boards"); len(got) != 1 || str(got[0], "title") != "From stdio" {
		t.Fatalf("list_boards: %v", got)
	}

	// A wrong token is a tool error with the API's message, and the token stays out of it.
	bad := exec.Command(binary, "mcp", "--url", s.url, "--token", "lanes_wrong")
	failure := startSession(t, &mcp.CommandTransport{Command: bad}).fails("list_boards", nil)
	if failure == "" || strings.Contains(failure, "lanes_wrong") {
		t.Fatalf("bad token error: %q", failure)
	}
}

// TestLanesMCPCommandTellsWhatChanges: the real binary offers subscriptions and sends an update
// when a subscribed board changes.
func TestLanesMCPCommandTellsWhatChanges(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, cardID := sampleBoard(editor)

	updates := make(chan string, 10)
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) { updates <- req.Params.URI },
	})
	command := exec.Command(buildLanes(t), "mcp", "--url", s.url, "--token", ada.token)
	command.Env = []string{}
	session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: command}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	uri := "lanes://board/" + boardID
	if !session.InitializeResult().Capabilities.Resources.Subscribe {
		t.Fatal("lanes mcp does not offer subscriptions")
	}
	if err := session.Subscribe(t.Context(), &mcp.SubscribeParams{URI: uri}); err != nil {
		t.Fatal(err)
	}
	expect := func(what string) {
		t.Helper()
		select {
		case got := <-updates:
			if got != uri {
				t.Errorf("%s: update for %s, want %s", what, got, uri)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: no update", what)
		}
	}
	expect("catch-up")
	editor.call("update_card", obj{"card_id": cardID, "title": "Changed"})
	expect("after a change")
}

// A client that stops reading must not hold `lanes mcp` for ever: the write that cannot finish
// ends the server with an error, and the updates are not left to pile up.
func TestLanesMCPEndsWhenTheClientStopsReading(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, cardID := sampleBoard(editor)

	toServerR, toServerW := io.Pipe()
	toClientR, toClientW := io.Pipe()
	gate := &gatedReader{ReadCloser: toClientR, open: make(chan struct{})}
	served := make(chan error, 1)
	go func() {
		served <- lanesmcp.ServeStdio(t.Context(), lanesmcp.NewClient(s.url, ada.token), toServerR, toClientW)
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(t.Context(), &mcp.IOTransport{Reader: gate, Writer: toServerW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	uri := "lanes://board/" + boardID
	if err := session.Subscribe(t.Context(), &mcp.SubscribeParams{URI: uri}); err != nil {
		t.Fatal(err)
	}

	gate.closeAfterNextRead() // the client reads no more
	for i := range 20 {
		editor.call("update_card", obj{"card_id": cardID, "title": fmt.Sprint("Changed ", i)})
		select {
		case err := <-served:
			if !errors.Is(err, lanesmcp.ErrClientStalled) {
				t.Errorf("lanes mcp ended with %v, want %v", err, lanesmcp.ErrClientStalled)
			}
			return
		case <-time.After(400 * time.Millisecond):
		}
	}
	t.Fatal("lanes mcp is still running although the client reads nothing")
}

// gatedReader passes reads through until a test makes it stop.
type gatedReader struct {
	io.ReadCloser
	open     chan struct{}
	isClosed atomic.Bool
}

func (g *gatedReader) closeAfterNextRead() { g.isClosed.Store(true) }

func (g *gatedReader) Read(p []byte) (int, error) {
	if g.isClosed.Load() {
		<-g.open // never: a client that has stopped reading
	}
	return g.ReadCloser.Read(p)
}
