package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

const dismissPath = "/dismissed-link-previews"

// holdPages makes the site answer only once the returned channel is closed (the test closes it,
// and the cleanup does when the test failed before).
func holdPages(t *testing.T, site *previewSite) chan struct{} {
	gate := make(chan struct{})
	site.gate = gate
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	return gate
}

func (f previewFixture) cardDetail(cardID string) obj {
	return f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID, nil)
}

func (f previewFixture) cachedPreviews() int {
	var count int
	if err := f.e.pool.QueryRow(f.e.t.Context(), `SELECT count(*) FROM link_previews`).Scan(&count); err != nil {
		f.e.t.Fatal(err)
	}
	return count
}

func TestDismissedPreviewIsHiddenAndItsPictureDeleted(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	address := f.site.URL + "/gone"
	cardID := f.addCard(f.todo, "Read")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": address})
	f.waitForPreviews(cardID, 1)
	if got := storedFiles(f.e); got != 1 {
		t.Fatalf("%d files before the dismissal, want 1", got)
	}

	detail := f.owner.expect(http.StatusOK, "POST", "/api/cards/"+cardID+dismissPath, obj{"url": address})
	if previews := listOf(t, detail, "link_previews"); len(previews) != 0 {
		t.Errorf("previews after the dismissal: %v", previews)
	}
	if dismissed := listOf(t, detail, "dismissed_link_previews"); len(dismissed) != 1 || dismissed[0] != address {
		t.Errorf("dismissed: %v", dismissed)
	}
	if front := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards")[0]["link_preview"]; front != nil {
		t.Errorf("the card front still shows %v", front)
	}
	if got := f.cachedPreviews(); got != 0 {
		t.Errorf("%d cached previews, want none", got)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files after the dismissal, want 0", got)
	}
	if resp, _ := f.owner.fetch(imagePath(cardID, address, "image")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("image after the dismissal: %d", resp.StatusCode)
	}

	// Saving the card again does not bring it back, and nothing is fetched for it.
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": address + " again"})
	settle(t, "no fetch of a dismissed address")
	if hits := f.site.hits.Load(); hits != 1 {
		t.Errorf("%d fetches, want only the first", hits)
	}
	if got := f.previews(cardID); len(got) != 0 {
		t.Errorf("previews after saving: %v", got)
	}

	// Showing them again fetches the page anew.
	detail = f.owner.expect(http.StatusOK, "DELETE", "/api/cards/"+cardID+dismissPath, nil)
	if dismissed := listOf(t, detail, "dismissed_link_previews"); len(dismissed) != 0 {
		t.Errorf("dismissed after showing again: %v", dismissed)
	}
	f.waitForPreviews(cardID, 1)
}

func TestDismissedPreviewStaysWhileAnotherCardShowsIt(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	address := f.site.URL + "/shared"
	first := f.addCard(f.todo, address)
	f.waitForPreviews(first, 1)
	second := f.addCard(f.todo, address)
	f.waitForPreviews(second, 1)

	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+first+dismissPath, obj{"url": address})
	if got := f.previews(second); len(got) != 1 {
		t.Errorf("the other card lost its preview: %v", got)
	}
	if got, files := f.cachedPreviews(), storedFiles(f.e); got != 1 || files != 1 {
		t.Errorf("%d cached previews and %d files, want 1 and 1", got, files)
	}

	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+second+dismissPath, obj{"url": address})
	if got, files := f.cachedPreviews(), storedFiles(f.e); got != 0 || files != 0 {
		t.Errorf("%d cached previews and %d files after the last dismissal, want 0 and 0", got, files)
	}
}

func TestDismissingNeedsTheEditorRole(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	address := f.site.URL + "/who"
	cardID := f.addCard(f.todo, address)
	f.waitForPreviews(cardID, 1)

	body := obj{"url": address}
	f.cleo.expect(http.StatusForbidden, "POST", "/api/cards/"+cardID+dismissPath, body)
	f.cleo.expect(http.StatusForbidden, "DELETE", "/api/cards/"+cardID+dismissPath, nil)
	f.eve.expect(http.StatusNotFound, "POST", "/api/cards/"+cardID+dismissPath, body)
	f.e.newClient().expect(http.StatusUnauthorized, "POST", "/api/cards/"+cardID+dismissPath, body)
	f.owner.expect(http.StatusBadRequest, "POST", "/api/cards/"+cardID+dismissPath, obj{"url": "ftp://example.com/x"})
	if got := f.previews(cardID); len(got) != 1 {
		t.Fatalf("a refused request removed the preview: %v", got)
	}
	f.bob.expect(http.StatusOK, "POST", "/api/cards/"+cardID+dismissPath, body)
	if got := f.previews(cardID); len(got) != 0 {
		t.Errorf("previews after an editor's dismissal: %v", got)
	}
}

func TestPlaceholderDismissalsAreStoredWithTheCard(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	kept, dropped := f.site.URL+"/kept", f.site.URL+"/dropped"
	cardID := f.addCard(f.todo, "Read")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{
		"description": kept + " " + dropped, "dismiss_link_previews": []string{dropped},
	})
	if previews := f.waitForPreviews(cardID, 1); previews[0].(obj)["title"] != "Page /kept" {
		t.Errorf("previews: %v", previews)
	}
	settle(t, "no fetch of the dismissed address")
	if hits := f.site.hits.Load(); hits != 1 {
		t.Errorf("%d fetches, want 1", hits)
	}

	f.cleo.expect(http.StatusForbidden, "PATCH", "/api/cards/"+cardID, obj{"dismiss_link_previews": []string{kept}})
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/cards/"+cardID, obj{"dismiss_link_previews": []string{"nonsense"}})
	tooMany := []string{kept + "/1", kept + "/2", kept + "/3", kept + "/4"}
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/cards/"+cardID, obj{"dismiss_link_previews": tooMany})
}

