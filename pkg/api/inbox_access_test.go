package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// inboxFixture is the personal inbox of a person with one card, a checklist with an item, a
// comment and a file, and everybody who must not get near it. The inbox is made by SQL: this
// file tests the access to an inbox, not the routes that make one.
type inboxFixture struct {
	e *env
	// root is an instance admin, owner is the account of the inbox, stranger a person without
	// any relation, teammate somebody who shares a team with the owner (that the owner left).
	root, owner, stranger, teammate *client
	visitor                         *client
	strangerToken, botToken         string

	boardID, listID, cardID                  string
	checklistID, itemID, commentID, attachID string
	// listedCardID is a card of an ordinary board of the owner, to link and mention from.
	listedBoardID, listedCardID string
}

const inboxSecret = "inbox-secret-needle"

func newInboxFixture(t *testing.T) inboxFixture {
	t.Helper()
	e := newEnv(t)
	f := inboxFixture{e: e}
	f.root = e.register("root") // the first account is the instance admin
	f.owner = e.register("ada")
	f.stranger = e.register("bob")
	f.teammate = e.register("cy")
	f.visitor = e.newClient()
	f.strangerToken = createToken(t, f.stranger, "ci", nil)
	_, f.botToken = newBot(t, e, f.owner, "Helper", "")

	team := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.teammate.id, "role": "owner"})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+f.owner.id, nil)

	f.boardID = e.insertID(`INSERT INTO boards (kind, title, owner_user_id, created_by, link_previews_enabled)
		VALUES ('inbox', 'Inbox', $1, $1, false) RETURNING id`, f.owner.id)
	f.listID = e.insertID(`INSERT INTO lists (board_id, title, position) VALUES ($1, 'Inbox', 1) RETURNING id`, f.boardID)
	f.cardID = e.insertID(`INSERT INTO cards (list_id, board_id, number, title, description, position, created_by)
		VALUES ($1, $2, 1, $3, $3, 1, $4) RETURNING id`, f.listID, f.boardID, inboxSecret+" title", f.owner.id)
	e.exec(`UPDATE boards SET next_card_number = 2 WHERE id = $1`, f.boardID)

	// The owner reaches their own card through the door.
	checklist := f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/checklists", obj{"title": inboxSecret})
	f.checklistID = id(checklist)
	f.itemID = id(f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+f.checklistID+"/items", obj{"text": inboxSecret}))
	f.commentID = id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/comments", obj{"body": inboxSecret}))
	f.attachID = id(f.owner.uploadOK("/api/cards/"+f.cardID+"/attachments", "secret.txt", []byte(inboxSecret)))

	f.listedBoardID = createBoard(f.owner, obj{"title": "Plans"})
	f.listedCardID = createCard(f.owner, createList(f.owner, f.listedBoardID, "To do"), "Listed")
	return f
}

// insertID runs an INSERT ... RETURNING id.
func (e *env) insertID(query string, args ...any) string {
	e.t.Helper()
	var newID string
	if err := e.pool.QueryRow(e.t.Context(), query, args...).Scan(&newID); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return newID
}

// exec runs a statement on the server's database.
func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), query, args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

// doorRoutes are the routes that work on an inbox card for its owner: the same list as the
// door functions of door_internal_test.go.
var doorRoutes = map[string]bool{
	"GET /api/cards/{id}": true, "PATCH /api/cards/{id}": true, "DELETE /api/cards/{id}": true,
	"POST /api/cards/{id}/move": true, "POST /api/inbox/cards/{id}/move": true,
	"GET /api/cards/{id}/comments":  true,
	"POST /api/cards/{id}/comments": true,
	"PATCH /api/comments/{id}":      true, "DELETE /api/comments/{id}": true,
	"POST /api/cards/{id}/checklists": true,
	"PATCH /api/checklists/{id}":      true, "DELETE /api/checklists/{id}": true,
	"POST /api/checklists/{id}/items": true,
	"PATCH /api/checklist-items/{id}": true, "DELETE /api/checklist-items/{id}": true,
	"POST /api/cards/{id}/attachments": true,
	"GET /api/attachments/{id}":        true, "DELETE /api/attachments/{id}": true,
	"GET /api/cards/{id}/activity": true,
}

