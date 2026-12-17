package api_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// These tests hold a lock by hand, wait until the request under test waits for it and then let
// it go, so that the interleaving is the same every time.

// providerLockSQL takes the exclusive provider lock, which a change of the OIDC settings holds.
const providerLockSQL = `SELECT pg_advisory_xact_lock(hashtextextended('provider_settings:oidc', 0))`

// connectAside opens a connection of its own: the pool of a test has four, and the requests under
// test may need them all.
func (e *groupsEnv) connectAside(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(t.Context(), e.pool.Config().ConnConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })
	return conn
}

// begin starts a transaction on a connection of its own and runs the statement that takes the lock.
func (e *groupsEnv) begin(t *testing.T, lockSQL string, args ...any) pgx.Tx {
	t.Helper()
	ctx := t.Context()
	tx, err := e.connectAside(t).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(ctx)) })
	if _, err := tx.Exec(ctx, lockSQL, args...); err != nil {
		t.Fatal(err)
	}
	return tx
}

// waitForWaiters is waitForLockWaits on a connection of its own.
func (e *groupsEnv) waitForWaiters(t *testing.T, n int) {
	t.Helper()
	conn := e.connectAside(t)
	waitForState(t, fmt.Sprintf("%d transactions to wait for a lock", n), func() (bool, any) {
		var waiting int
		err := conn.QueryRow(t.Context(),
			`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		return waiting >= n, waiting
	})
}

// expectNoDeadlock fails when the database detected a deadlock, which the transaction helper
// would retry and hide behind a 200.
func (e *groupsEnv) expectNoDeadlock(t *testing.T) {
	t.Helper()
	var deadlocks int
	if err := e.pool.QueryRow(t.Context(), `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`).Scan(&deadlocks); err != nil || deadlocks != 0 {
		t.Errorf("the database detected %d deadlocks (%v)", deadlocks, err)
	}
}

func TestLoginThatChangesNothingTakesNoTeamLock(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))
	userID := e.signInWith(t, "pat", []string{"staff"})

	e.begin(t, `SELECT 1 FROM teams WHERE id = $1 FOR UPDATE`, team)
	b := e.browser()
	claims := map[string]any{"sub": "pat", "email": "pat@example.com", "groups": []string{"staff"}}
	location := callbackAsync(b, e.startLogin(t, b, loginOptions{claims: claims}))
	select {
	case got := <-location:
		e.expectSignedIn(t, b, got)
	case <-time.After(10 * time.Second):
		t.Fatal("a login that changes nothing waited for the lock of a team")
	}
	e.expectMembership(t, userID, team, &membership{"member", true, false})
}

// TestMappingThatChangesWhileALoginWaitsIsAppliedWhole: the login planned with the old list and
// holds its team, then waits for the provider lock that the change of the mappings holds. It must
// apply the new list, not the old one and not a mix.
func TestMappingThatChangesWhileALoginWaitsIsAppliedWhole(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	t1, t2 := e.createTeam(t, "One"), e.createTeam(t, "Two")
	e.setMappings(t, mapping("staff", t1, "member"))

	change := e.begin(t, providerLockSQL)
	b := e.browser()
	claims := map[string]any{"sub": "pat", "email": "pat@example.com", "groups": []string{"staff"}}
	location := callbackAsync(b, e.startLogin(t, b, loginOptions{claims: claims}))
	// The login waits for its own new account's registration lock or the provider lock; once it
	// does, its plan has been made from the old list.
	e.waitForWaiters(t, 1)
	ctx := t.Context()
	for _, statement := range []string{
		`DELETE FROM oidc_group_mappings`,
		`INSERT INTO oidc_group_mappings (group_name, team_id, role) VALUES ('staff', '` + t2 + `', 'admin')`,
	} {
		if _, err := change.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := change.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	e.expectSignedIn(t, b, <-location)
	var userID string
	if err := e.pool.QueryRow(ctx, `SELECT id FROM users WHERE email = 'pat@example.com'`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	e.expectMembership(t, userID, t1, nil)
	e.expectMembership(t, userID, t2, &membership{"admin", true, false})
}

// TestSyncThatRacesAnOwnerChangeKeepsAnOwner: two flagged owners both lose their group. The
// login of the first planned to remove it because the second is an owner; the second is demoted
// by hand while that login waits for the team lock. Under the lock the first is the last owner.
func TestSyncThatRacesAnOwnerChangeKeepsAnOwner(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("leads", team, "owner"))
	first := e.signInWith(t, "first", []string{"leads"})
	second := e.signInWith(t, "second", []string{"leads"})
	e.admin.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+e.admin.id, nil)

	handler := e.begin(t, `SELECT 1 FROM teams WHERE id = $1 FOR UPDATE`, team)
	b := e.browser()
	claims := map[string]any{"sub": "first", "email": "first@example.com", "groups": []string{}}
	location := callbackAsync(b, e.startLogin(t, b, loginOptions{claims: claims}))
	e.waitForWaiters(t, 1)
	if _, err := handler.Exec(t.Context(), `UPDATE team_members SET role = 'member', oidc_granted = false WHERE user_id = $1`, second); err != nil {
		t.Fatal(err)
	}
	if err := handler.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.expectSignedIn(t, b, <-location)
	e.expectMembership(t, first, team, &membership{"owner", true, true})
}

// TestMappingSettingsAndTeamChangesRacingALoginDoNotDeadlock: a login holds its team and waits for
// the provider lock; the mapping PUT, a change of the team and the settings PATCH that empties
// the claim queue up behind it, each in the order users, teams, provider lock.
func TestMappingSettingsAndTeamChangesRacingALoginDoNotDeadlock(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))
	userID := e.signInWith(t, "pat", []string{"staff"})

	provider := e.begin(t, providerLockSQL)
	b := e.browser()
	claims := map[string]any{"sub": "pat", "email": "pat@example.com", "groups": []string{}}
	location := callbackAsync(b, e.startLogin(t, b, loginOptions{claims: claims}))
	e.waitForWaiters(t, 1)

	statuses := make(chan int, 3)
	go func() {
		statuses <- e.admin.do("PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{mapping("staff", team, "admin")}}, nil)
	}()
	e.waitForWaiters(t, 2)
	go func() { statuses <- e.admin.do("PATCH", "/api/teams/"+team, obj{"description": "changed"}, nil) }()
	e.waitForWaiters(t, 3)
	go func() { statuses <- e.admin.do("PATCH", "/api/admin/settings", obj{"oidc_groups_claim": ""}, nil) }()
	e.waitForWaiters(t, 4)

	if err := provider.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-location // the login ends signed in, or refused when the claim went first; neither is a failure here
	for range 3 {
		if status := <-statuses; status != http.StatusOK {
			t.Errorf("a request answered %d, want 200", status)
		}
	}
	e.expectNoDeadlock(t)
	// Whatever the order was, no flag outlives the claim.
	var flagged int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM team_members WHERE oidc_granted OR oidc_kept`).Scan(&flagged); err != nil || flagged != 0 {
		t.Errorf("%d flagged rows after the claim was emptied (%v); user %s", flagged, err, userID)
	}
}
