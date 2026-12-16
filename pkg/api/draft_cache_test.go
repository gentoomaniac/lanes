package api_test

import (
	"net/http"
	"testing"
)

func TestDraftsOnPublicBoardsAreNotCached(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, f.owner.makeWorld())
	draft := f.draftOK(f.bob, f.cardID)
	file := id(f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "a.png", pngBytes(t)))

	if resp, _ := f.bob.fetch("/api/attachments/" + draft); resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("draft download: %d, Cache-Control %q, want 200 and no-store", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if resp, _ := f.e.newClient().fetch("/api/attachments/" + file); resp.Header.Get("Cache-Control") != "private, no-cache" {
		t.Errorf("public card file: Cache-Control %q, want private, no-cache", resp.Header.Get("Cache-Control"))
	}
}
