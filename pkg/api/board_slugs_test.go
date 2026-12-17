package api_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"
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

func TestSlugsOfDeletedBoardsStayReserved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.register("bob")

	// A deleted board, a deleted team's board and a deleted account's board.
	byBoardDelete := createBoard(bob, obj{"title": "Alpha"})
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+byBoardDelete, nil)
	team := id(bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	createBoard(bob, obj{"title": "Bravo", "owner_team_id": team})
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team, nil)
	carol := e.register("carol")
	createBoard(carol, obj{"title": "Charlie"})
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, carol.id); err != nil {
		t.Fatal(err)
	}
	if reserved := e.count(`SELECT count(*) FROM board_slugs WHERE board_id IS NULL`); reserved != 3 {
		t.Fatalf("reserved slugs: %d, want 3", reserved)
	}

	again := bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Alpha"})
	if slugOf(t, again) != "AL1" {
		t.Fatalf("a deleted board's slug is not given out again: %v", again["slug"])
	}
}
