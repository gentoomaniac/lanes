package mcp_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

// shortWriter writes at most limit bytes of a chunk and then returns err (nil: a short write).
type shortWriter struct {
	limit int
	err   error
	got   strings.Builder
}

func (w *shortWriter) Write(p []byte) (int, error) {
	n := min(w.limit, len(p))
	w.got.Write(p[:n])
	return n, w.err
}

// A write that failed or stopped short leaves a half message behind, so nothing may follow it.
func TestAWriteThatFailsEndsTheOutputForGood(t *testing.T) {
	for name, out := range map[string]*shortWriter{
		"an error":    {limit: 3, err: errors.New("broken pipe")},
		"a short one": {limit: 3},
	} {
		counts, errs, failure := lanesmcp.WriteThrough(out, `{"jsonrpc":"2.0"}`+"\n", "second\n")
		if counts[0] != 3 || errs[0] == nil || failure == nil {
			t.Errorf("%s: wrote %d bytes with error %v and failure %v, want the real count, an error and a failure", name, counts[0], errs[0], failure)
		}
		if errs[1] == nil || out.got.String() != `{"j` {
			t.Errorf("%s: the next write got %v and the output is %q, want it refused and nothing appended", name, errs[1], out.got.String())
		}
	}
}

// The token ends while the client keeps starting listens and keeps its input open: lanes mcp
// still returns, with the reason.
func TestLanesMCPEndsWhenTheTokenGoesDuringNewListens(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	boardID, cardID := sampleBoard(ada.connect())
	created := ada.session("POST", "/api/me/tokens", obj{"name": "short-lived"})

	toServerR, toServerW := io.Pipe()
	toClientR, toClientW := io.Pipe()
	served := make(chan error, 1)
	go func() {
		served <- lanesmcp.ServeStdio(t.Context(), lanesmcp.NewClient(s.url, str(created, "token")), toServerR, toClientW)
	}()
	subscribed := make(chan struct{}, 1)
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(context.Context, *mcp.ResourceUpdatedNotificationRequest) {
			select {
			case subscribed <- struct{}{}:
			default:
			}
		},
	})
	session, err := client.Connect(t.Context(), &mcp.IOTransport{Reader: toClientR, Writer: toServerW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	if err := session.Subscribe(t.Context(), &mcp.SubscribeParams{URI: "lanes://board/" + boardID}); err != nil {
		t.Fatal(err)
	}
	<-subscribed // the catch-up: the subscription is held

	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = session.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fmt.Sprintf("lanes://card/%s", cardID) + strings.Repeat("0", i%2)})
			time.Sleep(5 * time.Millisecond)
		}
	}()
	ada.session("DELETE", "/api/me/tokens/"+str(created, "id"), nil)

	select {
	case err := <-served:
		if !errors.Is(err, lanesmcp.ErrTokenInvalid) {
			t.Errorf("lanes mcp ended with %v, want %v", err, lanesmcp.ErrTokenInvalid)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("lanes mcp did not end")
	}
}
