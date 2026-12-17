package api_test

import (
	"net/http"
	"regexp"
	"slices"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// slugOf is the slug of a board, from the answer of a create, a patch or the board's view.
func slugOf(t testing.TB, board obj) string { return strOf(t, board, "slug") }

func TestBoardsGetTheSuggestedSlugAndATakenOneGetsADigit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	titles := []string{"Lanes Tasks", "Lemon Tea", "Planning", "x", "日本語"}
	want := []string{"LT", "LT1", "PL", "X1", "B1"}
	for i, title := range titles {
		created := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": title})
		if slugOf(t, created) != want[i] {
			t.Errorf("slug of %q: %q, want %q", title, slugOf(t, created), want[i])
		}
	}
}

func TestBoardCreatesSpendTheSlugBudgetAndOverItTheSlugIsRandom(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withLimits(limitsOf(func(l *api.Limits) { l.SlugRenamesPerUserPerHour = 2 })))
	ada := e.register("ada")

	first := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Alpha Beta"})
	second := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Alpha Beta"})
	over := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Alpha Beta"})
	if slugOf(t, first) != "AB" || slugOf(t, second) != "AB1" {
		t.Fatalf("within the budget the slug is the suggestion: %v %v", first["slug"], second["slug"])
	}
	if !regexp.MustCompile(`^[A-Z]{5}$`).MatchString(slugOf(t, over)) {
		t.Fatalf("over the budget the board is made with a random slug: %v", over["slug"])
	}
	// A rename draws on the same budget.
	ada.expect(http.StatusTooManyRequests, "PATCH", "/api/boards/"+id(first), obj{"slug": "NEWONE"})
}

func TestTrelloImportsSpendTheSlugBudgetToo(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withLimits(limitsOf(func(l *api.Limits) { l.SlugRenamesPerUserPerHour = 1 })))
	ada := e.register("ada")

	_, within, _ := ada.importTrelloFile(trelloFixture(t, "board.json"), nil)
	_, over, _ := ada.importTrelloFile(trelloFixture(t, "board.json"), nil)
	if within["slug"] != "WR" {
		t.Fatalf("within the budget the slug is the suggestion: %v", within["slug"])
	}
	if !regexp.MustCompile(`^[A-Z]{5}$`).MatchString(slugOf(t, over)) {
		t.Fatalf("over the budget the imported board gets a random slug: %v", over["slug"])
	}
}

func TestConcurrentBoardCreatesPickDifferentSlugs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	const creators = 8
	var wg sync.WaitGroup
	slugs := make(chan string, creators)
	for range creators {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var board obj
			if status := ada.do("POST", "/api/boards", obj{"title": "Alpha Beta"}, &board); status == http.StatusCreated {
				slugs <- slugOf(t, board)
			}
		}()
	}
	wg.Wait()
	close(slugs)
	var got []string
	for slug := range slugs {
		got = append(got, slug)
	}
	slices.Sort(got)
	if len(got) != creators || len(slices.Compact(slices.Clone(got))) != creators || got[0] != "AB" {
		t.Fatalf("slugs of %d boards made at once: %v", creators, got)
	}
}

func TestOnlyTheOwnerRenamesTheSlugAndTheOldOneStaysAnAlias(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	other := createBoard(f.owner, obj{"title": "Other board"})
	otherSlug := slugOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+other, nil)["board"].(obj))
	oldSlug := slugOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["board"].(obj))

	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "BOB"})
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "1ab"})
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "A"})
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "toolongslug1"})
	f.owner.expect(http.StatusConflict, "PATCH", "/api/boards/"+f.boardID, obj{"slug": otherSlug})
	f.owner.expect(http.StatusConflict, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "  " + otherSlug + " "})

	renamed := f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "wrk2"})
	if slugOf(t, renamed) != "WRK2" {
		t.Fatalf("stored upper case: %v", renamed)
	}
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if aliases := listOf(t, view, "slug_aliases"); len(aliases) != 1 || aliases[0] != oldSlug {
		t.Fatalf("the old slug is an alias: %v", aliases)
	}
	if aliases := listOf(t, bob.expect(http.StatusOK, "GET", f.boardViewPath, nil), "slug_aliases"); len(aliases) != 0 {
		t.Fatalf("only the owner sees the aliases: %v", aliases)
	}
	// The card's reference follows the rename.
	card := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+f.addCard(f.todo, "first"), nil)
	if card["ref"] != "WRK2-1" {
		t.Fatalf("reference after the rename: %v", card["ref"])
	}
	// An alias of another board is taken.
	f.owner.expect(http.StatusConflict, "PATCH", "/api/boards/"+other, obj{"slug": oldSlug})

	// Back to the alias: the two swap.
	swapped := f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"slug": oldSlug})
	view = f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if slugOf(t, swapped) != oldSlug || len(listOf(t, view, "slug_aliases")) != 1 || listOf(t, view, "slug_aliases")[0] != "WRK2" {
		t.Fatalf("swap with an alias: %v %v", swapped["slug"], view["slug_aliases"])
	}
}

