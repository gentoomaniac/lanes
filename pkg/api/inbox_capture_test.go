package api_test

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
)

// addToInbox adds a card and returns its id.
func addToInbox(c *client, fields obj) string {
	c.t.Helper()
	return id(c.expect(http.StatusCreated, "POST", "/api/inbox/cards", fields))
}

// inboxTitles are the titles of the open cards of the inbox, in the order the page shows them.
func inboxTitles(c *client) []string {
	c.t.Helper()
	var titles []string
	for _, card := range objsOf(c.t, c.expect(http.StatusOK, "GET", "/api/inbox", nil), "cards") {
		titles = append(titles, strOf(c.t, card, "title"))
	}
	return titles
}

func TestReadingAnUnusedInboxMakesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	view := ada.expect(http.StatusOK, "GET", "/api/inbox", nil)
	if view["board_id"] != nil || view["list_id"] != nil || len(listOf(t, view, "cards")) != 0 || view["archived_count"] != float64(0) {
		t.Errorf("an inbox that was never used: %v", view)
	}
	if n := e.count(`SELECT count(*) FROM boards WHERE kind = 'inbox'`); n != 0 {
		t.Errorf("%d inbox boards after a read, want none", n)
	}
	e.register("bob").expect(http.StatusOK, "GET", "/api/inbox", nil)
}

func TestCardsAreAddedOnTopByDefault(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	first := ada.expect(http.StatusCreated, "POST", "/api/inbox/cards", obj{"title": "  first  ", "description": "**details**"})
	if first["title"] != "first" || first["description"] != "**details**" || first["ref"] != "" || first["number"] != float64(1) {
		t.Errorf("the first card: %v", first)
	}
	addToInbox(ada, obj{"title": "second"})
	addToInbox(ada, obj{"title": "last", "placement": "bottom"})
	addToInbox(ada, obj{"title": "third", "placement": "top"})
	if got := inboxTitles(ada); !slices.Equal(got, []string{"third", "second", "first", "last"}) {
		t.Errorf("the inbox shows %v", got)
	}

	view := ada.expect(http.StatusOK, "GET", "/api/inbox", nil)
	if view["board_id"] == nil || view["list_id"] == nil {
		t.Errorf("the ids of the inbox are missing: %v", view)
	}
	if n := e.count(`SELECT count(*) FROM boards WHERE kind = 'inbox'`); n != 1 {
		t.Errorf("%d inbox boards, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM chat_channels WHERE board_id = $1`, view["board_id"]); n != 0 {
		t.Errorf("the inbox has %d chat channels, want none", n)
	}

	// Archived cards leave the list and are kept under their own listing.
	archivedID := strOf(t, objsOf(t, view, "cards")[0], "id")
	ada.expect(http.StatusOK, "PATCH", "/api/cards/"+archivedID, obj{"archived": true})
	if got := inboxTitles(ada); !slices.Equal(got, []string{"second", "first", "last"}) {
		t.Errorf("the inbox shows %v after an archive", got)
	}
	archived := ada.expect(http.StatusOK, "GET", "/api/inbox?archived=true", nil)
	if cards := objsOf(t, archived, "cards"); len(cards) != 1 || cards[0]["title"] != "third" || archived["archived_count"] != float64(1) {
		t.Errorf("archived cards: %v", archived)
	}
	// The badge of the top bar counts the open cards, and only of the caller's own inbox.
	if count := ada.expect(http.StatusOK, "GET", "/api/me", nil)["inbox_count"]; count != float64(3) {
		t.Errorf("inbox_count %v, want 3", count)
	}
	if count := e.register("bob").expect(http.StatusOK, "GET", "/api/me", nil)["inbox_count"]; count != float64(0) {
		t.Errorf("inbox_count of somebody else %v, want 0", count)
	}
}

func TestTheListingCarriesAnExcerptAndACardItsBoardKind(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	long := strings.Repeat("word ", 100)
	card := addToInbox(ada, obj{"title": "with text", "description": long})
	addToInbox(ada, obj{"title": "without"})
	cards := objsOf(t, ada.expect(http.StatusOK, "GET", "/api/inbox", nil), "cards")
	if cards[0]["description_excerpt"] != "" || cards[1]["description_excerpt"] != long[:200] {
		t.Errorf("excerpts %q and %q", cards[0]["description_excerpt"], cards[1]["description_excerpt"])
	}

	if kind := ada.expect(http.StatusOK, "GET", "/api/cards/"+card, nil)["board_kind"]; kind != "inbox" {
		t.Errorf("board_kind of an inbox card: %v", kind)
	}
	ordinary := createCard(ada, createList(ada, createBoard(ada, obj{"title": "Plans"}), "To do"), "ordinary")
	if kind := ada.expect(http.StatusOK, "GET", "/api/cards/"+ordinary, nil)["board_kind"]; kind != "board" {
		t.Errorf("board_kind of a card of a board: %v", kind)
	}
}

func TestInboxesAreEachPersons(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	addToInbox(ada, obj{"title": "mine"})
	addToInbox(bob, obj{"title": "his"})
	if got := inboxTitles(ada); !slices.Equal(got, []string{"mine"}) {
		t.Errorf("ada's inbox shows %v", got)
	}
	if got := inboxTitles(bob); !slices.Equal(got, []string{"his"}) {
		t.Errorf("bob's inbox shows %v", got)
	}
	if n := e.count(`SELECT count(*) FROM boards WHERE kind = 'inbox'`); n != 2 {
		t.Errorf("%d inbox boards, want 2", n)
	}
}

func TestConcurrentFirstAddsMakeOneInbox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	const adds = 8
	statuses := make([]int, adds)
	numbers := make([]float64, adds)
	var wg sync.WaitGroup
	for i := range adds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var card obj
			statuses[i] = ada.do("POST", "/api/inbox/cards", obj{"title": "card"}, &card)
			numbers[i], _ = card["number"].(float64)
		}()
	}
	wg.Wait()
	for i, status := range statuses {
		if status != http.StatusCreated {
			t.Errorf("add %d: status %d", i, status)
		}
	}
	slices.Sort(numbers)
	for i, number := range numbers {
		if number != float64(i+1) {
			t.Errorf("card numbers %v, want 1 to %d", numbers, adds)
			break
		}
	}
	if boards, lists := e.count(`SELECT count(*) FROM boards WHERE kind = 'inbox'`), e.count(`SELECT count(*) FROM lists l JOIN boards b ON b.id = l.board_id WHERE b.kind = 'inbox'`); boards != 1 || lists != 1 {
		t.Errorf("%d inbox boards with %d lists, want 1 and 1", boards, lists)
	}
}

