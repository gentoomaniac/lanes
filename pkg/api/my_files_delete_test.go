package api_test

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"
)

func deleteMyFilePath(source string, fileOrID any) string {
	if file, isObj := fileOrID.(obj); isObj {
		return "/api/me/files/" + source + "/" + id(file)
	}
	return "/api/me/files/" + source + "/" + fileOrID.(string)
}

func TestDeletingACardFileLeavesAPlaceholderAndFreesTheSpace(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID
	cover := f.bob.uploadOK(cardPath+"/attachments", "cover.png", pngBytes(t))
	f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"cover_attachment_id": id(cover)})
	kept := f.bob.uploadOK(cardPath+"/attachments", "kept.txt", []byte("keep"))
	before, _ := storageOf(f.bob)

	f.bob.expectStatus(http.StatusNoContent, "DELETE", deleteMyFilePath("attachment", cover), nil)

	if used, _ := storageOf(f.bob); used != before-float64(len(pngBytes(t))) {
		t.Errorf("usage %v after the delete, was %v", used, before)
	}
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored, want only the kept one", got)
	}
	card := f.cleo.expect(http.StatusOK, "GET", cardPath, nil)
	if card["attachment_count"] != float64(1) || card["cover_attachment_id"] != nil {
		t.Errorf("count %v cover %v, want the placeholder not counted and no cover", card["attachment_count"], card["cover_attachment_id"])
	}
	files := objsOf(t, card, "attachments")
	if len(files) != 2 || files[0]["filename"] != "cover.png" || files[0]["is_deleted"] != true || files[1]["id"] != id(kept) || files[1]["is_deleted"] != false {
		t.Fatalf("attachments: %v", files)
	}
	if files[0]["size_bytes"] != float64(0) {
		t.Errorf("the placeholder has %v bytes", files[0]["size_bytes"])
	}

	// Those who read the card are told that the file is gone; nobody else learns even that.
	for name, tc := range map[string]struct {
		who  *client
		want int
	}{"owner": {f.owner, http.StatusGone}, "observer": {f.cleo, http.StatusGone}, "non-member": {f.eve, http.StatusNotFound}, "logged out": {f.e.newClient(), http.StatusUnauthorized}} {
		if resp, _ := tc.who.fetch("/api/attachments/" + id(cover)); resp.StatusCode != tc.want {
			t.Errorf("%s downloads the placeholder: %d, want %d", name, resp.StatusCode, tc.want)
		}
	}
	if len(objsOf(t, myFiles(f.bob, ""), "items")) != 1 {
		t.Errorf("the placeholder is still listed")
	}
	// The placeholder can be dismissed like any attachment, by an editor.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+id(cover), nil)
	if got := len(objsOf(t, f.owner.expect(http.StatusOK, "GET", cardPath, nil), "attachments")); got != 1 {
		t.Errorf("%d attachments after dismissing the placeholder, want 1", got)
	}
	f.bob.expectStatus(http.StatusNotFound, "DELETE", deleteMyFilePath("attachment", cover), nil)
}

func TestDeletingACommentFileOrADraft(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID
	inComment := f.draftOK(f.bob, f.cardID)
	f.commentWith(f.bob, f.cardID, inComment)
	draft := f.draftOK(f.bob, f.cardID)

	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/files/attachment/"+inComment, nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/files/attachment/"+draft, nil)

	comments := objsOf(t, f.cleo.expect(http.StatusOK, "GET", cardPath, nil), "comments")
	files := objsOf(t, comments[0], "attachments")
	if len(files) != 1 || files[0]["is_deleted"] != true || files[0]["filename"] != "shot.png" {
		t.Errorf("the comment's files: %v", files)
	}
	// A draft was never shown anywhere, so nothing is left of it.
	if resp, _ := f.bob.fetch("/api/attachments/" + draft); resp.StatusCode != http.StatusNotFound {
		t.Errorf("the deleted draft downloads: %d, want 404", resp.StatusCode)
	}
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v, want 0", used)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files stored, want none", got)
	}
}

