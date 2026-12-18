package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// How long a transaction that has to wait for a lock is given to prove that it waits.
const lockWait = 300 * time.Millisecond

// endingAccess is a way to end a user's access, as the code does it in a transaction. The
// session the subscribing browser uses is not the one a password change keeps.
type endingAccess struct {
	name string
	end  func(ctx context.Context, tx pgx.Tx, userID, keptSecret string) error
}

var endingAccessPaths = []endingAccess{
	{"endUserSessions", func(ctx context.Context, tx pgx.Tx, userID, _ string) error {
		return endUserSessions(ctx, tx, userID, false)
	}},
	{"endAllAccess", func(ctx context.Context, tx pgx.Tx, userID, _ string) error {
		_, err := endAllAccess(ctx, tx, userID, false)
		return err
	}},
	{"endOtherSessions", func(ctx context.Context, tx pgx.Tx, userID, keptSecret string) error {
		_, err := endOtherSessions(ctx, tx, userID, keptSecret)
		return err
	}},
}

func newPushDevice(t *testing.T, endpoint string) pushDevice {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pushDevice{endpoint: endpoint, p256dh: key.PublicKey().Bytes(), auth: make([]byte, 16), label: "test"}
}

func countSubscriptions(t *testing.T, pool *pgxpool.Pool, userID string) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM push_subscriptions WHERE user_id = $1`, userID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// isBlocked says whether the call is still waiting after lockWait.
func isBlocked(done <-chan error) bool {
	select {
	case <-done:
		return false
	case <-time.After(lockWait):
		return true
	}
}

func inGoroutine(fn func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	return done
}

// TestASubscriptionRacingTheEndOfAccessDoesNotSurvive runs the PUT of a subscription and each
// way of ending access in two transactions at once, in both orders: either the subscription is
// deleted by the ending transaction or it is never made, and nothing is left.
func TestASubscriptionRacingTheEndOfAccessDoesNotSurvive(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()
	for _, path := range endingAccessPaths {
		t.Run(path.name+" after the PUT took the session", func(t *testing.T) {
			userID, browserSecret, keptSecret := newUserWithTwoSessions(t, pool, path.name+"-a")
			put, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer put.Rollback(ctx) //nolint:errcheck // no-op after commit
			if _, err := savePushSubscription(ctx, put, userID, browserSecret, newPushDevice(t, "https://fcm.googleapis.com/a")); err != nil {
				t.Fatal(err)
			}
			end, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer end.Rollback(ctx) //nolint:errcheck // no-op after commit
			ended := inGoroutine(func() error { return path.end(ctx, end, userID, keptSecret) })

			if !isBlocked(ended) {
				t.Fatal("ending access did not wait for the session the PUT holds")
			}
			if err := put.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			if err := end.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if n := countSubscriptions(t, pool, userID); n != 0 {
				t.Fatalf("%d subscriptions survived", n)
			}
		})

		t.Run(path.name+" before the PUT looked at the session", func(t *testing.T) {
			userID, browserSecret, keptSecret := newUserWithTwoSessions(t, pool, path.name+"-b")
			end, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer end.Rollback(ctx) //nolint:errcheck // no-op after commit
			if err := path.end(ctx, end, userID, keptSecret); err != nil {
				t.Fatal(err)
			}
			put, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer put.Rollback(ctx) //nolint:errcheck // no-op after commit
			saved := inGoroutine(func() error {
				_, err := savePushSubscription(ctx, put, userID, browserSecret, newPushDevice(t, "https://fcm.googleapis.com/b"))
				return err
			})

			if !isBlocked(saved) {
				t.Fatal("the PUT did not wait for the session that is being deleted")
			}
			if err := end.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-saved; !errors.Is(err, errUnauthorized) {
				t.Fatalf("the PUT after the end of the session: %v, want errUnauthorized", err)
			}
			if err := put.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if n := countSubscriptions(t, pool, userID); n != 0 {
				t.Fatalf("%d subscriptions survived", n)
			}
		})
	}
}

// newUserWithTwoSessions makes an account with the session of the browser that subscribes and
// one that a password change keeps, and returns the secrets of both.
func newUserWithTwoSessions(t *testing.T, pool *pgxpool.Pool, name string) (userID, browserSecret, keptSecret string) {
	t.Helper()
	ctx := t.Context()
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $1, 'x') RETURNING id`, name+"@example.com").Scan(&userID); err != nil {
		t.Fatal(err)
	}
	browser, err := createSession(ctx, pool, userID, sessionOrigin{})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := createSession(ctx, pool, userID, sessionOrigin{})
	if err != nil {
		t.Fatal(err)
	}
	return userID, browser.token, kept.token
}

