package api_test

import (
	"net/http"
	"testing"
)

func TestReadTokenCannotChangeAnything(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	board := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"})
	created := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "reader", "scope": "read"})
	if created["scope"] != "read" {
		t.Fatalf("scope in the response: %v", created)
	}
	token := strOf(t, created, "token")

	if status, _ := e.withToken(token, "GET", "/api/boards/"+id(board), nil); status != http.StatusOK {
		t.Fatalf("a read token reads: %d", status)
	}
	boardPath := "/api/boards/" + id(board)
	for method, path := range map[string]string{
		"POST": boardPath + "/lists", "PATCH": boardPath, "PUT": boardPath + "/star", "DELETE": boardPath,
	} {
		if status, _ := e.withToken(token, method, path, obj{"title": "x"}); status != http.StatusForbidden {
			t.Errorf("%s with a read token: %d, want 403", method, status)
		}
	}
	// Absent means write, anything else is refused.
	if got := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "default"})["scope"]; got != "write" {
		t.Errorf("default scope: %v", got)
	}
	ada.expectStatus(http.StatusBadRequest, "POST", "/api/me/tokens", obj{"name": "odd", "scope": "admin"})
}
