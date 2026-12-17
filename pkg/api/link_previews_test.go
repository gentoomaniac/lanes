package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/linkpreview"
)

// previewSite is a web page with a picture; hits counts the requests for the page itself.
type previewSite struct {
	*httptest.Server
	hits atomic.Int32
	// status is what the page answers; changing it makes a refresh fail.
	status atomic.Int32
	// gate, when set before the first request, holds every page request until it is closed.
	gate chan struct{}
	// hold, when set, holds the page requests that come after it until the channel is closed;
	// arrived gets a value for each of them.
	hold    atomic.Pointer[chan struct{}]
	arrived chan struct{}
	// running counts the page requests being answered, maxRunning the most at once.
	running, maxRunning atomic.Int32
	// photo, when set before the first request, is the picture instead of the small default.
	photo []byte
}

func newPreviewSite(t *testing.T, status int) *previewSite {
	t.Helper()
	site := &previewSite{arrived: make(chan struct{}, 10)}
	site.status.Store(int32(status))
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/photo.png":
			w.Header().Set("Content-Type", "image/png")
			if site.photo != nil {
				w.Write(site.photo)
				return
			}
			w.Write(pngBytes(t))
		case "/favicon.ico":
			http.NotFound(w, r)
		default:
			site.hits.Add(1)
			running := site.running.Add(1)
			defer site.running.Add(-1)
			for max := site.maxRunning.Load(); running > max && !site.maxRunning.CompareAndSwap(max, running); max = site.maxRunning.Load() {
			}
			if hold := site.hold.Load(); hold != nil {
				site.arrived <- struct{}{}
				<-*hold
			}
			if site.gate != nil {
				<-site.gate
			}
			if status := int(site.status.Load()); status != http.StatusOK {
				http.Error(w, "no", status)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><head><title>Page %s</title><meta property="og:description" content="About %[1]s">
				<meta property="og:image" content="/photo.png"></head></html>`, r.URL.Path)
		}
	}))
	t.Cleanup(site.Close)
	return site
}

// localFetcher reaches the httptest servers on 127.0.0.1 and nothing else that is private.
func localFetcher() *linkpreview.Fetcher {
	return linkpreview.New(linkpreview.AllowForTests(func(hostPort string) bool { return strings.HasPrefix(hostPort, "127.0.0.1:") }))
}

// previewFixture is a board with Bob as member and Cleo as viewer, and a page to link to.
type previewFixture struct {
	attachmentFixture
	site *previewSite
}

func newPreviewFixture(t *testing.T, options ...envOption) previewFixture {
	t.Helper()
	e := newEnv(t, append([]envOption{withWorkers(localFetcher())}, options...)...)
	f := attachmentFixture{boardFixture: newBoardFixture(e), e: e}
	f.bob, f.cleo, f.eve = e.register("bob"), e.register("cleo"), e.register("eve")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"email": "bob@example.com", "role": "editor"})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"email": "cleo@example.com", "role": "viewer"})
	return previewFixture{attachmentFixture: f, site: newPreviewSite(t, http.StatusOK)}
}

func (f previewFixture) previews(cardID string) []any {
	return listOf(f.e.t, f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID, nil), "link_previews")
}

// waitForPreviews polls the card until it has n previews.
func (f previewFixture) waitForPreviews(cardID string, n int) []any {
	f.e.t.Helper()
	waitForState(f.e.t, fmt.Sprintf("%d previews", n), func() (bool, any) {
		previews := f.previews(cardID)
		return len(previews) == n, previews
	})
	return f.previews(cardID)
}

func imagePath(cardID, address, kind string) string {
	return "/api/cards/" + cardID + "/link-preview-image?kind=" + kind + "&url=" + url.QueryEscape(address)
}

func TestExtractLinkURLs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		title, description string
		dismissed          []string
		want               []string
	}{
		{"https://Example.com/a#x", "", nil, []string{"https://example.com/a"}},
		{"Read this https://example.com", "", nil, []string{}},
		{"Title", "see [docs](https://example.com/docs). And https://example.org/x, then <https://example.net>", nil, []string{"https://example.com/docs", "https://example.org/x", "https://example.net/"}},
		{"https://a.example", "https://a.example/ https://b.example https://c.example https://d.example", nil, []string{"https://a.example/", "https://b.example/", "https://c.example/"}},
		{"ftp://example.com", "javascript:alert(1) file:///etc/passwd https://user:pw@example.com/", nil, []string{}},
		{"https://a.example", "https://b.example https://c.example https://d.example https://e.example", []string{"https://b.example/", "https://d.example/"}, []string{"https://a.example/", "https://c.example/", "https://e.example/"}},
	} {
		if got := api.ExtractLinkURLs(tc.title, tc.description, tc.dismissed); !slices.Equal(got, tc.want) {
			t.Errorf("ExtractLinkURLs(%q, %q) = %v, want %v", tc.title, tc.description, got, tc.want)
		}
	}
}

func TestLinkPreviewsOfTitleAndDescription(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	titleURL := f.site.URL + "/title"
	cardID := f.addCard(f.todo, titleURL)
	preview := f.waitForPreviews(cardID, 1)[0].(obj)
	if preview["title"] != "Page /title" || preview["description"] != "About /title" || preview["has_image"] != true {
		t.Errorf("preview: %v", preview)
	}

	// The board shows the first preview on the card front.
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	front := objOf(t, objsOf(t, view, "cards")[0], "link_preview")
	if front["title"] != "Page /title" {
		t.Errorf("card front preview: %v", front)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{
		"description": fmt.Sprintf("%s/one and %s/two and %s/three and %s/four", f.site.URL, f.site.URL, f.site.URL, f.site.URL),
	})
	var titles []string
	for _, preview := range f.waitForPreviews(cardID, 3) {
		titles = append(titles, strOf(t, preview.(obj), "title"))
	}
	if !slices.Equal(titles, []string{"Page /title", "Page /one", "Page /two"}) {
		t.Errorf("previews: %v", titles)
	}

	resp, body := f.owner.fetch(imagePath(cardID, titleURL, "image"))
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" || len(body) == 0 {
		t.Fatalf("image: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("headers: %v", resp.Header)
	}
	if resp, _ := f.owner.fetch(imagePath(cardID, titleURL, "favicon")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a page without a favicon: %d", resp.StatusCode)
	}
	if resp, _ := f.owner.fetch(imagePath(cardID, titleURL, "bogus")); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown kind: %d", resp.StatusCode)
	}
}

func TestLinkPreviewImagesFollowCardAccess(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	address := f.site.URL + "/secret"
	cardID := f.addCard(f.todo, address)
	f.waitForPreviews(cardID, 1)
	other := f.addCard(f.todo, "Plain")

	for name, tc := range map[string]struct {
		who  *client
		card string
		want int
	}{
		"member": {f.bob, cardID, 200}, "viewer": {f.cleo, cardID, 200},
		"non-member": {f.eve, cardID, 404}, "logged out": {f.e.newClient(), cardID, 401},
		// The card must link to the address now: previews of other cards are not readable through it.
		"other card": {f.owner, other, 404},
	} {
		if resp, _ := tc.who.fetch(imagePath(tc.card, address, "image")); resp.StatusCode != tc.want {
			t.Errorf("%s: %d, want %d", name, resp.StatusCode, tc.want)
		}
	}

	// The content is public: logged-out visitors of a world board get previews and pictures too.
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, f.owner.makeWorld())
	anonymous := f.e.newClient()
	if resp, _ := anonymous.fetch(imagePath(cardID, address, "image")); resp.StatusCode != http.StatusOK {
		t.Errorf("logged out, world board: %d", resp.StatusCode)
	}
	if previews := listOf(t, anonymous.expect(http.StatusOK, "GET", "/api/cards/"+cardID, nil), "link_previews"); len(previews) != 1 {
		t.Errorf("logged-out previews: %v", previews)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"title": "No link any more"})
	if resp, _ := f.owner.fetch(imagePath(cardID, address, "image")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("after the link was removed: %d", resp.StatusCode)
	}
}

func TestLinkPreviewCacheLifetime(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	cardID := f.addCard(f.todo, f.site.URL+"/cached")
	f.waitForPreviews(cardID, 1)
	patch := func(description string) {
		f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": description})
	}

	// A fresh row is not fetched again.
	patch("a")
	patch("b")
	settle(t, "no other fetch of a fresh preview")
	if hits := f.site.hits.Load(); hits != 1 {
		t.Fatalf("%d fetches of a fresh preview, want 1", hits)
	}

	// An expired row is.
	if _, err := f.e.pool.Exec(t.Context(), `UPDATE link_previews SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	patch("c")
	waitFor(t, "the refetch", func() bool { return f.site.hits.Load() == 2 })
	var days float64
	waitFor(t, "the new expiry", func() bool {
		f.e.pool.QueryRow(t.Context(), `SELECT extract(epoch FROM expires_at - now()) / 86400 FROM link_previews`).Scan(&days)
		return days > 6
	})
	if days > 7.1 {
		t.Errorf("a fetched preview lives %.1f days, want 7", days)
	}
}

func TestFailedLinkPreviewsAreCachedForADay(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	broken := newPreviewSite(t, http.StatusInternalServerError)
	cardID := f.addCard(f.todo, broken.URL+"/down")

	var errorText string
	var days float64
	waitFor(t, "the failure row", func() bool {
		f.e.pool.QueryRow(t.Context(), `SELECT coalesce(error, ''), extract(epoch FROM expires_at - now()) / 86400 FROM link_previews`).Scan(&errorText, &days)
		return errorText != ""
	})
	if days > 1.01 || days < 0.9 {
		t.Errorf("a failure is kept %.2f days, want 1", days)
	}
	if previews := f.previews(cardID); len(previews) != 0 {
		t.Errorf("a failed fetch shows %v", previews)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": "again"})
	settle(t, "no other fetch of a failed preview")
	if hits := broken.hits.Load(); hits != 1 {
		t.Errorf("a failure was fetched %d times within a day", hits)
	}
}

func TestLinkPreviewsCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	cardID := f.addCard(f.todo, f.site.URL+"/before")
	f.waitForPreviews(cardID, 1)

	patched := f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"link_previews_enabled": false})
	if patched["link_previews_enabled"] != false {
		t.Fatalf("settings: %v", patched)
	}
	f.bob.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"link_previews_enabled": true})

	if got := f.previews(cardID); len(got) != 0 {
		t.Errorf("detail still has previews: %v", got)
	}
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if front := objsOf(t, view, "cards")[0]["link_preview"]; front != nil {
		t.Errorf("card front still has a preview: %v", front)
	}
	if resp, _ := f.owner.fetch(imagePath(cardID, f.site.URL+"/before", "image")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("image while off: %d", resp.StatusCode)
	}
	hits := f.site.hits.Load()
	f.addCard(f.todo, f.site.URL+"/after")
	settle(t, "no fetch while previews are off")
	if f.site.hits.Load() != hits {
		t.Error("a page was fetched while previews are off")
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"link_previews_enabled": true})
	if got := f.previews(cardID); len(got) != 1 {
		t.Errorf("after turning them on again: %v", got)
	}
}

