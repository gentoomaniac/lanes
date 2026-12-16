package api_test

import (
	"bytes"
	"net/http"
	"net/url"
	"testing"
)

func myFiles(c *client, query string) obj {
	c.t.Helper()
	return c.expect(http.StatusOK, "GET", "/api/me/files"+query, nil)
}

func fileNamed(t *testing.T, page obj, filename string) obj {
	t.Helper()
	for _, item := range objsOf(t, page, "items") {
		if item["filename"] == filename {
			return item
		}
	}
	t.Fatalf("no file %q in %v", filename, page["items"])
	return nil
}

func TestMyFilesListsOnlyTheCallersOwnUploadsOfEveryKind(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID

	f.bob.uploadOK(cardPath+"/attachments", "card.txt", bytes.Repeat([]byte("a"), 3000))
	f.bob.uploadOK(cardPath+"/attachments?draft=true", "draft.txt", bytes.Repeat([]byte("a"), 2000))
	commentFile := f.bob.uploadOK(cardPath+"/attachments?draft=true", "comment.txt", bytes.Repeat([]byte("a"), 1000))
	f.commentWith(f.bob, f.cardID, id(commentFile))
	f.bob.uploadBackgroundPhoto(f.boardID, pngBytes(t))
	f.owner.uploadOK(cardPath+"/attachments", "owners.txt", bytes.Repeat([]byte("a"), 9000))

	page := myFiles(f.bob, "")
	items := objsOf(t, page, "items")
	if len(items) != 4 {
		t.Fatalf("bob lists %d files, want his 4 uploads: %v", len(items), items)
	}
	if page["storage_used_bytes"] != float64(3000+2000+1000+len(pngBytes(t))) || page["storage_limit_mb"] != float64(0) {
		t.Errorf("totals %v / %v", page["storage_used_bytes"], page["storage_limit_mb"])
	}
	if used, _ := storageOf(f.bob); used != page["storage_used_bytes"] {
		t.Errorf("the list total %v differs from /api/me %v", page["storage_used_bytes"], used)
	}
	for kind, name := range map[string]string{"card": "card.txt", "draft": "draft.txt", "comment": "comment.txt", "board_photo": "bg.png"} {
		if item := fileNamed(t, page, name); item["kind"] != kind {
			t.Errorf("%s is kind %v, want %s", name, item["kind"], kind)
		}
	}
	// Largest first by default.
	if items[0]["filename"] != "card.txt" || items[1]["filename"] != "draft.txt" {
		t.Errorf("order by size: %v, %v", items[0]["filename"], items[1]["filename"])
	}

	card := fileNamed(t, page, "card.txt")
	if card["board_title"] != "Work" || card["card_title"] != "Card" || card["board_id"] != f.boardID || card["card_id"] != f.cardID || card["is_readable"] != true || card["can_delete"] != true {
		t.Errorf("card file: %v", card)
	}
	// A photo of the owner's library: bob edits the board but does not manage the library.
	if photo := fileNamed(t, page, "bg.png"); photo["can_delete"] != false || photo["is_readable"] != true {
		t.Errorf("photo of another's library: %v", photo)
	}
	if got := len(objsOf(t, myFiles(f.cleo, ""), "items")); got != 0 {
		t.Errorf("an observer who uploaded nothing lists %d files", got)
	}
	f.e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/me/files", nil)
}

func TestMyFilesChatFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.bob.sayWithFiles(f.teamChannel, "look", f.bob.uploadChatFile(f.teamChannel))
	f.bob.uploadChatFile(f.teamChannel)

	items := objsOf(t, myFiles(f.bob, ""), "items")
	if len(items) != 2 {
		t.Fatalf("%d files, want 2", len(items))
	}
	kinds := map[any]int{}
	for _, item := range items {
		kinds[item["kind"]]++
		if item["channel_id"] != f.teamChannel || item["channel_name"] != "Crew" || item["can_delete"] != true {
			t.Errorf("chat file: %v", item)
		}
	}
	if kinds["chat"] != 1 || kinds["draft"] != 1 {
		t.Errorf("kinds %v, want one chat file and one draft", kinds)
	}
	if got := len(objsOf(t, myFiles(f.ada, ""), "items")); got != 0 {
		t.Errorf("a teammate sees %d of bob's files", got)
	}
}

// A place the user can no longer read is not named: neither its ids nor its titles, in any field.
func TestMyFilesDoNotNameWhatTheUserCannotRead(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "card.txt", []byte("hello"))
	f.bob.uploadBackgroundPhoto(f.boardID, pngBytes(t))
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.bob.id, nil)

	page := myFiles(f.bob, "")
	card := fileNamed(t, page, "card.txt")
	if card["is_readable"] != false || card["can_delete"] != true {
		t.Errorf("unreadable card file: %v", card)
	}
	for _, field := range []string{"board_id", "board_title", "card_id", "card_title", "channel_id", "channel_name", "team_id", "team_name"} {
		if card[field] != nil {
			t.Errorf("unreadable card file names %s = %v", field, card[field])
		}
	}
	_, body := f.bob.fetch("/api/me/files")
	for _, secret := range []string{"Work", "Card", f.boardID, f.cardID} {
		if bytes.Contains(body, []byte(secret)) {
			t.Errorf("the list still contains %q", secret)
		}
	}
	if photo := fileNamed(t, page, "bg.png"); photo["is_readable"] != false {
		t.Errorf("photo of a library bob left: %v", photo)
	}
}

func TestMyFilesPageBySizeAndByDate(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	for _, name := range []string{"a", "bb", "ccc", "dddd", "eeeee"} {
		f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", name+".txt", bytes.Repeat([]byte("a"), len(name)*100))
	}
	// They were uploaded in order of size, so both orders are the same.
	want := []string{"eeeee.txt", "dddd.txt", "ccc.txt", "bb.txt", "a.txt"}
	for _, sort := range []string{"size", "date"} {
		var got []string
		query := "?limit=2&sort=" + sort
		for {
			page := myFiles(f.bob, query)
			for _, item := range objsOf(t, page, "items") {
				got = append(got, item["filename"].(string))
			}
			next, _ := page["next_cursor"].(string)
			if next == "" {
				break
			}
			query = "?limit=2&sort=" + sort + "&cursor=" + url.QueryEscape(next)
		}
		if len(got) != len(want) {
			t.Fatalf("sort %s paged %v, want %v", sort, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("sort %s paged %v, want %v", sort, got, want)
				break
			}
		}
	}
	f.bob.expectStatus(http.StatusBadRequest, "GET", "/api/me/files?sort=name", nil)
	f.bob.expectStatus(http.StatusBadRequest, "GET", "/api/me/files?cursor=nonsense", nil)
	f.bob.expectStatus(http.StatusBadRequest, "GET", "/api/me/files?limit=101", nil)
}

// The team of a photo library is named only while the user is in that team.
func TestMyFilesNameTheTeamOfAPhotoLibraryOnlyWhileInIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.bob.uploadBackgroundPhoto(f.teamBoard, pngBytes(t))
	if photo := fileNamed(t, myFiles(f.bob, ""), "bg.png"); photo["team_name"] != "Crew" || photo["team_id"] != f.teamID {
		t.Fatalf("photo of the team's library: %v", photo)
	}
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID+"/members/"+f.bob.id, nil)
	photo := fileNamed(t, myFiles(f.bob, ""), "bg.png")
	if photo["is_readable"] != false || photo["team_id"] != nil || photo["team_name"] != nil || photo["can_delete"] != true {
		t.Errorf("photo of a team bob left: %v", photo)
	}
}
