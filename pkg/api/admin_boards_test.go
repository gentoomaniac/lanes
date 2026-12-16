package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

const missingID = "00000000-0000-0000-0000-000000000000"

// adminBoardsFixture has Ada (instance admin), Bob, who owns the board "Secret plans" with one
// card, and Eve, an ordinary user.
type adminBoardsFixture struct {
	e               *env
	ada, bob, eve   *client
	boardID, cardID string
	listPath        string
	boardPath       string
}

const (
	secretBoardTitle = "Secret plans"
	secretCardTitle  = "Layoff list"
)

func newAdminBoardsFixture(t *testing.T) adminBoardsFixture {
	e := newEnv(t)
	f := adminBoardsFixture{e: e, listPath: "/api/admin/boards"}
	f.ada, f.bob, f.eve = e.register("ada"), e.register("bob"), e.register("eve")
	f.boardID = createBoard(f.bob, obj{"title": secretBoardTitle})
	list := id(f.bob.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "To do"}))
	f.cardID = id(f.bob.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": secretCardTitle}))
	f.boardPath = f.listPath + "/" + f.boardID
	return f
}

func (f adminBoardsFixture) listed(query string) []any {
	f.ada.t.Helper()
	return f.ada.expect(http.StatusOK, "GET", f.listPath+query, nil)["boards"].([]any)
}

func TestAdminBoardEndpointsAreAdminOnly(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)

	for _, who := range []*client{f.bob, f.eve} {
		who.expect(http.StatusForbidden, "GET", f.listPath, nil)
		who.expect(http.StatusForbidden, "GET", "/api/admin/teams", nil)
		who.expect(http.StatusForbidden, "PATCH", f.boardPath, obj{"archived": true})
		who.expect(http.StatusForbidden, "DELETE", f.boardPath, nil)
		who.expect(http.StatusForbidden, "POST", f.boardPath+"/join", nil)
	}
	f.e.newClient().expect(http.StatusUnauthorized, "GET", f.listPath, nil)
	if board := f.bob.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)["board"].(obj); board["archived"] != false {
		t.Fatalf("a refused request changed the board: %v", board)
	}
}

func TestAdminMemberCountMatchesTheMembersOfTheBoard(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	cy := f.e.register("cy")
	owningTeam := id(f.bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Owners"}))
	f.bob.expect(http.StatusCreated, "POST", "/api/teams/"+owningTeam+"/members", obj{"user_id": f.eve.id, "role": "member"})
	memberTeam := id(cy.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
	cy.expect(http.StatusCreated, "POST", "/api/teams/"+memberTeam+"/members", obj{"user_id": f.ada.id, "role": "member"})
	teamBoard := createBoard(f.bob, obj{"title": "Shared", "owner_team_id": owningTeam})
	// Ada is both an explicit member and in the member team: counted once.
	f.bob.expect(http.StatusCreated, "POST", "/api/boards/"+teamBoard+"/members", obj{"user_id": f.ada.id, "role": "viewer"})
	if _, err := f.e.pool.Exec(t.Context(),
		`INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'viewer')`, teamBoard, memberTeam); err != nil {
		t.Fatal(err)
	}

	counts := map[string]float64{}
	for _, board := range f.listed("") {
		counts[board.(obj)["id"].(string)] = board.(obj)["member_count"].(float64)
	}
	for _, boardID := range []string{f.boardID, teamBoard} {
		members := f.bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["members"].([]any)
		if float64(len(members)) != counts[boardID] {
			t.Errorf("board %s: %d members listed, count %v", boardID, len(members), counts[boardID])
		}
	}
	if counts[teamBoard] != 4 {
		t.Errorf("shared board count: %v, want 4 (bob, eve, ada, cy)", counts[teamBoard])
	}
}

func TestDemotedAdminLosesTheBoardEndpoints(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	f.ada.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.bob.id, obj{"is_admin": true})
	f.bob.expect(http.StatusOK, "GET", f.listPath, nil)

	f.ada.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.bob.id, obj{"is_admin": false})
	f.bob.expect(http.StatusForbidden, "GET", f.listPath, nil)
	f.bob.expect(http.StatusForbidden, "PATCH", f.boardPath, obj{"archived": true})
	f.bob.expect(http.StatusForbidden, "DELETE", f.boardPath, nil)
	f.bob.expect(http.StatusForbidden, "POST", f.boardPath+"/join", nil)
}