// TestARemovalRacingTheRepairPutLeavesTheDeviceRemoved runs the PUT of a device and its removal from
// another device in two transactions, in both orders: either way the device ends up removed and its
// next PUT is refused, never saved again behind the tombstone.
func TestARemovalRacingTheRepairPutLeavesTheDeviceRemoved(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()
	const endpoint = "https://fcm.googleapis.com/removed"
	begin := func(t *testing.T) pgx.Tx {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tx.Rollback(ctx) }) //nolint:errcheck // no-op after commit
		return tx
	}

	t.Run("the PUT first", func(t *testing.T) {
		userID, secret, _ := newUserWithTwoSessions(t, pool, "removal-a")
		first := begin(t)
		id, err := savePushSubscription(ctx, first, userID, secret, newPushDevice(t, endpoint))
		if err != nil {
			t.Fatal(err)
		}
		removal := begin(t)
		removed := inGoroutine(func() error { return removePushSubscription(ctx, removal, userID, id, false) })
		if !isBlocked(removed) {
			t.Fatal("the removal did not wait for the PUT")
		}
		if err := first.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-removed; err != nil {
			t.Fatal(err)
		}
		if err := removal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		again := begin(t)
		if _, err := savePushSubscription(ctx, again, userID, secret, newPushDevice(t, endpoint)); !errors.Is(err, errPushDeviceRemoved) {
			t.Fatalf("a PUT after the removal: %v, want errPushDeviceRemoved", err)
		}
	})

	t.Run("the removal first", func(t *testing.T) {
		userID, secret, _ := newUserWithTwoSessions(t, pool, "removal-b")
		setup := begin(t)
		id, err := savePushSubscription(ctx, setup, userID, secret, newPushDevice(t, endpoint+"-b"))
		if err != nil {
			t.Fatal(err)
		}
		if err := setup.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		removal := begin(t)
		if err := removePushSubscription(ctx, removal, userID, id, false); err != nil {
			t.Fatal(err)
		}
		put := begin(t)
		saved := inGoroutine(func() error {
			_, err := savePushSubscription(ctx, put, userID, secret, newPushDevice(t, endpoint+"-b"))
			return err
		})
		if !isBlocked(saved) {
			t.Fatal("the PUT did not wait for the removal")
		}
		if err := removal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-saved; !errors.Is(err, errPushDeviceRemoved) {
			t.Fatalf("the PUT racing the removal: %v, want errPushDeviceRemoved", err)
		}
		if n := countSubscriptions(t, pool, userID); n != 0 {
			t.Fatalf("%d subscriptions", n)
		}
	})
}

func renewalOf(oldEndpoint, endpoint string, t *testing.T) pushDevice {
	device := newPushDevice(t, endpoint)
	device.oldEndpoint = oldEndpoint
	return device
}