// objectPrefixes are the first path segments after /api whose routes name an object of a board
// by its id. The routes under them are all probed with the ids of the inbox; "" is an object an
// inbox never has, probed with a made-up id.
var objectPrefixes = map[string]string{
	"boards": "board", "lists": "list", "cards": "card", "comments": "comment", "checklists": "checklist",
	"checklist-items": "item", "attachments": "attachment", "inbox": "card",
	"labels": "", "automations": "", "card-links": "", "link-types": "", "background-photos": "",
}

// unaddressedRoutes are the routes under an object prefix that name no object; the tests that
// look for the inbox in listings and bodies cover them.
var unaddressedRoutes = map[string]bool{
	"GET /api/boards": true, "POST /api/boards": true, "GET /api/boards/archived": true,
	"GET /api/link-types": true, "POST /api/link-types": true,
	"GET /api/inbox": true, "POST /api/inbox/cards": true,
}

// unrelatedPrefixes are the first path segments whose routes have nothing to do with an inbox:
// they take accounts, teams, sessions and settings, or list what the caller may see (me,
// search, notifications, refs: see the tests that look for an inbox card in them).
var unrelatedPrefixes = map[string]bool{
	"admin": true, "auth": true, "chat": true, "import": true, "bots": true, "invites": true, "teams": true,
	"healthz": true, "openapi.json": true, "me": true, "users": true, "notifications": true, "notification-mail": true, "search": true, "refs": true,
}

// madeUpID is the id of an object that does not exist.
const madeUpID = "00000000-0000-4000-8000-000000000001"

// probePath fills the placeholders of a route pattern; the ids of the inbox go where the prefix
// says, or a made-up id everywhere for the control request.
func (f inboxFixture) probePath(pattern string, isControl bool) (method, path string) {
	method, path, _ = strings.Cut(pattern, " ")
	prefix := strings.Split(path, "/")[2]
	objectIDs := map[string]string{
		"board": f.boardID, "list": f.listID, "card": f.cardID, "comment": f.commentID,
		"checklist": f.checklistID, "item": f.itemID, "attachment": f.attachID,
		"": madeUpID,
	}
	objectID := objectIDs[objectPrefixes[prefix]]
	if isControl {
		objectID = madeUpID
	}
	replacements := []string{
		"{id}", objectID,
		"{userId}", f.stranger.id, "{labelId}", madeUpID, "{teamId}", madeUpID,
		"{slug}", "ZZ", "{emoji}", url.PathEscape("👍"),
	}
	path = strings.NewReplacer(replacements...).Replace(path)
	if strings.Contains(path, "{") {
		panic("route with a placeholder the inbox test does not know: " + pattern)
	}
	return method, path
}

// TestEveryRouteIsClassifiedForTheInbox: a new route under an object prefix is probed without a
// line of test code; a route under a new prefix fails until somebody says what it has to do
// with an inbox.
func TestEveryRouteIsClassifiedForTheInbox(t *testing.T) {
	t.Parallel()
	for _, pattern := range api.RoutePatterns() {
		_, path, _ := strings.Cut(pattern, " ")
		prefix := strings.Split(path, "/")[2]
		_, isObject := objectPrefixes[prefix]
		switch {
		case isObject && strings.Contains(path, "{"):
		case isObject && unaddressedRoutes[pattern]:
		case unrelatedPrefixes[prefix]:
		default:
			t.Errorf("%s: classify the route for the inbox in inbox_access_test.go", pattern)
		}
	}
}

