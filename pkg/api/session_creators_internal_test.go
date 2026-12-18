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
//   - finishOIDCLogin: the callback of the generic provider, Google and GitHub. No second step: the
//     provider's own protection is the person's choice; the session is not stamped second_factor_at.
//   - checkSecondStep: the second step of the password login. Only it stamps the session
//     (second_factor_at), and the challenge it spends is deleted in the same transaction.
//
// checkPasswordLogin makes a session only for an account without two-step: it asks twoFactorIsOn
// under the user lock first, and starts a challenge instead when it is on.
var sessionCreators = []string{"register", "checkPasswordLogin", "finishOIDCLogin", "checkSecondStep"}

// TestOnlyTheKnownCallersCreateSessions fails when a function outside sessionCreators calls
// createSession, or when one of them stops doing so.
func TestOnlyTheKnownCallersCreateSessions(t *testing.T) {
	t.Parallel()
	fset, pkgs := parseProductionFiles(t)
	var callers, asksTwoFactor []string
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name.Name == "createSession" {
					continue
				}
				ast.Inspect(fn, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && calledName(call) == "twoFactorIsOn" {
						asksTwoFactor = append(asksTwoFactor, fn.Name.Name)
					}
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
	if !slices.Contains(asksTwoFactor, "checkPasswordLogin") {
		t.Error("checkPasswordLogin no longer asks twoFactorIsOn before it creates a session")
	}
	for _, name := range sessionCreators {
		if !slices.Contains(callers, name) {
			t.Errorf("%s no longer calls createSession: update sessionCreators", name)
		}
	}
}
