package api_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
)

func photosPath(boardID string) string { return "/api/boards/" + boardID + "/background-photos" }

func photoIDOf(t testing.TB, board obj) string {
	return strings.TrimPrefix(strOf(t, board, "background"), "image:")
}

func TestBoardBackgroundPhotoLibrary(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	uploadPath := "/api/boards/" + f.boardID + "/background-image"
	picture := pngBytes(t)

	if status, _ := f.cleo.upload(uploadPath, "bg.png", picture); status != http.StatusForbidden {
		t.Errorf("viewer uploads a board photo: %d, want 403", status)
	}
	if status, _ := f.owner.upload(uploadPath, "bg.txt", []byte("not an image")); status != http.StatusBadRequest {
		t.Errorf("non-image board photo: %d, want 400", status)
	}
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+f.boardID, obj{"background": "image:" + f.cardID})

	// Any editor uploads into the library of the board's owner.
	status, first := f.owner.upload(uploadPath, "one.png", picture)
	if status != http.StatusCreated || !strings.HasPrefix(strOf(t, first, "background"), "image:") {
		t.Fatalf("board photo: %d %v", status, first)
	}
	firstID := photoIDOf(t, first)
	second := f.bob.uploadOK(uploadPath, "two.png", picture)
	secondID := photoIDOf(t, second)
	if secondID == firstID || storedFiles(f.e) != 2 {
		t.Errorf("two uploads left %d files, want both kept", storedFiles(f.e))
	}

	// Who sees the photo: readers of the board that uses it, not strangers or visitors.
	for name, tc := range map[string]struct {
		who  *client
		want int
	}{"owner": {f.owner, 200}, "editor": {f.bob, 200}, "viewer": {f.cleo, 200}, "stranger": {f.eve, 404}, "logged out": {f.e.newClient(), 401}} {
		if resp, _ := tc.who.fetch("/api/background-photos/" + secondID); resp.StatusCode != tc.want {
			t.Errorf("%s fetches the photo: %d, want %d", name, resp.StatusCode, tc.want)
		}
	}

	// The editors choose from the library, newest first; a viewer does not.
	listed := f.bob.expectList(http.StatusOK, "GET", photosPath(f.boardID), nil)
	if len(listed) != 2 || id(listed[0]) != secondID || id(listed[1]) != firstID || listed[0]["in_use_by"] != 1.0 || listed[1]["in_use_by"] != 0.0 {
		t.Fatalf("listed photos: %v", listed)
	}
	f.cleo.expectStatus(http.StatusForbidden, "GET", photosPath(f.boardID), nil)
	chosen := f.bob.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"background": "image:" + strings.ToUpper(firstID)})
	if chosen["background"] != "image:"+firstID {
		t.Errorf("a photo chosen by its upper-case id is stored as %v", chosen["background"])
	}
	f.cleo.expectStatus(http.StatusForbidden, "PATCH", "/api/boards/"+f.boardID, obj{"background": "image:" + secondID})
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+f.boardID, obj{"background": "image:00000000-0000-4000-8000-000000000000"})

	// Deleting is for the managers of the library, here the owning account; nothing in use goes.
	photoURL := func(photoID string) string { return "/api/background-photos/" + photoID }
	f.bob.expectStatus(http.StatusForbidden, "DELETE", photoURL(secondID), nil)
	f.eve.expectStatus(http.StatusNotFound, "DELETE", photoURL(secondID), nil)
	f.owner.expectStatus(http.StatusConflict, "DELETE", photoURL(firstID), nil)
	f.owner.expectStatus(http.StatusConflict, "DELETE", photoURL(strings.ToUpper(firstID)), nil) // the spelling of the id does not matter
	f.owner.expectStatus(http.StatusNoContent, "DELETE", photoURL(secondID), nil)
	f.owner.expectStatus(http.StatusNotFound, "DELETE", photoURL(secondID), nil)
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("deleting a photo left %d files", got)
	}

	// A colour keeps the photo for later.
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"background": "color:#5c5878"})
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("switching to a colour left %d files, want the photo kept", got)
	}
	f.owner.expectStatus(http.StatusNoContent, "DELETE", photoURL(firstID), nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files left after the last photo was deleted", got)
	}
}

func TestBoardsOfOneOwnerShareThePhotoLibrary(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	picture := pngBytes(t)
	first := createBoard(ada, obj{"title": "First"})
	second := createBoard(ada, obj{"title": "Second"})
	other := createBoard(bob, obj{"title": "Bob's"})

	photoID := photoIDOf(t, ada.uploadBackgroundPhoto(first, picture))
	listed := ada.expectList(http.StatusOK, "GET", photosPath(second), nil)
	if len(listed) != 1 || id(listed[0]) != photoID {
		t.Fatalf("the second board lists %v", listed)
	}
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+second, obj{"background": "image:" + photoID})
	if len(bob.expectList(http.StatusOK, "GET", photosPath(other), nil)) != 0 {
		t.Error("another owner sees the library")
	}
	bob.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+other, obj{"background": "image:" + photoID})

	// Both boards use it, and the refusal says how many.
	var body obj
	if status := ada.do("DELETE", "/api/background-photos/"+photoID, nil, &body); status != http.StatusConflict {
		t.Fatalf("deleting a photo of two boards: %d", status)
	}
	if !strings.Contains(strOf(t, body, "error"), "2 boards") {
		t.Errorf("the refusal should name the boards using the photo: %v", body)
	}
}

func TestTeamPhotosAreManagedByTeamAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, dee, bob, eve := e.register("ada"), e.register("dee"), e.register("bob"), e.register("eve")
	picture := pngBytes(t)
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": dee.id, "role": "admin"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	boardID := createBoard(ada, obj{"title": "Team board", "owner_team_id": teamID})
	uploadPath := "/api/boards/" + boardID + "/background-image"

	// A team member edits the board and uploads into the team's library.
	used := photoIDOf(t, bob.uploadOK(uploadPath, "used.png", picture))
	unused := photoIDOf(t, bob.uploadOK(uploadPath, "unused.png", picture))
	bob.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"background": "image:" + used})

	photoURL := func(photoID string) string { return "/api/background-photos/" + photoID }
	bob.expectStatus(http.StatusForbidden, "DELETE", photoURL(unused), nil) // an editor, not an admin
	eve.expectStatus(http.StatusNotFound, "DELETE", photoURL(unused), nil)
	dee.expectStatus(http.StatusConflict, "DELETE", photoURL(used), nil)
	dee.expectStatus(http.StatusNoContent, "DELETE", photoURL(unused), nil)
	if listed := bob.expectList(http.StatusOK, "GET", photosPath(boardID), nil); len(listed) != 1 || listed[0]["can_delete"] != false {
		t.Errorf("an editor who is not an admin is offered the photo for deletion: %v", listed)
	}
	if listed := dee.expectList(http.StatusOK, "GET", photosPath(boardID), nil); len(listed) != 1 || listed[0]["can_delete"] != false {
		t.Errorf("the photo in use can be deleted: %v", listed)
	}
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"background": "color:#5c5878"})
	if listed := dee.expectList(http.StatusOK, "GET", photosPath(boardID), nil); len(listed) != 1 || listed[0]["can_delete"] != true {
		t.Errorf("an admin should be offered the unused photo: %v", listed)
	}

	// Deleting the team deletes its library with the files.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+teamID, nil)
	if got := storedFiles(e); got != 0 {
		t.Errorf("deleting the team left %d files", got)
	}
}

func TestTransferredBoardKeepsItsPhoto(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	picture := pngBytes(t)
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	boardID := createBoard(ada, obj{"title": "Moving"})
	original := photoIDOf(t, ada.uploadBackgroundPhoto(boardID, picture))

	board := ada.expect(http.StatusOK, "POST", "/api/boards/"+boardID+"/transfer", obj{"team_id": teamID})
	copied := photoIDOf(t, board)
	if copied == original {
		t.Fatal("the board still uses the photo of its previous owner")
	}

	// The new owner's people see it; the library moved with the board's photo, not the others.
	if resp, _ := bob.fetch("/api/background-photos/" + copied); resp.StatusCode != http.StatusOK {
		t.Errorf("a team member fetches the transferred photo: %d", resp.StatusCode)
	}
	if listed := bob.expectList(http.StatusOK, "GET", photosPath(boardID), nil); len(listed) != 1 || id(listed[0]) != copied {
		t.Errorf("the team's library: %v", listed)
	}
	// The previous owner keeps the photo in their library, and the file lives while a copy uses it.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/background-photos/"+original, nil)
	if got := storedFiles(e); got != 1 {
		t.Errorf("%d files after the previous owner deleted their photo, want the shared file kept", got)
	}
	if resp, _ := bob.fetch("/api/background-photos/" + copied); resp.StatusCode != http.StatusOK {
		t.Errorf("the transferred photo after the previous owner deleted theirs: %d", resp.StatusCode)
	}
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"background": "color:#5c5878"})
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/background-photos/"+copied, nil)
	if got := storedFiles(e); got != 0 {
		t.Errorf("%d files left after the last row was deleted", got)
	}
}

