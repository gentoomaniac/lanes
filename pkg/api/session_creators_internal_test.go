package api

import (
	"go/ast"
	"slices"
	"testing"
)

// sessionCreators are the only functions that start a session. Each decides how the session is
// capped and whether the person must pass a second step first, so a new one is a decision, not a
// copy: it joins this list in the commit that explains it.
//   - register: the first session of a brand-new account, created inside the registration
//     transaction. There is nothing to cap, and no second step can exist yet.
//   - checkPasswordLogin: the password login.
//   - finishOIDCLogin: the callback of the generic provider, Google and GitHub.
var sessionCreators = []string{"register", "checkPasswordLogin", "finishOIDCLogin"}

// TestOnlyTheKnownCallersCreateSessions fails when a function outside sessionCreators calls
// createSession, or when one of them stops doing so.
func TestOnlyTheKnownCallersCreateSessions(t *testing.T) {
	t.Parallel()
	fset, pkgs := parseProductionFiles(t)
	var callers []string
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name.Name == "createSession" {
					continue
				}
				ast.Inspect(fn, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && calledName(call) == "createSession" {
						callers = append(callers, fn.Name.Name)
						if !slices.Contains(sessionCreators, fn.Name.Name) {
							t.Errorf("%s: %s calls createSession; see sessionCreators for what a new caller must decide",
								fset.Position(call.Pos()), fn.Name.Name)
						}
					}
					return true
				})
			}
		}
	}
	for _, name := range sessionCreators {
		if !slices.Contains(callers, name) {
			t.Errorf("%s no longer calls createSession: update sessionCreators", name)
		}
	}
}
