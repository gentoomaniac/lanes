package api_test

import (
	"net/http"
	"net/url"
	"testing"
)

func (f boardFixture) archivedTitles(kind, query string) (titles []string, next any) {
	page := f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived?kind="+kind+"&"+query, nil)
	for _, item := range page[kind].([]any) {
		titles = append(titles, strOf(f.owner.t, item.(obj), "title"))
	}
	return titles, page["next"]
}

func TestShowArchiveLaneIsABoardSettingForEditors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor, viewer := e.register("editor"), e.register("viewer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": editor.id, "role": "editor"})
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": viewer.id, "role": "viewer"})
	stream := f.owner.mustOpenStream(f.boardID)

	if objOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board")["show_archive_lane"] != false {
		t.Fatal("the archive lane starts hidden")
	}
	viewer.expectStatus(http.StatusForbidden, "PATCH", f.boardViewPath, obj{"show_archive_lane": true})
	if editor.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"show_archive_lane": true})["show_archive_lane"] != true {
		t.Fatal("an editor can show the lane")
	}
	if got := stream.next(); got["type"] != "board.updated" {
		t.Fatalf("event: %v", got)
	}
	if objOf(t, viewer.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board")["show_archive_lane"] != true {
		t.Fatal("the setting is the board's, for everybody")
	}
}

func TestShowCoversIsABoardSettingForEditors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor, viewer := e.register("editor"), e.register("viewer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": editor.id, "role": "editor"})
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": viewer.id, "role": "viewer"})
	stream := f.owner.mustOpenStream(f.boardID)

	if objOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board")["show_covers"] != true {
		t.Fatal("covers are shown on a new board")
	}
	viewer.expectStatus(http.StatusForbidden, "PATCH", f.boardViewPath, obj{"show_covers": false})
	if editor.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"show_covers": false})["show_covers"] != false {
		t.Fatal("an editor can hide the covers")
	}
	if got := stream.next(); got["type"] != "board.updated" {
		t.Fatalf("event: %v", got)
	}
	if objOf(t, viewer.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board")["show_covers"] != false {
		t.Fatal("the setting is the board's, for everybody")
	}
	listing := f.owner.expect(http.StatusOK, "GET", "/api/boards", nil)
	for _, entry := range listOf(t, listing, "personal") {
		if entry.(obj)["show_covers"] != false {
			t.Fatalf("the board listing lacks the setting: %v", entry)
		}
	}
}

func TestArchivedSearchAndPagination(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	for _, title := range []string{"apple pie", "banana 100%", "cherry", "date"} {
		card := f.addCard(f.todo, title)
		f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})
	}
	f.addCard(f.todo, "still open")
	for _, title := range []string{"Old A", "Old B", "Old C"} {
		createList(f.owner, f.boardID, title)
	}
	lists := listOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "lists")
	for _, l := range lists[2:] {
		f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+id(l.(obj)), obj{"archived": true})
	}

	got, next := f.archivedTitles("cards", "")
	if len(got) != 4 || got[0] != "date" || got[3] != "apple pie" || next != nil {
		t.Fatalf("newest archived first: %v, next %v", got, next)
	}
	if got, _ := f.archivedTitles("cards", "q="+url.QueryEscape("PIE")); len(got) != 1 || got[0] != "apple pie" {
		t.Fatalf("search ignores case: %v", got)
	}
	if got, _ := f.archivedTitles("cards", "q="+url.QueryEscape("%")); len(got) != 1 || got[0] != "banana 100%" {
		t.Fatalf("a percent sign is literal: %v", got)
	}

	var all []string
	cursor := ""
	for pages := 0; ; pages++ {
		got, next := f.archivedTitles("cards", "limit=3&before="+url.QueryEscape(cursor))
		all = append(all, got...)
		if next == nil {
			if pages != 1 {
				t.Fatalf("four cards in pages of three take two pages, took %d", pages+1)
			}
			break
		}
		cursor = next.(string)
	}
	if len(all) != 4 || all[0] != "date" || all[3] != "apple pie" {
		t.Fatalf("pages: %v", all)
	}

	got, next = f.archivedTitles("lists", "limit=2")
	if len(got) != 2 || got[0] != "Old A" || next == nil {
		t.Fatalf("lists page: %v, next %v", got, next)
	}
	got, next = f.archivedTitles("lists", "limit=2&before="+url.QueryEscape(next.(string)))
	if len(got) != 1 || got[0] != "Old C" || next != nil {
		t.Fatalf("lists last page: %v, next %v", got, next)
	}

	f.owner.expect(http.StatusBadRequest, "GET", f.boardViewPath+"/archived?kind=cards&limit=201", nil)
	f.owner.expect(http.StatusBadRequest, "GET", f.boardViewPath+"/archived?kind=cards&before=nonsense", nil)
}

func TestArchivedCardsShowWhoArchivedThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "gone")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})

	item := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived?kind=cards", nil), "cards")[0]
	if item["list_title"] != "To do" || objOf(t, item, "archived_by")["user_id"] != f.owner.id || item["archived_at"] == nil {
		t.Fatalf("archived card: %v", item)
	}
}

func TestRestoreFallsBackToTheFirstOpenList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.done, "in a closed list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"archived": true})

	if got := f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": false})["list_id"]; got != f.todo {
		t.Fatalf("restored into %v, want the first open list %v", got, f.todo)
	}
	if got := f.cardTitles(f.todo); len(got) != 1 || got[0] != "in a closed list" {
		t.Fatalf("restored card is on the board: %v", got)
	}

	open := f.addCard(f.todo, "stays")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+open, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+open, obj{"archived": false})
	if got := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+open, nil)["list_id"]; got != f.todo {
		t.Fatalf("a card whose list is open is restored in place: %v", got)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": true})
	f.owner.expect(http.StatusConflict, "PATCH", "/api/cards/"+card, obj{"archived": false})
}

func TestViewersCannotRestoreOrDeleteArchivedCards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer := e.register("viewer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": viewer.id, "role": "viewer"})
	card := f.addCard(f.todo, "closed")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})

	if got := listOf(t, viewer.expect(http.StatusOK, "GET", f.boardViewPath+"/archived?kind=cards", nil), "cards"); len(got) != 1 {
		t.Fatalf("viewers read the archive: %v", got)
	}
	viewer.expectStatus(http.StatusForbidden, "PATCH", "/api/cards/"+card, obj{"archived": false})
	viewer.expectStatus(http.StatusForbidden, "DELETE", "/api/cards/"+card, nil)
	viewer.expectStatus(http.StatusForbidden, "PATCH", "/api/lists/"+f.todo, obj{"archived": false})
}

func TestArchivedWithoutKindReturnsEverythingAsBefore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	closed := f.addCard(f.todo, "closed itself")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+closed, obj{"archived": true})
	f.addCard(f.done, "in a closed list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"archived": true})

	archived := f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived", nil)
	cards := listOf(t, archived, "cards")
	if len(listOf(t, archived, "lists")) != 1 || len(cards) != 2 || archived["next"] != nil || archived["truncated"] != false {
		t.Fatalf("everything is returned: %v", archived)
	}
	for _, c := range cards {
		if c.(obj)["list_title"] == nil || c.(obj)["archived_at"] == nil {
			t.Fatalf("card without the new fields: %v", c)
		}
	}
}

func TestArchivedCardsSayWhetherTheViewerWatchesThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	watched, other := f.addCard(f.todo, "watched"), f.addCard(f.todo, "other")
	// Creating a card watches it by default.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+other+"/watch", nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+watched, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+other, obj{"archived": true})

	page := f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived?kind=cards", nil)
	for _, card := range objsOf(t, page, "cards") {
		if want := id(card) == watched; card["watching"] != want {
			t.Errorf("archived card %v: watching %v, want %v", card["title"], card["watching"], want)
		}
	}
}
