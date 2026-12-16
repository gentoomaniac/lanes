package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// templateBoard is a board with everything a copy may or may not take over, marked as a template.
type templateBoard struct {
	boardFixture
	archivedList, label, template, dated string
}

func newTemplateBoard(e *env) templateBoard {
	f := newBoardFixture(e)
	t := templateBoard{boardFixture: f}
	t.label = id(f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["labels"].([]any)[0].(obj))
	f.owner.expect(http.StatusOK, "PATCH", "/api/labels/"+t.label, obj{"name": "urgent"})

	t.template = f.templateCardOf(t.label)
	t.dated = f.addCard(f.done, "Ship it")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+t.dated, obj{"due_at": dueIn(72 * time.Hour), "due_complete": true})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+t.dated+"/comments", obj{"body": "done early"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.addCard(f.done, "Dropped"), obj{"archived": true})

	t.archivedList = id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "Old"}))
	f.addCard(t.archivedList, "Hidden by its list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+t.archivedList, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"is_done": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"is_template": true, "background": "color:#123456"})
	return t
}

// cardsOf indexes the cards of a board view by title.
func cardsOf(view obj) map[string]obj {
	cards := map[string]obj{}
	for _, c := range view["cards"].([]any) {
		cards[c.(obj)["title"].(string)] = c.(obj)
	}
	return cards
}

func TestBoardFromTemplateCopiesTheStructureAndNothingElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := newTemplateBoard(e)
	bob := e.register("bob")
	tpl.addBoardMember(bob, "viewer")
	tpl.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+tpl.boardID, obj{"visibility": "world"})

	created := bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	newID := id(created)
	if created["title"] != "Work" || created["background"] != "color:#123456" || created["visibility"] != "members" ||
		created["is_template"] != false || created["owner_user_id"] != bob.id || created["created_by"] != bob.id {
		t.Fatalf("the new board: %v", created)
	}
	view := bob.expect(http.StatusOK, "GET", "/api/boards/"+newID, nil)
	if view["my_role"] != "owner" || len(view["members"].([]any)) != 1 {
		t.Fatalf("the creator alone owns the copy: %v", view["members"])
	}

	var listTitles []string
	var doneFlags []any
	for _, l := range view["lists"].([]any) {
		listTitles = append(listTitles, l.(obj)["title"].(string))
		doneFlags = append(doneFlags, l.(obj)["is_done"])
	}
	if !slices.Equal(listTitles, []string{"To do", "Done"}) || doneFlags[0] != false || doneFlags[1] != true {
		t.Fatalf("open lists, in order, with their done flag: %v %v", listTitles, doneFlags)
	}
	labels := view["labels"].([]any)
	if len(labels) != 6 || id(labels[0].(obj)) == tpl.label {
		t.Fatalf("labels are copies: %v", labels)
	}
	cards := cardsOf(view)
	if len(cards) != 2 || cards["Dropped"] != nil || cards["Hidden by its list"] != nil {
		t.Fatalf("only open cards: %v", cards)
	}

	bugCard := cards["Bug report"]
	if bugCard["is_template"] != true || bugCard["due_at"] != nil || bugCard["has_description"] != true || bugCard["cover_color"] != "green" ||
		len(bugCard["member_ids"].([]any)) != 0 || bugCard["comment_count"].(float64) != 0 {
		t.Fatalf("template card: %v", bugCard)
	}
	if got := bugCard["label_ids"].([]any); len(got) != 1 || got[0] == tpl.label {
		t.Fatalf("the card carries the copy of its label: %v", got)
	}
	if bugCard["checklist_total"].(float64) != 1 || bugCard["checklist_done"].(float64) != 0 {
		t.Fatalf("checklist items are unchecked: %v", bugCard)
	}
	shipped := cards["Ship it"]
	if shipped["due_at"] != nil || shipped["due_complete"] != false || shipped["comment_count"].(float64) != 0 {
		t.Fatalf("dates and comments stay behind: %v", shipped)
	}
	if shipped["list_id"] == tpl.done {
		t.Fatalf("cards sit in the copied lists: %v", shipped)
	}

	// The template is untouched.
	original := bob.expect(http.StatusOK, "GET", "/api/boards/"+tpl.boardID, nil)
	if cardsOf(original)["Ship it"]["due_at"] == nil || original["board"].(obj)["is_template"] != true {
		t.Fatalf("template changed: %v", original["board"])
	}

	kept := bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID, "keep_due_dates": true, "title": "Sprint 2"})
	if kept["title"] != "Sprint 2" {
		t.Fatalf("the title can be changed: %v", kept)
	}
	keptCards := cardsOf(bob.expect(http.StatusOK, "GET", "/api/boards/"+id(kept), nil))
	if keptCards["Ship it"]["due_at"] == nil || keptCards["Ship it"]["due_complete"] != false || keptCards["Bug report"]["due_at"] == nil {
		t.Fatalf("due dates kept: %v", keptCards)
	}
}

