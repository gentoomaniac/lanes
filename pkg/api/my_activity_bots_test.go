package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// botCard has the bot create a card with its token; the activity row is what the tests look at.
func botCard(t *testing.T, e *env, token, listID, title string) {
	t.Helper()
	if status, body := e.withToken(token, "POST", "/api/lists/"+listID+"/cards", obj{"title": title}); status != http.StatusCreated {
		t.Fatalf("bot creates %q: %d %v", title, status, body)
	}
}

func TestMyActivityOfBotsListsTheBotsIManageForWhatIMayRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	f := newBoardFixture(e)
	bob, dave := e.register("bob"), e.register("dave")
	f.addBoardMember(bob, "editor")
	triage, triageToken := newBot(t, e, bob, "Triage", "")
	audit, auditToken := newBot(t, e, bob, "audit", "")
	strangerBot, strangerToken := newBot(t, e, dave, "Stranger", "")
	for _, botID := range []string{triage, audit, strangerBot} {
		f.addBoardMember(&client{id: botID}, "editor")
	}
	botCard(t, e, triageToken, f.todo, "By triage")
	botCard(t, e, auditToken, f.todo, "By audit")
	botCard(t, e, strangerToken, f.todo, "By stranger")
	createCard(bob, f.todo, "By bob")

	// A board bob is not a member of: its bot rows stay hidden from him.
	elsewhere := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Elsewhere"}))
	elsewhereList := createList(f.owner, elsewhere, "Todo")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+elsewhere+"/members", obj{"user_id": triage, "role": "editor"})
	botCard(t, e, triageToken, elsewhereList, "Out of sight")

	cardTitles := func(path string) []string {
		var titles []string
		for _, item := range objsOf(t, bob.expect(http.StatusOK, "GET", path, nil), "items") {
			titles = append(titles, strOf(t, item, "card_title"))
		}
		return titles
	}
	if got := fmt.Sprint(cardTitles("/api/me/activity?of=bots")); got != "[By audit By triage]" {
		t.Errorf("all my bots' changes: %s", got)
	}
	if got := fmt.Sprint(cardTitles("/api/me/activity?of=bots&bot=" + triage)); got != "[By triage]" {
		t.Errorf("one bot's changes: %s", got)
	}
	if got := fmt.Sprint(cardTitles("/api/me/activity")); got != "[By bob]" {
		t.Errorf("personal view: %s", got)
	}

	// Every item names its actor.
	item := objsOf(t, bob.expect(http.StatusOK, "GET", "/api/me/activity?of=bots&bot="+audit, nil), "items")[0]
	if item["user_id"] != audit || item["user_name"] != "audit" {
		t.Errorf("actor of a bot's change: %v", item)
	}
	item = objsOf(t, bob.expect(http.StatusOK, "GET", "/api/me/activity", nil), "items")[0]
	if item["user_id"] != bob.id || item["user_name"] != "bob" {
		t.Errorf("actor of my change: %v", item)
	}

	// A bot of somebody else, and an unknown id, are not found; the other values are refused.
	bob.expectStatus(http.StatusNotFound, "GET", "/api/me/activity?of=bots&bot="+strangerBot, nil)
	bob.expectStatus(http.StatusNotFound, "GET", "/api/me/activity?of=bots&bot="+triage+"&bot="+strangerBot, nil)
	bob.expectStatus(http.StatusNotFound, "GET", "/api/me/activity?of=bots&bot="+bob.id, nil)
	bob.expectStatus(http.StatusNotFound, "GET", "/api/me/activity?of=bots&bot=nope", nil)
	bob.expectStatus(http.StatusBadRequest, "GET", "/api/me/activity?of=everyone", nil)
	bob.expectStatus(http.StatusBadRequest, "GET", "/api/me/activity?bot="+triage, nil)
	tooMany := "/api/me/activity?of=bots" + strings.Repeat("&bot="+triage, 101)
	bob.expectStatus(http.StatusBadRequest, "GET", tooMany, nil)

	// An id given twice counts once.
	if got := fmt.Sprint(cardTitles("/api/me/activity?of=bots&bot=" + triage + "&bot=" + triage)); got != "[By triage]" {
		t.Errorf("a repeated bot id: %s", got)
	}

	// Paging keeps the filter.
	botCard(t, e, auditToken, f.todo, "By audit again")
	first := bob.expect(http.StatusOK, "GET", "/api/me/activity?of=bots&bot="+audit+"&limit=1", nil)
	firstItem := objsOf(t, first, "items")[0]
	if first["has_more"] != true || firstItem["card_title"] != "By audit again" {
		t.Fatalf("first page of one bot: %v", first)
	}
	if got := fmt.Sprint(cardTitles("/api/me/activity?of=bots&bot=" + audit + "&limit=1&" + cursor(t, firstItem))); got != "[By audit]" {
		t.Errorf("second page of one bot: %s", got)
	}

	// A deleted bot is gone from the list and not found by id.
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+audit, nil)
	bob.expectStatus(http.StatusNotFound, "GET", "/api/me/activity?of=bots&bot="+audit, nil)
	if got := bob.expectList(http.StatusOK, "GET", "/api/me/bots", nil); len(got) != 1 || id(got[0]) != triage {
		t.Errorf("bots after a delete: %v", got)
	}

	// The board's activity setting hides the bots' changes from editors like their own.
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"editors": false}})
	if got := cardTitles("/api/me/activity?of=bots"); len(got) != 0 {
		t.Errorf("bots' changes with the editors switch off: %v", got)
	}
}

