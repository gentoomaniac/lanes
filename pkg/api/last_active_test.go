package api_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// fakeClock is a clock a test moves by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestLastActiveIsWrittenAtMostOncePerInterval(t *testing.T) {
	t.Parallel()
	clock := &fakeClock{now: time.Now().Truncate(time.Second)}
	e := newEnvWithWorkers(t, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, nil,
		func(o *api.Options) { o.NoWorkers, o.Now = true, clock.Now })
	admin := e.register("ada")
	bob := e.register("bob")
	token := createToken(t, bob, "ci", nil)

	lastActive := func() time.Time {
		t.Helper()
		for _, u := range admin.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
			if u["id"] == bob.id {
				at, err := time.Parse(time.RFC3339Nano, u["last_active_at"].(string))
				if err != nil {
					t.Fatal(err)
				}
				return at
			}
		}
		t.Fatal("bob is not in the user list")
		return time.Time{}
	}
	start := clock.Now()

	bob.expect(http.StatusOK, "GET", "/api/me", nil)
	clock.advance(time.Minute)
	bob.expect(http.StatusOK, "GET", "/api/me", nil)
	if got := lastActive(); !got.Equal(start) {
		t.Fatalf("a second request within the interval wrote last_active_at: %v, want %v", got, start)
	}

	clock.advance(5 * time.Minute)
	bob.expect(http.StatusOK, "GET", "/api/me", nil)
	if got := lastActive(); !got.Equal(clock.Now()) {
		t.Fatalf("a request after the interval: %v, want %v", got, clock.Now())
	}

	clock.advance(10 * time.Minute)
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusOK {
		t.Fatalf("token request: %d", status)
	}
	if got := lastActive(); !got.Equal(clock.Now()) {
		t.Fatalf("an API token request: %v, want %v", got, clock.Now())
	}
}
