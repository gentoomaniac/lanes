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
	t.Parallel()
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
	t.Parallel()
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

// Transferring a team's board takes team locks before the board lock, like deleteTeam and the
// team membership changes do. Taking the board first deadlocked with them (a 503 "busy").
func TestTransferringATeamBoardRacingTeamChangesDoesNotDeadlock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	isExpected := func(status int) bool {
		return status == http.StatusOK || status == http.StatusNoContent || status == http.StatusNotFound ||
			status == http.StatusForbidden || status == http.StatusConflict
	}
	for range 25 {
		owning := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Owning"}))
		target := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Target"}))
		ada.expect(http.StatusCreated, "POST", "/api/teams/"+owning+"/members", obj{"user_id": bob.id, "role": "member"})
		boardID := createBoard(ada, obj{"title": "Contested", "owner_team_id": owning})
		statuses := raceStatuses(
			func() int { return ada.do("POST", "/api/boards/"+boardID+"/transfer", obj{"team_id": target}, nil) },
			func() int { return ada.do("DELETE", "/api/teams/"+owning, nil, nil) },
			func() int { return ada.do("DELETE", "/api/teams/"+owning+"/members/"+bob.id, nil, nil) },
			func() int { return ada.do("DELETE", "/api/teams/"+target, nil, nil) },
		)
		for i, status := range statuses {
			if !isExpected(status) {
				t.Fatalf("request %d racing a transfer: status %d (all: %v)", i, status, statuses)
			}
		}
		for _, team := range []string{owning, target} {
			ada.do("DELETE", "/api/teams/"+team, nil, nil)
		}
	}
}