func TestBoardFromTemplateNeedsAReadableTemplateAndARightToCreate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := newTemplateBoard(e)
	bob := e.register("bob")
	plain := createBoard(tpl.owner, obj{"title": "Not a template"})
	teamID := id(tpl.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))

	// An unreadable template is as good as none.
	bob.expect(http.StatusNotFound, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	bob.expect(http.StatusNotFound, "POST", "/api/boards", obj{"template_id": "nonsense"})
	e.newClient().expect(http.StatusUnauthorized, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	tpl.owner.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"template_id": plain})

	// Reading is enough, also on an instance board bob is no member of; the team is checked as for any new board.
	tpl.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+tpl.boardID, obj{"visibility": "instance"})
	bob.expect(http.StatusNotFound, "POST", "/api/boards", obj{"template_id": tpl.boardID, "owner_team_id": teamID})
	bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	if got := boardTitlesIn(bob, "personal"); !slices.Equal(got, []string{"Work"}) {
		t.Fatalf("only the allowed copy exists: %v", got)
	}

	// Into a team of the caller: the team owns the copy.
	tpl.owner.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	copied := bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID, "owner_team_id": teamID})
	if copied["owner_team_id"] != teamID || copied["owner_user_id"] != nil {
		t.Fatalf("team copy: %v", copied)
	}
}

func TestBoardFromTemplateRefusesABoardThatIsNoTemplateAnymore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := newTemplateBoard(e)
	tpl.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+tpl.boardID, obj{"is_template": false})
	tpl.owner.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	if got := boardTitlesIn(tpl.owner, "personal"); len(got) != 1 {
		t.Fatalf("nothing was created: %v", got)
	}
}

func TestBoardFromTemplateKeepsAPhotoOnlyOfTheNewOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := newTemplateBoard(e)
	bob := e.register("bob")
	tpl.addBoardMember(bob, "viewer")
	// A photo of nobody's library, as when the template's owner is somebody else than the new owner.
	_, err := e.pool.Exec(t.Context(), `UPDATE boards SET background = 'image:' || gen_random_uuid() WHERE id = $1`, tpl.boardID)
	if err != nil {
		t.Fatal(err)
	}
	copied := bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	if copied["background"] != "color:#5c5878" {
		t.Fatalf("background: %v", copied["background"])
	}
}

func TestBoardFromTemplateRespectsTheBudgets(t *testing.T) {
	t.Parallel()
	e := newEnvWithOptions(t, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, api.Options{
		PasswordCost: bcrypt.MinCost, NoWorkers: true,
		Budgets: budgets.Counts{OpenCardsPerBoard: 2, ListsPerBoard: 3, LabelsPerBoard: 6, LabelsPerCard: 2, MembersPerCard: 2, ChecklistsPerCard: 2, ChecklistItemsPerCard: 2, AttachmentsPerCard: 1, TemplateRows: 100, TemplateTextBytes: 1 << 20},
	})
	f := newBoardFixture(e)
	f.addCard(f.todo, "one")
	f.addCard(f.todo, "two")
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"is_template": true})

	f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID})

	// A template that grew past the budgets (they were lowered since, here: a row added behind the API's back).
	_, err := e.pool.Exec(t.Context(),
		`INSERT INTO cards (list_id, board_id, title, position) VALUES ($1, $2, 'three', 9999)`, f.todo, f.boardID)
	if err != nil {
		t.Fatal(err)
	}
	f.owner.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"template_id": f.boardID})
	if got := boardTitlesIn(f.owner, "personal"); len(got) != 1 {
		t.Fatalf("a refused copy leaves no board behind: %v", got)
	}
}

func TestBoardFromTemplateIsRefusedWhenTheTemplateWritesTooMuch(t *testing.T) {
	t.Parallel()
	e := newEnvWithOptions(t, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, api.Options{
		PasswordCost: bcrypt.MinCost, NoWorkers: true,
		Budgets: func() budgets.Counts {
			counts := budgets.Default()
			counts.TemplateRows, counts.TemplateTextBytes = 6, 200
			return counts
		}(),
	})
	f := newBoardFixture(e)
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"is_template": true})
	card := f.addCard(f.todo, "one")
	checklist := id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/checklists", obj{"title": "steps"}))
	f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "a"})
	// Three rows so far: the card, the checklist and the item.
	f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID})

	// Rows: more cards, checklist items and labels on cards than the budget.
	for _, title := range []string{"two", "three", "four", "five"} {
		f.addCard(f.todo, title)
	}
	f.owner.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"template_id": f.boardID})

	// Bytes: a few cards with long descriptions.
	for _, c := range f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["cards"].([]any)[1:] {
		f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+id(c.(obj)), obj{"archived": true})
	}
	f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"description": strings.Repeat("x", 300)})
	f.owner.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"template_id": f.boardID})
	if got := boardTitlesIn(f.owner, "personal"); len(got) != 2 {
		t.Fatalf("only the two allowed copies exist: %v", got)
	}
}

func TestBoardFromTemplateIsRecordedWithoutTheTemplateTitleOrId(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := newTemplateBoard(e)
	copied := id(tpl.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID}))

	items := tpl.owner.expect(http.StatusOK, "GET", "/api/boards/"+copied+"/activity", nil)["items"].([]any)
	entry := items[0].(obj)
	if entry["kind"] != "board_created_from_template" || len(entry["data"].(obj)) != 0 {
		t.Fatalf("activity: %v", entry)
	}
}
