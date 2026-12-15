package mcp_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// bearerTransport adds the Authorization header to every request.
type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (p *person) connectHTTP() *toolSession {
	p.stack.t.Helper()
	transport := &mcp.StreamableClientTransport{
		Endpoint:   p.stack.url + "/mcp",
		HTTPClient: &http.Client{Transport: bearerTransport{p.token}},
	}
	return startSession(p.stack.t, transport)
}

func TestMCPEndpointNeedsAValidToken(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")

	for name, authorization := range map[string]string{
		"none":      "",
		"not ours":  "Bearer nope",
		"bad token": "Bearer lanes_wrong",
		"basic":     "Basic " + ada.token,
	} {
		req, err := http.NewRequest("POST", s.url+"/mcp", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		// The session cookie must not stand in for a token.
		resp, err := ada.browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
			t.Errorf("%s: status %d, want 401 with WWW-Authenticate", name, resp.StatusCode)
		}
	}
}

func TestMCPEndpointRunsTheToolsAsTheTokenUser(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bob := s.register("bob")
	adaTools, bobTools := ada.connectHTTP(), bob.connectHTTP()

	boardID := str(adaTools.call("create_board", obj{"title": "Over HTTP", "visibility": "private"}), "id")
	listID := str(adaTools.call("create_list", obj{"board": "Over HTTP", "title": "Todo"}), "id")
	adaTools.call("create_card", obj{"board": boardID, "list": "Todo", "title": "First"})
	if view := adaTools.call("get_board", obj{"board": boardID}); len(list(list(view, "lists")[0], "cards")) != 1 {
		t.Fatalf("get_board: %v", view)
	}

	if got := list(bobTools.call("list_boards", nil), "boards"); len(got) != 0 {
		t.Fatalf("bob sees %v", got)
	}
	failure := bobTools.fails("create_card", obj{"board": boardID, "list": listID, "title": "Intruder"})
	if !strings.Contains(failure, "not found") && !strings.Contains(failure, "not allowed") {
		t.Fatalf("bob creates a card: %q", failure)
	}
	if strings.Contains(failure, bob.token) {
		t.Fatalf("token leaked: %q", failure)
	}
}

func TestTokensStayOutOfAdminRoutesAndMCPHasNoAdminTools(t *testing.T) {
	s := newStack(t)
	admin := s.register("admin") // the first account is instance admin

	req, err := http.NewRequest("GET", s.url+"/api/admin/users", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+admin.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("admin route with a token: %d", resp.StatusCode)
	}

	tools, err := admin.connectHTTP().session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) < 18 {
		t.Fatalf("only %d tools", len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "admin") || strings.Contains(tool.Name, "token") {
			t.Errorf("tool %s should not exist", tool.Name)
		}
	}
}