func TestAdminBoardListShowsMetadataOnly(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	team := id(f.bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	createBoard(f.bob, obj{"title": "Team board", "owner_team_id": team})

	body := f.ada.expect(http.StatusOK, "GET", f.listPath, nil)
	boards := body["boards"].([]any)
	if len(boards) != 2 || body["next_cursor"] != nil {
		t.Fatalf("list: %v", body)
	}
	// The team board was created last and comes first.
	teamBoard, secret := boards[0].(obj), boards[1].(obj)
	if teamBoard["owner_team"].(obj)["name"] != "Platform" || teamBoard["member_count"] != float64(1) {
		t.Errorf("team board: %v", teamBoard)
	}
	if secret["title"] != secretBoardTitle || secret["owner_team"] != nil || secret["owner_user"].(obj)["name"] != "bob" ||
		secret["card_count"] != float64(1) || secret["member_count"] != float64(1) || secret["is_member"] != false ||
		secret["last_activity"] == nil || secret["created_at"] == nil {
		t.Errorf("personal board: %v", secret)
	}

	resp, raw := f.ada.fetch(f.listPath)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), secretCardTitle) {
		t.Errorf("the list leaks card titles")
	}
	f.ada.expect(http.StatusNotFound, "GET", "/api/boards/"+f.boardID, nil)
	f.ada.expect(http.StatusNotFound, "GET", "/api/cards/"+f.cardID, nil)
}

func TestAdminBoardListFiltersByUser(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	team := id(f.bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	f.bob.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.eve.id, "role": "member"})
	const teamBoards = 52
	for range teamBoards {
		createBoard(f.bob, obj{"title": "Shared", "owner_team_id": team})
	}
	// Eve is in the team but cannot reach a personal board of Bob's.
	createBoard(f.bob, obj{"title": "Hidden"})
	f.bob.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"email": "eve@example.com", "role": "editor"})
	adaBoard := createBoard(f.ada, obj{"title": "Ada's"})

	count := func(query string) int { return len(f.listed(query)) }
	for query, want := range map[string]int{
		"?user_id=" + f.bob.id: 50, // owner of 54 boards, one page
		"?user_id=" + f.bob.id + "&relation=owner&owner_team_id=personal": 2,
		"?user_id=" + f.eve.id + "&relation=owner":                        0,
		"?user_id=" + f.eve.id + "&relation=member&q=secret":              1,
		"?user_id=" + f.eve.id + "&visibility=members&q=secret":           1,
		"?user_id=" + f.eve.id + "&q=hidden":                              0,
		"?user_id=" + f.ada.id + "&relation=member":                       1,
		"?user_id=" + missingID:                                           0,
	} {
		if got := count(query); got != want {
			t.Errorf("%s: %d boards, want %d", query, got, want)
		}
	}
	if got := f.listed("?user_id=" + f.ada.id); id(got[0].(obj)) != adaBoard || len(got) != 1 {
		t.Errorf("ada's boards: %v", got)
	}

	// Eve reaches the secret board and the team's shared boards: two pages.
	first := f.ada.expect(http.StatusOK, "GET", f.listPath+"?user_id="+f.eve.id, nil)
	second := f.ada.expect(http.StatusOK, "GET", f.listPath+"?user_id="+f.eve.id+"&cursor="+first["next_cursor"].(string), nil)
	if len(first["boards"].([]any)) != 50 || len(second["boards"].([]any)) != teamBoards+1-50 || second["next_cursor"] != nil {
		t.Errorf("pages of eve's boards: %d and %d", len(first["boards"].([]any)), len(second["boards"].([]any)))
	}
	f.ada.expect(http.StatusNotFound, "GET", f.listPath+"?user_id=junk", nil)
	f.ada.expect(http.StatusBadRequest, "GET", f.listPath+"?user_id="+f.eve.id+"&relation=boss", nil)
}

