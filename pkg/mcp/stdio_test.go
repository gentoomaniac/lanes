package mcp_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestLanesMCPCommand runs the real `lanes mcp` binary against the API, as an agent would.
func TestLanesMCPCommand(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")

	binary := filepath.Join(t.TempDir(), "lanes")
	if output, err := exec.Command("go", "build", "-o", binary, "../../cmd/lanes").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	command := exec.Command(binary, "mcp", "--url", s.url, "--token", ada.token)
	command.Env = []string{} // no DATABASE_URL: the command must not need a database
	tools := startSession(t, &mcp.CommandTransport{Command: command})

	tools.call("create_board", obj{"title": "From stdio"})
	if got := list(tools.call("list_boards", nil), "boards"); len(got) != 1 || str(got[0], "title") != "From stdio" {
		t.Fatalf("list_boards: %v", got)
	}

	// A wrong token is a tool error with the API's message, and the token stays out of it.
	bad := exec.Command(binary, "mcp", "--url", s.url, "--token", "lanes_wrong")
	failure := startSession(t, &mcp.CommandTransport{Command: bad}).fails("list_boards", nil)
	if failure == "" || strings.Contains(failure, "lanes_wrong") {
		t.Fatalf("bad token error: %q", failure)
	}
}
