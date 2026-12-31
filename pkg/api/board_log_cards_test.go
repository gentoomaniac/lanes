package api_test

import (
	"net/http"
	"testing"
)

// A card that is deleted for good leaves one row with what the board needs to name it. The row
// has no card (the delete would null it), and the older rows of the card lose theirs.
func TestADeletedCardIsLoggedWithItsNumberAndTitle(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	cardID := b.addCard(b.todo, "Fix login")
	b.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"archived": true})
	number := numOf(t, b.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID, nil), "number")

	row := b.expectLogRow("card_deleted", b.owner, obj{"card_id": cardID, "number": number, "title": "Fix login", "list_id": b.todo}, func() {
		b.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+cardID, nil)
	})

	if row.CardID != nil {
		t.Errorf("card_deleted names the card %s, which is gone", *row.CardID)
	}
	if created := b.rowsOf("card_created"); len(created) != 1 || created[0].CardID != nil {
		t.Errorf("the creation of the deleted card: %+v, want one row without a card", created)
	}
}

func TestADeleteThatIsRefusedIsNotLogged(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	open := b.addCard(b.todo, "Still open")
	b.expectNoLogRow([]string{"card_deleted"}, func() {
		b.owner.expectStatus(http.StatusConflict, "DELETE", "/api/cards/"+open, nil)
	})
}

// A copy that the automation of a list makes is a card that was created, and the log has to show
// it: the run of the rule is not a row of the log.
func TestACopyMadeByAutomationIsLogged(t *testing.T) {
	t.Parallel()
	t.Run("a personal board's rule acts as the person who saved it", func(t *testing.T) {
		t.Parallel()
		f := newAutomationFixture(t)
		f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.done})
		original := id(f.createIn(f.editor, f.todo, "First"))

		rows := f.e.cardCreatedRows(f.boardID)
		if len(rows) != 2 {
			t.Fatalf("card_created rows %+v, want the card and its copy", rows)
		}
		copied := rows[1]
		if copied.CardID == nil || *copied.CardID == original || copied.UserID == nil || *copied.UserID != f.owner.id {
			t.Errorf("the row of the copy: %+v, want the copy, by the owner who saved the rule", copied)
		}
		want := obj{"list_id": f.done, "title": "First", "automation_list_id": f.todo}
		if len(copied.Data) != len(want) || copied.Data["list_id"] != want["list_id"] || copied.Data["title"] != want["title"] || copied.Data["automation_list_id"] != want["automation_list_id"] {
			t.Errorf("data %v, want %v", copied.Data, want)
		}
	})
	t.Run("a team's rule acts as nobody and names who set it up as ids", func(t *testing.T) {
		t.Parallel()
		f := newTeamAutomationFixture(t)
		f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.done})
		f.createIn(f.editor, f.todo, "First")

		rows := f.e.cardCreatedRows(f.boardID)
		if len(rows) != 2 {
			t.Fatalf("card_created rows %+v, want the card and its copy", rows)
		}
		copied := rows[1]
		if copied.UserID != nil {
			t.Errorf("the copy is credited to %s, want nobody", *copied.UserID)
		}
		for key, want := range map[string]string{"list_id": f.done, "title": "First", "automation_list_id": f.todo, "set_up_by_id": f.owner.id, "changed_by_id": f.owner.id} {
			if copied.Data[key] != want {
				t.Errorf("data[%s] is %v, want %s (%v)", key, copied.Data[key], want, copied.Data)
			}
		}
		if len(copied.Data) != 5 {
			t.Errorf("data %v holds more than ids and the title", copied.Data)
		}
	})
}

func TestACardMadeFromATemplateHasOneCreationRow(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	template := b.addCard(b.todo, "Template")
	b.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	made := id(b.owner.expect(http.StatusCreated, "POST", "/api/lists/"+b.todo+"/cards", obj{"template_id": template}))

	rows := b.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind = 'card_created'`, made)
	if rows != 1 {
		t.Errorf("%d card_created rows for the card made from a template, want 1", rows)
	}
}

func (e *env) cardCreatedRows(boardID string) []logRow {
	e.t.Helper()
	return logBoard{boardFixture: boardFixture{boardID: boardID}, e: e}.rowsOf("card_created")
}
