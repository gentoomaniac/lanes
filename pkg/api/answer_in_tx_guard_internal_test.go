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

// answerLoaders are the readers of a mutation's answer. They take the pool or a transaction as
// their second argument.
var answerLoaders = []string{
	"loadCardDetail", "loadTeam", "loadComment", "loadChatMessage", "loadBoardMember", "loadBoardTeam",
	"loadBoard", "queryCards", "boardMembers", "boardTeams", "cardComments", "cardAttachments", "cardChecklists", "cardLinks",
}

// readOnlyCallers are the functions that may hand a loader something other than the transaction
// `tx`: the handlers that change nothing, and the loaders that build on each other.
var readOnlyCallers = []string{
	"getCard", "getTeam", "getBoard", "getChatMessage", "listCardLinks", "listComments", "listChatMembers",
	"archivedCards", "loadCardDetail", "loadCardDetailPausing", "loadComment", "loadBoardMember", "loadBoardTeam", "cardComments", "getInbox",
}

// TestMutationsAnswerFromTheirTransaction keeps the answer of a change inside the transaction
// that checked the access: an answer read on the pool after the commit can show what a
// revocation in between should have hidden. It checks syntax only: every call of an answer
// loader passes the identifier tx, unless it is in a function of readOnlyCallers.
func TestMutationsAnswerFromTheirTransaction(t *testing.T) {
	t.Parallel()
	fset, pkgs := parseProductionFiles(t)
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || slices.Contains(readOnlyCallers, fn.Name.Name) {
					continue
				}
				ast.Inspect(fn, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || len(call.Args) < 2 {
						return true
					}
					name := calledName(call)
					if !slices.Contains(answerLoaders, name) {
						return true
					}
					if db, isName := call.Args[1].(*ast.Ident); !isName || db.Name != "tx" {
						t.Errorf("%s: %s calls %s without the transaction (tx); a mutation answers from its transaction, "+
							"a read-only function belongs in readOnlyCallers", fset.Position(call.Pos()), fn.Name.Name, name)
					}
					return true
				})
			}
		}
	}
}

// TestFunctionsWithADatabaseParameterDoNotUseThePool keeps the loaders that are handed a
// transaction (or the pool) on that handle: a nested read on the pool takes a second connection
// while the transaction holds the first, and enough concurrent mutations then wait for each
// other until the pool is empty. Functions and function literals count when a parameter is a
// pgx.Tx or a querier, whatever its name; using any `.db` field inside them fails. Not covered:
// a pool reached through another function that takes no database (a method that reads s.db
// internally), and a transaction that is only captured by a closure.
func TestFunctionsWithADatabaseParameterDoNotUseThePool(t *testing.T) {
	t.Parallel()
	fset, pkgs := parseProductionFiles(t)
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				var params *ast.FieldList
				switch fn := n.(type) {
				case *ast.FuncDecl:
					params = fn.Type.Params
				case *ast.FuncLit:
					params = fn.Type.Params
				default:
					return true
				}
				if !hasDatabaseParameter(params) {
					return true
				}
				ast.Inspect(n, func(inner ast.Node) bool {
					sel, ok := inner.(*ast.SelectorExpr)
					if ok && sel.Sel.Name == "db" {
						t.Errorf("%s: a function that takes its database as a parameter uses a pool (.db)", fset.Position(sel.Pos()))
					}
					return true
				})
				return true
			})
		}
	}
}

func parseProductionFiles(t *testing.T) (*token.FileSet, map[string]*ast.Package) {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info fs.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	return fset, pkgs
}

// hasDatabaseParameter is true when a parameter is a pgx.Tx or a querier.
func hasDatabaseParameter(params *ast.FieldList) bool {
	for _, field := range params.List {
		switch typ := field.Type.(type) {
		case *ast.Ident:
			if typ.Name == "querier" {
				return true
			}
		case *ast.SelectorExpr:
			if pkg, ok := typ.X.(*ast.Ident); ok && pkg.Name == "pgx" && typ.Sel.Name == "Tx" {
				return true
			}
		}
	}
	return false
}

// calledName is the name of the function or method a call names.
func calledName(call *ast.CallExpr) string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}
	return ""
}
