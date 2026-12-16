package mcp_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

// The API only answers with dated cards when asked for a range, but the tool must not panic on a
// card without a due date if that ever changes.
func TestListDueCardsSkipsCardsWithoutDueDate(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"cards":[
			{"id":"1","title":"Dated","due_at":"2026-12-31T00:00:00Z"},
			{"id":"2","title":"Undated","due_at":null}]}`))
	}))
	t.Cleanup(api.Close)
	server := lanesmcp.NewServer(lanesmcp.FixedClient(lanesmcp.NewClient(api.URL, "token")))
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverSide, nil); err != nil {
		t.Fatal(err)
	}
	tools := startSession(t, clientSide)

	due := list(tools.call("list_due_cards", obj{"from": "2026-12-01", "to": "2027-01-01"}), "cards")
	if len(due) != 1 || str(due[0], "title") != "Dated" {
		t.Fatalf("list_due_cards: %v", due)
	}
}