func TestPendingPreviewsListTheAddressesStillToFetch(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	slow := newPreviewSite(t, http.StatusOK)
	gate := holdPages(t, slow)
	address := slow.URL + "/slow"
	cardID := f.addCard(f.todo, address)
	waitFor(t, "the pending address", func() bool {
		return len(listOf(t, f.cardDetail(cardID), "pending_link_previews")) == 1
	})
	close(gate)
	f.waitForPreviews(cardID, 1)
	if pending := listOf(t, f.cardDetail(cardID), "pending_link_previews"); len(pending) != 0 {
		t.Errorf("pending after the fetch: %v", pending)
	}
}

func TestQueuedFetchOfADismissedAddressIsDropped(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	gate := holdPages(t, f.site)

	// Both workers hold a fetch, so the third card's job waits in the queue.
	f.addCard(f.todo, f.site.URL+"/one")
	f.addCard(f.todo, f.site.URL+"/two")
	waitFor(t, "both workers busy", func() bool { return f.site.hits.Load() == 2 })
	queued := f.addCard(f.todo, f.site.URL+"/queued")
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+queued+dismissPath, obj{"url": f.site.URL + "/queued"})
	close(gate)

	waitFor(t, "the two fetches", func() bool { return f.cachedPreviews() == 2 })
	settle(t, "no fetch of the dismissed address")
	if hits := f.site.hits.Load(); hits != 2 {
		t.Errorf("%d pages fetched, want 2", hits)
	}
}

func TestSweepSkipsDismissedAddresses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := previewFixture{attachmentFixture: attachmentFixture{boardFixture: newBoardFixture(e), e: e}, site: newPreviewSite(t, http.StatusOK)}
	dismissed := f.addCard(f.todo, f.site.URL+"/dismissed")
	f.addCard(f.todo, f.site.URL+"/wanted")
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+dismissed+dismissPath, obj{"url": f.site.URL + "/dismissed"})

	// A server with workers sweeps once at start, over the state the first one left.
	store, err := storage.NewFilesystem(e.filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	sweeper := httptest.NewServer(api.NewWithOptions(t.Context(), e.pool, openRegistration, store, api.Options{Fetcher: localFetcher()}))
	t.Cleanup(sweeper.Close)
	waitFor(t, "the sweep to fetch the wanted address", func() bool { return f.cachedPreviews() == 1 })
	settle(t, "no fetch of the dismissed address")
	var urls []string
	rows, err := e.pool.Query(t.Context(), `SELECT url FROM link_previews`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var address string
		rows.Scan(&address)
		urls = append(urls, address)
	}
	if want := f.site.URL + "/wanted"; !slices.Equal(urls, []string{want}) {
		t.Errorf("cached %v, want only %s", urls, want)
	}
	if hits := f.site.hits.Load(); hits != 1 {
		t.Errorf("%s: %d pages fetched, want 1", fmt.Sprint(urls), hits)
	}
}

func TestFailedFetchOfADismissedAddressLeavesNothing(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	f.site.status.Store(http.StatusInternalServerError)
	gate := holdPages(t, f.site)
	address := f.site.URL + "/failing"
	cardID := f.addCard(f.todo, address)
	waitFor(t, "the fetch to start", func() bool { return f.site.hits.Load() == 1 })
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+cardID+dismissPath, obj{"url": address})
	close(gate)
	settle(t, "no failure entry for a dismissed address")
	if got := f.cachedPreviews(); got != 0 {
		t.Errorf("%d cached entries, want none", got)
	}
}

func TestDismissalsOfRemovedLinksAreForgotten(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	address := f.site.URL + "/forgotten"
	cardID := f.addCard(f.todo, "Read")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": address})
	f.waitForPreviews(cardID, 1)
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+cardID+dismissPath, obj{"url": address})

	// An edit that keeps the link keeps the dismissal; one that drops it forgets it.
	detail := f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": "still " + address})
	if got := listOf(t, detail, "dismissed_link_previews"); len(got) != 1 {
		t.Errorf("dismissals after an edit that keeps the link: %v", got)
	}
	detail = f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": "no link"})
	if got := listOf(t, detail, "dismissed_link_previews"); len(got) != 0 {
		t.Errorf("dismissals after the link was removed: %v", got)
	}
}

// The sweep works out the addresses of a card under the lock of its board, so a dismissal that is
// committing cannot be overwritten with addresses read before it.
func TestSweepWorksOutCardLinksUnderTheBoardLock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := previewFixture{attachmentFixture: attachmentFixture{boardFixture: newBoardFixture(e), e: e}, site: newPreviewSite(t, http.StatusOK)}
	address := f.site.URL + "/locked"
	cardID := f.addCard(f.todo, address)
	if _, err := e.pool.Exec(t.Context(), `UPDATE cards SET link_urls = NULL WHERE id = $1`, cardID); err != nil {
		t.Fatal(err)
	}

	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM boards WHERE id = $1 FOR UPDATE`, f.boardID); err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewFilesystem(e.filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	sweeper := httptest.NewServer(api.NewWithOptions(t.Context(), e.pool, openRegistration, store, api.Options{Fetcher: localFetcher()}))
	t.Cleanup(sweeper.Close)
	settle(t, "the sweep waits for the board lock")
	var isStillUnset bool
	if err := e.pool.QueryRow(t.Context(), `SELECT link_urls IS NULL FROM cards WHERE id = $1`, cardID).Scan(&isStillUnset); err != nil || !isStillUnset {
		t.Fatalf("the sweep worked out the card without the board lock: %v %v", isStillUnset, err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.waitForPreviews(cardID, 1)
}
