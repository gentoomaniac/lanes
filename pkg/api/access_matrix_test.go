package api_test

import (
	"fmt"
	"net/http"
	"testing"
)

// Relations of a person to a board, as the access matrix tests them.
const (
	relOwner       = "owner" // the owning account, or an owner of the owning team
	relTeamAdmin   = "team admin"
	relTeamMember  = "team member"
	relEditor      = "editor"
	relViewer      = "viewer"
	relTeamEditor  = "member team editor"
	relTeamViewer  = "member team viewer"
	relStranger    = "stranger"
	relAnonymous   = "anonymous"
	boardOfAccount = "account board"
	boardOfTeam    = "team board"
)

var relations = []string{
	relOwner, relTeamAdmin, relTeamMember, relEditor, relViewer, relTeamEditor, relTeamViewer, relStranger, relAnonymous,
}

// matrixBoard is one board of the matrix, with a card on it.
type matrixBoard struct {
	kind, visibility string
	boardID, cardID  string
}

// matrixFixture builds boards of both owner kinds and all visibilities and one person for each
// relation. "owner" is the owning account of the account boards and an owner of the owning team
// of the team boards.
type matrixFixture struct {
	e       *env
	clients map[string]*client
	boards  []matrixBoard
}

func newMatrixFixture(t *testing.T) matrixFixture {
	e := newEnv(t)
	f := matrixFixture{e: e, clients: map[string]*client{relAnonymous: e.newClient()}}
	for _, relation := range relations[:len(relations)-1] {
		f.clients[relation] = e.register(fmt.Sprintf("p%d", len(f.clients)))
	}
	owner := f.clients[relOwner]

	owningTeam := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Owners"}))
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+owningTeam+"/members", obj{"user_id": f.clients[relTeamAdmin].id, "role": "admin"})
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+owningTeam+"/members", obj{"user_id": f.clients[relTeamMember].id, "role": "member"})
	editorsTeam := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Editors"}))
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+editorsTeam+"/members", obj{"user_id": f.clients[relTeamEditor].id, "role": "member"})
	viewersTeam := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Viewers"}))
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+viewersTeam+"/members", obj{"user_id": f.clients[relTeamViewer].id, "role": "member"})

	for _, kind := range []string{boardOfAccount, boardOfTeam} {
		for _, visibility := range []string{"members", "instance", "world"} {
			fields := obj{"title": kind + " " + visibility, "visibility": visibility}
			if kind == boardOfTeam {
				fields["owner_team_id"] = owningTeam
			}
			boardID := createBoard(owner, fields)
			list := id(owner.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/lists", obj{"title": "To do"}))
			cardID := id(owner.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "A card"}))
			owner.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": f.clients[relEditor].id, "role": "editor"})
			owner.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": f.clients[relViewer].id, "role": "viewer"})
			f.addMemberTeam(boardID, editorsTeam, "editor")
			f.addMemberTeam(boardID, viewersTeam, "viewer")
			f.boards = append(f.boards, matrixBoard{kind: kind, visibility: visibility, boardID: boardID, cardID: cardID})
		}
	}
	return f
}

// addMemberTeam writes the row directly, so that the matrix tests the access rule on its own.
func (f matrixFixture) addMemberTeam(boardID, teamID, role string) {
	f.e.t.Helper()
	_, err := f.e.pool.Exec(f.e.t.Context(),
		`INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, $3)`, boardID, teamID, role)
	if err != nil {
		f.e.t.Fatal(err)
	}
}

// Roles, weakest first; they are the my_role values of the board view.
const (
	levelNone = iota
	levelReader
	levelViewer
	levelEditor
	levelOwner
)

var levelNames = []string{"", "reader", "viewer", "editor", "owner"}

// expectedLevel is what the design says a person with the relation may do on the board.
func expectedLevel(b matrixBoard, relation string) int {
	level := levelNone
	switch visibility := b.visibility; {
	case visibility == "world":
		level = levelReader
	case visibility == "instance" && relation != relAnonymous:
		level = levelReader
	}
	var own int
	switch relation {
	case relOwner:
		own = levelOwner
	case relTeamAdmin:
		own = map[string]int{boardOfTeam: levelOwner}[b.kind]
	case relTeamMember:
		own = map[string]int{boardOfTeam: levelEditor}[b.kind]
	case relEditor, relTeamEditor:
		own = levelEditor
	case relViewer, relTeamViewer:
		own = levelViewer
	}
	return max(level, own)
}

// matrixAction is one request whose success needs at least minLevel.
type matrixAction struct {
	name, method string
	path         func(f matrixFixture, b matrixBoard) string
	body         func(f matrixFixture, b matrixBoard) any
	success      int
	minLevel     int
}

func boardPath(suffix string) func(matrixFixture, matrixBoard) string {
	return func(_ matrixFixture, b matrixBoard) string { return "/api/boards/" + b.boardID + suffix }
}

func cardPath(suffix string) func(matrixFixture, matrixBoard) string {
	return func(_ matrixFixture, b matrixBoard) string { return "/api/cards/" + b.cardID + suffix }
}

// memberPath is the explicit viewer's membership of the board.
func memberPath(f matrixFixture, b matrixBoard) string {
	return "/api/boards/" + b.boardID + "/members/" + f.clients[relViewer].id
}

