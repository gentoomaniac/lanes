package mcp_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

const streamWait = 10 * time.Second

// clients returns the two ways the stream is opened: in process, as /mcp does, and over the
// network, as `lanes mcp` does.
func (p *person) clients() map[string]*lanesmcp.Client {
	return map[string]*lanesmcp.Client{
		"in process": lanesmcp.NewInProcessClient(p.stack.handler, p.token),
		"network":    lanesmcp.NewClient(p.stack.url, p.token),
	}
}

func openStream(t *testing.T, c *lanesmcp.Client, query url.Values) *lanesmcp.EventStream {
	t.Helper()
	stream, err := lanesmcp.OpenEvents(t.Context(), c, query)
	if err != nil {
		t.Fatalf("open the stream: %v", err)
	}
	t.Cleanup(stream.Close)
	return stream
}

// nextFrame returns the next frame of the named kind, skipping the others, or nil when the
// stream ends first.
func nextFrame(t *testing.T, stream *lanesmcp.EventStream, name string) *lanesmcp.EventFrame {
	t.Helper()
	timeout := time.After(streamWait)
	for {
		select {
		case frame, ok := <-stream.Frames:
			if !ok {
				return nil
			}
			if frame.Name == name {
				return &frame
			}
		case <-timeout:
			t.Fatalf("no %q frame within %v", name, streamWait)
		}
	}
}

func hasEnded(t *testing.T, stream *lanesmcp.EventStream) {
	t.Helper()
	select {
	case frame, ok := <-stream.Frames:
		if ok {
			t.Fatalf("the stream went on with %s %s", frame.Name, frame.Data)
		}
	case <-time.After(streamWait):
		t.Fatalf("the stream did not end within %v", streamWait)
	}
}

func decode(t *testing.T, frame *lanesmcp.EventFrame) obj {
	t.Helper()
	if frame == nil {
		t.Fatal("the stream ended without the frame")
	}
	var out obj
	if err := json.Unmarshal(frame.Data, &out); err != nil {
		t.Fatalf("frame %s: %v", frame.Data, err)
	}
	return out
}

func TestTheEventStreamCarriesTheFramesOfABoard(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()
	boardID := str(tools.call("create_board", obj{"title": "Plans", "visibility": "members"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "Todo"})

	for name, c := range ada.clients() {
		t.Run(name, func(t *testing.T) {
			stream := openStream(t, c, url.Values{"board": {boardID}})
			cardID := str(tools.call("create_card", obj{"board": boardID, "list": "Todo", "title": name}), "id")

			event := decode(t, nextFrame(t, stream, "board"))
			if event["board_id"] != boardID || event["type"] != "card.created" || event["card_id"] != cardID {
				t.Errorf("board frame %v, want card.created of card %s on board %s", event, cardID, boardID)
			}
		})
	}
}

func TestTheEventStreamCarriesOverviewFramesAndNotifications(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	for name, c := range bob.clients() {
		t.Run(name, func(t *testing.T) {
			overview, plain := openStream(t, c, url.Values{"overview": {"boards"}}), openStream(t, c, nil)
			boardID := str(ada.connect().call("create_board", obj{"title": "For " + name, "visibility": "members"}), "id")
			ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})

			if frame := decode(t, nextFrame(t, overview, "overview")); frame["topic"] != "boards" {
				t.Errorf("overview frame %v, want topic boards", frame)
			}
			frame := decode(t, nextFrame(t, plain, "notification"))
			if notification, _ := frame["notification"].(obj); notification["reason"] != "added" {
				t.Errorf("notification frame %v, want the reason added", frame)
			}
		})
	}
}

func TestTheEventStreamEndsWithAnAccessFrameWhenTheRoleIsGone(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	boardID := str(ada.connect().call("create_board", obj{"title": "Plans", "visibility": "members"}), "id")
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})

	for name, c := range bob.clients() {
		t.Run(name, func(t *testing.T) {
			stream := openStream(t, c, url.Values{"board": {boardID}})
			ada.session("DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)

			if frame := decode(t, nextFrame(t, stream, "access")); frame["board_id"] != boardID {
				t.Errorf("access frame %v, want board %s", frame, boardID)
			}
			hasEnded(t, stream)
			ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
		})
	}
}

func TestTheEventStreamEndsWhenItsTokenIsRevoked(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	for name := range ada.clients() {
		t.Run(name, func(t *testing.T) {
			created := ada.session("POST", "/api/me/tokens", obj{"name": name})
			token := &person{token: str(created, "token"), stack: s}
			stream := openStream(t, token.clients()[name], nil)

			ada.session("DELETE", "/api/me/tokens/"+str(created, "id"), nil)

			hasEnded(t, stream)
		})
	}
}

func TestTheEventStreamRefusalsAreTheAPIsErrors(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	boardID := str(ada.connect().call("create_board", obj{"title": "Private", "visibility": "members"}), "id")

	cases := map[string]struct {
		token  string
		query  url.Values
		status int
	}{
		"a token that is not valid":    {"lanes_wrong", nil, http.StatusUnauthorized},
		"a board the token cannot see": {bob.token, url.Values{"board": {boardID}}, http.StatusNotFound},
	}
	for caseName, want := range cases {
		for name, c := range map[string]*lanesmcp.Client{
			"in process": lanesmcp.NewInProcessClient(s.handler, want.token),
			"network":    lanesmcp.NewClient(s.url, want.token),
		} {
			_, err := lanesmcp.OpenEvents(t.Context(), c, want.query)
			var apiErr *lanesmcp.APIError
			if !errors.As(err, &apiErr) || apiErr.Status != want.status {
				t.Errorf("%s, %s: %v, want the API's %d", caseName, name, err, want.status)
			}
			if err != nil && strings.Contains(err.Error(), want.token) {
				t.Errorf("%s, %s: the error names the token: %v", caseName, name, err)
			}
		}
	}
}
