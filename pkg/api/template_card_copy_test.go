package api_test

import (
	"net/http"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// templateCardOf makes a card that has everything a copy may or may not take over.
func (f boardFixture) templateCardOf(label string) string {
	card := f.addCard(f.todo, "Bug report")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card,
		obj{"description": "Steps to reproduce", "is_template": true, "cover_color": "green", "due_at": dueIn(48 * time.Hour)})
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/labels/"+label, nil)
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+f.owner.id, nil)
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "a note"})
	checklist := id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/checklists", obj{"title": "Triage"}))
	item := id(f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "Reproduce"}))
	f.owner.expect(http.StatusOK, "PATCH", "/api/checklist-items/"+item, obj{"done": true})
	return card
}

func TestCardFromTemplateCopiesTheContentAndNothingElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	label := id(f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["labels"].([]any)[0].(obj))
	template := f.templateCardOf(label)

	copied := f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template})
	if copied["title"] != "Bug report" || copied["description"] != "Steps to reproduce" || copied["cover_color"] != "green" {
		t.Fatalf("copied text: %v", copied)
	}
	if copied["is_template"] != false || copied["list_id"] != f.done || copied["id"] == template {
		t.Fatalf("the copy is an ordinary card of the chosen list: %v", copied)
	}
	if labels := copied["labels"].([]any); len(labels) != 1 || id(labels[0].(obj)) != label {
		t.Fatalf("labels: %v", labels)
	}
	checklists := copied["checklists"].([]any)
	items := checklists[0].(obj)["items"].([]any)
	if len(checklists) != 1 || checklists[0].(obj)["title"] != "Triage" || len(items) != 1 ||
		items[0].(obj)["text"] != "Reproduce" || items[0].(obj)["done"] != false {
		t.Fatalf("checklists are copied unchecked: %v", checklists)
	}
	if copied["due_at"] != nil || len(copied["members"].([]any)) != 0 || len(copied["comments"].([]any)) != 0 {
		t.Fatalf("due date, members and comments stay behind: %v", copied)
	}

	titled := f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template, "title": "Crash on start"})
	if titled["title"] != "Crash on start" || titled["description"] != "Steps to reproduce" {
		t.Fatalf("the title can be changed: %v", titled)
	}
	if got := f.cardTitles(f.done); len(got) != 2 {
		t.Fatalf("copies are appended to the list: %v", got)
	}

	// The template itself is untouched.
	original := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+template, nil)
	if original["checklists"].([]any)[0].(obj)["items"].([]any)[0].(obj)["done"] != true || original["due_at"] == nil {
		t.Fatalf("template changed: %v", original)
	}
}

func TestCardFromTemplateNeedsAnEditorAndATemplateOfTheSameBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer := e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	template := f.addCard(f.todo, "Template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	plain := f.addCard(f.todo, "Plain")
	otherBoard := createBoard(f.owner, obj{"title": "Other"})
	otherList := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+otherBoard+"/lists", obj{"title": "To do"}))
	foreign := f.addCard(otherList, "Foreign template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+foreign, obj{"is_template": true})
	archived := f.addCard(f.todo, "Old template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"is_template": true, "archived": true})
	oldList := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "Old"}))
	hidden := f.addCard(oldList, "Template in an old list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+hidden, obj{"is_template": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+oldList, obj{"archived": true})

	viewer.expect(http.StatusForbidden, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template})
	for _, notATemplate := range []string{plain, archived, hidden, foreign, "nonsense"} {
		f.owner.expect(http.StatusBadRequest, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": notATemplate})
	}
	f.owner.expect(http.StatusBadRequest, "POST", "/api/lists/"+f.done+"/cards", obj{})
	if got := f.cardTitles(f.done); len(got) != 0 {
		t.Fatalf("nothing was created: %v", got)
	}
}

func TestCardFromTemplateRespectsTheOpenCardBudget(t *testing.T) {
	t.Parallel()
	e := newEnvWithOptions(t, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, api.Options{
		PasswordCost: bcrypt.MinCost, NoWorkers: true,
		Budgets: budgets.Counts{OpenCardsPerBoard: 2, ListsPerBoard: 5, LabelsPerBoard: 9, LabelsPerCard: 2, MembersPerCard: 2, ChecklistsPerCard: 2, ChecklistItemsPerCard: 2, AttachmentsPerCard: 1},
	})
	f := newBoardFixture(e)
	template := f.addCard(f.todo, "Template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+template+"/checklists", obj{"title": "Steps"})

	f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template})
	f.owner.expect(http.StatusBadRequest, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template})
	if got := f.cardTitles(f.done); len(got) != 1 {
		t.Fatalf("a refused copy leaves nothing behind: %v", got)
	}
}

func TestCardFromTemplateIsRecordedInTheActivity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	template := f.addCard(f.todo, "Template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	copied := id(f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template}))

	items := f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/activity?card="+copied, nil)["items"].([]any)
	data := items[0].(obj)["data"].(obj)
	if items[0].(obj)["kind"] != "card_created" || data["template_id"] != template || data["title"] != "Template" {
		t.Fatalf("activity: %v", items[0])
	}
}

func TestCardsFromTemplatesAreLimitedPerHour(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.CardCopiesPerUserPerHour = 2
	e := newEnvWithLimits(t, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, lim)
	f := newBoardFixture(e)
	template := f.addCard(f.todo, "Template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})

	f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template})
	f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template})
	f.owner.expect(http.StatusTooManyRequests, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": template})
	f.addCard(f.done, "A plain card is not limited here")
}
