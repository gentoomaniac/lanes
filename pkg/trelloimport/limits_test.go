package trelloimport

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func commentAction(cardID, text string) Action {
	action := Action{Type: "commentCard", Date: time.Now()}
	action.Data.Card.ID = cardID
	action.Data.Text = text
	return action
}

func TestHugeTitlesAndLinkFloodsStayBounded(t *testing.T) {
	huge := strings.Repeat("é", 1<<20)
	flood := strings.Repeat("https://trello.com/c/T1 ", 50_000)
	export := &Export{Name: huge, Lists: []List{{ID: "l", Name: huge}}}
	export.Cards = append(export.Cards, Card{ID: "target", Name: huge, IDList: "l", ShortLink: "T1"})
	for i := range 20 {
		export.Cards = append(export.Cards, Card{
			ID: fmt.Sprint("c", i), Name: huge, IDList: "l", Desc: flood,
			Attachments: slices.Repeat([]Attachment{{Name: huge, URL: "https://example.com/" + huge}}, 1000),
		})
	}
	export.Actions = []Action{commentAction("c0", huge)}

	plan := BuildPlan(export, nil, importerID)

	if len(plan.Title) > maxNameBytes || len(plan.Lists[0].Title) > maxNameBytes {
		t.Fatal("board and list titles are cut")
	}
	for _, card := range plan.Lists[0].Cards {
		if len(card.Title) > maxNameBytes || len(card.Description) > maxDescriptionBytes {
			t.Fatalf("card %.20s: title %d bytes, description %d bytes", card.ID, len(card.Title), len(card.Description))
		}
		if !utf8.ValidString(card.Title) || !utf8.ValidString(card.Description) {
			t.Fatal("cutting must not split a character")
		}
		for _, comment := range card.Comments {
			if len(comment.Body) > maxDescriptionBytes {
				t.Fatalf("comment of %d bytes", len(comment.Body))
			}
		}
	}
}

func TestParseStopsAtTheItemBudgets(t *testing.T) {
	tooManyNulls := `{"name": "x", "actions": [` + strings.Repeat("null,", maxActions) + `null]}`
	if _, err := Parse(strings.NewReader(tooManyNulls)); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("err %v", err)
	}
	nullsWithinBudget := `{"name": "x", "actions": [` + strings.Repeat("null,", maxActions-1) + `null], "unknown": [1, 2]}`
	export, err := Parse(strings.NewReader(nullsWithinBudget))
	if err != nil || len(export.Actions) != 0 {
		t.Fatalf("nulls are counted but dropped: %v", err)
	}
}

