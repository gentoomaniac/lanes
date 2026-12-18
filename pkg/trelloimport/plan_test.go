package trelloimport

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const importerID = "user-me"

func loadExport(t *testing.T, name string) *Export {
	t.Helper()
	file, err := os.Open("../../testdata/trello/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	export, err := Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	return export
}

func boardPlan(t *testing.T) *Plan {
	t.Helper()
	mapping := map[string]string{"65a0000000000000000000d1": "user-ada", "65a0000000000000000000d2": "user-bob"}
	return BuildPlan(loadExport(t, "board.json"), mapping, importerID)
}

func cardTitles(list *PlannedList) []string {
	var titles []string
	for _, card := range list.Cards {
		titles = append(titles, card.Title)
	}
	return titles
}

func findCard(t *testing.T, plan *Plan, title string) *PlannedCard {
	t.Helper()
	for _, list := range plan.Lists {
		for _, card := range list.Cards {
			if card.Title == title {
				return card
			}
		}
	}
	t.Fatalf("no card %q", title)
	return nil
}

func TestListsAndCardsFollowTrelloPositions(t *testing.T) {
	plan := boardPlan(t)

	var listTitles []string
	for _, list := range plan.Lists {
		listTitles = append(listTitles, list.Title)
	}
	if want := []string{"Backlog", "Doing", "Done", "Old ideas"}; !slices.Equal(listTitles, want) {
		t.Fatalf("lists %v, want %v", listTitles, want)
	}
	if plan.Lists[0].Position != 1024 || plan.Lists[3].Position != 4096 {
		t.Fatalf("list positions %v %v", plan.Lists[0].Position, plan.Lists[3].Position)
	}
	if !plan.Lists[3].Archived || plan.Lists[0].Archived {
		t.Fatal("only the closed list is archived")
	}
	if got, want := cardTitles(plan.Lists[1]), []string{"Set up CI", "Write launch plan"}; !slices.Equal(got, want) {
		t.Fatalf("Doing cards %v, want %v", got, want)
	}
	if got, want := cardTitles(plan.Lists[0]), []string{"Collect brand assets", "Pick a CMS"}; !slices.Equal(got, want) {
		t.Fatalf("Backlog cards %v, want %v", got, want)
	}
	if plan.Lists[1].Cards[0].Position != 1024 || plan.Lists[1].Cards[1].Position != 2048 {
		t.Fatal("card positions are renumbered in pos order")
	}
}

func TestCardFields(t *testing.T) {
	plan := boardPlan(t)
	launch := findCard(t, plan, "Write launch plan")

	if launch.Due == nil || !launch.Due.Equal(time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("due %v", launch.Due)
	}
	if launch.Start == nil || launch.DueComplete {
		t.Fatalf("start %v, due complete %v", launch.Start, launch.DueComplete)
	}
	if launch.CoverColor == nil || *launch.CoverColor != "green" {
		t.Fatalf("cover %v", launch.CoverColor)
	}
	if got, want := launch.MemberIDs, []string{"user-ada", "user-bob"}; !slices.Equal(got, want) {
		t.Fatalf("members %v, want %v (Carol is not mapped)", got, want)
	}
	if len(launch.LabelIDs) != 2 {
		t.Fatalf("labels %v: the unknown label id is dropped", launch.LabelIDs)
	}

	archived := findCard(t, plan, "Pick a CMS")
	if !archived.Archived || !archived.DueComplete {
		t.Fatalf("archived %v, due complete %v", archived.Archived, archived.DueComplete)
	}
	if findCard(t, plan, "Set up CI").Due != nil || findCard(t, plan, "Set up CI").CoverColor != nil {
		t.Fatal("missing due and cover stay empty")
	}
	if got, want := plan.BoardMemberIDs, []string{"user-ada", "user-bob"}; !slices.Equal(got, want) {
		t.Fatalf("board members %v, want %v", got, want)
	}
}

func TestLabelColours(t *testing.T) {
	plan := boardPlan(t)

	var got []string
	for _, label := range plan.Labels {
		got = append(got, label.Name+"="+label.Color)
	}
	want := []string{"Backend=green", "=sky", "Design=lime", "Urgent=pink", "Blocked=gray", "Someday=gray"}
	if !slices.Equal(got, want) {
		t.Fatalf("labels %v, want %v", got, want)
	}
}

func TestChecklistsAreOrderedAndKeepTheirState(t *testing.T) {
	plan := boardPlan(t)
	launch := findCard(t, plan, "Write launch plan")

	if len(launch.Checklists) != 2 || launch.Checklists[0].Title != "Before launch" || launch.Checklists[1].Title != "Launch day" {
		t.Fatalf("checklists %+v", launch.Checklists)
	}
	var items []string
	for _, item := range launch.Checklists[1].Items {
		items = append(items, item.Text+"="+map[bool]string{true: "done", false: "open"}[item.Done])
	}
	if want := []string{"Switch DNS=done", "Smoke test=done", "Announce=open"}; !slices.Equal(items, want) {
		t.Fatalf("items %v, want %v", items, want)
	}
	if launch.Checklists[1].Items[2].Position != 3072 {
		t.Fatalf("item position %v", launch.Checklists[1].Items[2].Position)
	}
	if len(findCard(t, plan, "Set up CI").Checklists) != 1 {
		t.Fatal("an empty checklist is kept")
	}
}

func TestCommentsKeepAuthorsAndDates(t *testing.T) {
	plan := boardPlan(t)
	comments := findCard(t, plan, "Write launch plan").Comments

	if len(comments) != 2 {
		t.Fatalf("want 2 comments (history actions and comments on missing cards are ignored), got %d", len(comments))
	}
	unmapped, mapped := comments[0], comments[1]
	if !unmapped.CreatedAt.Equal(time.Date(2026, 1, 3, 9, 15, 0, 0, time.UTC)) || !mapped.CreatedAt.After(unmapped.CreatedAt) {
		t.Fatalf("comments are ordered by Trello date: %v, %v", unmapped.CreatedAt, mapped.CreatedAt)
	}
	if unmapped.UserID != importerID || unmapped.Body != "*Originally by Carol Unmapped*\n\nCan we launch before the 20th?" {
		t.Fatalf("unmapped author: %+v", unmapped)
	}
	if mapped.UserID != "user-ada" || mapped.Body != "Draft is in the spec document." {
		t.Fatalf("mapped author: %+v", mapped)
	}
	if got := findCard(t, plan, "Pick a CMS").Comments; len(got) != 1 || got[0].UserID != "user-bob" {
		t.Fatalf("comments on Pick a CMS: %+v", got)
	}
}

func TestDescriptionsListAttachmentsAndRewriteCardLinks(t *testing.T) {
	plan := boardPlan(t)
	pick := findCard(t, plan, "Pick a CMS")
	launch := findCard(t, plan, "Write launch plan")
	pickURL := "/b/" + plan.BoardID + "/c/" + pick.ID

	for _, want := range []string{
		"Depends on [Pick a CMS](" + pickURL + ") and also",
		"https://trello.com/c/ZzZzZz9/9-elsewhere",
		"## Trello attachments\n",
		"- [Spec document](https://example.com/spec)\n",
		"- [mockup.png](https://trello.com/1/cards/65a0000000000000000000e1/attachments/65a000000000000000000a02/download/mockup.png) (file, needs a Trello login)\n",
		"- [Related: CMS](" + pickURL + ")",
	} {
		if !strings.Contains(launch.Description, want) {
			t.Errorf("description lacks %q:\n%s", want, launch.Description)
		}
	}
	if strings.Contains(launch.Description, "Xy9Zk2") {
		t.Errorf("a link to a card of the board is still a Trello link:\n%s", launch.Description)
	}
	if pick.Description != "Compare three options." {
		t.Fatalf("a card without attachments keeps its description: %q", pick.Description)
	}
}

func TestCardCoversPreferenceIsMapped(t *testing.T) {
	off, on := false, true
	for name, tc := range map[string]struct {
		pref *bool
		want bool
	}{"absent": {nil, true}, "on": {&on, true}, "off": {&off, false}} {
		export := &Export{Name: "x"}
		export.Prefs.CardCovers = tc.pref
		if got := BuildPlanWithFiles(export, nil, "importer", nil).ShowCovers; got != tc.want {
			t.Errorf("%s: show covers %v, want %v", name, got, tc.want)
		}
	}
}

func TestBackgroundAndVisibilityInputs(t *testing.T) {
	plan := boardPlan(t)
	if plan.Background != "color:#2b6a99" {
		t.Fatalf("background %q", plan.Background)
	}
	for _, tc := range []struct {
		hex, want string
	}{
		{"#A85D12", "color:#a85d12"},
		{"#2B6A9A", "color:#2b6a99"},
		{"#ff0000", "color:#b3402e"}, // nearest preset, not exact
	} {
		export := &Export{Name: "x"}
		export.Prefs.BackgroundColor = tc.hex
		if got := mapBackground(export); got != tc.want {
			t.Errorf("background %s -> %q, want %q", tc.hex, got, tc.want)
		}
	}
}

func TestSummaryAndWarnings(t *testing.T) {
	plan := boardPlan(t)

	want := Summary{Lists: 4, Cards: 5, ArchivedCards: 1, Labels: 6, Checklists: 3, ChecklistItems: 4, Comments: 3}
	if got := plan.Summary(); got != want {
		t.Fatalf("summary %+v, want %+v", got, want)
	}
	joined := strings.Join(plan.Warnings, "\n")
	for _, fragment := range []string{`Card "Card of a deleted list"`, "1 file attachments"} {
		if !strings.Contains(joined, fragment) {
			t.Errorf("warnings lack %q: %v", fragment, plan.Warnings)
		}
	}
}

func TestSparseBoardWithMissingFieldsAndUnknownColours(t *testing.T) {
	plan := BuildPlan(loadExport(t, "edge.json"), nil, importerID)

	if plan.Title != "Sparse board" || plan.Background != "gradient:night" {
		t.Fatalf("title %q, background %q", plan.Title, plan.Background)
	}
	if plan.Labels[0].Color != "gray" || plan.Labels[1].Color != "orange" || plan.Labels[1].Name != "" {
		t.Fatalf("labels %+v", plan.Labels)
	}
	joined := strings.Join(plan.Warnings, "\n")
	for _, fragment := range []string{`"chartreuse"`} {
		if !strings.Contains(joined, fragment) {
			t.Errorf("warnings lack %q: %v", fragment, plan.Warnings)
		}
	}
	if got, want := cardTitles(plan.Lists[0]), []string{"Second in the file", "Third in the file", "Has a due date but no flags"}; !slices.Equal(got, want) {
		t.Fatalf("cards with equal pos keep the file order: %v", got)
	}
	if cover := plan.Lists[0].Cards[1].CoverColor; cover == nil || *cover != "gray" {
		t.Fatalf("unknown cover colour: %v", cover)
	}
	flagged := plan.Lists[0].Cards[2]
	if flagged.Due == nil || flagged.DueComplete || len(flagged.LabelIDs) != 1 || len(flagged.MemberIDs) != 0 {
		t.Fatalf("card with a due date: %+v", flagged)
	}
	first := plan.Lists[0].Cards[0]
	if items := first.Checklists[0].Items; len(items) != 1 || items[0].Done {
		t.Fatalf("an item without state is open: %+v", items)
	}
	if len(first.Comments) != 2 ||
		!strings.HasPrefix(first.Comments[0].Body, "*Originally by an unknown Trello user*") ||
		!strings.HasPrefix(first.Comments[1].Body, "*Originally by whoever*") {
		t.Fatalf("comments: blank ones are dropped, authors fall back: %+v", first.Comments)
	}
}

func TestEmptyBoard(t *testing.T) {
	export, err := Parse(strings.NewReader(`{"id": "1", "name": "Nothing yet"}`))
	if err != nil {
		t.Fatal(err)
	}
	plan := BuildPlan(export, nil, importerID)

	if plan.Summary() != (Summary{}) || plan.Background != defaultBackground || len(plan.Warnings) != 0 {
		t.Fatalf("empty board: %+v, %+v", plan.Summary(), plan.Warnings)
	}
}

func TestParseRejectsWhatIsNotABoardExport(t *testing.T) {
	for name, input := range map[string]string{
		"not json":        "hello",
		"array":           `[{"name": "x"}]`,
		"no name":         `{"id": "1", "lists": []}`,
		"unnamed card":    `{"name": "x", "cards": [{"id": "c1", "name": " "}]}`,
		"unnamed list":    `{"name": "x", "lists": [{"id": "l1"}]}`,
		"bad due date":    `{"name": "x", "cards": [{"id": "c1", "name": "a", "due": "tomorrow"}]}`,
		"bad action date": `{"name": "x", "actions": [{"type": "commentCard", "date": "yesterday"}]}`,
	} {
		if _, err := Parse(strings.NewReader(input)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestParseRejectsTooLargeExports(t *testing.T) {
	huge := `{"name": "x", "desc": "` + strings.Repeat("a", MaxExportBytes) + `"}`
	if _, err := Parse(strings.NewReader(huge)); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("err %v", err)
	}
}

func TestBackgroundPhotoURLPrefersTheSmallestImageThatIsWideEnough(t *testing.T) {
	scaled := func(widths ...int) *Export {
		export := &Export{}
		export.Prefs.BackgroundImage = "unscaled"
		for _, width := range widths {
			export.Prefs.BackgroundImageScaled = append(export.Prefs.BackgroundImageScaled, ScaledImage{width, strconv.Itoa(width)})
		}
		return export
	}
	for _, tc := range []struct {
		export *Export
		want   string
	}{
		{scaled(2560, 400, 1920, 3840), "1920"},
		{scaled(2560, 3840), "2560"},
		{scaled(400, 1280, 800), "1280"}, // none wide enough: the largest
		{scaled(), "unscaled"},
		{&Export{}, ""},
	} {
		if got := tc.export.BackgroundPhotoURL(); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.export.Prefs.BackgroundImageScaled, got, tc.want)
		}
	}
}
