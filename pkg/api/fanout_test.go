package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

// notificationKinds returns the activity kinds of the user's notifications, oldest first.
func (e *env) notificationKinds(userID string) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(),
		`SELECT a.kind FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 ORDER BY n.id`, userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	kinds := []string{}
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			e.t.Fatal(err)
		}
		kinds = append(kinds, kind)
	}
	return kinds
}

func (e *env) expectKinds(user *client, want ...string) {
	e.t.Helper()
	if want == nil {
		want = []string{}
	}
	if got := e.notificationKinds(user.id); !slices.Equal(got, want) {
		e.t.Fatalf("notifications of user %s: %v, want %v", user.id, got, want)
	}
}

// watchDirectly writes a watch row without the API, which checks more than these tests need.
func (e *env) watchDirectly(user *client, kind, objectID string) {
	e.t.Helper()
	_, err := e.pool.Exec(e.t.Context(),
		`INSERT INTO watches (user_id, object_kind, object_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, user.id, kind, objectID)
	if err != nil {
		e.t.Fatal(err)
	}
}

// addBoardMember makes the user a board member with the given role.
func (f boardFixture) addBoardMember(user *client, role string) {
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": user.id, "role": role})
}

func TestFanOutReachesWatchersThroughCardListAndBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	onCard, onList, onBoard := e.register("on-card"), e.register("on-list"), e.register("on-board")
	for _, u := range []*client{onCard, onList, onBoard} {
		f.addBoardMember(u, "editor")
	}
	card := f.addCard(f.todo, "watched")
	e.watchDirectly(onCard, "card", card)
	e.watchDirectly(onList, "list", f.todo)
	e.watchDirectly(onBoard, "board", f.boardID)

	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.done, "index": 0})
	f.addCard(f.todo, "another")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "Later"})

	e.expectKinds(onCard, "board_member_added", "comment_added", "card_moved")
	// The list watcher saw the comment and the new card in its list, but not the move to the
	// other list (the card left it) and not the board-level list creation.
	e.expectKinds(onList, "board_member_added", "comment_added", "card_created")
	e.expectKinds(onBoard, "board_member_added", "comment_added", "card_moved", "card_created", "list_created")
}

func TestFanOutSkipsTheActor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "mine")
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "note to self"})
	e.watchDirectly(f.owner, "card", card)
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "again"})
	e.expectKinds(f.owner)
}

func TestFanOutCoversTheMutationsThatNotify(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "all things")
	e.watchDirectly(bob, "card", card)
	cardPath := "/api/cards/" + card

	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"due_at": "2030-01-02T10:00:00Z"})
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"due_at": "2030-01-02T10:00:00Z"}) // unchanged
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"due_complete": true})             // not news
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"description": "new text"})
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"title": "renamed"}) // not news
	checklist := f.owner.expect(http.StatusCreated, "POST", cardPath+"/checklists", obj{"title": "steps"})
	item := f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+id(checklist)+"/items", obj{"text": "one"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/checklist-items/"+id(item), obj{"done": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/checklist-items/"+id(item), obj{"done": true}) // already done
	f.owner.expect(http.StatusOK, "POST", cardPath+"/move", obj{"list_id": f.todo, "index": 0}) // same list
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"archived": false})

	e.expectKinds(bob, "board_member_added", "card_due_changed", "card_description_changed", "checklist_item_done", "card_archived", "card_restored")
}

func TestFanOutNotifiesTheUsersAMutationIsAbout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob, cy := e.register("bob"), e.register("cy")

	f.addBoardMember(bob, "editor")
	e.expectKinds(bob, "board_member_added")

	card := f.addCard(f.todo, "assigned")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+bob.id, nil)
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+bob.id, nil) // already on it
	e.expectKinds(bob, "board_member_added", "card_member_added")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+f.owner.id, nil)
	e.expectKinds(f.owner) // adding oneself is not news

	team := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": cy.id, "role": "member"})
	e.expectKinds(cy, "team_member_added")
}

func TestFanOutMentionsInCommentsAndChat(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob, outsider := e.register("bob"), e.register("outsider")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "discussed")

	mention := func(u *client) string { return "@user:" + u.id }
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments",
		obj{"body": fmt.Sprintf("%s and %s, and %s again", mention(bob), mention(outsider), mention(bob))})
	// The outsider cannot read the board, so nothing reaches them; bob gets one notification.
	e.expectKinds(bob, "board_member_added", "comment_added")
	e.expectKinds(outsider)

	channel := f.owner.channelNamed("Work")
	f.owner.say(channel, "hi "+mention(bob)+" "+mention(outsider)+" "+mention(f.owner))
	e.expectKinds(bob, "board_member_added", "comment_added", "chat_mentioned")
	e.expectKinds(outsider)
	e.expectKinds(f.owner)
}

func TestFanOutDropsUsersWhoLostAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "secret")
	e.watchDirectly(bob, "card", card)

	if _, err := e.pool.Exec(t.Context(), `DELETE FROM board_members WHERE user_id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "no longer for bob"})
	e.expectKinds(bob, "board_member_added")
}