func TestLinkPreviewsNeverReachTheLocalNetwork(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withWorkers(nil)) // the server's own fetcher: the guard is as in production
	site := newPreviewSite(t, http.StatusOK)
	f := newBoardFixture(e)
	f.addCard(f.todo, site.URL+"/local")

	var errorText string
	waitFor(t, "the failure row", func() bool {
		e.pool.QueryRow(t.Context(), `SELECT coalesce(error, '') FROM link_previews`).Scan(&errorText)
		return errorText != ""
	})
	if !strings.Contains(errorText, "refusing") {
		t.Errorf("error: %q", errorText)
	}
	if site.hits.Load() != 0 {
		t.Error("the loopback server was reached")
	}
}

func TestPreviewsAreCachedPerBoardAndHiddenWhenExpired(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	address := f.site.URL + "/shared"
	cardID := f.addCard(f.todo, address)
	f.waitForPreviews(cardID, 1)

	// Another board with the same address gets a fetch of its own: nothing cached for one board
	// is shown on another.
	otherBoard := createBoard(f.owner, obj{"title": "Other"})
	otherList := createList(f.owner, otherBoard, "L")
	otherCard := createCard(f.owner, otherList, address)
	f.waitForPreviews(otherCard, 1)
	var rows int
	f.e.pool.QueryRow(t.Context(), `SELECT count(*) FROM link_previews WHERE url = $1`, address).Scan(&rows)
	if hits := f.site.hits.Load(); hits != 2 || rows != 2 {
		t.Errorf("%d fetches and %d rows for one address on two boards, want 2 and 2", hits, rows)
	}

	// An entry past its expiry is hidden, with its pictures, until it is refreshed.
	if _, err := f.e.pool.Exec(t.Context(), `UPDATE link_previews SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if got := f.previews(cardID); len(got) != 0 {
		t.Errorf("an expired preview is shown: %v", got)
	}
	if resp, _ := f.owner.fetch(imagePath(cardID, address, "image")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("image of an expired preview: %d", resp.StatusCode)
	}
}

func TestFailedRefreshClearsTheOldContent(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	cardID := f.addCard(f.todo, f.site.URL+"/flaky")
	f.waitForPreviews(cardID, 1)
	if storedFiles(f.e) != 1 {
		t.Fatalf("%d files stored, want the picture", storedFiles(f.e))
	}

	f.site.status.Store(http.StatusInternalServerError)
	expire := func() {
		if _, err := f.e.pool.Exec(t.Context(), `UPDATE link_previews SET expires_at = now() - interval '1 minute'`); err != nil {
			t.Fatal(err)
		}
	}
	// Retries keep failing; the old text and picture must not come back or live on.
	for attempt := 1; attempt <= 2; attempt++ {
		expire()
		f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": fmt.Sprint("refresh ", attempt)})
		waitFor(t, "the failed refresh", func() bool { return f.site.hits.Load() == int32(1+attempt) })
		waitFor(t, "the failure entry", func() bool {
			var failures int
			f.e.pool.QueryRow(t.Context(), `SELECT count(*) FROM link_previews WHERE error IS NOT NULL AND expires_at > now()`).Scan(&failures)
			return failures == 1
		})
		var title string
		var size int64
		f.e.pool.QueryRow(t.Context(), `SELECT title, size_bytes FROM link_previews`).Scan(&title, &size)
		if title != "" || size != 0 {
			t.Errorf("attempt %d: the old content is still stored: %q, %d bytes", attempt, title, size)
		}
		if got := f.previews(cardID); len(got) != 0 {
			t.Errorf("attempt %d: stale previews shown: %v", attempt, got)
		}
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files left after the failed refreshes", got)
	}
}

func TestOneAddressIsNeverFetchedByTwoWorkersAtOnce(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	cardID := f.addCard(f.todo, f.site.URL+"/slow")
	f.waitForPreviews(cardID, 1)
	if _, err := f.e.pool.Exec(t.Context(), `UPDATE link_previews SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	f.site.hold.Store(&release)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": "first"})
	<-f.site.arrived
	// The page is being fetched and the preview is still expired, so this asks for it again.
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": "second"})
	close(release)

	waitFor(t, "the refreshed preview", func() bool {
		var isFresh bool
		f.e.pool.QueryRow(t.Context(), `SELECT bool_and(expires_at > now()) FROM link_previews`).Scan(&isFresh)
		return isFresh
	})
	// The second request runs after the first fetch and finds its result.
	settle(t, "no second fetch of a fresh preview")
	if hits := f.site.hits.Load(); hits != 2 {
		t.Errorf("%d fetches, want the first one and the refresh", hits)
	}
	if most := f.site.maxRunning.Load(); most != 1 {
		t.Errorf("%d fetches of one address at once", most)
	}
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored, want the picture", got)
	}
}