func TestAdminBoardListFiltersAndPages(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	team := id(f.bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	const teamBoards = 54
	for range teamBoards {
		createBoard(f.bob, obj{"title": "Filler", "owner_team_id": team})
	}
	createBoard(f.bob, obj{"title": "Public 100%", "visibility": "world"})

	seen := map[string]bool{}
	path := f.listPath
	pages := 0
	for {
		page := f.ada.expect(http.StatusOK, "GET", path, nil)
		for _, b := range page["boards"].([]any) {
			boardID := b.(obj)["id"].(string)
			if seen[boardID] {
				t.Fatalf("board %v is on two pages", boardID)
			}
			seen[boardID] = true
		}
		pages++
		if page["next_cursor"] == nil {
			break
		}
		path = f.listPath + "?cursor=" + page["next_cursor"].(string)
	}
	if want := teamBoards + 2; pages != 2 || len(seen) != want {
		t.Errorf("%d pages with %d boards, want 2 with %d", pages, len(seen), want)
	}

	const fullPage = 50
	for query, want := range map[string]int{
		"?q=secret":               1,
		"?q=100%25":               1,
		"?owner_team_id=" + team:  fullPage,
		"?owner_team_id=personal": 2,
		"?visibility=world":       1,
		"?visibility=members":     fullPage,
		"?archived=true":          0,
		"?archived=false&q=plan":  1,
	} {
		if got := len(f.listed(query)); got != want {
			t.Errorf("%s: %d boards, want %d", query, got, want)
		}
	}
	f.ada.expect(http.StatusBadRequest, "GET", f.listPath+"?visibility=secret", nil)
	f.ada.expect(http.StatusBadRequest, "GET", f.listPath+"?archived=maybe", nil)
	f.ada.expect(http.StatusBadRequest, "GET", f.listPath+"?cursor=junk", nil)
	f.ada.expect(http.StatusNotFound, "GET", f.listPath+"?owner_team_id=junk", nil)
}

func TestAdminListsAllTeams(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	f.bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"})
	f.eve.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Alpha"})

	teams := f.ada.expectList(http.StatusOK, "GET", "/api/admin/teams", nil)
	if len(teams) != 2 || teams[0]["name"] != "Alpha" || teams[1]["name"] != "Platform" {
		t.Errorf("teams: %v", teams)
	}
}

func TestAdminJoinGrantsAccessAndRecordsActivity(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	stream := f.bob.mustOpenStream(f.boardID)

	joined := f.ada.expect(http.StatusOK, "POST", f.boardPath+"/join", nil)
	if joined["is_member"] != true || joined["member_count"] != float64(2) {
		t.Errorf("joined board: %v", joined)
	}
	if role := f.ada.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)["my_role"]; role != "editor" {
		t.Errorf("role after joining: %v", role)
	}
	if e := stream.next(); e["type"] != "members.changed" {
		t.Errorf("event: %v", e)
	}

	var kind string
	err := f.e.pool.QueryRow(t.Context(),
		`SELECT kind FROM activity WHERE board_id = $1 AND user_id = $2`, f.boardID, f.ada.id).Scan(&kind)
	if err != nil || kind != "admin_joined" {
		t.Errorf("activity: %q, %v", kind, err)
	}

	// Joining again changes nothing and records nothing.
	f.ada.expect(http.StatusOK, "POST", f.boardPath+"/join", nil)
	var count int
	if err := f.e.pool.QueryRow(t.Context(), `SELECT count(*) FROM activity WHERE kind = 'admin_joined'`).Scan(&count); err != nil || count != 1 {
		t.Errorf("%d admin_joined rows, want 1 (%v)", count, err)
	}
	f.ada.expect(http.StatusNotFound, "POST", f.listPath+"/"+missingID+"/join", nil)
}

func TestAdminPatchBoard(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	team := id(f.eve.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	stream := f.bob.mustOpenStream(f.boardID)

	archived := f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"archived": true})
	if archived["archived"] != true {
		t.Errorf("archived: %v", archived)
	}
	for _, want := range []string{"board.updated", "members.changed"} {
		if e := stream.next(); e["type"] != want {
			t.Errorf("event %v, want %s", e, want)
		}
	}
	f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"archived": false})

	// Moving into a team: the team's people own the board, Bob stays on it as an editor.
	moved := f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"owner_team_id": team})
	if moved["owner_team"].(obj)["id"] != team || moved["owner_user"] != nil || moved["visibility"] != "members" || moved["member_count"] != float64(2) {
		t.Errorf("moved board: %v", moved)
	}
	if role := f.eve.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)["my_role"]; role != "owner" {
		t.Errorf("team owner's role: %v", role)
	}
	if role := f.bob.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)["my_role"]; role != "editor" {
		t.Errorf("previous owner's role: %v", role)
	}

	// A board has one owner and the visibility must be known.
	f.ada.expect(http.StatusBadRequest, "PATCH", f.boardPath, obj{"owner_team_id": team, "owner_user_id": f.eve.id})
	f.ada.expect(http.StatusBadRequest, "PATCH", f.boardPath, obj{"visibility": "xyz"})
	f.ada.expect(http.StatusNotFound, "PATCH", f.boardPath, obj{"owner_team_id": missingID})
	f.ada.expect(http.StatusBadRequest, "PATCH", f.boardPath, obj{"owner_team_id": "junk"})
	f.ada.expect(http.StatusNotFound, "PATCH", f.listPath+"/"+missingID, obj{"archived": true})

	personal := f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"owner_user_id": f.eve.id, "visibility": "instance"})
	if personal["owner_team"] != nil || personal["owner_user"].(obj)["name"] != "eve" || personal["visibility"] != "instance" {
		t.Errorf("personal board: %v", personal)
	}
	if role := f.eve.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)["my_role"]; role != "owner" {
		t.Errorf("new owner's role: %v", role)
	}
}

