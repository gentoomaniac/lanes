package api_test

import (
	"net/http"
	"testing"
)

func TestChangesOfTheBoardAndItsLabelsAreLogged(t *testing.T) {
	t.Parallel()
	patchBoard := func(b logBoard, fields obj) func() {
		return func() { b.owner.expect(http.StatusOK, "PATCH", b.boardViewPath, fields) }
	}
	newLabel := func(b logBoard, name, color string) string {
		return id(b.owner.expect(http.StatusCreated, "POST", b.boardViewPath+"/labels", obj{"name": name, "color": color}))
	}
	cases := map[string]func(t *testing.T, b logBoard){
		"board_renamed": func(t *testing.T, b logBoard) {
			b.expectLogRow("board_renamed", b.owner, obj{"from": "Work", "to": "Plan"}, patchBoard(b, obj{"title": "Plan"}))
		},
		"board_visibility_changed": func(t *testing.T, b logBoard) {
			b.expectLogRow("board_visibility_changed", b.owner, obj{"from": "members", "to": "instance"}, patchBoard(b, obj{"visibility": "instance"}))
		},
		"board_activity_visibility_changed": func(t *testing.T, b logBoard) {
			b.expectLogRow("board_activity_visibility_changed", b.owner, obj{
				"from": obj{"editors": true, "viewers": false, "readers": false},
				"to":   obj{"editors": true, "viewers": true, "readers": false},
			}, patchBoard(b, obj{"activity_visibility": obj{"viewers": true}}))
		},
		"board_archived and board_restored": func(t *testing.T, b logBoard) {
			b.expectLogRow("board_archived", b.owner, obj{}, patchBoard(b, obj{"archived": true}))
			b.expectLogRow("board_restored", b.owner, obj{}, patchBoard(b, obj{"archived": false}))
		},
		"label_created": func(t *testing.T, b logBoard) {
			var labelID string
			b.expectLogRowWith("label_created", b.owner, func() obj { return obj{"label_id": labelID, "name": "Bug", "color": "red"} }, func() {
				labelID = newLabel(b, "Bug", "red")
			})
		},
		"label_changed": func(t *testing.T, b logBoard) {
			labelID := newLabel(b, "Bug", "red")
			path := "/api/labels/" + labelID
			b.expectLogRow("label_changed", b.owner, obj{"label_id": labelID, "name": "Defect", "from": obj{"name": "Bug"}, "to": obj{"name": "Defect"}}, func() {
				b.owner.expect(http.StatusOK, "PATCH", path, obj{"name": "Defect", "color": "red"})
			})
			b.expectLogRow("label_changed", b.owner, obj{"label_id": labelID, "name": "Bug", "from": obj{"name": "Defect", "color": "red"}, "to": obj{"name": "Bug", "color": "blue"}}, func() {
				b.owner.expect(http.StatusOK, "PATCH", path, obj{"name": "Bug", "color": "blue"})
			})
		},
		"label_deleted": func(t *testing.T, b logBoard) {
			labelID := newLabel(b, "Bug", "red")
			for _, title := range []string{"One", "Two"} {
				b.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+b.addCard(b.todo, title)+"/labels/"+labelID, nil)
			}
			b.addCard(b.todo, "Without it")
			b.expectLogRow("label_deleted", b.owner, obj{"label_id": labelID, "name": "Bug", "color": "red", "cards": 2}, func() {
				b.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/labels/"+labelID, nil)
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

func TestASettingOrLabelChangeThatChangesNothingIsNotLogged(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	labelID := id(b.owner.expect(http.StatusCreated, "POST", b.boardViewPath+"/labels", obj{"name": "Bug", "color": "red"}))
	kinds := []string{
		"board_renamed", "board_visibility_changed", "board_activity_visibility_changed", "board_archived", "board_restored",
		"label_changed", "label_deleted",
	}
	b.expectNoLogRow(kinds, func() {
		b.owner.expect(http.StatusOK, "PATCH", b.boardViewPath, obj{"title": "Work", "visibility": "members", "archived": false, "activity_visibility": obj{"editors": true}})
		b.owner.expect(http.StatusOK, "PATCH", "/api/labels/"+labelID, obj{"name": "Bug", "color": "red"})
		b.owner.expectStatus(http.StatusNotFound, "DELETE", "/api/labels/00000000-0000-0000-0000-000000000000", nil)
	})
}
