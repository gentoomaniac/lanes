package api_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

var openRegistration = config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}

// limitsOf is the default limits with the given changes, so that a test names only what it shrinks.
func limitsOf(change func(*api.Limits)) api.Limits {
	lim := api.DefaultLimits()
	change(&lim)
	return lim
}

func TestBusyHashingAnswersQuicklyWith503(t *testing.T) {
	t.Parallel()
	// At the production cost, so that a hash holds its slot long enough for the others to find it taken.
	e := newEnvWithOptions(t, openRegistration, api.Options{PasswordCost: bcrypt.DefaultCost, Limits: limitsOf(func(l *api.Limits) {
		l.HashSlots = 1
		l.HashSlotWait = time.Millisecond
	})})
	e.register("ada")

	const attempts = 12
	statuses := make([]int, attempts)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range attempts {
		wg.Go(func() {
			statuses[i] = e.newClient().do("POST", "/api/auth/login", obj{"email": path("nobody%d@example.com", i), "password": "wrong-password"}, nil)
		})
	}
	wg.Wait()

	busy := 0
	for _, status := range statuses {
		switch status {
		case http.StatusServiceUnavailable:
			busy++
		case http.StatusUnauthorized:
		default:
			t.Errorf("unexpected status %d", status)
		}
	}
	if busy == 0 {
		t.Error("no request was turned away although one hash fits at a time")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %v", elapsed)
	}
}