// adminActivityKinds lists what the admin's changes recorded on the board, oldest first.
func (f adminBoardsFixture) adminActivityKinds() []string {
	f.e.t.Helper()
	rows, err := f.e.pool.Query(f.e.t.Context(),
		`SELECT kind FROM activity WHERE board_id = $1 AND kind LIKE 'admin\_%' ORDER BY id`, f.boardID)
	if err != nil {
		f.e.t.Fatal(err)
	}
	kinds, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		f.e.t.Fatal(err)
	}
	return kinds
}

func TestEveryAccessGrantingChangeIsRecorded(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	team := id(f.eve.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))

	f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"archived": true})
	if kinds := f.adminActivityKinds(); len(kinds) != 0 {
		t.Errorf("archiving records %v, want nothing", kinds)
	}
	f.ada.expect(http.StatusOK, "PATCH", f.boardPath, f.ada.makeWorld())
	f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"owner_team_id": team})
	// Transferring the board to oneself is joining it: it gives the admin access, however the id is spelled.
	f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"owner_user_id": strings.ToUpper(f.ada.id)})
	f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"owner_user_id": f.bob.id})

	want := []string{"admin_visibility", "admin_transferred", "admin_transferred", "admin_joined", "admin_transferred"}
	if got := f.adminActivityKinds(); !slices.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
}

func TestAdminPatchOfAGoneBoardIs404(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	f.ada.expectStatus(http.StatusNoContent, "DELETE", f.boardPath, nil)

	f.ada.expect(http.StatusNotFound, "PATCH", f.boardPath, obj{"archived": true})
	f.ada.expect(http.StatusNotFound, "POST", f.boardPath+"/join", nil)
}

func TestAdminTransferNeedsAnActiveUser(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	f.ada.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.eve.id, obj{"deactivated": true})

	f.ada.expect(http.StatusBadRequest, "PATCH", f.boardPath, obj{"owner_user_id": f.eve.id})
	f.ada.expect(http.StatusBadRequest, "PATCH", f.boardPath, obj{"owner_user_id": missingID})
	f.ada.expect(http.StatusBadRequest, "PATCH", f.boardPath, obj{"owner_user_id": "junk"})

	f.ada.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.eve.id, obj{"deactivated": false})
	transferred := f.ada.expect(http.StatusOK, "PATCH", f.boardPath, obj{"owner_user_id": f.eve.id})
	if transferred["owner_user"].(obj)["name"] != "eve" || transferred["member_count"] != float64(2) {
		t.Errorf("transferred board: %v", transferred)
	}
}

func TestAdminDeleteBoardRemovesItsFiles(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "a.png", pngBytes(t))
	if storedFiles(f.e) != 1 {
		t.Fatal("the attachment was not stored")
	}
	stream := f.bob.mustOpenStream(f.boardID)

	f.ada.expectStatus(http.StatusNoContent, "DELETE", f.boardPath, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files left after deleting the board", got)
	}
	// board.deleted ends the stream of a viewer who lost access, instead of being sent.
	stream.expectClosed()
	f.bob.expect(http.StatusNotFound, "GET", "/api/boards/"+f.boardID, nil)
	f.ada.expect(http.StatusNotFound, "DELETE", f.boardPath, nil)
	if got := len(f.listed("")); got != 0 {
		t.Errorf("%d boards listed after the delete", got)
	}
}
