package trello

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestTheSafeTransportIgnoresProxies(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:3128")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:3128")
	if safeTransport().Proxy != nil {
		t.Error("a proxy would hide the destination from the address check")
	}
}

func TestTheSafeTransportDoesNotConnectToLocalServers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the safe transport reached a server on localhost")
		io.WriteString(w, "secret")
	}))
	defer server.Close()
	client := &http.Client{Transport: safeTransport()}
	if _, err := client.Get(server.URL); err == nil || !strings.Contains(err.Error(), "refusing to connect") {
		t.Fatalf("connect to localhost: %v", err)
	}
}

func TestStrictClientOnlyTalksToTrelloOverHTTPS(t *testing.T) {
	client, err := New(APIBase, "key", "token")
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"https://api.trello.com/1/members/me", "https://trello.com/1/cards/x", "https://trello-attachments.s3.amazonaws.com/a/b", "https://API.TRELLO.COM/x", "https://api.trello.com:443/x"}
	refused := []string{
		"http://api.trello.com/x", "https://api.trello.com:8443/x", "https://evil.trello.com/x", "https://trello.com.evil.example/x",
		"https://example.com/x", "https://127.0.0.1/x", "https://s3.amazonaws.com/x", "ftp://trello.com/x",
	}
	for _, address := range allowed {
		if parsed, _ := url.Parse(address); !client.isAllowedHost(parsed, trelloHosts) {
			t.Errorf("%s should be allowed", address)
		}
	}
	for _, address := range refused {
		if parsed, _ := url.Parse(address); client.isAllowedHost(parsed, trelloHosts) {
			t.Errorf("%s should be refused", address)
		}
	}
}

func TestRedirectsStayWithinTheHostsOfTheFirstRequest(t *testing.T) {
	client, err := New(APIBase, "key", "token")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		from, to  string
		isAllowed bool
	}{
		{"https://api.trello.com/1/x", "https://trello-attachments.s3.amazonaws.com/f", true},
		{"https://api.trello.com/1/x", "https://images.unsplash.com/p", false},
		{"https://api.trello.com/1/x", "https://trello-backgrounds.s3.amazonaws.com/p", false},
		{"https://images.unsplash.com/p", "https://api.trello.com/1/members/me", false},
		{"https://images.unsplash.com/p", "https://trello.com/x", false},
		{"https://trello-backgrounds.s3.amazonaws.com/p", "https://images.unsplash.com/q", true},
		{"https://images.unsplash.com/p", "http://images.unsplash.com/q", false},
	} {
		first, _ := http.NewRequest("GET", tc.from, nil)
		next, _ := http.NewRequest("GET", tc.to, nil)
		err := client.http.CheckRedirect(next, []*http.Request{first})
		if (err == nil) != tc.isAllowed {
			t.Errorf("redirect %s -> %s: allowed %v, error %v", tc.from, tc.to, tc.isAllowed, err)
		}
	}
}
