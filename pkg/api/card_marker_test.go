package api_test

import (
	"net/http"
	"testing"
)

func TestMarkerIsSetClearedAndKeptInItsCanonicalForm(t *testing.T) {
	t.Parallel()
	f := newBoardFixture(newEnv(t))
	card := f.addCard(f.todo, "Ship it")

	// "❤" without the variation selector is stored as the emoji list spells it.
	set := f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"marker": "❤"})
	if set["marker"] != "❤️" {
		t.Fatalf("the detail shows the canonical form: %v", set["marker"])
	}
	if got := cardsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil))["Ship it"]["marker"]; got != "❤️" {
		t.Fatalf("the board view shows it: %v", got)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"title": "Ship it now"})
	if got := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+card, nil)["marker"]; got != "❤️" {
		t.Fatalf("a patch without marker leaves it: %v", got)
	}

	cleared := f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"marker": nil})
	if cleared["marker"] != nil {
		t.Fatalf("null clears the marker: %v", cleared["marker"])
	}
}

func TestMarkerMustBeExactlyOneEmoji(t *testing.T) {
	t.Parallel()
	f := newBoardFixture(newEnv(t))
	card := f.addCard(f.todo, "Ship it")

	for _, bad := range []string{"", "x", "done", "✅✅", "✅ ", "✅x"} {
		f.owner.expect(http.StatusBadRequest, "PATCH", "/api/cards/"+card, obj{"marker": bad})
	}
	if got := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+card, nil)["marker"]; got != nil {
		t.Fatalf("a refused marker leaves nothing behind: %v", got)
	}
}

func TestMarkerNeedsAnEditor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer := e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	card := f.addCard(f.todo, "Ship it")

	viewer.expect(http.StatusForbidden, "PATCH", "/api/cards/"+card, obj{"marker": "✅"})
}

func TestMarkerShowsInLinkedCardsExceptForAHiddenCard(t *testing.T) {
	t.Parallel()
	f := newSecretFixture(t)
	f.ada.expect(http.StatusOK, "PATCH", "/api/cards/"+f.secret, obj{"marker": "✅"})
	f.ada.expect(http.StatusOK, "PATCH", "/api/cards/"+f.visible, obj{"marker": "🔥"})

	seenByAda := objOf(t, f.ada.expectList(http.StatusOK, "GET", "/api/cards/"+f.visible+"/links", nil)[0], "other")
	if seenByAda["marker"] != "✅" {
		t.Fatalf("the other card's marker: %v", seenByAda)
	}
	seenByBob := objOf(t, f.bob.expectList(http.StatusOK, "GET", "/api/cards/"+f.visible+"/links", nil)[0], "other")
	if len(seenByBob) != 1 || seenByBob["hidden"] != true {
		t.Fatalf("a hidden card shows no marker: %v", seenByBob)
	}
}

func TestMarkerIsCopiedByTemplateCardsAndTemplateBoards(t *testing.T) {
	t.Parallel()
	tpl := newTemplateBoard(newEnv(t))
	tpl.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+tpl.template, obj{"marker": "🐛"})

	fromCard := tpl.owner.expect(http.StatusCreated, "POST", "/api/lists/"+tpl.done+"/cards", obj{"template_id": tpl.template})
	if fromCard["marker"] != "🐛" {
		t.Fatalf("card from a template card: %v", fromCard["marker"])
	}

	newBoard := id(tpl.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID}))
	copied := cardsOf(t, tpl.owner.expect(http.StatusOK, "GET", "/api/boards/"+newBoard, nil))["Bug report"]
	if copied["marker"] != "🐛" {
		t.Fatalf("card of a board from a template: %v", copied["marker"])
	}
}
