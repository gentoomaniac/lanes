package mcp_test

import (
	"regexp"
	"testing"
	"time"
)

// These tests pin what the live code relies on in the SDK, so that an upgrade that changes it
// fails here and not at a user.

func TestTheLiveServerOffersSubscriptionsButNoListChanges(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")

	live := s.connectLiveToken(ada.token, nil).session.InitializeResult()
	caps := live.Capabilities
	if caps.Resources == nil || !caps.Resources.Subscribe || caps.Resources.ListChanged {
		t.Errorf("resources capability %+v, want subscribe without listChanged", caps.Resources)
	}
	if caps.Tools == nil || caps.Tools.ListChanged || caps.Prompts == nil || caps.Prompts.ListChanged {
		t.Errorf("tools %+v and prompts %+v, want no listChanged: an explicit false is kept", caps.Tools, caps.Prompts)
	}

	// The server of /mcp offers none of it, and its instructions are not the live ones.
	plain := ada.connectHTTP().session.InitializeResult()
	if plain.Capabilities.Resources.Subscribe {
		t.Error("/mcp offers subscriptions")
	}
	if plain.Instructions == live.Instructions || len(live.Instructions) <= len(plain.Instructions) {
		t.Error("the live instructions are the plain ones or shorter")
	}
}

// The live instructions name tools like the plain ones do, and only tools that exist.
func TestTheLiveInstructionsNameOnlyToolsThatExist(t *testing.T) {
	live := newStack(t)
	tools := live.connectLiveToken(live.register("ada").token, nil)
	listed, err := tools.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	for _, tool := range listed.Tools {
		registered[tool.Name] = true
	}
	for _, name := range regexp.MustCompile(`\b[a-z]+_[a-z_]+\b`).FindAllString(tools.session.InitializeResult().Instructions, -1) {
		if !registered[name] {
			t.Errorf("the instructions name %q, which is no tool", name)
		}
	}
}

// The recovery observer of docs/mcp.md: a sending middleware sees the end of a listen, which
// Subscribe never reports. These are the ends a stdio client meets.
func TestTheSendingMiddlewareSeesHowAListenEnds(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	boardID, _ := sampleBoard(ada.connect())
	live := s.connectLiveToken(ada.token, nil)
	uri := "lanes://board/" + boardID
	live.subscribe(uri)

	// A refused listen.
	other := s.connectLiveToken(bob.token, nil)
	if err := other.trySubscribe(uri); err == nil || !isNotFound(err) {
		t.Errorf("refused listen: %v, want not found", err)
	}

	// A listen the server closed.
	if err := live.server.Close(); err != nil {
		t.Log(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		live.mu.Lock()
		err, hasEnded := live.ended[uri]
		live.mu.Unlock()
		if hasEnded && err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the middleware did not see the end of the listen the server closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