// TestNobodyReachesAnInboxByRoute: every route that takes the id of an object of the inbox
// answers everybody but the owner as it answers for an object that does not exist, 404 or
// 401 to a visitor in the ordinary case, and so does the owner on every route that the door does
// not open. A route that checks something else first (a bot may not use list automation at all)
// answers the same for both, so the control request is what the answer is compared with.
func TestNobodyReachesAnInboxByRoute(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	type actor struct {
		name string
		do   func(method, path string, body any) int
	}
	actors := []actor{
		{"visitor", func(m, p string, b any) int { return f.visitor.do(m, p, b, nil) }},
		{"stranger", func(m, p string, b any) int { return f.stranger.do(m, p, b, nil) }},
		{"admin", func(m, p string, b any) int { return f.root.do(m, p, b, nil) }},
		{"teammate", func(m, p string, b any) int { return f.teammate.do(m, p, b, nil) }},
		{"token of a stranger", func(m, p string, b any) int { status, _ := f.e.withToken(f.strangerToken, m, p, b); return status }},
		{"token of a bot of the owner", func(m, p string, b any) int { status, _ := f.e.withToken(f.botToken, m, p, b); return status }},
		{"owner", func(m, p string, b any) int { return f.owner.do(m, p, b, nil) }},
	}
	for _, pattern := range api.RoutePatterns() {
		_, routePath, _ := strings.Cut(pattern, " ")
		prefix := strings.Split(routePath, "/")[2]
		if _, isObject := objectPrefixes[prefix]; !isObject || !strings.Contains(routePath, "{") {
			continue
		}
		method, path := f.probePath(pattern, false)
		_, controlPath := f.probePath(pattern, true)
		var body any
		if method != http.MethodGet && method != http.MethodDelete {
			body = obj{}
		}
		for _, who := range actors {
			if who.name == "owner" && doorRoutes[pattern] {
				continue
			}
			control := who.do(method, controlPath, body)
			if got := who.do(method, path, body); got != control {
				t.Errorf("%s as %s: status %d on the inbox, %d on an object that does not exist", pattern, who.name, got, control)
			}
			if who.name == "visitor" && control != http.StatusUnauthorized {
				t.Errorf("%s as a visitor: status %d, want 401", pattern, control)
			}
		}
	}
}

// TestTheOwnerWorksOnTheirInboxCardThroughTheDoor: what the door opens works, with the history.
func TestTheOwnerWorksOnTheirInboxCardThroughTheDoor(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	c := f.owner

	card := c.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)
	if card["title"] != inboxSecret+" title" || card["ref"] != "" || len(listOf(t, card, "attachments")) != 1 ||
		len(listOf(t, card, "checklists")) != 1 || len(listOf(t, card, "comments")) != 1 {
		t.Errorf("card as the owner sees it: %v", card)
	}
	c.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"description": "more", "cover_color": "green"})
	c.expect(http.StatusOK, "PATCH", "/api/checklist-items/"+f.itemID, obj{"done": true})
	c.expect(http.StatusOK, "PATCH", "/api/comments/"+f.commentID, obj{"body": "edited"})
	if got := len(listOf(t, c.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID+"/comments", nil), "comments")); got != 1 {
		t.Errorf("%d comments, want 1", got)
	}
	if resp, body := c.fetch("/api/attachments/" + f.attachID); resp.StatusCode != http.StatusOK || string(body) != inboxSecret {
		t.Errorf("download: %d %q", resp.StatusCode, body)
	}
	c.expect(http.StatusBadRequest, "PATCH", "/api/cards/"+f.cardID, obj{"is_template": true})

	// The owner sees the history of their card: the setting is pinned to editors.
	activity := c.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID+"/activity", nil)
	if activity["changes_included"] != true {
		t.Errorf("the owner does not see the changes of their own card: %v", activity)
	}
	c.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"archived": true})
	c.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+f.attachID, nil)
	c.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+f.cardID, nil)
}