// TestARenewalRacingARemovalLeavesNoDevice: a changed subscription takes the new address into the
// row of the device, so that a removal, in either order, removes the device and not only its old address.
func TestARenewalRacingARemovalLeavesNoDevice(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()
	begin := func(t *testing.T) pgx.Tx {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tx.Rollback(ctx) }) //nolint:errcheck // no-op after commit
		return tx
	}
	subscribed := func(t *testing.T, name string) (userID, secret, id string) {
		userID, secret, _ = newUserWithTwoSessions(t, pool, name)
		tx := begin(t)
		id, err := savePushSubscription(ctx, tx, userID, secret, newPushDevice(t, "https://fcm.googleapis.com/"+name+"-old"))
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return userID, secret, id
	}

	t.Run("the renewal first", func(t *testing.T) {
		userID, secret, id := subscribed(t, "renewal-a")
		renewal := begin(t)
		renewedID, err := savePushSubscription(ctx, renewal, userID, secret, renewalOf("https://fcm.googleapis.com/renewal-a-old", "https://fcm.googleapis.com/renewal-a-new", t))
		if err != nil || renewedID != id {
			t.Fatalf("the renewal made %q (%v), want the row %q", renewedID, err, id)
		}
		removal := begin(t)
		removed := inGoroutine(func() error { return removePushSubscription(ctx, removal, userID, id, false) })
		if !isBlocked(removed) {
			t.Fatal("the removal did not wait for the renewal")
		}
		if err := renewal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-removed; err != nil {
			t.Fatal(err)
		}
		if err := removal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if n := countSubscriptions(t, pool, userID); n != 0 {
			t.Fatalf("%d subscriptions left: the renewed address survived the removal", n)
		}
		again := begin(t)
		if _, err := savePushSubscription(ctx, again, userID, secret, newPushDevice(t, "https://fcm.googleapis.com/renewal-a-new")); !errors.Is(err, errPushDeviceRemoved) {
			t.Fatalf("a PUT of the renewed address after the removal: %v, want errPushDeviceRemoved", err)
		}
	})

	t.Run("the removal first", func(t *testing.T) {
		userID, secret, id := subscribed(t, "renewal-b")
		removal := begin(t)
		if err := removePushSubscription(ctx, removal, userID, id, false); err != nil {
			t.Fatal(err)
		}
		renewal := begin(t)
		renewed := inGoroutine(func() error {
			_, err := savePushSubscription(ctx, renewal, userID, secret, renewalOf("https://fcm.googleapis.com/renewal-b-old", "https://fcm.googleapis.com/renewal-b-new", t))
			return err
		})
		if !isBlocked(renewed) {
			t.Fatal("the renewal did not wait for the removal")
		}
		if err := removal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-renewed; !errors.Is(err, errPushDeviceRemoved) {
			t.Fatalf("the renewal after the removal: %v, want errPushDeviceRemoved", err)
		}
		if n := countSubscriptions(t, pool, userID); n != 0 {
			t.Fatalf("%d subscriptions", n)
		}
	})

	t.Run("the repair saved the new endpoint first", func(t *testing.T) {
		userID, secret, id := subscribed(t, "renewal-d")
		repair := begin(t)
		duplicateID, err := savePushSubscription(ctx, repair, userID, secret, newPushDevice(t, "https://fcm.googleapis.com/renewal-d-new"))
		if err != nil || duplicateID == id {
			t.Fatalf("the repair made %q (%v), want a row besides %q", duplicateID, err, id)
		}
		if err := repair.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		renewal := begin(t)
		renewedID, err := savePushSubscription(ctx, renewal, userID, secret, renewalOf("https://fcm.googleapis.com/renewal-d-old", "https://fcm.googleapis.com/renewal-d-new", t))
		if err != nil || renewedID != id {
			t.Fatalf("the renewal made %q (%v), want the original row %q", renewedID, err, id)
		}
		if err := renewal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if n := countSubscriptions(t, pool, userID); n != 1 {
			t.Fatalf("%d subscriptions, want the one device", n)
		}
		removal := begin(t)
		if err := removePushSubscription(ctx, removal, userID, id, false); err != nil {
			t.Fatalf("the removal of the original id: %v", err)
		}
		if err := removal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		again := begin(t)
		if _, err := savePushSubscription(ctx, again, userID, secret, newPushDevice(t, "https://fcm.googleapis.com/renewal-d-new")); !errors.Is(err, errPushDeviceRemoved) {
			t.Fatalf("a PUT of the new endpoint after the removal: %v, want errPushDeviceRemoved", err)
		}
	})

	t.Run("the new endpoint belongs to another account", func(t *testing.T) {
		userID, secret, _ := subscribed(t, "renewal-e")
		otherID, otherSecret, _ := newUserWithTwoSessions(t, pool, "renewal-e-other")
		other := begin(t)
		if _, err := savePushSubscription(ctx, other, otherID, otherSecret, newPushDevice(t, "https://fcm.googleapis.com/renewal-e-new")); err != nil {
			t.Fatal(err)
		}
		if err := other.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		renewal := begin(t)
		if _, err := savePushSubscription(ctx, renewal, userID, secret, renewalOf("https://fcm.googleapis.com/renewal-e-old", "https://fcm.googleapis.com/renewal-e-new", t)); !errors.Is(err, errPushEndpointTaken) {
			t.Fatalf("got %v, want errPushEndpointTaken", err)
		}
	})

	t.Run("another account claims the new endpoint while the renewal runs", func(t *testing.T) {
		userID, secret, id := subscribed(t, "renewal-f")
		otherID, otherSecret, _ := newUserWithTwoSessions(t, pool, "renewal-f-other")
		const newEndpoint = "https://fcm.googleapis.com/renewal-f-new"
		// The other account has saved it, but not committed: the renewal does not see it.
		other := begin(t)
		if _, err := savePushSubscription(ctx, other, otherID, otherSecret, newPushDevice(t, newEndpoint)); err != nil {
			t.Fatal(err)
		}
		renewal := begin(t)
		renewed := inGoroutine(func() error {
			_, err := savePushSubscription(ctx, renewal, userID, secret, renewalOf("https://fcm.googleapis.com/renewal-f-old", newEndpoint, t))
			return err
		})
		if !isBlocked(renewed) {
			t.Fatal("the renewal did not wait for the claim of the endpoint")
		}
		if err := other.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-renewed; !errors.Is(err, errPushEndpointTaken) {
			t.Fatalf("the renewal: %v, want errPushEndpointTaken", err)
		}
		if err := renewal.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		var rows int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`, otherID, newEndpoint).Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("the other account's row: %d (%v), want it untouched", rows, err)
		}
		var endpoint string
		if err := pool.QueryRow(ctx, `SELECT endpoint FROM push_subscriptions WHERE id = $1`, id).Scan(&endpoint); err != nil || endpoint != "https://fcm.googleapis.com/renewal-f-old" {
			t.Fatalf("the device after the failed renewal: %q (%v), want its old endpoint", endpoint, err)
		}
	})

	t.Run("a removal by the id the repair answered with", func(t *testing.T) {
		userID, secret, id := subscribed(t, "renewal-g")
		const newEndpoint = "https://fcm.googleapis.com/renewal-g-new"
		repair := begin(t)
		repairedID, err := savePushSubscription(ctx, repair, userID, secret, newPushDevice(t, newEndpoint))
		if err != nil || repairedID == id {
			t.Fatalf("the repair made %q (%v), want a row besides %q", repairedID, err, id)
		}
		if err := repair.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		renewal := begin(t)
		if _, err := savePushSubscription(ctx, renewal, userID, secret, renewalOf("https://fcm.googleapis.com/renewal-g-old", newEndpoint, t)); err != nil {
			t.Fatal(err)
		}
		if err := renewal.Commit(ctx); err != nil {
			t.Fatal(err)
		}

		removal := begin(t)
		if err := removePushSubscription(ctx, removal, userID, repairedID, false); err != nil {
			t.Fatalf("the removal by the repaired id: %v", err)
		}
		if err := removal.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if n := countSubscriptions(t, pool, userID); n != 0 {
			t.Fatalf("%d subscriptions left: the device kept receiving", n)
		}
		again := begin(t)
		if _, err := savePushSubscription(ctx, again, userID, secret, newPushDevice(t, newEndpoint)); !errors.Is(err, errPushDeviceRemoved) {
			t.Fatalf("a PUT after the removal: %v, want errPushDeviceRemoved", err)
		}
		other, _, _ := newUserWithTwoSessions(t, pool, "renewal-g-other")
		foreign := begin(t)
		if err := removePushSubscription(ctx, foreign, other, repairedID, false); !errors.Is(err, errNotFound) {
			t.Fatalf("an alias of another account: %v, want errNotFound", err)
		}
	})

	t.Run("a renewal of a device that is not there", func(t *testing.T) {
		userID, secret, _ := newUserWithTwoSessions(t, pool, "renewal-c")
		tx := begin(t)
		if _, err := savePushSubscription(ctx, tx, userID, secret, renewalOf("https://fcm.googleapis.com/never-saved", "https://fcm.googleapis.com/renewal-c-new", t)); !errors.Is(err, errPushDeviceRemoved) {
			t.Fatalf("got %v, want errPushDeviceRemoved", err)
		}
	})
}