func TestMyBotsAndTheirActivityFollowTeamRoles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	ada, bob, carol := e.register("ada"), e.register("bob"), e.register("carol")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "admin"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": carol.id, "role": "member"})
	teamBot, token := newBot(t, e, ada, "Deploy", team)
	personalBot, _ := newBot(t, e, bob, "alpha", "")

	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"}))
	list := createList(ada, board, "Todo")
	for _, member := range []*client{bob, carol} {
		ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": member.id, "role": "editor"})
	}
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": teamBot, "role": "editor"})
	botCard(t, e, token, list, "Deployed")

	// An admin of the team manages the team bot; the list shows personal and team bots by name.
	bots := bob.expectList(http.StatusOK, "GET", "/api/me/bots", nil)
	if len(bots) != 2 || id(bots[0]) != personalBot || bots[0]["team_id"] != nil ||
		id(bots[1]) != teamBot || bots[1]["team_id"] != team || bots[1]["team_name"] != "Platform" {
		t.Errorf("bots of the admin: %v", bots)
	}
	if got := len(listOf(t, bob.expect(http.StatusOK, "GET", "/api/me/activity?of=bots&bot="+teamBot, nil), "items")); got != 1 {
		t.Errorf("admin sees %d changes of the team bot, want 1", got)
	}

	// A plain member does not manage it: no bots, nothing in the activity, and a 404 for its id.
	if got := carol.expectList(http.StatusOK, "GET", "/api/me/bots", nil); len(got) != 0 {
		t.Errorf("bots of a plain member: %v", got)
	}
	if got := len(listOf(t, carol.expect(http.StatusOK, "GET", "/api/me/activity?of=bots", nil), "items")); got != 0 {
		t.Errorf("a plain member sees %d changes of bots, want 0", got)
	}
	carol.expectStatus(http.StatusNotFound, "GET", "/api/me/activity?of=bots&bot="+teamBot, nil)

	// Demoting the admin takes the bot's rows away at once.
	ada.expect(http.StatusOK, "PATCH", "/api/teams/"+team+"/members/"+bob.id, obj{"role": "member"})
	bob.expectStatus(http.StatusNotFound, "GET", "/api/me/activity?of=bots&bot="+teamBot, nil)

	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/me/bots", nil)
}