// TestTheOwnerCannotUseTheClosedFeaturesOnAnInboxCard: labels, members, links, reactions and
// watching need other people or boards.
func TestTheOwnerCannotUseTheClosedFeaturesOnAnInboxCard(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	c := f.owner
	for _, request := range []struct{ method, path string }{
		{"PUT", "/api/cards/" + f.cardID + "/members/" + c.id},
		{"PUT", "/api/cards/" + f.cardID + "/reactions/" + url.PathEscape("👍")},
		{"PUT", "/api/cards/" + f.cardID + "/watch"},
		{"GET", "/api/cards/" + f.cardID + "/links"},
		{"POST", "/api/cards/" + f.cardID + "/links"},
		{"POST", "/api/lists/" + f.listID + "/cards"},
		{"PATCH", "/api/lists/" + f.listID},
		{"GET", "/api/boards/" + f.boardID},
		{"PATCH", "/api/boards/" + f.boardID},
		{"DELETE", "/api/boards/" + f.boardID},
		{"POST", "/api/boards/" + f.boardID + "/transfer"},
		{"POST", "/api/boards/" + f.boardID + "/members"},
	} {
		if got := c.do(request.method, request.path, obj{}, nil); got != http.StatusNotFound {
			t.Errorf("%s %s: status %d, want 404", request.method, request.path, got)
		}
	}
}

// TestNobodyFindsInboxCardsInListingsAndSearches: the text of an inbox card is in no search, list,
// calendar, picker, reference or count, not even for its owner.
func TestNobodyFindsInboxCardsInListingsAndSearches(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	f.e.exec(`UPDATE cards SET due_at = now() + interval '1 day' WHERE id = $1`, f.cardID)
	boardLists := f.owner.expect(http.StatusOK, "GET", "/api/boards", nil)
	if personal := objsOf(t, boardLists, "personal"); len(personal) != 1 || personal[0]["title"] != "Plans" {
		t.Errorf("boards of the owner: %v", boardLists)
	}
	for name, c := range map[string]*client{"owner": f.owner, "stranger": f.stranger, "admin": f.root} {
		for _, path := range []string{
			"/api/search?q=" + inboxSecret,
			"/api/search?include_public=true&q=" + inboxSecret,
			"/api/search?q=title&board_id=" + f.boardID,
			"/api/me/cards",
			"/api/me/cards?assigned=true",
			"/api/me/cards?due_from=2000-01-01T00:00:00Z&due_to=2100-01-01T00:00:00Z",
			"/api/boards/archived",
			"/api/me/activity",
			"/api/admin/boards",
			"/api/admin/overview",
			"/api/notifications",
			"/api/me/board-access",
		} {
			var raw any
			status := c.do("GET", path, nil, &raw)
			if status == http.StatusOK && strings.Contains(fmt.Sprint(raw), inboxSecret) {
				t.Errorf("%s: GET %s shows the text of the inbox card: %v", name, path, raw)
			}
			if status == http.StatusOK && strings.Contains(fmt.Sprint(raw), f.boardID) {
				t.Errorf("%s: GET %s shows the inbox board: %v", name, path, raw)
			}
		}
		for _, ref := range []string{"1?board_id=" + f.boardID, f.cardID} {
			if got := c.do("GET", "/api/refs/"+ref, nil, nil); got != http.StatusNotFound {
				t.Errorf("%s: GET /api/refs/%s: status %d, want 404", name, ref, got)
			}
		}
	}
	// The counts of the admin do not include it.
	overview := f.root.expect(http.StatusOK, "GET", "/api/admin/overview", nil)
	if boards := numOf(t, overview, "boards"); boards != 1 {
		t.Errorf("the overview counts %v boards, want 1", boards)
	}
	if cards := numOf(t, overview, "cards"); cards != 1 {
		t.Errorf("the overview counts %v cards, want 1 (the inbox card is not one)", cards)
	}
}

