package api_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
)

// raceStatuses runs the requests at the same time and returns their statuses in order.
func raceStatuses(requests ...func() int) []int {
	statuses := make([]int, len(requests))
	var wg sync.WaitGroup
	for i, request := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = request()
		}()
	}
	wg.Wait()
	return statuses
}

// Creators race a list that is archived and deleted while they run. Before createCard took the
// board lock first, its insert and deleteList locked list and board in opposite orders and
// deadlocked (a 500).
func TestCreatingCardsRacingListDeletionDoesNotDeadlock(t *testing.T) {
	e := newEnv(t)
	f := newBoardFixture(e)
	const creators = 8
	for range 25 {
		list := id(f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/lists", obj{"title": "Doomed"}))
		requests := []func() int{func() int {
			if status := f.owner.do("PATCH", "/api/lists/"+list, obj{"archived": true}, nil); status != http.StatusOK {
				return status
			}
			return f.owner.do("DELETE", "/api/lists/"+list, nil, nil)
		}}
		for range creators {
			requests = append(requests, func() int {
				return f.owner.do("POST", "/api/lists/"+list+"/cards", obj{"title": "late"}, nil)
			})
		}
		statuses := raceStatuses(requests...)
		if statuses[0] != http.StatusNoContent {
			t.Fatalf("archiving and deleting the list: status %d", statuses[0])
		}
		for _, status := range statuses[1:] {
			if status != http.StatusCreated && status != http.StatusBadRequest && status != http.StatusNotFound {
				t.Fatalf("creating a card while the list is deleted: status %d", status)
			}
		}
	}
}

func TestDeletingTeamRacingBoardCreationLeavesNoBoards(t *testing.T) {
	e := newEnv(t)
	owner := e.register("owner")
	for range 25 {
		teamID := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Doomed"}))
		statuses := raceStatuses(
			func() int { return owner.do("DELETE", "/api/teams/"+teamID, nil, nil) },
			func() int { return owner.do("POST", "/api/boards", obj{"title": "late", "owner_team_id": teamID}, nil) },
		)
		if statuses[0] != http.StatusNoContent {
			t.Fatalf("deleting the team: status %d", statuses[0])
		}
		if statuses[1] != http.StatusCreated && statuses[1] != http.StatusNotFound {
			t.Fatalf("creating a board in the deleted team: status %d", statuses[1])
		}
		owner.expect(http.StatusNotFound, "GET", "/api/teams/"+teamID, nil)
		var left int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM boards WHERE owner_team_id = $1`, teamID).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != 0 {
			t.Fatalf("%d boards of the deleted team are left", left)
		}
	}
}
