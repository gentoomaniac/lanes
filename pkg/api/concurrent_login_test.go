package api_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
)

func TestConcurrentLoginsOfOneUserAllSucceed(t *testing.T) {
	t.Parallel()
	// The race detector makes bcrypt slow enough for ten logins to outwait the default slot wait.
	// At the production cost: the logins must queue for the slots to make the wait matter.
	e := newEnvWithOptions(t, openRegistration, api.Options{PasswordCost: bcrypt.DefaultCost, Limits: limitsOf(func(l *api.Limits) { l.HashSlotWait = time.Minute })})
	e.register("ada")

	const logins = 10
	statuses := make(chan int, logins)
	var wg sync.WaitGroup
	for range logins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- e.newClient().do("POST", "/api/auth/login",
				obj{"email": "ada@example.com", "password": "password-ada"}, nil)
		}()
	}
	wg.Wait()
	close(statuses)
	for status := range statuses {
		if status != http.StatusOK {
			t.Fatalf("a concurrent login got status %d", status)
		}
	}
}
