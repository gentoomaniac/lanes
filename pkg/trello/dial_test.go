package trello

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSpecialAddressesAreRefused(t *testing.T) {
	refused := []string{
		"127.0.0.1:443", "[::1]:443", "10.1.2.3:443", "172.16.0.1:443", "192.168.1.1:443",
		"169.254.169.254:443", "[fe80::1]:443", "[fd00::1]:443", "100.64.0.1:443", "0.0.0.0:443",
		"[::ffff:127.0.0.1]:443", "224.0.0.1:443", "255.255.255.255:443", "198.18.0.1:443",
		"[64:ff9b::7f00:1]:443", "not-an-ip:443",
	}
	for _, address := range refused {
		if err := refuseSpecialAddress("tcp", address, nil); err == nil {
			t.Errorf("%s should be refused", address)
		}
	}
	for _, address := range []string{"104.192.136.1:443", "[2606:4700::1]:443", "52.216.0.1:443"} {
		if err := refuseSpecialAddress("tcp", address, nil); err != nil {
			t.Errorf("%s is public: %v", address, err)
		}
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
		if parsed, _ := url.Parse(address); !client.isAllowed(parsed) {
			t.Errorf("%s should be allowed", address)
		}
	}
	for _, address := range refused {
		if parsed, _ := url.Parse(address); client.isAllowed(parsed) {
			t.Errorf("%s should be refused", address)
		}
	}
}
