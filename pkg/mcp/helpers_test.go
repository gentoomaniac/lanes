package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

type obj = map[string]any

// stack is a Lanes API on a fresh database.
type stack struct {
	t       *testing.T
	url     string
	pool    *pgxpool.Pool
	handler http.Handler
}

// testTransport is the transport of every client the tests build. It is not http.DefaultTransport,
// whose idle connections httptest.Server.Close closes: with the tests in parallel, that cancelled
// another test's request that waited for a connection ("CloseIdleConnections called").
var testTransport = http.DefaultTransport.(*http.Transport).Clone()

// plainClient is a client without cookies on testTransport.
func plainClient() *http.Client { return &http.Client{Transport: testTransport} }

func newStack(t *testing.T) *stack {
	t.Helper()
	pool := dbtest.New(t)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	handler := api.NewWithOptions(t.Context(), pool, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, store,
		api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &stack{t: t, url: server.URL, pool: pool, handler: handler}
}

// person is a registered user with an API token and a browser-style session.
type person struct {
	id, token string
	browser   *http.Client
	stack     *stack
}

// register creates the account "<name>@example.com" with a token. The first one is instance admin.
func (s *stack) register(name string) *person {
	s.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		s.t.Fatal(err)
	}
	p := &person{browser: &http.Client{Jar: jar, Transport: testTransport}, stack: s}
	user := p.session("POST", "/api/auth/register", obj{"email": name + "@example.com", "name": name, "password": "password-" + name})
	p.id = user["id"].(string)
	p.session("POST", "/api/me/sudo", obj{"password": "password-" + name}) // minting a token needs it
	p.token = p.session("POST", "/api/me/tokens", obj{"name": "mcp", "expires_in_days": nil})["token"].(string)
	return p
}

// session sends a request with the person's cookies, the way the web app does.
func (p *person) session(method, path string, body any) obj {
	p.stack.t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			p.stack.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, p.stack.url+path, &payload)
	if err != nil {
		p.stack.t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "lanes")
	resp, err := p.browser.Do(req)
	if err != nil {
		p.stack.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out obj
	// An empty body (204) is fine; a body that is not JSON is not.
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil && !errors.Is(err, io.EOF) {
		p.stack.t.Fatalf("%s %s: %d, decode response: %v", method, path, resp.StatusCode, err)
	}
	if resp.StatusCode >= 300 {
		p.stack.t.Fatalf("%s %s: %d %v", method, path, resp.StatusCode, out)
	}
	return out
}

// connect returns an MCP client session on an in-memory connection to a server that calls the
// API over HTTP with the person's token, like `lanes mcp` does.
func (p *person) connect() *toolSession {
	p.stack.t.Helper()
	server := lanesmcp.NewServer(lanesmcp.FixedClient(lanesmcp.NewClient(p.stack.url, p.token)))
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := server.Connect(p.stack.t.Context(), serverSide, nil); err != nil {
		p.stack.t.Fatal(err)
	}
	return startSession(p.stack.t, clientSide)
}

type toolSession struct {
	t       *testing.T
	session *mcp.ClientSession
}

func startSession(t *testing.T, transport mcp.Transport) *toolSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(t.Context(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return &toolSession{t: t, session: session}
}

// call runs a tool that must succeed and returns its structured result.
func (s *toolSession) call(name string, args obj) obj {
	s.t.Helper()
	out, failure := s.try(name, args)
	if failure != "" {
		s.t.Fatalf("%s %v failed: %s", name, args, failure)
	}
	return out
}

// try runs a tool and returns either its result or the text of its tool error.
func (s *toolSession) try(name string, args obj) (obj, string) {
	s.t.Helper()
	result, err := s.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		s.t.Fatalf("%s: protocol error: %v", name, err)
	}
	if result.IsError {
		var text strings.Builder
		for _, c := range result.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				text.WriteString(t.Text)
			}
		}
		return nil, text.String()
	}
	out, _ := result.StructuredContent.(map[string]any)
	return out, ""
}

// fails runs a tool that must fail and returns the error text.
func (s *toolSession) fails(name string, args obj) string {
	s.t.Helper()
	out, failure := s.try(name, args)
	if failure == "" {
		s.t.Fatalf("%s %v succeeded: %v", name, args, out)
	}
	return failure
}

// readResource reads a resource and returns its JSON text, or the protocol error.
func (s *toolSession) readResource(uri string) (string, error) {
	s.t.Helper()
	result, err := s.session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return "", err
	}
	if len(result.Contents) != 1 || result.Contents[0].MIMEType != "application/json" {
		s.t.Fatalf("%s: contents %v, want one application/json text", uri, result.Contents)
	}
	return result.Contents[0].Text, nil
}

// resource reads a resource that must exist and returns its decoded JSON.
func (s *toolSession) resource(uri string) obj {
	s.t.Helper()
	text, err := s.readResource(uri)
	if err != nil {
		s.t.Fatalf("read %s: %v", uri, err)
	}
	var out obj
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		s.t.Fatalf("read %s: %v", uri, err)
	}
	return out
}

// missing reads a resource that must not be found and returns the error.
func (s *toolSession) missing(uri string) error {
	s.t.Helper()
	text, err := s.readResource(uri)
	if err == nil {
		s.t.Fatalf("read %s succeeded: %.200s", uri, text)
	}
	return err
}

func list(o obj, key string) []obj {
	items, _ := o[key].([]any)
	out := make([]obj, len(items))
	for i, item := range items {
		out[i] = item.(map[string]any)
	}
	return out
}

func str(o obj, key string) string {
	s, _ := o[key].(string)
	return s
}
