package mcp_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

// connectLiveHTTP is a client of /mcp/live on the stack's whole mux.
func (s *stack) connectLiveHTTP(token string) *liveSession {
	s.t.Helper()
	return s.connectLiveHTTPAt(s.url, token)
}

// connectLiveHTTPAt is a client of the /mcp/live at the server url.
func (s *stack) connectLiveHTTPAt(url, token string) *liveSession {
	s.t.Helper()
	return connectLiveHTTPClient(s.t, url, token)
}

func connectLiveHTTPClient(t *testing.T, url, token string) *liveSession {
	t.Helper()
	ls := &liveSession{ended: map[string]error{}}
	session, err := ls.newClient().Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   url + "/mcp/live",
		HTTPClient: &http.Client{Transport: bearerTransport{token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	ls.toolSession = &toolSession{t: t, session: session}
	return ls
}

// mountLive serves /mcp/live of a handler of its own next to the stack's API, so that the test can
// look at what the handler holds. The server can be closed by the test.
func (s *stack) mountLive() (server *httptest.Server, registry *lanesmcp.LiveRegistry) {
	s.t.Helper()
	return s.mountLiveOn(nil)
}

// mountLiveOn is mountLive on the listener, or on a new one when it is nil.
func (s *stack) mountLiveOn(listener net.Listener) (*httptest.Server, *lanesmcp.LiveRegistry) {
	s.t.Helper()
	live, registry := lanesmcp.NewLiveHandlerWithRegistry(s.handler, time.Minute, func(*http.Request) string { return "" })
	mux := http.NewServeMux()
	mux.Handle("/mcp/live", live)
	mux.Handle("/", s.handler)
	server := httptest.NewUnstartedServer(mux)
	if listener != nil {
		server.Listener.Close()
		server.Listener = listener
	}
	server.Start()
	s.t.Cleanup(server.Close)
	return server, registry
}

// expectHeld waits for the registry to hold the listens and feeds.
func expectHeld(t *testing.T, registry *lanesmcp.LiveRegistry, wantListens, wantFeeds int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		listens, feeds := registry.Held()
		if listens == wantListens && feeds == wantFeeds {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the registry holds %d listens and %d feeds, want %d and %d", listens, feeds, wantListens, wantFeeds)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// expectListenEnded waits for the listen of the URI to end and returns the error it ended with.
func (ls *liveSession) expectListenEnded(uri string) error {
	ls.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ls.mu.Lock()
		err, hasEnded := ls.ended[uri]
		ls.mu.Unlock()
		if hasEnded {
			return err
		}
		if time.Now().After(deadline) {
			ls.t.Fatalf("the listen of %s did not end", uri)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}`

// listenRequest is a subscriptions/listen POST for the URIs, the way a client of 2026-07-28 sends it.
func listenRequest(t *testing.T, url, token string, uris ...string) *http.Request {
	t.Helper()
	quoted, err := json.Marshal(uris)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{"notifications":{"resourceSubscriptions":%s},%s}}`, quoted, modernMeta)
	req, err := http.NewRequestWithContext(t.Context(), "POST", url+"/mcp/live", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	return req
}

// replaceBody gives the request another body.
func replaceBody(req *http.Request, body string) {
	req.Body = io.NopCloser(strings.NewReader(body))
	req.ContentLength = int64(len(body))
	req.GetBody = nil
}

// answerOf sends the request and returns the status and the whole body.
func answerOf(t *testing.T, client *http.Client, req *http.Request) (int, string) {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestTheLiveEndpointTellsWhatChanges(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, cardID := sampleBoard(editor)
	live := s.connectLiveHTTP(ada.token)

	// The token reaches the subscribe handler, and the notification reaches the listen, which
	// has no session of its own beyond the request.
	boardURI, cardURI := "lanes://board/"+boardID, "lanes://card/"+cardID
	live.subscribe(boardURI, cardURI)
	editor.call("add_comment", obj{"card_id": cardID, "body": "hello"})
	live.expectUpdate(boardURI)
	live.expectUpdate(cardURI)
}

// The live endpoint is a stateless server of 2026-07-28 and later, and nothing else reaches the SDK.
func TestOnlyRequestsOfTheModernProtocolReachTheSDKOfTheLiveEndpoint(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	server, registry := s.mountLive()
	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}, Timeout: 10 * time.Second}
	t.Cleanup(client.CloseIdleConnections)

	// listen builds a fresh listen request each time it is called, as the loop needs.
	listen := func(mutate func(*http.Request)) func() *http.Request {
		return func() *http.Request {
			req := listenRequest(t, server.URL, ada.token, "lanes://inbox")
			mutate(req)
			return req
		}
	}
	withBody := func(req *http.Request, body string) { replaceBody(req, body) }
	call := func(method, params string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":{%s%s}}`, method, params, modernMeta)
	}
	oneListen := call("subscriptions/listen", `"notifications":{"resourceSubscriptions":["lanes://inbox"]},`)
	removed := func(method, params string) func() *http.Request {
		return listen(func(req *http.Request) {
			req.Header.Set("Mcp-Method", method)
			withBody(req, call(method, params))
		})
	}
	for name, c := range map[string]struct {
		newRequest func() *http.Request
		wantStatus int
	}{
		"initialize without a version": {listen(func(req *http.Request) {
			req.Header.Del("Mcp-Protocol-Version")
			req.Header.Set("Mcp-Method", "initialize")
			withBody(req, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
		}), 400},
		"a call with an older version": {listen(func(req *http.Request) {
			req.Header.Set("Mcp-Protocol-Version", "2025-11-25")
			req.Header.Set("Mcp-Method", "tools/list")
		}), 400},
		"a listen with an older version":   {listen(func(req *http.Request) { req.Header.Set("Mcp-Protocol-Version", "2025-11-25") }), 400},
		"a listen with no version":         {listen(func(req *http.Request) { req.Header.Del("Mcp-Protocol-Version") }), 400},
		"a listen without Mcp-Method":      {listen(func(req *http.Request) { req.Header.Del("Mcp-Method") }), 400},
		"a listen with another Mcp-Method": {listen(func(req *http.Request) { req.Header.Set("Mcp-Method", "tools/list") }), 400},
		"a batch of two listens":           {listen(func(req *http.Request) { withBody(req, "["+oneListen+","+oneListen+"]") }), 400},
		"a modern initialize":              {removed("initialize", `"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"t","version":"1"},`), 404},
		"a modern ping":                    {removed("ping", ""), 404},
		"a modern subscribe":               {removed("resources/subscribe", `"uri":"lanes://inbox",`), 404},
		"a modern unsubscribe":             {removed("resources/unsubscribe", `"uri":"lanes://inbox",`), 404},
		"GET":                              {listen(func(req *http.Request) { req.Method = "GET" }), 405},
		"DELETE":                           {listen(func(req *http.Request) { req.Method = "DELETE" }), 405},
	} {
		// Fifty times on one connection: nothing that is refused holds a slot.
		for range 50 {
			if status, body := answerOf(t, client, c.newRequest()); status != c.wantStatus {
				t.Fatalf("%s: status %d (%s), want %d", name, status, body, c.wantStatus)
			}
			if listens, feeds := registry.Held(); listens != 0 || feeds != 0 {
				t.Fatalf("%s holds %d listens and %d feeds after it was refused", name, listens, feeds)
			}
		}
	}
}

// A listen with no resource, and one for list changes only (which the server says it does not
// offer), are answered at once and hold nothing.
func TestListensThatHoldNothingHoldNoSlot(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	server, registry := s.mountLive()

	for name, notifications := range map[string]string{
		"no resource":      `{"resourceSubscriptions":[]}`,
		"list changes":     `{"toolsListChanged":true,"promptsListChanged":true,"resourcesListChanged":true}`,
		"list and nothing": `{}`,
	} {
		req := listenRequest(t, server.URL, ada.token)
		replaceBody(req, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{"notifications":%s,%s}}`, notifications, modernMeta))
		status, answer := answerOf(t, &http.Client{Transport: testTransport, Timeout: 5 * time.Second}, req)
		if status != 200 || !strings.Contains(answer, `"result"`) {
			t.Errorf("%s: %d %s, want an answer that ended", name, status, answer)
		}
		expectHeld(t, registry, 0, 0)
	}
}

// A refused listen is answered like any request: a token that does not exist or was revoked is a
// 401, and nothing is left behind.
func TestAListenWithABadOrRevokedTokenIsRefusedWith401(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	server, registry := s.mountLive()
	created := ada.session("POST", "/api/me/tokens", obj{"name": "short-lived"})
	ada.session("DELETE", "/api/me/tokens/"+str(created, "id"), nil)

	for name, token := range map[string]string{"unknown": "lanes_nope", "revoked": str(created, "token"), "none": ""} {
		req := listenRequest(t, server.URL, token, "lanes://inbox")
		if token == "" {
			req.Header.Del("Authorization")
		}
		status, body := answerOf(t, plainClient(), req)
		if status != 401 {
			t.Errorf("%s: %d %s, want 401", name, status, body)
		}
	}
	expectHeld(t, registry, 0, 0)
}

// Every listen of the token is cut by its revocation, the other token of the same person goes on,
// and the next listen of the revoked token is a 401.
func TestARevokedTokenEndsItsListensAndNotThoseOfAnotherToken(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, cardID := sampleBoard(editor)
	server, registry := s.mountLive()
	created := ada.session("POST", "/api/me/tokens", obj{"name": "short-lived"})
	revoked := s.connectLiveHTTPAt(server.URL, str(created, "token"))
	kept := s.connectLiveHTTPAt(server.URL, ada.token)
	boardURI := "lanes://board/" + boardID
	revoked.subscribe(boardURI, "lanes://notifications")
	kept.subscribe(boardURI)
	expectHeld(t, registry, 3, 2) // two tokens, two feeds

	ada.session("DELETE", "/api/me/tokens/"+str(created, "id"), nil)

	revoked.expectListenEnded(boardURI)
	revoked.expectListenEnded("lanes://notifications")
	expectHeld(t, registry, 1, 1)
	status, body := answerOf(t, plainClient(), listenRequest(t, server.URL, str(created, "token"), boardURI))
	if status != 401 {
		t.Errorf("a listen of the revoked token: %d %s, want 401", status, body)
	}
	editor.call("add_comment", obj{"card_id": cardID, "body": "still there"})
	kept.expectUpdate(boardURI)
}

func TestAnExpiredTokenAndADeactivatedUserAreFoundByTheCheckOfTheListens(t *testing.T) {
	s := newStack(t)
	admin, ada := s.register("admin"), s.register("ada")
	server, registry := s.mountLive()
	created := ada.session("POST", "/api/me/tokens", obj{"name": "expiring", "expires_in_days": 1})
	live := s.connectLiveHTTPAt(server.URL, str(created, "token"))
	live.subscribe("lanes://notifications")

	if _, err := s.pool.Exec(t.Context(), `UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE id = $1`, str(created, "id")); err != nil {
		t.Fatal(err)
	}
	live.expectListenEnded("lanes://notifications")
	expectHeld(t, registry, 0, 0)

	other := s.connectLiveHTTPAt(server.URL, ada.token)
	other.subscribe("lanes://notifications")
	admin.session("PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": true})
	other.expectListenEnded("lanes://notifications")
	expectHeld(t, registry, 0, 0)
}

// The database failing after the admission ends the listens after two checks that could not tell.
func TestADatabaseThatFailsEndsTheListensAfterTwoChecks(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	server, registry := s.mountLive()
	live := s.connectLiveHTTPAt(server.URL, ada.token)
	live.subscribe("lanes://notifications")

	s.pool.Close()

	live.expectListenEnded("lanes://notifications")
	expectHeld(t, registry, 0, 0)
}

// hangingAPI is a Lanes API that holds the event streams open and answers a token check as its
// test says.
type hangingAPI struct {
	isHanging atomic.Bool
	// boardsDelay is how long reading the boards takes.
	boardsDelay time.Duration
}

func (a *hangingAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/me":
		if a.isHanging.Load() {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"id":"u1"}`))
	case "/api/me/events":
		_, _ = w.Write([]byte(": connected\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	case "/api/boards":
		time.Sleep(a.boardsDelay)
		_, _ = w.Write([]byte(`{}`))
	default:
		_, _ = w.Write([]byte(`{"notifications":[]}`))
	}
}

// A check of the token that never answers is cut at its deadline and counts as one that could not
// tell; two of them end the listens.
func TestACheckThatHangsEndsTheListensAtItsDeadline(t *testing.T) {
	api := &hangingAPI{}
	handler, registry := lanesmcp.NewLiveHandlerWithRegistry(api, time.Minute, func(*http.Request) string { return "" })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	live := connectLiveHTTPClient(t, server.URL, "lanes_x")
	live.subscribe("lanes://notifications")

	api.isHanging.Store(true)

	live.expectListenEnded("lanes://notifications")
	expectHeld(t, registry, 0, 0)
}

// The acknowledgement is the first thing a listen is sent, however long it takes to subscribe the
// URIs after the first: their updates wait for it.
func TestNothingIsToldBeforeTheAcknowledgementOfAListenWithSeveralURIs(t *testing.T) {
	api := &hangingAPI{boardsDelay: 400 * time.Millisecond} // several flush windows of the tests
	handler, _ := lanesmcp.NewLiveHandlerWithRegistry(api, time.Minute, func(*http.Request) string { return "" })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	resp, err := plainClient().Do(listenRequest(t, server.URL, "lanes_x", "lanes://notifications", "lanes://boards"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	timeout := time.AfterFunc(10*time.Second, func() { resp.Body.Close() })
	defer timeout.Stop()
	var messages []string
	lines := bufio.NewScanner(resp.Body)
	for len(messages) < 3 && lines.Scan() {
		if message, isData := strings.CutPrefix(lines.Text(), "data: "); isData {
			messages = append(messages, message)
		}
	}
	if len(messages) < 3 {
		t.Fatalf("only %d messages arrived: %v", len(messages), messages)
	}
	if !strings.Contains(messages[0], "notifications/subscriptions/acknowledged") {
		t.Errorf("the first message is %s, want the acknowledgement", messages[0])
	}
	for _, uri := range []string{"lanes://notifications", "lanes://boards"} {
		if !strings.Contains(messages[1]+messages[2], uri) {
			t.Errorf("no update for %s in %v", uri, messages[1:])
		}
	}
}

// The listens of a server that is closed with listens open are gone and so are their feeds.
func TestClosingTheServerEndsEveryListen(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	server, registry := s.mountLive()
	live := s.connectLiveHTTPAt(server.URL, ada.token)
	live.subscribe("lanes://notifications", "lanes://boards")
	expectHeld(t, registry, 2, 1)

	server.CloseClientConnections()

	expectHeld(t, registry, 0, 0)
}

// /mcp/live is /mcp with subscriptions: its own instructions, no list changes, the same tools.
func TestTheLiveEndpointOffersSubscriptionsAndTheSameTools(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	live, plain := s.connectLiveHTTP(ada.token), ada.connectHTTP()

	result := live.session.InitializeResult()
	if caps := result.Capabilities; caps.Resources == nil || !caps.Resources.Subscribe || caps.Resources.ListChanged {
		t.Errorf("resources capability %+v, want subscribe without listChanged", caps.Resources)
	}
	if !strings.Contains(result.Instructions, "Live updates") || strings.Contains(plain.session.InitializeResult().Instructions, "Live updates") {
		t.Error("the instructions of /mcp/live do not tell of live updates, or those of /mcp do")
	}
	liveTools, err := live.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	plainTools, err := plain.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(liveTools.Tools) != len(plainTools.Tools) {
		t.Errorf("%d tools on /mcp/live, %d on /mcp", len(liveTools.Tools), len(plainTools.Tools))
	}
	if got := live.call("list_boards", nil); got == nil {
		t.Error("a tool call over /mcp/live returned nothing")
	}
}
