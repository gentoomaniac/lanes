package mcp_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/mcp_responses.json from the current answers of /mcp")

// goldenResponse is what /mcp answered: everything a client of it can see but the date.
type goldenResponse struct {
	Name    string
	Status  int
	Headers map[string]string
	Body    string
}

// Polling is not touched by live updates: /mcp answers a representative set of requests byte for
// byte as it did before /mcp/live existed. The golden file was recorded from the code of that
// time (go test ./pkg/mcp -run PollingStaysAsItWas -update-golden). An intended change to /mcp
// needs the file recorded again with that flag, and the new file reviewed like code.
func TestPollingStaysAsItWas(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bearer := "Bearer " + ada.token
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}`
	call := func(id int, method, params string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params)
	}
	exchanges := []struct {
		name, method, authorization, version, mcpMethod, body string
	}{
		{"initialize", "POST", bearer, "", "", initialize},
		{"tools/list", "POST", bearer, "2025-06-18", "", call(2, "tools/list", `{}`)},
		{"resources/list", "POST", bearer, "2025-06-18", "", call(3, "resources/list", `{}`)},
		{"resources/templates/list", "POST", bearer, "2025-06-18", "", call(4, "resources/templates/list", `{}`)},
		{"prompts/list", "POST", bearer, "2025-06-18", "", call(5, "prompts/list", `{}`)},
		{"list_boards", "POST", bearer, "2025-06-18", "", call(6, "tools/call", `{"name":"list_boards","arguments":{}}`)},
		{"resources/subscribe", "POST", bearer, "2025-06-18", "", call(7, "resources/subscribe", `{"uri":"lanes://inbox"}`)},
		{"modern tools/list", "POST", bearer, "2026-07-28", "tools/list", call(8, "tools/list", `{`+modernMeta+`}`)},
		{"modern subscriptions/listen", "POST", bearer, "2026-07-28", "subscriptions/listen", call(9, "subscriptions/listen", `{"notifications":{"resourceSubscriptions":["lanes://inbox"]},`+modernMeta+`}`)},
		{"GET", "GET", bearer, "", "", ""},
		{"DELETE", "DELETE", bearer, "", "", ""},
		{"no token", "POST", "", "", "", initialize},
		{"bad token", "POST", "Bearer lanes_wrong", "", "", initialize},
	}

	got := make([]goldenResponse, len(exchanges))
	for i, e := range exchanges {
		req, err := http.NewRequest(e.method, s.url+"/mcp", strings.NewReader(e.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for name, value := range map[string]string{"Authorization": e.authorization, "Mcp-Protocol-Version": e.version, "Mcp-Method": e.mcpMethod} {
			if value != "" {
				req.Header.Set(name, value)
			}
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		headers := map[string]string{}
		for name, values := range resp.Header {
			if name != "Date" {
				headers[name] = strings.Join(values, ",")
			}
		}
		got[i] = goldenResponse{e.name, resp.StatusCode, headers, string(body)}
	}

	const path = "testdata/mcp_responses.json"
	if *updateGolden {
		data, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want []goldenResponse
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Fatalf("%d answers, golden has %d", len(got), len(want))
	}
	for i := range want {
		if want[i].Status != got[i].Status || want[i].Body != got[i].Body || !maps.Equal(want[i].Headers, got[i].Headers) {
			t.Errorf("%s changed:\nwant %d %v %q\ngot  %d %v %q", want[i].Name,
				want[i].Status, want[i].Headers, want[i].Body, got[i].Status, got[i].Headers, got[i].Body)
		}
	}
}
