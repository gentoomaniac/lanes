package mcp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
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

	boardID := str(adaTools.call("create_board", obj{"title": "Over HTTP", "visibility": "members"}), "id")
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

func TestMCPRequestEndsWhenTheAPIStalls(t *testing.T) {
	stalled := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	handler := lanesmcp.NewHTTPHandler(stalled, 100*time.Millisecond, func(*http.Request) string { return "" })

	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer lanes_x")
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(recorder, req)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the request hangs while the API stalls")
	}
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", recorder.Code)
	}
}

// The API behind /mcp sees the caller's address on the token check and on every call a tool
// makes, not an empty one.
func TestMCPCallsCarryTheCallersAddress(t *testing.T) {
	var seen []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.RemoteAddr)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	})
	handler := lanesmcp.NewHTTPHandler(api, time.Second, func(*http.Request) string { return "203.0.113.7" })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	transport := &mcp.StreamableClientTransport{
		Endpoint:   server.URL,
		HTTPClient: &http.Client{Transport: bearerTransport{"lanes_x"}},
	}
	startSession(t, transport).try("list_boards", obj{})

	if len(seen) < 2 {
		t.Fatalf("the API saw %d calls, want the token check and the tool call", len(seen))
	}
	for _, address := range seen {
		if address != "203.0.113.7" {
			t.Errorf("the API saw remote address %q", address)
		}
	}
}

// deadlineRecorder is a ResponseWriter that, like the server's, supports read deadlines.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadline time.Time
}

func (d *deadlineRecorder) SetReadDeadline(t time.Time) error {
	d.readDeadline = t
	return nil
}

// The server has no read timeout of its own, so the handler must put one on the connection
// itself, or a client can trickle the body of a request for as long as it likes.
func TestMCPBodiesHaveAReadDeadline(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	handler := lanesmcp.NewHTTPHandler(api, time.Minute, func(*http.Request) string { return "" })
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}

	handler.ServeHTTP(w, httptest.NewRequest("POST", "/mcp", strings.NewReader(`{}`)))

	if until := time.Until(w.readDeadline); until < 50*time.Second || until > time.Minute {
		t.Errorf("read deadline is in %v, want about a minute", until)
	}
}