func TestParseRejectsMillionsOfNestedItemsEarly(t *testing.T) {
	nested := `{"name": "x", "cards": [{"name": "c", "attachments": [` + strings.Repeat("{},", 4_000_000) + `{}]}]}`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Parse(strings.NewReader(nested))
	runtime.ReadMemStats(&after)

	if err == nil || !strings.Contains(err.Error(), "entries in its") {
		t.Fatalf("err %v", err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 100<<20 {
		t.Fatalf("rejecting took %d MB of allocations", allocated>>20)
	}
}

func TestParseRejectsAmbiguousAndTrailingData(t *testing.T) {
	for name, input := range map[string]string{
		"duplicate card id": `{"name": "x", "lists": [{"id": "l", "name": "l"}], "cards": [{"id": "c", "name": "a", "idList": "l"}, {"id": "c", "name": "b", "idList": "gone"}]}`,
		"duplicate list id": `{"name": "x", "lists": [{"id": "l", "name": "a"}, {"id": "l", "name": "b"}]}`,
		"trailing data":     `{"name": "x"} {"name": "y"}`,
	} {
		if _, err := Parse(strings.NewReader(input)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestPlanSurvivesCardsWithMissingListsAndDuplicateIDs(t *testing.T) {
	export := &Export{
		Name:  "x",
		Lists: []List{{ID: "l", Name: "l"}},
		Cards: []Card{
			{ID: "c", IDList: "l", Name: "valid"},
			{ID: "c", IDList: "gone", Name: "same id, missing list"},
		},
		Checklists: []Checklist{{IDCard: "nobody", Name: "orphan"}},
	}

	plan := BuildPlan(export, nil, importerID)

	if plan.Summary().Cards != 1 || len(plan.Warnings) != 1 {
		t.Fatalf("summary %+v, warnings %v", plan.Summary(), plan.Warnings)
	}
}

func TestAttachmentAddressesAreLinkedOnlyForWebSchemes(t *testing.T) {
	export := &Export{
		Name:  "x",
		Lists: []List{{ID: "l", Name: "l"}},
		Cards: []Card{{
			ID: "c", IDList: "l", Name: "c",
			Attachments: []Attachment{
				{Name: "evil", URL: "javascript:alert(3)"},
				{Name: "data", URL: "data:text/html;base64,AAAA"},
				{Name: "break out", URL: "https://example.com/a)[x](javascript:alert(4)"},
				{Name: "fine", URL: "https://example.com/spec"},
			},
		}},
	}

	description := BuildPlan(export, nil, importerID).Lists[0].Cards[0].Description

	if regexp.MustCompile(`(?i)\]\(\s*(javascript|data|vbscript):`).MatchString(description) {
		t.Errorf("clickable script link in:\n%s", description)
	}
	for _, want := range []string{"[fine](https://example.com/spec)", "- evil (address not linked)", "- break out (address not linked)"} {
		if !strings.Contains(description, want) {
			t.Errorf("description lacks %q:\n%s", want, description)
		}
	}
}

func TestParseHasABudgetPerKindOfNestedList(t *testing.T) {
	for name, tc := range map[string]struct {
		key, item string
		count     int
	}{
		"check items": {"checkItems", `{"name": "i"}`, maxCheckItems + 1},
		"attachments": {"attachments", `{}`, maxAttachments + 1},
		"label ids":   {"idLabels", `"a"`, maxCardIDs + 1},
		"other lists": {"somethingElse", `1`, maxOtherNested + 1},
		// encoding/json matches field names case-insensitively, so the budgets must too.
		"odd-cased check items": {"ChEcKiTeMs", `{}`, maxCheckItems + 1},
		"odd-cased attachments": {"ATTACHMENTS", `{}`, maxAttachments + 1},
		"odd-cased label ids":   {"IDLABELS", `"a"`, maxCardIDs + 1},
		"odd-cased member ids":  {"idmembers", `"a"`, maxCardIDs + 1},
		"long s check items":    {"checkItem\u017f", `{}`, maxCheckItems + 1},
		"long s attachments":    {"attachment\u017f", `{}`, maxAttachments + 1},
	} {
		input := `{"name": "x", "checklists": [{"id": "a", "` + tc.key + `": [` + strings.Repeat(tc.item+",", tc.count-1) + tc.item + `]}]}`
		if _, err := Parse(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "entries in its") {
			t.Errorf("%s: err %v", name, err)
		}
	}
	atTheLimit := `{"name": "x", "checklists": [{"id": "a", "checkItems": [` + strings.Repeat(`{},`, maxCheckItems-1) + `{}]}]}`
	if _, err := Parse(strings.NewReader(atTheLimit)); err != nil {
		t.Fatalf("a board at the budget is fine: %v", err)
	}
}

func TestParseRejectsOneHugeString(t *testing.T) {
	input := `{"name": "x", "desc": "` + strings.Repeat("a", 2*maxStringBytes) + `"}`
	if _, err := Parse(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Fatalf("err %v", err)
	}
}

func TestParseRejectsMembersWithoutTrelloIDs(t *testing.T) {
	if _, err := Parse(strings.NewReader(`{"name": "x", "members": [{"id": "not-an-id"}]}`)); err == nil {
		t.Fatal("want an error")
	}
}