func TestDeletingMyFilesNeverGoesBeyondTheRules(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID
	cardFile := f.bob.uploadOK(cardPath+"/attachments", "card.txt", []byte("hello"))
	photo := photoIDOf(t, f.bob.uploadBackgroundPhoto(f.boardID, pngBytes(t)))
	owners := f.owner.uploadOK(cardPath+"/attachments", "owners.txt", []byte("hello"))

	// Somebody else's file is an unknown id, also for the board's owner.
	f.owner.expectStatus(http.StatusNotFound, "DELETE", deleteMyFilePath("attachment", cardFile), nil)
	f.bob.expectStatus(http.StatusNotFound, "DELETE", deleteMyFilePath("attachment", owners), nil)
	f.eve.expectStatus(http.StatusNotFound, "DELETE", deleteMyFilePath("attachment", cardFile), nil)
	f.e.newClient().expectStatus(http.StatusUnauthorized, "DELETE", deleteMyFilePath("attachment", cardFile), nil)
	f.bob.expectStatus(http.StatusNotFound, "DELETE", "/api/me/files/nonsense/"+id(cardFile), nil)
	f.bob.expectStatus(http.StatusNotFound, "DELETE", "/api/me/files/chat_file/"+id(cardFile), nil)

	// Bob edits the board but does not manage the owner's photo library.
	f.bob.expectStatus(http.StatusForbidden, "DELETE", deleteMyFilePath("background_photo", photo), nil)

	// Demoted to observer, he cannot delete from the card any more, as with the card's own endpoint.
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.bob.id, obj{"role": "viewer"})
	f.bob.expectStatus(http.StatusForbidden, "DELETE", "/api/attachments/"+id(cardFile), nil)
	f.bob.expectStatus(http.StatusForbidden, "DELETE", deleteMyFilePath("attachment", cardFile), nil)
	if item := fileNamed(t, myFiles(f.bob, ""), "card.txt"); item["can_delete"] != false || item["is_readable"] != true {
		t.Errorf("a file of an observer: %v", item)
	}
}

func TestACommentFileOnlyItsAuthorMayDeleteEvenAsTheUploader(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	// The comment is the owner's, but the draft was claimed from bob's upload? Not possible: a
	// draft is only claimed by its uploader, so the uploader is always the author.
	draft := f.draftOK(f.bob, f.cardID)
	f.commentWith(f.bob, f.cardID, draft)
	if item := fileNamed(t, myFiles(f.bob, ""), "shot.png"); item["kind"] != "comment" || item["can_delete"] != true {
		t.Errorf("the author's comment file: %v", item)
	}
	f.owner.expectStatus(http.StatusNotFound, "DELETE", "/api/me/files/attachment/"+draft, nil)
	f.owner.expectStatus(http.StatusForbidden, "DELETE", "/api/attachments/"+draft, nil)
}

func TestDeletingAFileOfAPlaceTheUserLeftFreesTheQuotaWithoutNamingIt(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	file := f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "card.txt", bytes.Repeat([]byte("a"), 500))
	photo := photoIDOf(t, f.bob.uploadBackgroundPhoto(f.boardID, pngBytes(t)))
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.bob.id, nil)

	// The card endpoint no longer knows bob; the page still lets him free the space.
	f.bob.expectStatus(http.StatusNotFound, "DELETE", "/api/attachments/"+id(file), nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", deleteMyFilePath("attachment", file), nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", deleteMyFilePath("background_photo", photo), nil)
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v, want 0", used)
	}
	// The owner sees the placeholder, and nothing else of bob.
	files := objsOf(t, f.owner.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil), "attachments")
	if len(files) != 1 || files[0]["is_deleted"] != true {
		t.Errorf("attachments: %v", files)
	}
}