func TestTransfersReuseTheCopyAndStayWithinTheLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	picture := pngBytes(t)
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	transfer := func(boardID string) obj {
		return ada.expect(http.StatusOK, "POST", "/api/boards/"+boardID+"/transfer", obj{"team_id": teamID})
	}

	// Two boards that use one photo of Ada's share one copy in the team's library.
	first := createBoard(ada, obj{"title": "First"})
	second := createBoard(ada, obj{"title": "Second"})
	photoID := photoIDOf(t, ada.uploadBackgroundPhoto(first, picture))
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+second, obj{"background": "image:" + photoID})
	copyOfFirst, copyOfSecond := photoIDOf(t, transfer(first)), photoIDOf(t, transfer(second))
	if copyOfFirst != copyOfSecond || copyOfFirst == photoID {
		t.Errorf("the boards use %s and %s, want one shared copy in the team library", copyOfFirst, copyOfSecond)
	}
	if listed := ada.expectList(http.StatusOK, "GET", photosPath(first), nil); len(listed) != 1 {
		t.Errorf("the team's library has %d photos, want 1", len(listed))
	}

	// A full library takes no copy: the transfer succeeds and the board gets the default background.
	for range 49 {
		ada.uploadBackgroundPhoto(first, picture)
	}
	third := createBoard(ada, obj{"title": "Third"})
	ada.uploadBackgroundPhoto(third, picture)
	moved := transfer(third)
	if moved["background"] != "color:#5c5878" {
		t.Errorf("a board moved into a full library has the background %v, want the default", moved["background"])
	}
	if listed := ada.expectList(http.StatusOK, "GET", photosPath(first), nil); len(listed) != 50 {
		t.Errorf("the team's library has %d photos, want the limit of 50", len(listed))
	}
}

// The spelling of the team id in a transfer must not matter to the library limit.
func TestConcurrentTransfersWithMixedCaseIdsStayWithinTheLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	picture := pngBytes(t)
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	teamBoard := createBoard(ada, obj{"title": "Team", "owner_team_id": teamID})
	for range 49 {
		ada.uploadBackgroundPhoto(teamBoard, picture)
	}
	boards := []string{createBoard(ada, obj{"title": "A"}), createBoard(ada, obj{"title": "B"})}
	for _, boardID := range boards {
		ada.uploadBackgroundPhoto(boardID, picture)
	}

	var wg sync.WaitGroup
	for i, boardID := range boards {
		spelled := []string{strings.ToLower(teamID), strings.ToUpper(teamID)}[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			ada.do("POST", "/api/boards/"+boardID+"/transfer", obj{"team_id": spelled}, nil)
		}()
	}
	wg.Wait()
	if listed := ada.expectList(http.StatusOK, "GET", photosPath(teamBoard), nil); len(listed) != 50 {
		t.Errorf("the team's library has %d photos, want the limit of 50", len(listed))
	}
}

// A delete that races the reuse of a copy by a transfer either wins (the board gets a copy of its
// own) or is refused; the board never points at a deleted photo.
func TestTransferReuseRacingADeleteNeverLeavesADanglingBackground(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	picture := pngBytes(t)
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))

	for round := range 12 {
		first := createBoard(ada, obj{"title": "First"})
		second := createBoard(ada, obj{"title": "Second"})
		photoID := photoIDOf(t, ada.uploadBackgroundPhoto(first, picture))
		ada.expect(http.StatusOK, "PATCH", "/api/boards/"+second, obj{"background": "image:" + photoID})
		moved := ada.expect(http.StatusOK, "POST", "/api/boards/"+first+"/transfer", obj{"team_id": teamID})
		sharedCopy := photoIDOf(t, moved)
		ada.expect(http.StatusOK, "PATCH", "/api/boards/"+first, obj{"background": "color:#5c5878"}) // the copy is unused now

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			ada.do("DELETE", "/api/background-photos/"+sharedCopy, nil, nil)
		}()
		go func() {
			defer wg.Done()
			ada.do("POST", "/api/boards/"+second+"/transfer", obj{"team_id": teamID}, nil)
		}()
		wg.Wait()

		background := strOf(t, objOf(t, ada.expect(http.StatusOK, "GET", "/api/boards/"+second, nil), "board"), "background")
		if !strings.HasPrefix(background, "image:") {
			continue // a colour cannot dangle
		}
		if resp, _ := ada.fetch("/api/background-photos/" + strings.TrimPrefix(background, "image:")); resp.StatusCode != http.StatusOK {
			t.Fatalf("round %d: the board uses %s, which answers %d", round, background, resp.StatusCode)
		}
	}
}

func TestPhotoLibraryHasALimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	picture := pngBytes(t)
	boardID := createBoard(ada, obj{"title": "Many"})
	for range 50 {
		ada.uploadOK("/api/boards/"+boardID+"/background-image", "p.png", picture)
	}
	if status, _ := ada.upload("/api/boards/"+boardID+"/background-image", "p.png", picture); status != http.StatusConflict {
		t.Errorf("the 51st photo: %d, want 409", status)
	}
	if got := storedFiles(e); got != 50 {
		t.Errorf("%d files stored, want 50 (the refused upload leaves none)", got)
	}
}

// uploadBackgroundPhoto uploads a photo to the board and returns the board.
func (c *client) uploadBackgroundPhoto(boardID string, picture []byte) obj {
	c.t.Helper()
	return c.uploadOK("/api/boards/"+boardID+"/background-image", "bg.png", picture)
}
