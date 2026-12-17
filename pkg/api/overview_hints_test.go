package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// boardEventsListener LISTENs on board_events with a connection of its own, so that a test sees
// what the handlers send without a stream that follows a board.
func (e *env) boardEventsListener() *boardEvents {
	e.t.Helper()
	conn, err := e.pool.Acquire(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(conn.Release)
	if _, err := conn.Exec(e.t.Context(), "LISTEN board_events"); err != nil {
		e.t.Fatal(err)
	}
	return &boardEvents{e: e, wait: conn.Conn().WaitForNotification}
}

type boardEvents struct {
	e    *env
	wait func(context.Context) (*pgconn.Notification, error)
}

// next is the next event sent.
func (b *boardEvents) next() obj {
	b.e.t.Helper()
	ctx, cancel := context.WithTimeout(b.e.t.Context(), eventWait)
	defer cancel()
	n, err := b.wait(ctx)
	if err != nil {
		b.e.t.Fatalf("no board event: %v", err)
	}
	var event obj
	if err := json.Unmarshal([]byte(n.Payload), &event); err != nil {
		b.e.t.Fatal(err)
	}
	return event
}

// hintedUsers collects n events of the type and returns the users they are for.
func (b *boardEvents) hintedUsers(typ string, n int) map[string]bool {
	b.e.t.Helper()
	users := map[string]bool{}
	for range n {
		event := b.next()
		if event["type"] != typ {
			b.e.t.Fatalf("got %v, want %s", event, typ)
		}
		if len(event) != 2 {
			b.e.t.Fatalf("hint %v carries more than its type and user", event)
		}
		users[event["user_id"].(string)] = true
	}
	return users
}

func TestCreateBoardHintsItsOwners(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	cy := e.register("cy")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	next := e.boardEventsListener()

	createBoard(ada, obj{"title": "Personal"})
	if got := next.hintedUsers("overview.gain", 1); !got[ada.id] || len(got) != 1 {
		t.Fatalf("a personal board hints %v, want only its creator", got)
	}

	createBoard(bob, obj{"title": "Team", "owner_team_id": team})
	if got := next.hintedUsers("overview.gain", 2); !got[ada.id] || !got[bob.id] || got[cy.id] {
		t.Fatalf("a team board hints %v, want the team's members", got)
	}
}

func TestTrelloImportHintsTheOwnersOfTheNewBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob, cy := e.register("ada"), e.register("bob"), e.register("cy")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	next := e.boardEventsListener()
	export := trelloFixture(t, "board.json")

	if status, _, _ := ada.importTrelloFile(export, nil); status != http.StatusCreated {
		t.Fatalf("import: status %d", status)
	}
	if got := next.hintedUsers("overview.gain", 1); !got[ada.id] || len(got) != 1 {
		t.Fatalf("an imported board hints %v, want only the importer", got)
	}

	if status, _, _ := ada.importTrelloFile(export, obj{"owner_team_id": team}); status != http.StatusCreated {
		t.Fatalf("team import: status %d", status)
	}
	if got := next.hintedUsers("overview.gain", 2); !got[ada.id] || !got[bob.id] || got[cy.id] {
		t.Fatalf("an imported team board hints %v, want the team's members", got)
	}
}
