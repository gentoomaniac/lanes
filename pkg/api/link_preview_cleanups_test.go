package api_test

import (
	"net/http"
	"testing"
)

const (
	cachePath   = "/api/admin/link-previews/cache"
	cleanupPath = cachePath + "/cleanup"
)

// cacheWith is a fixture with two previews: one a card links to, one nobody links to any more.
func cacheWith(t *testing.T) (f previewFixture, used, unused string) {
	t.Helper()
	f = newPreviewFixture(t)
	used, unused = f.site.URL+"/used", f.site.URL+"/unused"
	liveCard := f.addCard(f.todo, used)
	f.waitForPreviews(liveCard, 1)
	goneCard := f.addCard(f.todo, unused)
	f.waitForPreviews(goneCard, 1)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+goneCard, obj{"title": "No link any more"})
	return f, used, unused
}

func (f previewFixture) cleanup(action string) obj {
	f.e.t.Helper()
	return f.owner.expect(http.StatusOK, "POST", cleanupPath, obj{"action": action})
}

func TestCleaningUpUnusedPreviews(t *testing.T) {
	t.Parallel()
	f, used, _ := cacheWith(t)
	stats := f.owner.expect(http.StatusOK, "GET", cachePath, nil)
	if stats["entries"] != float64(2) || stats["image_files"] != float64(2) || numOf(t, stats, "size_bytes") <= 0 {
		t.Fatalf("stats: %v", stats)
	}

	result := f.cleanup("unused")
	if result["handled"] != float64(1) || result["is_done"] != true {
		t.Errorf("result: %v", result)
	}
	if stats := f.owner.expect(http.StatusOK, "GET", cachePath, nil); stats["entries"] != float64(1) {
		t.Errorf("stats: %v", stats)
	}
	var address string
	if err := f.e.pool.QueryRow(t.Context(), `SELECT url FROM link_previews`).Scan(&address); err != nil || address != used {
		t.Errorf("kept %q (%v), want %q", address, err, used)
	}
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files left, want the used picture", got)
	}
	if rows := f.e.auditRows("link_previews.cleaned"); len(rows) != 1 || rows[0].Details["action"] != "unused" || rows[0].Details["handled"] != float64(1) {
		t.Errorf("audit rows: %+v", rows)
	}
}

func TestCleaningUpPreviewPicturesKeepsTheTexts(t *testing.T) {
	t.Parallel()
	f, _, _ := cacheWith(t)
	result := f.cleanup("images")
	if result["handled"] != float64(2) || result["is_done"] != true {
		t.Errorf("result: %v", result)
	}
	if stats := f.owner.expect(http.StatusOK, "GET", cachePath, nil); stats["entries"] != float64(2) || stats["image_files"] != float64(0) || stats["size_bytes"] != float64(0) {
		t.Errorf("stats: %v", stats)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files left", got)
	}
	cardID := f.addCard(f.todo, f.site.URL+"/used")
	previews := f.waitForPreviews(cardID, 1)
	if previews[0].(obj)["title"] != "Page /used" || previews[0].(obj)["has_image"] != false {
		t.Errorf("a preview after the picture cleanup: %v", previews[0])
	}
	// A second run has nothing left to do.
	if result := f.cleanup("images"); result["handled"] != float64(0) || result["is_done"] != true {
		t.Errorf("second run: %v", result)
	}
}

func TestCleaningUpTheWholePreviewCache(t *testing.T) {
	t.Parallel()
	f, _, _ := cacheWith(t)
	// More entries than one batch: the request stops at the batch and says so.
	if _, err := f.e.pool.Exec(t.Context(),
		`INSERT INTO link_previews (board_id, url, expires_at) SELECT $1, 'https://example.com/' || n, now() + interval '1 day'
		 FROM generate_series(1, 600) n`, f.boardID); err != nil {
		t.Fatal(err)
	}
	first := f.cleanup("all")
	if first["handled"] != float64(500) || first["is_done"] != false {
		t.Errorf("first batch: %v", first)
	}
	second := f.cleanup("all")
	if second["handled"] != float64(102) || second["is_done"] != true || f.cachedPreviews() != 0 {
		t.Errorf("second batch: %v", second)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files left", got)
	}
	if rows := f.e.auditRows("link_previews.cleaned"); len(rows) != 2 {
		t.Errorf("%d audit rows, want one per batch", len(rows))
	}
}

func TestPreviewCleanupsAreForAdminsWithAFreshPassword(t *testing.T) {
	t.Parallel()
	f, _, _ := cacheWith(t)
	body := obj{"action": "all"}
	f.bob.expect(http.StatusForbidden, "GET", cachePath, nil)
	f.bob.expect(http.StatusForbidden, "POST", cleanupPath, body)
	f.e.newClient().expect(http.StatusUnauthorized, "POST", cleanupPath, body)
	f.owner.expect(http.StatusBadRequest, "POST", cleanupPath, obj{"action": "everything"})

	session := f.e.login("owner") // has not confirmed its password
	if got := session.expect(http.StatusForbidden, "POST", cleanupPath, body)["code"]; got != "password_required" {
		t.Errorf("without the password: %v", got)
	}
	session.expect(http.StatusOK, "GET", cachePath, nil)
	if f.cachedPreviews() != 2 || len(f.e.auditRows("link_previews.cleaned")) != 0 {
		t.Error("a refused cleanup changed something")
	}
}
