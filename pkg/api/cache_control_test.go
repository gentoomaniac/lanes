package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestResponsesAreNotCacheable: answers depend on who asks, so no shared cache and no browser
// keeps them; only attachments of world boards may be kept (and revalidated).
func TestResponsesAreNotCacheable(t *testing.T) {
	t.Parallel()
	f := newWorldBoardFixture(t)
	privateBoard := f.hiddenBoard
	list := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+privateBoard+"/lists", obj{"title": "L"}))
	card := id(f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "C"}))
	privateAttachment := id(f.owner.uploadOK("/api/cards/"+card+"/attachments", "a.png", pngBytes(t)))

	check := func(c *client, path, wantCache string) {
		t.Helper()
		resp, _ := c.fetch(path)
		if got := resp.Header.Get("Cache-Control"); got != wantCache {
			t.Errorf("%s: Cache-Control %q, want %q", path, got, wantCache)
		}
		if vary := resp.Header.Get("Vary"); !strings.Contains(vary, "Cookie") {
			t.Errorf("%s: Vary %q lacks Cookie", path, vary)
		}
	}
	visitor := f.e.newClient()
	check(visitor, f.boardViewPath, "private, no-store")
	check(f.owner, "/api/boards", "private, no-store")
	check(visitor, "/api/boards/"+f.hiddenBoard, "private, no-store") // an error answer too
	check(f.owner, "/api/attachments/"+privateAttachment, "private, no-store")
	check(visitor, "/api/attachments/"+f.attachmentID, "private, no-cache")
}

func TestEventStreamIsNotCacheableEither(t *testing.T) {
	t.Parallel()
	f := newWorldBoardFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", f.owner.url+"/api/me/events?board="+f.boardID, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := f.owner.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("Cache-Control %q", got)
	}
	if !strings.Contains(resp.Header.Get("Vary"), "Cookie") {
		t.Errorf("Vary %q", resp.Header.Get("Vary"))
	}
}