func TestABoardKeepsAtMostTenAliasesUntilOneIsDropped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")

	names := []string{"AA", "AB", "AC", "AD", "AE", "AF", "AG", "AH", "AI", "AJ", "AK"}
	for _, name := range names[:10] {
		f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"slug": name})
	}
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "AK"})

	f.owner.expectStatus(http.StatusNotFound, "DELETE", "/api/boards/"+f.boardID+"/slugs/AJ", nil)
	bob.expectStatus(http.StatusNotFound, "DELETE", "/api/boards/"+f.boardID+"/slugs/AA", nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/slugs/aa", nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"slug": "AK"})
	// A dropped alias is free again.
	bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Zed"})
	bobBoard := createBoard(bob, obj{"title": "Other"})
	bob.expect(http.StatusOK, "PATCH", "/api/boards/"+bobBoard, obj{"slug": "AA"})
}

func TestConcurrentRenamesToTheSameSlugLetOneWin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	boards := []string{createBoard(ada, obj{"title": "One"}), createBoard(ada, obj{"title": "Two"}), createBoard(ada, obj{"title": "Three"})}

	var wg sync.WaitGroup
	statuses := make(chan int, len(boards))
	for _, boardID := range boards {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- ada.do("PATCH", "/api/boards/"+boardID, obj{"slug": "RACE"}, nil)
		}()
	}
	wg.Wait()
	close(statuses)
	var ok, conflicts int
	for status := range statuses {
		switch status {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			conflicts++
		}
	}
	if ok != 1 || conflicts != len(boards)-1 {
		t.Fatalf("%d renames won and %d conflicted", ok, conflicts)
	}
}

func TestSlugsOfDeletedBoardsStayReservedUntilAnAdminReleasesThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")
	bob := e.register("bob")

	// A deleted board, a deleted team's board and a deleted account's board.
	byBoardDelete := createBoard(bob, obj{"title": "Alpha"})
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+byBoardDelete, nil)
	team := id(bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	teamBoard := createBoard(bob, obj{"title": "Bravo", "owner_team_id": team})
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team, nil)
	carol := e.register("carol")
	carolsBoard := createBoard(carol, obj{"title": "Charlie"})
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, carol.id); err != nil {
		t.Fatal(err)
	}
	_ = teamBoard
	_ = carolsBoard
	if reserved := e.count(`SELECT count(*) FROM board_slugs WHERE board_id IS NULL`); reserved != 3 {
		t.Fatalf("reserved slugs: %d, want 3", reserved)
	}

	again := bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Alpha"})
	if slugOf(t, again) != "AL1" {
		t.Fatalf("a deleted board's slug is not given out again: %v", again["slug"])
	}
	bob.expect(http.StatusConflict, "PATCH", "/api/boards/"+id(again), obj{"slug": "al"})

	bob.expectStatus(http.StatusForbidden, "DELETE", "/api/admin/board-slugs/AL", nil)
	if listed := admin.expectList(http.StatusOK, "GET", "/api/admin/board-slugs", nil); len(listed) != 3 {
		t.Fatalf("the admin sees the reserved slugs: %v", listed)
	}
	admin.expectStatus(http.StatusNotFound, "DELETE", "/api/admin/board-slugs/AL1", nil)
	admin.expectStatus(http.StatusNoContent, "DELETE", "/api/admin/board-slugs/al", nil)
	bob.expect(http.StatusOK, "PATCH", "/api/boards/"+id(again), obj{"slug": "AL"})
}
