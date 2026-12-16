package api_test

import (
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestTextsAreLimitedOnEveryWritePath(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "card")
	checklist := id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/checklists", obj{"title": "steps"}))
	item := id(f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "step"}))
	comment := id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hi"}))
	label := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/labels", obj{"name": "bug", "color": "red"}))
	team := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "crew"}))

	longTitle := strings.Repeat("é", budgets.TitleChars+1) // characters, not bytes, are counted
	longText := strings.Repeat("x", budgets.TextChars+1)
	maxTitle := strings.Repeat("é", budgets.TitleChars)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"title": maxTitle, "description": strings.Repeat("x", budgets.TextChars)})

	for _, tc := range []struct {
		method, path string
		body         obj
	}{
		{"POST", "/api/boards", obj{"title": longTitle}},
		{"PATCH", "/api/boards/" + f.boardID, obj{"title": longTitle}},
		{"POST", "/api/boards/" + f.boardID + "/lists", obj{"title": longTitle}},
		{"PATCH", "/api/lists/" + f.todo, obj{"title": longTitle}},
		{"POST", "/api/lists/" + f.todo + "/cards", obj{"title": longTitle}},
		{"PATCH", "/api/cards/" + card, obj{"title": longTitle}},
		{"PATCH", "/api/cards/" + card, obj{"description": longText}},
		{"POST", "/api/boards/" + f.boardID + "/labels", obj{"name": longTitle, "color": "red"}},
		{"PATCH", "/api/labels/" + label, obj{"name": longTitle}},
		{"POST", "/api/cards/" + card + "/checklists", obj{"title": longTitle}},
		{"PATCH", "/api/checklists/" + checklist, obj{"title": longTitle}},
		{"POST", "/api/checklists/" + checklist + "/items", obj{"text": longTitle}},
		{"PATCH", "/api/checklist-items/" + item, obj{"text": longTitle}},
		{"POST", "/api/cards/" + card + "/comments", obj{"body": longText}},
		{"PATCH", "/api/comments/" + comment, obj{"body": longText}},
		{"POST", "/api/teams", obj{"name": longTitle}},
		{"PATCH", "/api/teams/" + team, obj{"description": longText}},
	} {
		f.owner.expect(http.StatusBadRequest, tc.method, tc.path, tc.body)
	}
}

func TestColorsAreCheckedOnEveryWritePath(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "card")
	label := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/labels", obj{"name": "bug", "color": "red"}))

	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/labels", obj{"color": "#A1b2c3"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"cover_color": "sky"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"cover_color": nil})
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"background": "gradient:ocean"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/me", obj{"avatar_color": "#17714b"})

	huge := strings.Repeat("x", 100_000)
	for _, tc := range []struct {
		method, path string
		body         obj
	}{
		{"POST", "/api/boards/" + f.boardID + "/labels", obj{"color": huge}},
		{"POST", "/api/boards/" + f.boardID + "/labels", obj{"color": "url(x)"}},
		{"PATCH", "/api/labels/" + label, obj{"color": huge}},
		{"PATCH", "/api/cards/" + card, obj{"cover_color": huge}},
		{"PATCH", "/api/cards/" + card, obj{"cover_color": "red;x"}},
		{"POST", "/api/boards", obj{"title": "b", "background": "color:" + huge}},
		{"PATCH", "/api/boards/" + f.boardID, obj{"background": "color:" + huge}},
		{"PATCH", "/api/boards/" + f.boardID, obj{"background": "javascript:alert(1)"}},
		{"PATCH", "/api/me", obj{"avatar_color": huge}},
	} {
		f.owner.expect(http.StatusBadRequest, tc.method, tc.path, tc.body)
	}
}

func TestEmailAddressesAreLimited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	register := func(email string) int {
		status, _ := e.newClient().send("POST", "/api/auth/register", obj{"email": email, "name": "x", "password": "password1"}, true, nil)
		return status
	}
	if status := register(strings.Repeat("a", 250) + "@b.de"); status != http.StatusBadRequest {
		t.Fatalf("an email over 254 bytes: %d", status)
	}
	if status := register(strings.Repeat("a", 249) + "@b.de"); status != http.StatusCreated {
		t.Fatalf("an email of 254 bytes: %d", status)
	}
}

