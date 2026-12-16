package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestBoardAccessListsOnlyTheBoardsTheUserCanStillOpen(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	kept := createBoard(ada, obj{"title": "Kept"})
	removed := createBoard(ada, obj{"title": "Removed"})
	closed := createBoard(ada, obj{"title": "Closed"})
	for _, boardID := range []string{kept, removed, closed} {
		ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "viewer"})
	}
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+closed, obj{"archived": true})
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+removed+"/members/"+bob.id, nil)
	never := createBoard(ada, obj{"title": "Never shared"})
	unknown := "00000000-0000-4000-8000-000000000000"

	ids := kept + "," + removed + "," + closed + "," + never + "," + unknown + ",not-an-id"
	got := bob.expect(http.StatusOK, "GET", "/api/me/board-access?boards="+ids, nil)

	var boards []string
	for _, id := range listOf(t, got, "boards") {
		boards = append(boards, id.(string))
	}
	slices.Sort(boards)
	want := []string{kept, closed}
	slices.Sort(want)
	if !slices.Equal(boards, want) {
		t.Fatalf("boards = %v, want %v", boards, want)
	}
}

func TestBoardAccessRefusesMoreThanTwoHundredBoards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	ids := make([]string, 201)
	for i := range ids {
		ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}

	ada.expectStatus(http.StatusBadRequest, "GET", "/api/me/board-access?boards="+strings.Join(ids, ","), nil)
	ada.expectStatus(http.StatusOK, "GET", "/api/me/board-access?boards="+strings.Join(ids[:200], ","), nil)
}

func TestBoardAccessNeedsALoginAndAnEmptyAskGivesAnEmptyList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	got := ada.expect(http.StatusOK, "GET", "/api/me/board-access", nil)
	if boards, ok := got["boards"].([]any); !ok || len(boards) != 0 {
		t.Fatalf("boards = %v, want an empty list", got["boards"])
	}
	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/me/board-access", nil)
}