// TestNobodyReferencesLinksOrMentionsAnInboxCard: the #card: token of an inbox card is a hidden
// card for everybody, a link to or from it is refused and a mention in its comments tells nobody.
func TestNobodyReferencesLinksOrMentionsAnInboxCard(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	listed := f.listedCardID
	token := "#card:" + f.cardID

	// In a card of an ordinary board, of the owner and of somebody else.
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+listed, obj{"description": token})
	refs := objOf(t, f.owner.expect(http.StatusOK, "GET", "/api/cards/"+listed, nil), "refs")
	if refs[f.cardID] != nil {
		t.Errorf("the owner sees the inbox card in a reference on a board: %v", refs)
	}
	comment := f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+listed+"/comments", obj{"body": token})
	if got := objOf(t, comment, "refs")[f.cardID]; got != nil {
		t.Errorf("the owner sees the inbox card in a reference in a comment: %v", got)
	}

	// Links: neither end can be an inbox card.
	linkTypeID := id(f.owner.expectList(http.StatusOK, "GET", "/api/link-types", nil)[0])
	for _, direction := range []string{"outward", "inward"} {
		f.owner.expectStatus(http.StatusNotFound, "POST", "/api/cards/"+listed+"/links",
			obj{"link_type_id": linkTypeID, "other_card_id": f.cardID, "direction": direction})
		f.owner.expectStatus(http.StatusNotFound, "POST", "/api/cards/"+f.cardID+"/links",
			obj{"link_type_id": linkTypeID, "other_card_id": listed, "direction": direction})
	}
	f.owner.expectStatus(http.StatusNotFound, "POST", "/api/link-types", obj{"board_id": f.boardID, "outward_name": "a", "inward_name": "b"})

	// Mentions and watches: a comment of the owner that mentions another person tells nobody.
	mention := "@user:" + f.stranger.id
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.listedBoardID+"/members", obj{"user_id": f.stranger.id, "role": "editor"})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+listed+"/comments", obj{"body": mention})
	if n := f.e.count(`SELECT count(*) FROM notifications n JOIN activity a ON a.id = n.activity_id WHERE a.card_id = $1`, listed); n == 0 {
		t.Fatal("a mention on an ordinary board notifies nobody: the test would prove nothing")
	}
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/comments", obj{"body": mention + " " + inboxSecret})
	if n := f.e.count(`SELECT count(*) FROM notifications n JOIN activity a ON a.id = n.activity_id WHERE a.card_id = $1`, f.cardID); n != 0 {
		t.Errorf("%d notifications about the inbox card, want none", n)
	}
	if n := f.e.count(`SELECT count(*) FROM notifications n JOIN activity a ON a.id = n.activity_id WHERE a.board_id = $1`, f.boardID); n != 0 {
		t.Errorf("%d notifications of the inbox, want none", n)
	}
	if n := f.e.count(`SELECT count(*) FROM watches WHERE object_id IN ($1, $2, $3)`, f.boardID, f.listID, f.cardID); n != 0 {
		t.Errorf("%d watches on the inbox, want none", n)
	}
}

// TestTheStreamOfAnInboxIsTheOwners: nobody else subscribes to the events of an inbox.
func TestTheStreamOfAnInboxIsTheOwners(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	for name, c := range map[string]*client{"stranger": f.stranger, "admin": f.root, "teammate": f.teammate} {
		if got := c.do("GET", "/api/me/events?board="+f.boardID, nil, nil); got != http.StatusNotFound {
			t.Errorf("%s: event stream of the inbox: status %d, want 404", name, got)
		}
	}
	if got := f.visitor.do("GET", "/api/me/events?board="+f.boardID, nil, nil); got != http.StatusUnauthorized {
		t.Errorf("visitor: event stream of the inbox: status %d, want 401", got)
	}
	if got, _ := f.e.withToken(f.botToken, "GET", "/api/me/events?board="+f.boardID, nil); got != http.StatusNotFound {
		t.Errorf("bot: event stream of the inbox: status %d, want 404", got)
	}
}

// TestAdminsDoNotSeeOrChangeAnInbox: the admin board routes load boards through one select that
// leaves inboxes out.
func TestAdminsDoNotSeeOrChangeAnInbox(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	page := f.root.expect(http.StatusOK, "GET", "/api/admin/boards", nil)
	for _, b := range objsOf(t, page, "boards") {
		if id(b) == f.boardID {
			t.Errorf("the admin list shows the inbox: %v", b)
		}
	}
	adminPath := "/api/admin/boards/" + f.boardID
	f.root.expectStatus(http.StatusNotFound, "PATCH", adminPath, obj{"title": "Mine now"})
	f.root.expectStatus(http.StatusNotFound, "DELETE", adminPath, nil)
	f.root.expectStatus(http.StatusNotFound, "POST", adminPath+"/join", obj{})
}
