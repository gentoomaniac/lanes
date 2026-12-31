package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// withAlias makes 149 on board A the old reference of the card, as a move leaves it.
func (f moveHistoryFixture) withAlias() moveHistoryFixture {
	f.exec(`INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 149, $2)`, f.boardA, f.card)
	return f
}

// answerOf is everything a client can tell two answers apart by: status, body and the headers
// that are not about the moment.
func answerOf(c *client, path string) string {
	c.t.Helper()
	var body obj
	status, resp := c.send("GET", path, nil, true, &body)
	return fmt.Sprintf("%d %v %q %q", status, body, resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"))
}

func TestAnOldReferenceResolvesForReadersOfTheCardOnItsNewBoard(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t).withAlias()
	oldRef := f.slugA + "-149"

	for name, path := range map[string]string{"slug": "/api/refs/" + oldRef, "lower case": "/api/refs/" + strings.ToLower(oldRef), "number": "/api/refs/149?board_id=" + f.boardA} {
		got := f.dstOnly.expect(http.StatusOK, "GET", path, nil)
		card := objOf(t, got, "card")
		if got["board_id"] != f.boardB || got["slug"] != f.slugB || card["id"] != f.card || card["ref"] != f.refB() || card["number"] != float64(123) {
			t.Errorf("%s: a reader of the new board gets %v, want the card on its new board", name, got)
		}
	}
	// The live reference is the same card.
	if live := f.dstOnly.expect(http.StatusOK, "GET", "/api/refs/"+f.refB(), nil); objOf(t, live, "card")["id"] != f.card {
		t.Errorf("the new reference: %v", live)
	}
	f.both.expectStatus(http.StatusOK, "GET", "/api/refs/"+oldRef, nil)
}

// TestAnOldReferenceIsTheAnswerOfAnUnknownNumberForEverybodyElse: nobody learns from the answer
// that a card moved or where, so the answer, headers included, is the one for a number that
// never was.
func TestAnOldReferenceIsTheAnswerOfAnUnknownNumberForEverybodyElse(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t).withAlias()
	stranger := f.e.register("stranger")
	for name, reader := range map[string]*client{"an editor of the old board only": f.srcOnly, "somebody with no role": stranger, "a visitor": f.e.newClient()} {
		for _, form := range []struct{ asked, control string }{
			{"/api/refs/" + f.slugA + "-149", "/api/refs/" + f.slugA + "-148"},
			{"/api/refs/149?board_id=" + f.boardA, "/api/refs/148?board_id=" + f.boardA},
		} {
			got, want := answerOf(reader, form.asked), answerOf(reader, form.control)
			if got != want {
				t.Errorf("%s asks %s: %s, want the answer for an unknown number: %s", name, form.asked, got, want)
			}
			if !strings.HasPrefix(got, "404") {
				t.Errorf("%s asks %s: %s, want a 404", name, form.asked, got)
			}
		}
	}
}

func TestOnlyTheBareNumberResolvesForAReaderOfAWorldBoard(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t).withAlias()
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardB, obj{"visibility": "world"})
	stranger := f.e.register("stranger")

	// As on any board: a slug needs a role, a number on a board the caller names needs only read access.
	stranger.expectStatus(http.StatusNotFound, "GET", "/api/refs/"+f.slugA+"-149", nil)
	got := stranger.expect(http.StatusOK, "GET", "/api/refs/149?board_id="+f.boardA, nil)
	if objOf(t, got, "card")["id"] != f.card {
		t.Errorf("a reader of the world board by the old number: %v", got)
	}
	f.e.newClient().expectStatus(http.StatusNotFound, "GET", "/api/refs/149?board_id="+f.boardA, nil)
}

func TestSearchFindsAMovedCardByItsOldReferenceForItsReadersOnly(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t).withAlias()
	found := func(c *client, query string, boardID string) []string {
		path := "/api/search?q=" + url.QueryEscape(query)
		if boardID != "" {
			path += "&board_id=" + boardID
		}
		var ids []string
		for _, hit := range c.expectList(http.StatusOK, "GET", path, nil) {
			ids = append(ids, id(hit))
			if hit["ref"] != f.refB() {
				t.Errorf("%q found the card with the reference %v, want the live one %s", query, hit["ref"], f.refB())
			}
		}
		return ids
	}
	for _, query := range []string{f.slugA + "-149", "#" + strings.ToLower(f.slugA) + "-149"} {
		if ids := found(f.dstOnly, query, ""); len(ids) != 1 || ids[0] != f.card {
			t.Errorf("%q for a reader of the new board: %v", query, ids)
		}
		if ids := found(f.srcOnly, query, ""); len(ids) != 0 {
			t.Errorf("%q for an editor of the old board only: %v", query, ids)
		}
	}
	if ids := found(f.dstOnly, "149", f.boardA); len(ids) != 1 || ids[0] != f.card {
		t.Errorf("a number on the old board for a reader of the new one: %v", ids)
	}
	if ids := found(f.srcOnly, "149", f.boardA); len(ids) != 0 {
		t.Errorf("a number on the old board for an editor of it: %v", ids)
	}
}

// mcpSessionOf connects an MCP client with the caller's own token, like `lanes mcp` does.
func mcpSessionOf(t *testing.T, c *client) *mcp.ClientSession {
	t.Helper()
	token := strOf(t, c.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "mcp", "expires_in_days": nil}), "token")
	return connectMCP(t, c.url, token)
}

func TestMCPResolvesAnOldReferenceForReadersOfTheCardOnItsNewBoard(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t).withAlias()
	oldRef := f.slugA + "-149"

	reader := mcpSessionOf(t, f.dstOnly)
	result, err := reader.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_card", Arguments: obj{"card_id": oldRef}})
	if err != nil || result.IsError {
		t.Fatalf("get_card %s: %v %v", oldRef, err, result)
	}
	if card, _ := result.StructuredContent.(map[string]any); card["id"] != f.card || card["ref"] != f.refB() {
		t.Errorf("get_card by the old reference: %v", result.StructuredContent)
	}
	resource, err := reader.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "lanes://card/" + oldRef})
	if err != nil || len(resource.Contents) != 1 || !strings.Contains(resource.Contents[0].Text, f.card) {
		t.Errorf("the resource of the old reference: %v %v", resource, err)
	}

	other := mcpSessionOf(t, f.srcOnly)
	failure := func(card string) string {
		result, err := other.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_card", Arguments: obj{"card_id": card}})
		if err != nil || !result.IsError {
			t.Fatalf("get_card %s for an editor of the old board only: %v %v", card, err, result)
		}
		return result.Content[0].(*mcp.TextContent).Text
	}
	if got, want := failure(oldRef), strings.ReplaceAll(failure(f.slugA+"-148"), "-148", "-149"); got != want {
		t.Errorf("an old reference of a card the caller cannot read: %q, want the answer for an unknown one: %q", got, want)
	}
	if _, err := other.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "lanes://card/" + oldRef}); err == nil {
		t.Error("the resource of an old reference of a card the caller cannot read was served")
	}
}