var matrixActions = []matrixAction{
	{"read the board", "GET", boardPath(""), nil, http.StatusOK, levelReader},
	{"read a card", "GET", cardPath(""), nil, http.StatusOK, levelReader},
	{"read the archive", "GET", boardPath("/archived"), nil, http.StatusOK, levelReader},
	{"read a card's links", "GET", cardPath("/links"), nil, http.StatusOK, levelReader},
	{"star the board", "PUT", boardPath("/star"), nil, http.StatusNoContent, levelViewer},
	{"watch the board", "PUT", boardPath("/watch"), nil, http.StatusNoContent, levelViewer},
	{"create a label", "POST", boardPath("/labels"), func(matrixFixture, matrixBoard) any { return obj{"color": "red"} }, http.StatusCreated, levelEditor},
	{"edit a card", "PATCH", cardPath(""), func(matrixFixture, matrixBoard) any { return obj{"title": "Edited"} }, http.StatusOK, levelEditor},
	{"comment on a card", "POST", cardPath("/comments"), func(matrixFixture, matrixBoard) any { return obj{"body": "hi"} }, http.StatusCreated, levelEditor},
	{"rename the board", "PATCH", boardPath(""), func(matrixFixture, matrixBoard) any { return obj{"title": "Renamed"} }, http.StatusOK, levelEditor},
	{"change a member's role", "PATCH", memberPath, func(matrixFixture, matrixBoard) any { return obj{"role": "viewer"} }, http.StatusOK, levelEditor},
	{"change the visibility", "PATCH", boardPath(""), func(_ matrixFixture, b matrixBoard) any { return obj{"visibility": b.visibility} }, http.StatusOK, levelOwner},
}

// wantStatus is the status a person at the level gets for the action: the success status, 403
// for a member or reader who may not, 404 for somebody who may not even read the board and 401
// for a visitor who is not logged in.
func wantStatus(a matrixAction, level int, isAnonymous bool) int {
	switch {
	case level >= a.minLevel && level != levelNone:
		if isAnonymous && a.method != "GET" {
			return http.StatusUnauthorized
		}
		return a.success
	case isAnonymous:
		return http.StatusUnauthorized
	case level == levelNone:
		return http.StatusNotFound
	}
	return http.StatusForbidden
}

func TestAccessMatrix(t *testing.T) {
	t.Parallel()
	f := newMatrixFixture(t)
	for _, b := range f.boards {
		for _, relation := range relations {
			level := expectedLevel(b, relation)
			c := f.clients[relation]
			isAnonymous := relation == relAnonymous
			for _, a := range matrixActions {
				var body any
				if a.body != nil {
					body = a.body(f, b)
				}
				// Publishing asks a session for its password, like the UI does.
				if fields, ok := body.(obj); ok && fields["visibility"] == "world" {
					fields["current_password"] = c.password
				}
				want := wantStatus(a, level, isAnonymous)
				if got := c.do(a.method, a.path(f, b), body, nil); got != want {
					t.Errorf("%s, %s %s (%s): %s: status %d, want %d", b.kind, b.visibility, relation, levelNames[level], a.name, got, want)
				}
			}
		}
	}
}

// TestMyRoleNamesTheEffectiveRole checks the role the board view reports for each relation.
func TestMyRoleNamesTheEffectiveRole(t *testing.T) {
	t.Parallel()
	f := newMatrixFixture(t)
	for _, b := range f.boards {
		for _, relation := range relations {
			level := expectedLevel(b, relation)
			if level == levelNone {
				continue
			}
			view := f.clients[relation].expect(http.StatusOK, "GET", "/api/boards/"+b.boardID, nil)
			if view["my_role"] != levelNames[level] {
				t.Errorf("%s, %s %s: my_role %v, want %s", b.kind, b.visibility, relation, view["my_role"], levelNames[level])
			}
		}
	}
}

// TestOnlyMembersSeeEmailAddresses: people who merely read an instance or world board never get
// the e-mail addresses of its members, neither in the board view nor in the card detail.
func TestOnlyMembersSeeEmailAddresses(t *testing.T) {
	t.Parallel()
	f := newMatrixFixture(t)
	owner := f.clients[relOwner]
	for _, b := range f.boards {
		owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+b.cardID+"/members/"+f.clients[relEditor].id, nil)
		for _, relation := range relations {
			level := expectedLevel(b, relation)
			if level == levelNone {
				continue
			}
			wantEmail := level >= levelViewer
			view := f.clients[relation].expect(http.StatusOK, "GET", "/api/boards/"+b.boardID, nil)
			for _, m := range view["members"].([]any) {
				if _, hasEmail := m.(obj)["email"]; hasEmail != wantEmail {
					t.Errorf("%s, %s %s: member with email = %v, want %v", b.kind, b.visibility, relation, hasEmail, wantEmail)
				}
			}
			card := f.clients[relation].expect(http.StatusOK, "GET", "/api/cards/"+b.cardID, nil)
			for _, m := range card["members"].([]any) {
				if _, hasEmail := m.(obj)["email"]; hasEmail != wantEmail {
					t.Errorf("%s, %s %s: card member with email = %v, want %v", b.kind, b.visibility, relation, hasEmail, wantEmail)
				}
			}
		}
	}
}
