package api_test

import (
	"net/http"
	"testing"
)

func TestBoardCanTurnLinkPreviewsOff(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	boardPath := "/api/boards/" + f.boardID
	cardID := f.addCard(f.todo, f.site.URL+"/before")
	f.waitForPreviews(cardID, 1)
	if got := storedFiles(f.e); got != 1 {
		t.Fatalf("%d files before, want 1", got)
	}

	if board := f.owner.expect(http.StatusOK, "GET", boardPath, nil); objOf(t, board, "board")["link_previews_enabled"] != true {
		t.Fatalf("a new board has previews on: %v", board)
	}
	f.cleo.expect(http.StatusForbidden, "PATCH", boardPath, obj{"link_previews_enabled": false})

	// Any editor may switch it.
	if board := f.bob.expect(http.StatusOK, "PATCH", boardPath, obj{"link_previews_enabled": false}); board["link_previews_enabled"] != false {
		t.Fatalf("patched board: %v", board)
	}
	if got := f.previews(cardID); len(got) != 0 {
		t.Errorf("previews while off: %v", got)
	}
	// Hidden at once, deleted by the sweep a moment later; the picture is not served meanwhile.
	if resp, _ := f.owner.fetch(imagePath(cardID, f.site.URL+"/before", "image")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("image while off: %d", resp.StatusCode)
	}
	waitFor(t, "the sweep to delete the board's previews", func() bool { return f.cachedPreviews() == 0 && storedFiles(f.e) == 0 })
	row := f.e.onlyAuditRow("board.link_previews_changed")
	if row.Details["old"] != true || row.Details["new"] != false {
		t.Errorf("audit row: %+v", row)
	}

	// Nothing is fetched for the board, not for new cards and not for edited ones.
	hits := f.site.hits.Load()
	other := f.addCard(f.todo, f.site.URL+"/after")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": "see " + f.site.URL + "/edited"})
	settle(t, "no fetch for a board with previews off")
	if f.site.hits.Load() != hits {
		t.Error("a page was fetched for a board with previews off")
	}
	if pending := listOf(t, f.cardDetail(other), "pending_link_previews"); len(pending) != 0 {
		t.Errorf("pending previews while off: %v", pending)
	}

	// Turning it on again fetches what the cards link to.
	f.owner.expect(http.StatusOK, "PATCH", boardPath, obj{"link_previews_enabled": true})
	f.waitForPreviews(other, 1)
	f.waitForPreviews(cardID, 2)
	if rows := f.e.auditRows("board.link_previews_changed"); len(rows) != 2 {
		t.Errorf("%d audit rows after switching off and on, want 2", len(rows))
	}
}
