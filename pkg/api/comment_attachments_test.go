package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// draftOK uploads a draft for the card's next comment.
func (f attachmentFixture) draftOK(who *client, cardID string) string {
	f.e.t.Helper()
	return id(who.uploadOK("/api/cards/"+cardID+"/attachments?draft=true", "shot.png", pngBytes(f.e.t)))
}

func (f attachmentFixture) commentWith(who *client, cardID string, draftIDs ...string) obj {
	f.e.t.Helper()
	return who.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "see ![shot](x)", "attachment_ids": draftIDs})
}

func TestCommentAttachmentsBelongToTheirCommentOnly(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID

	cardFile := f.owner.uploadOK(cardPath+"/attachments", "card.png", pngBytes(t))
	draft := f.draftOK(f.bob, f.cardID)

	card := f.owner.expect(http.StatusOK, "GET", cardPath, nil)
	if got := len(card["attachments"].([]any)); got != 1 || card["attachment_count"] != float64(1) {
		t.Fatalf("a draft shows on the card: %d attachments, count %v", got, card["attachment_count"])
	}
	added := 0
	for _, item := range f.owner.expect(http.StatusOK, "GET", cardPath+"/activity", nil)["items"].([]any) {
		if item.(obj)["kind"] == "attachment_added" {
			added++
		}
	}
	if added != 1 {
		t.Errorf("%d attachment_added entries, want only the card file's", added)
	}

	comment := f.commentWith(f.bob, f.cardID, draft)
	if _, ok := comment["bot"]; !ok {
		t.Errorf("created comment lacks the bot field next to its files: %v", comment)
	}
	files := comment["attachments"].([]any)
	if len(files) != 1 || files[0].(obj)["id"] != draft || files[0].(obj)["comment_id"] != id(comment) {
		t.Fatalf("created comment lacks its file: %v", comment)
	}

	card = f.owner.expect(http.StatusOK, "GET", cardPath, nil)
	if len(card["attachments"].([]any)) != 1 || card["attachment_count"] != float64(1) {
		t.Errorf("a comment's file shows in the card's attachments: %v", card["attachments"])
	}
	if got := card["comments"].([]any)[0].(obj)["attachments"].([]any); len(got) != 1 {
		t.Errorf("card detail's comment has %d files, want 1", len(got))
	}
	for _, item := range f.owner.expect(http.StatusOK, "GET", cardPath+"/activity", nil)["items"].([]any) {
		if item.(obj)["kind"] == "comment" && len(item.(obj)["attachments"].([]any)) != 1 {
			t.Errorf("the feed's comment has no file: %v", item)
		}
	}
	page := f.owner.expect(http.StatusOK, "GET", cardPath+"/comments", nil)
	if len(page["comments"].([]any)[0].(obj)["attachments"].([]any)) != 1 {
		t.Errorf("listComments lacks the file: %v", page)
	}

	// Comment files are no cover.
	f.owner.expect(http.StatusBadRequest, "PATCH", cardPath, obj{"cover_attachment_id": draft})
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"cover_attachment_id": id(cardFile)})
}

