package api

import (
	"go/ast"
	"slices"
	"strings"
	"testing"
)

// doorFunctions are the only functions outside permissions.go that let the owner of a personal
// inbox in ("The door" in docs/design.md): the ones that make sense on a private card. Every
// other function that checks access is closed for an inbox, which is the default: a new card
// feature does not work on inbox cards until somebody names it here.
var doorFunctions = []string{
	"getCard", "patchCard", "deleteCard", "moveCard",
	"listComments", "createComment", "requireOwnComment",
	"createChecklist", "patchChecklist", "deleteChecklist",
	"createChecklistItem", "patchChecklistItem", "deleteChecklistItem",
	"uploadAttachment", "downloadAttachment", "deleteAttachment",
	"listCardActivity", "streamEvents",
	"getInbox", "createInboxCard", "moveInboxCard",
}

// doorChecks answer for the owner of an inbox; closedChecks are blind to inboxes.
var (
	doorChecks   = []string{"requireCardRoleFor", "requireBoardOrInboxRole", "boardOrInboxRoleOf", "inboxRoleOf"}
	closedChecks = []string{"requireRoleFor", "requireBoardRole", "boardRoleOf"}
)

// TestOnlyDoorFunctionsAskTheDoor keeps the access decision of a door function in one call: it
// asks the door (and uses the role it returns) and makes no closed check besides, which would
// answer 0 for an inbox and silently take the history or the card away from its owner, or, the
// other way round, decide a second time. The helpers that a door function calls (loadCardDetail,
// cardComments, readableCardRefs) are closed by design and are not looked at: they only show
// what the owner may see, so a `#card:` link to an inbox card is a hidden card even to its owner.
func TestOnlyDoorFunctionsAskTheDoor(t *testing.T) {
	t.Parallel()
	fset, pkgs := parseProductionFiles(t)
	seenDoorFunctions := map[string]bool{}
	for _, pkg := range pkgs {
		for filename, file := range pkg.Files {
			if strings.HasSuffix(filename, "permissions.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				isDoorFunction := slices.Contains(doorFunctions, fn.Name.Name)
				asksDoor := false
				ast.Inspect(fn, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					switch name := calledName(call); {
					case slices.Contains(doorChecks, name):
						asksDoor = true
						if !isDoorFunction {
							t.Errorf("%s: %s asks the door of the inbox but is not in doorFunctions", fset.Position(call.Pos()), fn.Name.Name)
						}
					case slices.Contains(closedChecks, name) && isDoorFunction:
						t.Errorf("%s: %s is a door function and calls %s, which is closed for an inbox; use the role the door returned",
							fset.Position(call.Pos()), fn.Name.Name, name)
					}
					return true
				})
				if isDoorFunction {
					seenDoorFunctions[fn.Name.Name] = true
					if !asksDoor {
						t.Errorf("%s is in doorFunctions but never asks the door", fn.Name.Name)
					}
				}
			}
		}
	}
	for _, name := range doorFunctions {
		if !seenDoorFunctions[name] {
			t.Errorf("doorFunctions names %s, which does not exist", name)
		}
	}
}
