package api_test

import (
	"net/http"
	"testing"
)

// The per-file deletes leave the same placeholder as the Storage page does.
func TestDeletingAnAttachmentLeavesAPlaceholderForOthersToDismiss(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID
	file := f.bob.uploadOK(cardPath+"/attachments", "plan.pdf", []byte("12345"))

	// Any editor may delete it, and the uploader's quota is freed.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+id(file), nil)
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v, want 0", used)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files stored, want none", got)
	}
	files := objsOf(t, f.cleo.expect(http.StatusOK, "GET", cardPath, nil), "attachments")
	if len(files) != 1 || files[0]["is_deleted"] != true || files[0]["filename"] != "plan.pdf" {
		t.Fatalf("attachments: %v", files)
	}
	if resp, _ := f.cleo.fetch("/api/attachments/" + id(file)); resp.StatusCode != http.StatusGone {
		t.Errorf("downloading the placeholder: %d, want 410", resp.StatusCode)
	}

	// Deleting the placeholder removes it; a draft never leaves one.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+id(file), nil)
	draft := f.draftOK(f.bob, f.cardID)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+draft, nil)
	if got := len(objsOf(t, f.cleo.expect(http.StatusOK, "GET", cardPath, nil), "attachments")); got != 0 {
		t.Errorf("%d attachments left, want none", got)
	}
}

func TestDeletingAChatFileLeavesAPlaceholderForItsUploaderToDismiss(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	message := f.bob.sayWithFiles(f.teamChannel, "look", f.bob.uploadChatFile(f.teamChannel))
	file := id(filesOf(t, message)[0].(obj))

	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+file, nil)
	files := objsOf(t, f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message), nil), "files")
	if len(files) != 1 || files[0]["is_deleted"] != true {
		t.Fatalf("the message's files: %v", files)
	}
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v, want 0", used)
	}
	f.ada.expectStatus(http.StatusNotFound, "DELETE", "/api/chat/files/"+file, nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+file, nil)
	if got := len(filesOf(t, f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message), nil))); got != 0 {
		t.Errorf("%d files left, want none", got)
	}
}
