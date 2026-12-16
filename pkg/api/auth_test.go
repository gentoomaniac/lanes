package api_test

import (
	"net/http"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestRegisterLoginLogout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.newClient()

	user := first.expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": "Ada@Example.com", "name": "Ada", "password": "correct horse"})
	if user["is_admin"] != true || user["email"] != "ada@example.com" {
		t.Fatalf("first user should be admin with a lowercased email: %v", user)
	}
	if first.expect(http.StatusOK, "GET", "/api/me", nil)["name"] != "Ada" {
		t.Fatal("registering should log in")
	}

	second := e.newClient()
	user = second.expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": "bob@example.com", "name": "Bob", "password": "battery staple"})
	if user["is_admin"] != false {
		t.Fatalf("second user must not be admin: %v", user)
	}
	second.expect(http.StatusConflict, "POST", "/api/auth/register",
		obj{"email": "ADA@example.com", "name": "Ada Again", "password": "correct horse"})

	first.expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil)
	first.expect(http.StatusUnauthorized, "GET", "/api/me", nil)

	first.expect(http.StatusUnauthorized, "POST", "/api/auth/login",
		obj{"email": "ada@example.com", "password": "wrong password"})
	first.expect(http.StatusOK, "POST", "/api/auth/login",
		obj{"email": "ada@example.com", "password": "correct horse"})
	first.expect(http.StatusOK, "GET", "/api/me", nil)
}

func TestSessionCookieAttributes(t *testing.T) {
	t.Parallel()
	e := newEnvWithConfig(t, config.Config{RegistrationMode: config.RegistrationOpen, CookieSecure: true})
	c := e.newClient()

	var user obj
	status, resp := c.send("POST", "/api/auth/register",
		obj{"email": "ada@example.com", "name": "Ada", "password": "correct horse"}, true, &user)
	if status != http.StatusCreated {
		t.Fatalf("register: %d", status)
	}
	cookies := resp.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("want one cookie, got %v", cookies)
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge < 0 {
		t.Fatalf("cookie attributes wrong: %+v", cookie)
	}
}

func TestRegistrationClosedStillAllowsFirstUser(t *testing.T) {
	t.Parallel()
	e := newEnvWithConfig(t, config.Config{RegistrationMode: config.RegistrationAdmin})

	e.newClient().expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": "ada@example.com", "name": "Ada", "password": "correct horse"})
	e.newClient().expect(http.StatusForbidden, "POST", "/api/auth/register",
		obj{"email": "bob@example.com", "name": "Bob", "password": "battery staple"})
}

func TestMutationsNeedCSRFHeader(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := e.newClient()
	body := obj{"email": "ada@example.com", "name": "Ada", "password": "correct horse"}

	if status, _ := c.send("POST", "/api/auth/register", body, false, nil); status != http.StatusForbidden {
		t.Fatalf("register without header: status %d, want 403", status)
	}
	if status, _ := c.send("GET", "/api/healthz", nil, false, nil); status != http.StatusOK {
		t.Fatalf("GET without header: status %d, want 200", status)
	}
	c.expect(http.StatusCreated, "POST", "/api/auth/register", body)
}

func TestProfileUpdate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := e.register("ada")

	me := c.expect(http.StatusOK, "PATCH", "/api/me", obj{"name": "Ada L.", "theme": "dark"})
	if me["name"] != "Ada L." || me["theme"] != "dark" {
		t.Fatalf("profile not updated: %v", me)
	}
	c.expect(http.StatusBadRequest, "PATCH", "/api/me", obj{"theme": "neon"})

	c.expect(http.StatusForbidden, "PATCH", "/api/me", obj{"password": "new password", "current_password": "nope"})
	c.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "new password", "current_password": "password-ada"})
	e.newClient().expect(http.StatusOK, "POST", "/api/auth/login",
		obj{"email": "ada@example.com", "password": "new password"})
}

func TestUserSearch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	e.register("bob")

	found := ada.expectList(http.StatusOK, "GET", "/api/users?q=BO", nil)
	if len(found) != 1 || found[0]["name"] != "bob" {
		t.Fatalf("search result: %v", found)
	}
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/users?q=bo", nil)
}

func TestPasswordChangeRevokesOtherSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	laptop := e.register("ada")
	phone := e.newClient()
	phone.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": "password-ada"})

	laptop.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "a-new-password", "current_password": "password-ada"})

	laptop.expect(http.StatusOK, "GET", "/api/me", nil)
	phone.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
}

// The other tests hash with bcrypt.MinCost to stay fast; this one keeps the production cost covered.
func TestPasswordsAreHashedWithTheProductionCost(t *testing.T) {
	t.Parallel()
	e := newEnvWithOptions(t, config.Config{RegistrationMode: config.RegistrationOpen}, api.Options{})
	c := e.newClient()
	c.expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": "ada@example.com", "name": "Ada", "password": "correct horse"})

	var hash string
	if err := e.pool.QueryRow(t.Context(), `SELECT password_hash FROM users`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != bcrypt.DefaultCost {
		t.Fatalf("cost %d, err %v; want %d", cost, err, bcrypt.DefaultCost)
	}
	c.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": "correct horse"})
}