func TestBoardsHaveAFetchQuota(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t, withOptions(func(o *api.Options) { o.PreviewFetchesPerBoardHour = 2 }))
	for _, name := range []string{"/q1", "/q2", "/q3"} {
		f.addCard(f.todo, f.site.URL+name)
	}
	waitFor(t, "two fetches", func() bool { return f.site.hits.Load() >= 2 })
	settle(t, "no third fetch beyond the quota")
	if hits := f.site.hits.Load(); hits != 2 {
		t.Errorf("%d pages fetched for one board with a quota of 2", hits)
	}
}

func TestPreviewCacheEvictsTheLeastRecentlyUsed(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	oldCard := f.addCard(f.todo, f.site.URL+"/old")
	f.waitForPreviews(oldCard, 1)
	// Pretend the first entry is huge and was used long ago; the cache holds 1 MB at most.
	if _, err := f.e.pool.Exec(t.Context(), `UPDATE link_previews SET size_bytes = 600 * 1024 * 1024, last_used_at = now() - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"link_preview_cache_mb": 1})
	newCard := f.addCard(f.todo, f.site.URL+"/new")
	f.waitForPreviews(newCard, 1)
	waitFor(t, "the eviction", func() bool { return len(f.previews(oldCard)) == 0 })
	if got := f.previews(newCard); len(got) != 1 {
		t.Errorf("the newest entry was evicted: %v", got)
	}
	// Only the picture of the new entry is left in the store.
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored after the eviction, want 1", got)
	}
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"link_preview_cache_mb": 0})
}

func TestTitleOnlyLinksAreMarked(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	address := f.site.URL + "/marked"
	cardID := f.addCard(f.todo, address)
	f.waitForPreviews(cardID, 1)
	front := objOf(t, objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards")[0], "link_preview")
	if front["is_title"] != true {
		t.Errorf("a title that is only the address: %v", front)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"title": "Read", "description": address})
	f.waitForPreviews(cardID, 1)
	front = objOf(t, objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards")[0], "link_preview")
	if front["is_title"] != false {
		t.Errorf("an address in the description: %v", front)
	}
}
