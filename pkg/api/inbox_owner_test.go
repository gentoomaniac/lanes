package api_test

import (
	"net/http"
	"testing"
)

// TestAnInboxFileIsListedWithoutItsPlace: the files page names no board or card of the inbox
// (the access function says the owner cannot read it) but says it is in the inbox, and its
// uploader may still delete the file.
func TestAnInboxFileIsListedWithoutItsPlace(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	files := objsOf(t, f.owner.expect(http.StatusOK, "GET", "/api/me/files", nil), "items")
	if len(files) != 1 || files[0]["id"] != f.attachID || files[0]["is_readable"] != false ||
		files[0]["board_id"] != nil || files[0]["card_title"] != nil || files[0]["can_delete"] != true || files[0]["in_inbox"] != true {
		t.Fatalf("files of the owner: %v", files)
	}
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/me/files/attachment/"+f.attachID, nil)
}

// TestTheOwnerFollowsTheirInboxOnTheStream: the events of an inbox reach its owner's streams, and
// the stream ends when the account is deactivated.
func TestTheOwnerFollowsTheirInboxOnTheStream(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	stream := f.owner.mustOpenStream(f.boardID)

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"title": "Renamed"})
	if e := stream.next(); e["type"] != "card.updated" || e["board_id"] != f.boardID {
		t.Errorf("event %v, want card.updated of the inbox", e)
	}

	f.root.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.owner.id, obj{"deactivated": true})
	stream.expectClosed()
	f.e.notifyBoard(f.boardID, "card.updated")
	stream.expectNoEvent()
}
