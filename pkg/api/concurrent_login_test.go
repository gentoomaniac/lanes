package api_test

import (
	"net/http"
	"sync"
	"testing"
)

func TestConcurrentLoginsOfOneUserAllSucceed(t *testing.T) {
	e := newEnv(t)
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
