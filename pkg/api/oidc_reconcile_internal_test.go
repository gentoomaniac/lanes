package api

import (
	"context"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// A reconcile that failed leaves the server storing and using no ID token, until a later one works.
func TestFailedReconcileOfTheSignOutLeavesTokensUnusedUntilItWorks(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	s.reconcileRPLogout(gone)
	if s.isRPLogoutReconciled.Load() {
		t.Fatal("a reconcile that failed counts as done")
	}
	if got := s.endSessionURL(t.Context(), &providerSession{issuer: "https://id.example.com", idToken: "token"}); got != "" {
		t.Fatalf("the sign-out went on before the reconcile worked: %q", got)
	}

	s.reconcileRPLogout(t.Context())
	if !s.isRPLogoutReconciled.Load() {
		t.Fatal("a reconcile that worked does not count as done")
	}
}
