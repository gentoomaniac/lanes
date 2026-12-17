package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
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

// hint is the audience of the next hint, which must be of the type and carry nothing else; the
// board events in between are skipped.
func (b *boardEvents) hint(typ string) (users []string, team string) {
	b.e.t.Helper()
	event := b.next()
	for event["audience"] == nil {
		event = b.next()
	}
	audience, _ := event["audience"].(obj)
	if event["type"] != typ || len(event) != 2 {
		b.e.t.Fatalf("got %v, want only a %s hint with its audience", event, typ)
	}
	list, _ := audience["users"].([]any)
	for _, user := range list {
		users = append(users, user.(string))
	}
	team, _ = audience["team"].(string)
	return users, team
}

func TestCreateBoardHintsItsOwners(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	next := e.boardEventsListener()

	createBoard(ada, obj{"title": "Personal"})
	if users, hinted := next.hint("overview.changed"); !slices.Equal(users, []string{ada.id}) || hinted != "" {
		t.Fatalf("a personal board hints users %v, team %q; want only its creator", users, hinted)
	}

	createBoard(bob, obj{"title": "Team", "owner_team_id": team})
	if users, hinted := next.hint("overview.changed"); len(users) != 0 || hinted != team {
		t.Fatalf("a team board hints users %v, team %q; want the team", users, hinted)
	}
}

// A hint names the members of a team by the team: one notification, however many they are.
func TestHintForABigTeamIsOneNotification(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Everybody"}))
	if _, err := e.pool.Exec(t.Context(),
		`WITH members AS (INSERT INTO users (email, name, password_hash) SELECT 'm' || n || '@example.com', 'm' || n, 'x'
		                  FROM generate_series(1, 500) n RETURNING id)
		 INSERT INTO team_members (team_id, user_id, role) SELECT $1, id, 'member' FROM members`, team); err != nil {
		t.Fatal(err)
	}
	next := e.boardEventsListener()

	createBoard(ada, obj{"title": "For all", "owner_team_id": team})
	createBoard(ada, obj{"title": "Mine"})

	if _, hinted := next.hint("overview.changed"); hinted != team {
		t.Fatalf("the team board's hint is for team %q", hinted)
	}
	// The next event is the one of the second board: the first sent nothing more.
	if users, _ := next.hint("overview.changed"); !slices.Equal(users, []string{ada.id}) {
		t.Fatalf("the next hint is for %v, want the creator of the second board", users)
	}
}

// Whoever loses a board is told, and only they: the servers cannot find them in the rows afterwards.
func TestLosingABoardHintsThoseWhoLoseIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob, cy := e.register("ada"), e.register("bob"), e.register("cy")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	boardID := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "viewer"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": cy.id, "role": "viewer"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/teams", obj{"team_id": team, "role": "viewer"})
	next := e.boardEventsListener()

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)
	if users, hinted := next.hint("overview.changed"); !slices.Equal(users, []string{bob.id}) || hinted != "" {
		t.Fatalf("removing a member hints users %v, team %q; want the member", users, hinted)
	}

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/teams/"+team, nil)
	if users, hinted := next.hint("overview.changed"); len(users) != 0 || hinted != team {
		t.Fatalf("removing a team hints users %v, team %q; want the team", users, hinted)
	}

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID, nil)
	users, _ := next.hint("overview.changed")
	slices.Sort(users)
	if want := []string{ada.id, cy.id}; !slices.Equal(users, sortedCopy(want)) {
		t.Fatalf("deleting a board hints %v, want its remaining members %v", users, want)
	}
}

func sortedCopy(ids []string) []string {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	return sorted
}

// The bots that go with a person lose the team with them, and the hint names them too.
func TestRemovingAMemberHintsTheBotsThatGoWithThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	botID, _ := newBot(t, e, bob, "Triage", "")
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "member"})
	next := e.boardEventsListener()

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+bob.id, nil)

	if users, hinted := next.hint("team.changed"); !slices.Equal(users, []string{bob.id}) || hinted != team {
		t.Fatalf("the removal hints users %v, team %q; want the team and the person", users, hinted)
	}
	users, _ := next.hint("team.changed")
	slices.Sort(users)
	if want := sortedCopy([]string{bob.id, botID}); !slices.Equal(users, want) {
		t.Fatalf("the removal hints %v, want the person and their bot %v", users, want)
	}
}

func TestTrelloImportHintsTheOwnersOfTheNewBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	next := e.boardEventsListener()
	export := trelloFixture(t, "board.json")

	if status, _, _ := ada.importTrelloFile(export, nil); status != http.StatusCreated {
		t.Fatalf("import: status %d", status)
	}
	if users, hinted := next.hint("overview.changed"); !slices.Equal(users, []string{ada.id}) || hinted != "" {
		t.Fatalf("an imported board hints users %v, team %q; want only the importer", users, hinted)
	}

	if status, _, _ := ada.importTrelloFile(export, obj{"owner_team_id": team}); status != http.StatusCreated {
		t.Fatalf("team import: status %d", status)
	}
	if users, hinted := next.hint("overview.changed"); !slices.Equal(users, []string{ada.id}) || hinted != team {
		t.Fatalf("an imported team board hints users %v, team %q; want the importer and the team", users, hinted)
	}
}
