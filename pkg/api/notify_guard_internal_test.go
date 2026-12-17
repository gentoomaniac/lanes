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

// notifySites are the declarations that may contain pg_notify SQL: the emitters of the live
// events and the SQL constant of the notifications. A new one is added here on purpose, after
// asking whether emitBoardEvent already does the job.
var notifySites = []string{"emitBoardEvent", "emitOverviewHints", "notifyTeamBoards", "sendChatEvent", "notifyUser", "notifyLinkTypeChange", "notifyOnCommitSQL"}

// TestPgNotifyOnlyInTheEmittersAndInTransactions keeps events inside the transaction of their
// change: a pg_notify sent on the pool is a separate statement that can fail after the change
// committed, which is the bug the link preview worker once had. It checks syntax only:
//  1. pg_notify text appears only in the declarations of notifySites, and
//  2. no Exec, Query, QueryRow or SendBatch call on a receiver other than one named tx has an
//     argument with pg_notify text or a const or var that holds it.
//
// It does not follow a pg_notify built in another way (the string assembled from parts, a pool
// stored in a variable called tx) and does not prove that a tx is the transaction of the change.
func TestPgNotifyOnlyInTheEmittersAndInTransactions(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info fs.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		// tainted names the constants and variables whose SQL sends a pg_notify, directly or
		// through another tainted name.
		tainted := map[string]bool{}
		mentionsNotify := func(expr ast.Node) bool {
			found := false
			ast.Inspect(expr, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BasicLit:
					found = found || strings.Contains(n.Value, "pg_notify")
				case *ast.Ident:
					found = found || tainted[n.Name]
				}
				return !found
			})
			return found
		}
		for changed := true; changed; {
			changed = false
			for _, file := range pkg.Files {
				ast.Inspect(file, func(n ast.Node) bool {
					if spec, ok := n.(*ast.ValueSpec); ok {
						for i, name := range spec.Names {
							if i < len(spec.Values) && !tainted[name.Name] && mentionsNotify(spec.Values[i]) {
								tainted[name.Name], changed = true, true
							}
						}
					}
					return true
				})
			}
		}
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				for _, name := range declaredNames(decl) {
					if containsNotifyText(decl) && !slices.Contains(notifySites, name) {
						t.Errorf("%s: %s sends pg_notify but is not one of notifySites", fset.Position(decl.Pos()), name)
					}
				}
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				method, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !strings.Contains(" Exec Query QueryRow SendBatch ", " "+method.Sel.Name+" ") {
					return true
				}
				if receiver, isName := method.X.(*ast.Ident); isName && receiver.Name == "tx" {
					return true
				}
				for _, arg := range call.Args {
					if mentionsNotify(arg) {
						t.Errorf("%s: pg_notify outside the transaction of the change", fset.Position(call.Pos()))
					}
				}
				return true
			})
		}
	}
}

// declaredNames are the names a top-level declaration introduces: the function, or its consts and vars.
func declaredNames(decl ast.Decl) []string {
	switch decl := decl.(type) {
	case *ast.FuncDecl:
		return []string{decl.Name.Name}
	case *ast.GenDecl:
		var names []string
		for _, spec := range decl.Specs {
			if value, ok := spec.(*ast.ValueSpec); ok {
				for _, name := range value.Names {
					names = append(names, name.Name)
				}
			}
		}
		return names
	}
	return nil
}

func containsNotifyText(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && strings.Contains(lit.Value, "pg_notify") {
			found = true
		}
		return !found
	})
	return found
}