func TestBoardsAndCardsHaveBudgets(t *testing.T) {
	t.Parallel()
	e := newEnvWithOptions(t, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, api.Options{
		PasswordCost: bcrypt.MinCost, NoWorkers: true,
		Budgets: budgets.Counts{OpenCardsPerBoard: 2, ListsPerBoard: 3, LabelsPerBoard: 7, LabelsPerCard: 1, MembersPerCard: 1, ChecklistsPerCard: 1, ChecklistItemsPerCard: 2, AttachmentsPerCard: 1},
	})
	f := newBoardFixture(e) // two lists, six default labels
	archived := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "Old"}))
	f.owner.expect(http.StatusBadRequest, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "one too many"})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/labels", obj{"name": "last", "color": "red"})
	f.owner.expect(http.StatusBadRequest, "POST", "/api/boards/"+f.boardID+"/labels", obj{"name": "too many", "color": "red"})

	// Open cards are counted; archived ones make room, and unarchiving needs room again.
	hidden := f.addCard(archived, "in the old list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archived, obj{"archived": true})
	first, second := f.addCard(f.todo, "first"), f.addCard(f.todo, "second")
	f.owner.expect(http.StatusBadRequest, "POST", "/api/lists/"+f.todo+"/cards", obj{"title": "third"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+first, obj{"archived": true})
	third := f.addCard(f.todo, "third")
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/cards/"+first, obj{"archived": false})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+third, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+first, obj{"archived": false})

	// The cards of an archived list count again when the list comes back.
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/lists/"+archived, obj{"archived": false})
	// Moving a card out of an archived list shows it, which needs room too.
	f.owner.expect(http.StatusBadRequest, "POST", "/api/cards/"+hidden+"/move", obj{"list_id": f.done, "index": 0})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+second, obj{"archived": true})
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+hidden+"/move", obj{"list_id": f.done, "index": 0})

	labels := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["labels"].([]any)
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+first+"/labels/"+id(labels[0].(obj)), nil)
	f.owner.expect(http.StatusBadRequest, "PUT", "/api/cards/"+first+"/labels/"+id(labels[1].(obj)), nil)
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+first+"/labels/"+id(labels[0].(obj)), nil) // again: still idempotent
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+first+"/members/"+f.owner.id, nil)
	other := e.register("other")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": other.id, "role": "editor"})
	f.owner.expect(http.StatusBadRequest, "PUT", "/api/cards/"+first+"/members/"+other.id, nil)
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+first+"/members/"+f.owner.id, nil) // again: still idempotent

	checklist := id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+first+"/checklists", obj{"title": "steps"}))
	f.owner.expect(http.StatusBadRequest, "POST", "/api/cards/"+first+"/checklists", obj{"title": "second"})
	f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "a"})
	f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "b"})
	f.owner.expect(http.StatusBadRequest, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "c"})

	f.owner.uploadOK("/api/cards/"+first+"/attachments", "a.txt", []byte("a"))
	if status, _ := f.owner.upload("/api/cards/"+first+"/attachments", "b.txt", []byte("b")); status != http.StatusBadRequest {
		t.Fatalf("second attachment: status %d", status)
	}

	// Unsent drafts and the files of comments do not use the places of the card; one uploader
	// has at most 20 drafts per card.
	draftPath := "/api/cards/" + first + "/attachments?draft=true"
	var drafts []any
	for range 20 {
		drafts = append(drafts, id(f.owner.uploadOK(draftPath, "d.txt", []byte("d"))))
	}
	if status, _ := f.owner.upload(draftPath, "d.txt", []byte("d")); status != http.StatusBadRequest {
		t.Fatalf("21st draft: status %d", status)
	}
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+first+"/comments", obj{"body": "files", "attachment_ids": drafts})
	if status, _ := f.owner.upload("/api/cards/"+first+"/attachments", "b.txt", []byte("b")); status != http.StatusBadRequest {
		t.Fatalf("the card is still full: status %d", status)
	}
	f.owner.uploadOK(draftPath, "d.txt", []byte("d")) // the first 20 left the drafts with the comment
	// A comment's file does not take the only place of a card either.
	commentFile := id(f.owner.uploadOK("/api/cards/"+hidden+"/attachments?draft=true", "c.txt", []byte("c")))
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+hidden+"/comments", obj{"body": "file", "attachment_ids": []any{commentFile}})
	f.owner.uploadOK("/api/cards/"+hidden+"/attachments", "a.txt", []byte("a"))
}
