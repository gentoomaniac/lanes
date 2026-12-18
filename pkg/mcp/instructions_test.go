package mcp_test

import (
	"regexp"
	"testing"
)

// The instructions tell agents which tools to use; a renamed or removed tool must not leave them
// pointing at one that does not exist.
func TestInstructionsNameOnlyToolsThatExist(t *testing.T) {
	tools := newStack(t).register("ada").connect()

	listed, err := tools.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	for _, tool := range listed.Tools {
		registered[tool.Name] = true
	}

	instructions := tools.session.InitializeResult().Instructions
	named := regexp.MustCompile(`\b[a-z]+_[a-z_]+\b`).FindAllString(instructions, -1)
	if len(named) == 0 {
		t.Fatal("the instructions name no tool")
	}
	for _, name := range named {
		if !registered[name] {
			t.Errorf("the instructions name %q, which is no tool", name)
		}
	}
}
