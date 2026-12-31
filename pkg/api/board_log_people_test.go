package api_test

import (
	"net/http"
	"testing"
)

func TestChangesOfThePeopleOfABoardAreLogged(t *testing.T) {
	t.Parallel()
	membersPath := func(b logBoard) string { return b.boardViewPath + "/members/" }
	cases := map[string]func(t *testing.T, b logBoard){
		"board_member_removed by the owner": func(t *testing.T, b logBoard) {
			anna := b.e.register("anna")
			b.addBoardMember(anna, "editor")
			b.expectLogRow("board_member_removed", b.owner, obj{"user_id": anna.id, "role": "editor"}, func() {
				b.owner.expectStatus(http.StatusNoContent, "DELETE", membersPath(b)+anna.id, nil)
			})
		},
		"board_member_removed when a member leaves": func(t *testing.T, b logBoard) {
			anna := b.e.register("anna")
			b.addBoardMember(anna, "viewer")
			b.expectLogRow("board_member_removed", anna, obj{"user_id": anna.id, "role": "viewer", "left": true}, func() {
				anna.expectStatus(http.StatusNoContent, "DELETE", membersPath(b)+anna.id, nil)
			})
		},
		"board_member_role_changed": func(t *testing.T, b logBoard) {
			anna := b.e.register("anna")
			b.addBoardMember(anna, "editor")
			b.expectLogRow("board_member_role_changed", b.owner, obj{"user_id": anna.id, "from": "editor", "to": "viewer"}, func() {
				b.owner.expect(http.StatusOK, "PATCH", membersPath(b)+anna.id, obj{"role": "viewer"})
			})
			b.expectNoLogRow([]string{"board_member_role_changed"}, func() {
				b.owner.expect(http.StatusOK, "PATCH", membersPath(b)+anna.id, obj{"role": "viewer"})
			})
		},
		"the three kinds of a team": func(t *testing.T, b logBoard) {
			team := id(b.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
			path := b.boardViewPath + "/teams"
			b.expectLogRow("board_team_added", b.owner, obj{"team_id": team, "role": "viewer"}, func() {
				b.owner.expect(http.StatusCreated, "POST", path, obj{"team_id": team, "role": "viewer"})
			})
			b.expectLogRow("board_team_role_changed", b.owner, obj{"team_id": team, "from": "viewer", "to": "editor"}, func() {
				b.owner.expect(http.StatusOK, "PATCH", path+"/"+team, obj{"role": "editor"})
			})
			b.expectNoLogRow([]string{"board_team_role_changed"}, func() {
				b.owner.expect(http.StatusOK, "PATCH", path+"/"+team, obj{"role": "editor"})
			})
			b.expectLogRow("board_team_removed", b.owner, obj{"team_id": team, "role": "editor"}, func() {
				b.owner.expectStatus(http.StatusNoContent, "DELETE", path+"/"+team, nil)
			})
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run(t, newLogBoard(t))
		})
	}
}

// A retired bot leaves its boards with nobody doing it: the row has no actor, and says why.
func TestARetiredBotLeavesItsBoardsInTheLog(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	botID, _ := newBot(t, b.e, b.owner, "Triage", "")
	b.owner.expect(http.StatusCreated, "POST", b.boardViewPath+"/members", obj{"user_id": botID, "role": "editor"})

	b.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+botID, nil)

	rows := b.rowsOf("board_member_removed")
	if len(rows) != 1 || rows[0].UserID != nil {
		t.Fatalf("rows of the retired bot: %+v, want one with no actor", rows)
	}
	want := obj{"user_id": botID, "role": "editor", "reason": "bot_retired"}
	if rows[0].Data["user_id"] != want["user_id"] || rows[0].Data["role"] != want["role"] || rows[0].Data["reason"] != want["reason"] || len(rows[0].Data) != 3 {
		t.Errorf("data %v, want %v", rows[0].Data, want)
	}
}
