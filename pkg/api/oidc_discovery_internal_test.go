package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// discoveryServer answers the discovery document of its own address and counts the requests.
// While it is not healthy it answers 500; a request waits for hold to be closed when it is set.
type discoveryServer struct {
	server    *httptest.Server
	requests  atomic.Int64
	isHealthy atomic.Bool
	hold      chan struct{}
}

func newDiscoveryServer(t *testing.T) *discoveryServer {
	t.Helper()
	d := &discoveryServer{}
	d.isHealthy.Store(true)
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.requests.Add(1)
		if d.hold != nil {
			<-d.hold
		}
		if !d.isHealthy.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": d.server.URL, "authorization_endpoint": d.server.URL + "/authorize",
			"token_endpoint": d.server.URL + "/token", "jwks_uri": d.server.URL + "/jwks",
		})
	}))
	t.Cleanup(d.server.Close)
	return d
}

func TestOIDCDiscoveryRemembersAFailureForAShortTime(t *testing.T) {
	t.Parallel()
	idp := newDiscoveryServer(t)
	idp.isHealthy.Store(false)
	var discovery oidcDiscovery

	for range 3 {
		if _, err := discovery.get(t.Context(), idp.server.URL); err == nil {
			t.Fatal("discovery of a provider that is down succeeded")
		}
	}
	if got := idp.requests.Load(); got != 1 {
		t.Fatalf("the provider was asked %d times for 3 requests, want 1", got)
	}

	// The window is over: the provider is asked again, and a recovered one is used and kept.
	idp.isHealthy.Store(true)
	discovery.byIssuer[idp.server.URL].failedAt = time.Now().Add(-oidcDiscoveryFailureTTL - time.Second)
	for range 2 {
		if _, err := discovery.get(t.Context(), idp.server.URL); err != nil {
			t.Fatalf("discovery after the window: %v", err)
		}
	}
	if got := idp.requests.Load(); got != 2 {
		t.Fatalf("the provider was asked %d times, want 2", got)
	}
}

func TestOIDCDiscoveryOfOneIssuerDoesNotWaitForAnother(t *testing.T) {
	t.Parallel()
	slow, fast := newDiscoveryServer(t), newDiscoveryServer(t)
	slow.hold = make(chan struct{})
	var discovery oidcDiscovery

	slowDone := make(chan error, 1)
	go func() {
		_, err := discovery.get(t.Context(), slow.server.URL)
		slowDone <- err
	}()
	for slow.requests.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if _, err := discovery.get(t.Context(), fast.server.URL); err != nil {
		t.Fatalf("the other issuer: %v", err)
	}
	close(slow.hold)
	if err := <-slowDone; err != nil {
		t.Fatalf("the slow issuer: %v", err)
	}
}

func TestOIDCDiscoveryOfOneIssuerFetchesOnce(t *testing.T) {
	t.Parallel()
	idp := newDiscoveryServer(t)
	var discovery oidcDiscovery

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := discovery.get(t.Context(), idp.server.URL); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := idp.requests.Load(); got != 1 {
		t.Fatalf("the provider was asked %d times by 10 requests, want 1", got)
	}
}

func TestOIDCDiscoveryCachedNeverWaitsForAFetch(t *testing.T) {
	t.Parallel()
	idp := newDiscoveryServer(t)
	idp.hold = make(chan struct{})
	var discovery oidcDiscovery
	if discovery.cached(idp.server.URL) != nil {
		t.Fatal("a provider that was never discovered is cached")
	}

	done := make(chan error, 1)
	go func() {
		_, err := discovery.get(t.Context(), idp.server.URL)
		done <- err
	}()
	for idp.requests.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if discovery.cached(idp.server.URL) != nil {
		t.Fatal("a provider that is being discovered is cached")
	}
	close(idp.hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if discovery.cached(idp.server.URL) == nil {
		t.Fatal("a discovered provider is not cached")
	}
	// An old answer is still the best address of the provider's sign-out page.
	discovery.byIssuer[idp.server.URL].fetchedAt = time.Now().Add(-2 * oidcDiscoveryTTL)
	if discovery.cached(idp.server.URL) == nil {
		t.Fatal("a discovery older than its TTL is not cached")
	}
}
