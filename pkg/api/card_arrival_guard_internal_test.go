package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

// cardArrivalSites are the declarations that may put a card into a list: insert it, or move it
// with moveTo. Each was looked at for whether it triggers the automation of the list (see
// "List automation" in docs/design.md): createCard, moveCard and moveInboxCard (which sets
// list_id by an UPDATE this test cannot see) do, and the rest on purpose not (restoring a
// card, the board from a template, a card added to an inbox, which has no automation, the copy
// and the move an automation makes itself, which never chain). A new site is added here after
// deciding that.
var cardArrivalSites = []string{
	"createCard", "moveCard", "leaveArchivedList", "copyCardTo", "copyTemplateBoard",
	"copyCardInAutomation", "moveCardInAutomation", "createInboxCard", "moveInboxCard",
}

// TestCardsOnlyArriveInListsWhereTheAutomationWasConsidered keeps a later path that adds cards to
// a list from silently skipping the list's automation (or triggering it where it must not). It
// checks syntax only: INSERT INTO cards in a string literal and moveTo(..., "cards", "list_id",
// ...) calls outside the declarations of cardArrivalSites fail. It misses SQL assembled from
// parts, a statement in a helper that is not named here (a new helper that is called from a
// named site is not seen), and an UPDATE that sets cards.list_id directly.
func TestCardsOnlyArriveInListsWhereTheAutomationWasConsidered(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info fs.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				names := declaredNames(decl)
				ast.Inspect(decl, func(n ast.Node) bool {
					if !isCardArrival(n) {
						return true
					}
					for _, name := range names {
						if !slices.Contains(cardArrivalSites, name) {
							t.Errorf("%s: %s puts a card into a list but is not one of cardArrivalSites", fset.Position(n.Pos()), name)
						}
					}
					return true
				})
			}
		}
	}
}

// isCardArrival tells an INSERT INTO cards literal or a moveTo of cards into a list.
func isCardArrival(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.BasicLit:
		return n.Kind == token.STRING && strings.Contains(strings.ToLower(n.Value), "insert into cards")
	case *ast.CallExpr:
		callee, ok := n.Fun.(*ast.Ident)
		if !ok || callee.Name != "moveTo" || len(n.Args) < 4 {
			return false
		}
		table, isTable := n.Args[1].(*ast.BasicLit)
		column, isColumn := n.Args[2].(*ast.BasicLit)
		return isTable && isColumn && table.Value == `"cards"` && column.Value == `"list_id"`
	}
	return false
}