func TestDeletingAPhotoInUseGivesItsBoardsTheDefaultBackground(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	photo := photoIDOf(t, f.owner.uploadBackgroundPhoto(f.boardID, pngBytes(t)))
	// The photo's own endpoint refuses while a board uses it; the page does not.
	f.owner.expectStatus(http.StatusConflict, "DELETE", "/api/background-photos/"+photo, nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", deleteMyFilePath("background_photo", photo), nil)

	if got := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["board"].(obj)["background"]; got != "color:#5c5878" {
		t.Errorf("background %v, want the default", got)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files stored, want none", got)
	}
	if used, _ := storageOf(f.owner); used != 0 {
		t.Errorf("usage %v, want 0", used)
	}
}

func TestDeletingAChatFileLeavesAPlaceholderInTheMessage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	draft := f.bob.uploadChatFile(f.teamChannel)
	message := f.bob.sayWithFiles(f.teamChannel, "look", f.bob.uploadChatFile(f.teamChannel))
	sent := id(filesOf(t, message)[0].(obj))
	unsent := draft

	// Others cannot delete it; it is not theirs.
	f.ada.expectStatus(http.StatusNotFound, "DELETE", "/api/me/files/chat_file/"+sent, nil)

	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/files/chat_file/"+sent, nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/files/chat_file/"+unsent, nil)

	files := objsOf(t, f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message), nil), "files")
	if len(files) != 1 || files[0]["is_deleted"] != true || files[0]["filename"] != "shot.png" || files[0]["size_bytes"] != float64(0) {
		t.Fatalf("the message's files: %v", files)
	}
	for name, tc := range map[string]struct {
		who  *client
		want int
	}{"teammate": {f.ada, http.StatusGone}, "outsider": {f.outsider, http.StatusNotFound}} {
		if resp, _ := tc.who.fetch("/api/chat/files/" + sent); resp.StatusCode != tc.want {
			t.Errorf("%s downloads the placeholder: %d, want %d", name, resp.StatusCode, tc.want)
		}
	}
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v, want 0", used)
	}
	if got := storedFiles(e); got != 0 {
		t.Errorf("%d files stored, want none", got)
	}
	// The message may now be edited down to no text: it still has its (deleted) file.
	if got := len(objsOf(t, myFiles(f.bob, ""), "items")); got != 0 {
		t.Errorf("%d files listed, want none", got)
	}
}

// Placeholders count toward no limit, so the oldest beyond a bound are removed: deleting over and
// over does not grow what every read of the card or message collects.
func TestPlaceholdersOfOneCardAndOneMessageAreBounded(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID
	for i := range 25 {
		file := f.bob.uploadOK(cardPath+"/attachments", fmt.Sprintf("f%02d.txt", i), []byte("x"))
		f.bob.expectStatus(http.StatusNoContent, "DELETE", deleteMyFilePath("attachment", file), nil)
	}
	files := objsOf(t, f.owner.expect(http.StatusOK, "GET", cardPath, nil), "attachments")
	if len(files) != 20 || files[0]["filename"] != "f05.txt" || files[19]["filename"] != "f24.txt" {
		t.Errorf("%d placeholders on the card, want the newest 20: %v", len(files), files)
	}

	e := newEnv(t)
	chat := newChatFixture(e)
	message := chat.bob.sayWithFiles(chat.teamChannel, "look", chat.bob.uploadChatFile(chat.teamChannel))
	for range 25 {
		extra := chat.bob.uploadChatFile(chat.teamChannel)
		chat.bob.expect(http.StatusOK, "PATCH", "/api/chat/messages/"+id(message), obj{"body": "look", "file_ids": []string{extra}})
		chat.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/files/chat_file/"+extra, nil)
	}
	if got := len(filesOf(t, chat.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message), nil))); got != 21 {
		t.Errorf("%d files on the message, want its own and 20 placeholders", got)
	}
}