func TestOnlyTheUploaderCanBindTheirDraftOfThatCard(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	otherCard := f.addCard(f.todo, "Other")
	ownersDraft := f.draftOK(f.owner, f.cardID)
	bobsDraft := f.draftOK(f.bob, f.cardID)
	bobsDraftElsewhere := f.draftOK(f.bob, otherCard)
	cardFile := id(f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "card.png", pngBytes(t)))
	commentPath := "/api/cards/" + f.cardID + "/comments"

	// Another board entirely.
	foreignBoard := createBoard(f.eve, obj{"title": "Eve's"})
	foreignList := id(f.eve.expect(http.StatusCreated, "POST", "/api/boards/"+foreignBoard+"/lists", obj{"title": "L"}))
	foreignCard := id(f.eve.expect(http.StatusCreated, "POST", "/api/lists/"+foreignList+"/cards", obj{"title": "C"}))
	eves := f.draftOK(f.eve, foreignCard)

	for name, attachmentID := range map[string]string{
		"someone else's draft":    ownersDraft,
		"a draft of another card": bobsDraftElsewhere,
		"a card attachment":       cardFile,
		"another board's draft":   eves,
		"not an id":               "nope",
		"an unknown id":           "00000000-0000-4000-8000-000000000000",
	} {
		if status := f.bob.do("POST", commentPath, obj{"body": "x", "attachment_ids": []string{bobsDraft, attachmentID}}, nil); status != http.StatusBadRequest {
			t.Errorf("claiming %s: %d, want 400", name, status)
		}
	}
	// The failed requests created no comment and claimed nothing.
	if got := len(f.owner.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)["comments"].([]any)); got != 0 {
		t.Fatalf("%d comments after refused requests", got)
	}
	f.bob.expect(http.StatusBadRequest, "POST", commentPath, obj{"body": "x", "attachment_ids": []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u"}})

	comment := f.commentWith(f.bob, f.cardID, bobsDraft, bobsDraft)
	if got := len(comment["attachments"].([]any)); got != 1 {
		t.Errorf("a repeated id gave %d files", got)
	}
	// A claimed draft cannot be claimed again, by the same author or by an edit of another comment.
	f.bob.expect(http.StatusBadRequest, "POST", commentPath, obj{"body": "again", "attachment_ids": []string{bobsDraft}})
	second := f.commentWith(f.bob, f.cardID)
	f.bob.expect(http.StatusBadRequest, "PATCH", "/api/comments/"+id(second), obj{"body": "again", "attachment_ids": []string{bobsDraft}})
	// Viewers cannot comment, so they cannot upload for a comment either.
	if status, _ := f.cleo.upload("/api/cards/"+f.cardID+"/attachments?draft=true", "a.png", pngBytes(t)); status != http.StatusForbidden {
		t.Errorf("observer draft upload: %d, want 403", status)
	}
	// Someone else cannot edit a comment to take files either.
	f.owner.expect(http.StatusForbidden, "PATCH", "/api/comments/"+id(comment), obj{"body": "x", "attachment_ids": []string{ownersDraft}})
}

func TestEditingACommentClaimsDrafts(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	comment := f.commentWith(f.bob, f.cardID)
	draft := f.draftOK(f.bob, f.cardID)

	edited := f.bob.expect(http.StatusOK, "PATCH", "/api/comments/"+id(comment), obj{"body": "now with ![a](b)", "attachment_ids": []string{draft}})
	if got := edited["attachments"].([]any); len(got) != 1 || got[0].(obj)["id"] != draft {
		t.Errorf("edited comment: %v", edited)
	}
}

func TestDraftsAreVisibleOnlyToTheirUploader(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	draft := f.draftOK(f.bob, f.cardID)
	path := "/api/attachments/" + draft

	for name, tc := range map[string]struct {
		who  *client
		want int
	}{"uploader": {f.bob, 200}, "other editor": {f.owner, 404}, "observer": {f.cleo, 404}, "non-member": {f.eve, 404}, "logged out": {f.e.newClient(), 401}} {
		if resp, _ := tc.who.fetch(path); resp.StatusCode != tc.want {
			t.Errorf("%s downloads a draft: %d, want %d", name, resp.StatusCode, tc.want)
		}
	}
	f.owner.expect(http.StatusNotFound, "DELETE", path, nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", path, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("deleting a draft left %d files", got)
	}
}

func TestCommentFilesFollowTheCommentRules(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	draft := f.draftOK(f.bob, f.cardID)
	comment := f.commentWith(f.bob, f.cardID, draft)
	path := "/api/attachments/" + draft

	// Reading follows the card.
	for name, tc := range map[string]struct {
		who  *client
		want int
	}{"owner": {f.owner, 200}, "observer": {f.cleo, 200}, "non-member": {f.eve, 404}, "logged out": {f.e.newClient(), 401}} {
		if resp, _ := tc.who.fetch(path); resp.StatusCode != tc.want {
			t.Errorf("%s downloads a comment file: %d, want %d", name, resp.StatusCode, tc.want)
		}
	}
	// Deleting follows the comment: only its author, like editing or deleting the comment.
	f.owner.expect(http.StatusForbidden, "DELETE", path, nil)
	f.cleo.expect(http.StatusForbidden, "DELETE", path, nil)
	f.eve.expect(http.StatusNotFound, "DELETE", path, nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", path, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("deleting a comment file left %d files", got)
	}
	if got := f.bob.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID+"/comments", nil)["comments"].([]any); len(got) != 1 || len(got[0].(obj)["attachments"].([]any)) != 0 {
		t.Errorf("the comment after deleting its file: %v", got)
	}

	// Deleting the comment deletes its files, rows and stored files.
	f.commentWith(f.bob, f.cardID, f.draftOK(f.bob, f.cardID))
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/comments/"+id(comment), nil)
	other := f.commentWith(f.bob, f.cardID, f.draftOK(f.bob, f.cardID))
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/comments/"+id(other), nil)
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored, want only the one of the remaining comment", got)
	}
	// So does deleting the card.
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+f.cardID, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("deleting the card left %d files", got)
	}
}

func TestOldDraftsAreSweptWithTheirFiles(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	old := f.draftOK(f.bob, f.cardID)
	fresh := f.draftOK(f.bob, f.cardID)
	claimed := f.draftOK(f.bob, f.cardID)
	f.commentWith(f.bob, f.cardID, claimed)
	for _, attachmentID := range []string{old, claimed} {
		if _, err := f.e.pool.Exec(t.Context(), `UPDATE attachments SET created_at = now() - interval '2 days' WHERE id = $1`, attachmentID); err != nil {
			t.Fatal(err)
		}
	}

	// A server's workers sweep once when they start.
	store, err := storage.NewFilesystem(f.e.filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	sweeper := httptest.NewServer(api.New(t.Context(), f.e.pool, config.Config{MaxUploadMB: 1}, store))
	t.Cleanup(sweeper.Close)

	deadline := time.Now().Add(10 * time.Second)
	for storedFiles(f.e) != 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := storedFiles(f.e); got != 2 {
		t.Fatalf("%d files stored after the sweep, want the fresh draft and the claimed file", got)
	}
	if resp, _ := f.bob.fetch("/api/attachments/" + old); resp.StatusCode != http.StatusNotFound {
		t.Errorf("old draft: %d, want 404", resp.StatusCode)
	}
	for _, attachmentID := range []string{fresh, claimed} {
		if resp, _ := f.bob.fetch("/api/attachments/" + attachmentID); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d, want 200", attachmentID, resp.StatusCode)
		}
	}
}
