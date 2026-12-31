package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// addActivity writes an activity row by hand, as a handler of the board log will, and returns its
// number. cardID and userID may be empty.
func (e *env) addActivity(boardID, cardID, userID, kind string) string {
	e.t.Helper()
	var activityID string
	err := e.pool.QueryRow(e.t.Context(),
		`INSERT INTO activity (board_id, card_id, user_id, kind) VALUES ($1, nullif($2, '')::uuid, nullif($3, '')::uuid, $4)
		 RETURNING id::text`, boardID, cardID, userID, kind).Scan(&activityID)
	if err != nil {
		e.t.Fatal(err)
	}
	return activityID
}

// notify gives the user a notification for the activity row.
func (e *env) notify(userID, activityID string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO notifications (user_id, activity_id) VALUES ($1, $2)`, userID, activityID); err != nil {
		e.t.Fatal(err)
	}
}

func kindsOfItems(t testing.TB, page obj) []string {
	t.Helper()
	var kinds []string
	for _, item := range objsOf(t, page, "items") {
		kinds = append(kinds, strOf(t, item, "kind"))
	}
	return kinds
}

// The rows that tell who was removed or what was deleted are for members: a reader of a world or
// instance board, a former member included, never gets them, whatever the setting says, and
// whichever way they read (the board feed, the card feed, their own activity, notifications).
func TestMemberOnlyRowsAreNotShownToReadersWhoAreNotMembers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "Busy")
	viewer, reader, former := e.register("viewer"), e.register("reader"), e.register("former")
	f.addBoardMember(viewer, "viewer")
	f.addBoardMember(former, "viewer")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"visibility": "world", "activity_visibility": obj{"viewers": true, "readers": true}})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", f.boardViewPath+"/members/"+former.id, nil)

	removal := e.addActivity(f.boardID, "", f.owner.id, "board_member_removed")
	e.addActivity(f.boardID, card, f.owner.id, "label_deleted")
	e.addActivity(f.boardID, card, f.owner.id, "card_archived")
	people := []struct {
		name           string
		client         *client
		seesMemberOnly bool
	}{{"viewer", viewer, true}, {"reader", reader, false}, {"former member", former, false}}
	for _, p := range people {
		e.notify(p.client.id, removal)
		e.addActivity(f.boardID, "", p.client.id, "board_member_removed")
		e.addActivity(f.boardID, "", p.client.id, "card_archived")

		feed := kindsOfItems(t, p.client.expect(http.StatusOK, "GET", f.boardViewPath+"/activity", nil))
		cardFeed := kindsOfItems(t, p.client.expect(http.StatusOK, "GET", "/api/cards/"+card+"/activity", nil))
		mine := kindsOfItems(t, p.client.expect(http.StatusOK, "GET", "/api/me/activity", nil))
		notifications := notificationKindsShownTo(p.client)
		shown := map[string]bool{
			"board feed":    slices.Contains(feed, "board_member_removed"),
			"card feed":     slices.Contains(cardFeed, "label_deleted"),
			"my activity":   slices.Contains(mine, "board_member_removed"),
			"notifications": slices.Contains(notifications, "board_member_removed"),
		}
		for place, isShown := range shown {
			if isShown != p.seesMemberOnly {
				t.Errorf("%s, %s: member-only row shown is %v, want %v", p.name, place, isShown, p.seesMemberOnly)
			}
		}
		if !slices.Contains(feed, "card_created") || !slices.Contains(cardFeed, "card_archived") || !slices.Contains(mine, "card_archived") {
			t.Errorf("%s lost the ordinary rows: %v %v %v", p.name, feed, cardFeed, mine)
		}
	}
}

// A log kind follows the board's activity setting wherever recorded changes are read, except the
// one that is addressed to the person it is about.
func TestTheSettingHidesTheLogKindsFromARoleItExcludes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer := e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": false}})
	for _, kind := range api.BoardLogKinds() {
		e.notify(viewer.id, e.addActivity(f.boardID, "", viewer.id, kind))
	}

	viewer.expectStatus(http.StatusForbidden, "GET", f.boardViewPath+"/activity", nil)
	want := []string{"board_member_added", "board_transferred"}
	if got := kindsOfItems(t, viewer.expect(http.StatusOK, "GET", "/api/me/activity", nil)); !slices.Equal(sortedCopy(got), want) {
		t.Errorf("my activity shows %v, want only %v, which are addressed to the person", got, want)
	}
	// The first is the real one, from adding the viewer to the board.
	if got := slices.Compact(sortedCopy(notificationKindsShownTo(viewer))); !slices.Equal(got, want) {
		t.Errorf("notifications show %v, want only %v", got, want)
	}
}

// A transfer is addressed to the new owner like an addition to a board: it stays in their
// notifications after they handed the board on and became an editor the setting excludes.
func TestATransferNoticeSurvivesAnOnwardTransferAndTheSetting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob, cy := e.register("bob"), e.register("cy")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"editors": false}})
	f.owner.expect(http.StatusOK, "POST", f.boardViewPath+"/transfer", obj{"user_id": bob.id})
	bob.expect(http.StatusOK, "POST", f.boardViewPath+"/transfer", obj{"user_id": cy.id})

	if got := notificationKindsShownTo(bob); !slices.Contains(got, "board_transferred") {
		t.Errorf("bob's notifications are %v, want the transfer to him", got)
	}
}

// The feed and the log decide who may read them in the snapshot that loads them: a member who is
// removed or excluded by the setting between the access check of the handler and the load gets
// nothing. A removed member of a world board is still a reader, which the feed shows when the
// setting lets readers see the changes, and the log never does.
func TestTheFeedAndTheLogAnswerAMemberWhoLostAccessWhileTheyLoaded(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, role            string
		isWorld               bool
		feedStatus, logStatus int
		change                func(f boardFixture, member *client)
	}{
		{"removed", "viewer", false, http.StatusNotFound, http.StatusNotFound, func(f boardFixture, member *client) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", f.boardViewPath+"/members/"+member.id, nil)
		}},
		{"removed from a world board that shows readers the changes", "viewer", true, http.StatusOK, http.StatusForbidden, func(f boardFixture, member *client) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", f.boardViewPath+"/members/"+member.id, nil)
		}},
		{"switched off", "viewer", false, http.StatusForbidden, http.StatusForbidden, func(f boardFixture, member *client) {
			f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": false}})
		}},
		{"demoted to a role the setting excludes", "editor", false, http.StatusForbidden, http.StatusForbidden, func(f boardFixture, member *client) {
			f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath+"/members/"+member.id, obj{"role": "viewer"})
		}},
	}
	for _, c := range cases {
		for _, endpoint := range []struct {
			path   string
			status func() int
		}{
			{"/activity", func() int { return c.feedStatus }},
			{"/log", func() int { return c.logStatus }},
		} {
			t.Run(c.name+endpoint.path, func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				f := newBoardFixture(e)
				f.addCard(f.todo, "Busy")
				member := e.register("member")
				f.addBoardMember(member, c.role)
				switches := obj{"editors": true, "viewers": c.role == "viewer", "readers": c.isWorld}
				f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": switches})
				if c.isWorld {
					f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
				}
				hookRan := false
				api.SetAfterAccessCheck(t, e.app, func(context.Context) {
					hookRan = true
					c.change(f, member)
				})

				member.expectStatus(endpoint.status(), "GET", f.boardViewPath+endpoint.path, nil)
				if !hookRan {
					t.Error("the hook did not run: the handler does not pause after its access check")
				}
			})
		}
	}
}
