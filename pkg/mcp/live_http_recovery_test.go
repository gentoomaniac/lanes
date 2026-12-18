package mcp_test

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestALostBoardEndsTheListensWithOneLastUpdate(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	boardID, cardID := sampleBoard(ada.connect())
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	server, registry := s.mountLive()
	live := s.connectLiveHTTPAt(server.URL, bob.token)
	boardURI, cardURI := "lanes://board/"+boardID, "lanes://card/"+cardID
	live.subscribe(boardURI, cardURI)

	ada.session("DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)

	live.expectUpdate(boardURI)
	live.expectUpdate(cardURI)
	// The listen ended, which the observer sees; the client reads and gets not found, and
	// subscribing again is refused in the same way, which the observer also sees.
	for _, uri := range []string{boardURI, cardURI} {
		live.expectListenEnded(uri)
		if err := live.missing(uri); !isNotFound(err) {
			t.Errorf("after the loss, %s: %v", uri, err)
		}
		if err := live.trySubscribe(uri); err == nil || !isNotFound(err) {
			t.Errorf("subscribing %s again: %v, want not found", uri, err)
		}
	}
	expectHeld(t, registry, 0, 0)
}

// keepSubscribed is the recovery loop of docs/mcp.md: when the observer says a listen ended, the
// agent subscribes again after a backoff, and stops when it is refused with 401. It reports each
// time it subscribed again, and the error that made it stop.
func (ls *liveSession) keepSubscribed(uri string) (resubscribed <-chan struct{}, stopped <-chan error) {
	again, stop := make(chan struct{}, 100), make(chan error, 1)
	go func() {
		backoff := 20 * time.Millisecond
		for ls.t.Context().Err() == nil {
			ls.mu.Lock()
			err, hasEnded := ls.ended[uri]
			delete(ls.ended, uri)
			ls.mu.Unlock()
			if !hasEnded {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			if strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "Unauthorized") {
				stop <- err
				return
			}
			time.Sleep(backoff)
			backoff = min(2*backoff, 200*time.Millisecond)
			_ = ls.session.Unsubscribe(ls.t.Context(), &mcp.UnsubscribeParams{URI: uri})
			if err := ls.session.Subscribe(ls.t.Context(), &mcp.SubscribeParams{URI: uri}); err == nil {
				again <- struct{}{}
			}
		}
	}()
	return again, stop
}

func expectSignal[T any](t *testing.T, signal <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-signal:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out: %s", what)
		panic("unreachable")
	}
}

// What the recovery loop meets: a feed the server closed, a server that restarted, a revoked token.
func TestTheRecoveryLoopSubscribesAgainAfterTheEndOfAListen(t *testing.T) {
	// start gives each case a stack of its own, so that its servers are closed with it.
	start := func(t *testing.T) (s *stack, ada *person, editor *toolSession, boardURI, cardID string) {
		s = newStack(t)
		ada = s.register("ada")
		editor = ada.connect()
		boardID, cardID := sampleBoard(editor)
		return s, ada, editor, "lanes://board/" + boardID, cardID
	}

	t.Run("the server closes the feed", func(t *testing.T) {
		s, ada, editor, boardURI, cardID := start(t)
		server, registry := s.mountLive()
		live := s.connectLiveHTTPAt(server.URL, ada.token)
		live.subscribe(boardURI)
		resubscribed, _ := live.keepSubscribed(boardURI)

		registry.FailFeeds()

		expectSignal(t, resubscribed, "the loop to subscribe again")
		live.expectUpdate(boardURI) // the catch-up
		editor.call("add_comment", obj{"card_id": cardID, "body": "after the close"})
		live.expectUpdate(boardURI)
	})

	t.Run("the server restarts", func(t *testing.T) {
		s, ada, editor, boardURI, cardID := start(t)
		server, _ := s.mountLive()
		live := s.connectLiveHTTPAt(server.URL, ada.token)
		live.subscribe(boardURI)
		resubscribed, _ := live.keepSubscribed(boardURI)

		// No new connection may be accepted while the old ones are cut, or Close waits for it.
		address := server.Listener.Addr().String()
		server.Listener.Close()
		server.CloseClientConnections()
		server.Close()
		var listener net.Listener
		var err error
		for range 100 { // the port may take a moment to be free
			if listener, err = net.Listen("tcp", address); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		s.mountLiveOn(listener)
		// The client goes before the server it listens to, or closing the server waits for it.
		t.Cleanup(func() { live.session.Close() })

		expectSignal(t, resubscribed, "the loop to subscribe again")
		live.expectUpdate(boardURI)
		editor.call("add_comment", obj{"card_id": cardID, "body": "after the restart"})
		live.expectUpdate(boardURI)
	})

	t.Run("the token is revoked", func(t *testing.T) {
		s, ada, _, boardURI, _ := start(t)
		server, _ := s.mountLive()
		created := ada.session("POST", "/api/me/tokens", obj{"name": "short-lived"})
		live := s.connectLiveHTTPAt(server.URL, str(created, "token"))
		live.subscribe(boardURI)
		_, stopped := live.keepSubscribed(boardURI)

		ada.session("DELETE", "/api/me/tokens/"+str(created, "id"), nil)

		if err := expectSignal(t, stopped, "the loop to stop"); err == nil {
			t.Error("the loop stopped without the refusal")
		}
	})
}