func TestInboxCardsHaveTheLimitsOfCards(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(func(o *api.Options) {
		o.Budgets = budgets.Default()
		o.Budgets.OpenCardsPerBoard = 2
	}))
	ada := e.register("ada")
	for body, want := range map[string]string{
		`title`: strings.Repeat("a", 513), `description`: strings.Repeat("a", 65537),
	} {
		fields := obj{"title": "ok", body: want}
		ada.expect(http.StatusBadRequest, "POST", "/api/inbox/cards", fields)
	}
	ada.expect(http.StatusBadRequest, "POST", "/api/inbox/cards", obj{"title": "  "})
	ada.expect(http.StatusBadRequest, "POST", "/api/inbox/cards", obj{"title": "x", "placement": "middle"})
	if n := e.count(`SELECT count(*) FROM boards WHERE kind = 'inbox'`); n != 0 {
		t.Errorf("a refused request made %d inboxes", n)
	}
	addToInbox(ada, obj{"title": strings.Repeat("a", 512), "description": strings.Repeat("a", 65536)})
	one := addToInbox(ada, obj{"title": "one"})
	ada.expect(http.StatusBadRequest, "POST", "/api/inbox/cards", obj{"title": "too many"})
	// Archived cards make room, and unarchiving needs room again.
	ada.expect(http.StatusOK, "PATCH", "/api/cards/"+one, obj{"archived": true})
	addToInbox(ada, obj{"title": "two"})
	ada.expect(http.StatusBadRequest, "PATCH", "/api/cards/"+one, obj{"archived": false})
}

// TestAPastedAddressIsTheTitleAsItIs: the server never fetches anything for an inbox card.
func TestAPastedAddressIsTheTitleAsItIs(t *testing.T) {
	t.Parallel()
	site := newPreviewSite(t, http.StatusOK)
	e := newEnv(t, withWorkers(localFetcher()))
	ada := e.register("ada")
	address := site.URL + "/article?utm=1"
	card := ada.expect(http.StatusCreated, "POST", "/api/inbox/cards", obj{"title": address, "description": address})
	if card["title"] != address || len(listOf(t, card, "link_previews")) != 0 || len(listOf(t, card, "pending_link_previews")) != 0 {
		t.Errorf("the card of an address: %v", card)
	}
	ada.expect(http.StatusOK, "PATCH", "/api/cards/"+id(card), obj{"description": address + "/other"})
	settle(t, "any preview job to run")
	if hits := site.hits.Load(); hits != 0 {
		t.Errorf("%d requests for the address, want none", hits)
	}
}

func TestTokensAndBotsAndTheInbox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	writeToken := createToken(t, ada, "write", nil)
	readToken := strOf(t, ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "read", "scope": "read"}), "token")
	_, botToken := newBot(t, e, ada, "Helper", "")

	if status, card := e.withToken(writeToken, "POST", "/api/inbox/cards", obj{"title": "from a token"}); status != http.StatusCreated {
		t.Fatalf("a write token adds: %d %v", status, card)
	}
	if status, _ := e.withToken(readToken, "POST", "/api/inbox/cards", obj{"title": "no"}); status != http.StatusForbidden {
		t.Errorf("a read token adds: %d, want 403", status)
	}
	if status, view := e.withToken(readToken, "GET", "/api/inbox", nil); status != http.StatusOK || len(listOf(t, view, "cards")) != 1 {
		t.Errorf("a read token lists: %d %v", status, view)
	}
	for _, request := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/inbox", nil},
		{"POST", "/api/inbox/cards", obj{"title": "from a bot"}},
	} {
		if status, _ := e.withToken(botToken, request.method, request.path, request.body); status != http.StatusForbidden {
			t.Errorf("a bot token on %s %s: %d, want 403", request.method, request.path, status)
		}
	}
	if got := inboxTitles(ada); !slices.Equal(got, []string{"from a token"}) {
		t.Errorf("the inbox shows %v", got)
	}
	if n := e.count(`SELECT count(*) FROM boards WHERE kind = 'inbox'`); n != 1 {
		t.Errorf("%d inbox boards, want 1", n)
	}
}

// TestInboxFilesCountAgainstTheQuota: a file of an inbox card is the uploader's storage like any.
func TestInboxFilesCountAgainstTheQuota(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	ada.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"storage_limit_mb": 1})
	card := addToInbox(ada, obj{"title": "files"})
	path := "/api/cards/" + card + "/attachments"

	ada.uploadOK(path, "a.txt", quotaFile())
	if used, _ := storageOf(ada); used != 600<<10 {
		t.Errorf("usage %v after an upload to the inbox, want it counted", used)
	}
	if status, _ := ada.upload(path, "b.txt", quotaFile()); status != http.StatusForbidden {
		t.Errorf("an upload over the quota: %d, want 403", status)
	}
}
