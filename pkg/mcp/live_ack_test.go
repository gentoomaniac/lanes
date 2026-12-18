package mcp_test

import (
	"bufio"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

// A listen of `lanes mcp` with several URIs gets its acknowledgement before any update, although
// the URIs after the first take longer to subscribe than a flush window.
func TestStdioTellsNothingBeforeTheAcknowledgementOfAListenWithSeveralURIs(t *testing.T) {
	api := &hangingAPI{boardsDelay: 400 * time.Millisecond} // several flush windows of the tests
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	toServerR, toServerW := io.Pipe()
	toClientR, toClientW := io.Pipe()
	t.Cleanup(func() { toServerW.Close() })
	go func() {
		_ = lanesmcp.ServeStdio(t.Context(), lanesmcp.NewClient(server.URL, "lanes_x"), toServerR, toClientW)
		toClientW.Close()
	}()

	listen := fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"subscriptions/listen","params":{"notifications":{"resourceSubscriptions":["lanes://notifications","lanes://boards"]},%s}}`, modernMeta)
	if _, err := io.WriteString(toServerW, listen+"\n"); err != nil {
		t.Fatal(err)
	}
	timeout := time.AfterFunc(10*time.Second, func() { toClientR.Close() })
	defer timeout.Stop()
	var messages []string
	lines := bufio.NewScanner(toClientR)
	for len(messages) < 3 && lines.Scan() {
		messages = append(messages, lines.Text())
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
