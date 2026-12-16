package api_test

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestConnectStoresTheTokenEncryptedAndNeverReturnsIt(t *testing.T) {
	t.Parallel()
	fake := newFakeTrello(t)
	e := newEnv(t, withConfig(fake.config()))
	ada := e.register("ada")

	status := ada.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)
	if status["connected"] != false || status["api_key"] != fakeTrelloKey {
		t.Fatalf("before connecting: %v", status)
	}

	ada.expect(http.StatusBadRequest, "PUT", "/api/import/trello/connection", obj{"token": "wrong-token", "state": ada.newTrelloState()})
	ada.expect(http.StatusBadRequest, "PUT", "/api/import/trello/connection", obj{"token": "bad token\r\nX: y", "state": ada.newTrelloState()})
	connected := ada.connectTrello()
	if connected["connected"] != true || connected["trello_username"] != "trellouser" || connected["expires_at"] == nil {
		t.Fatalf("connected: %v", connected)
	}
	for _, response := range []obj{connected, ada.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)} {
		if _, hasToken := response["token"]; hasToken {
			t.Fatalf("the token is in the response: %v", response)
		}
	}

	var stored []byte
	var lifetimeSeconds float64
	err := e.pool.QueryRow(context.Background(),
		`SELECT credentials, extract(epoch FROM expires_at - now()) FROM trello_connections`).Scan(&stored, &lifetimeSeconds)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(fakeTrelloToken)) {
		t.Error("the token is stored in plaintext")
	}
	if lifetimeSeconds > 3600 || lifetimeSeconds < 3500 {
		t.Errorf("a connection must last at most an hour, has %.0f seconds", lifetimeSeconds)
	}

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/import/trello/connection", nil)
	if ada.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)["connected"] != false {
		t.Error("still connected after disconnecting")
	}
}

func TestConnectionIsPrivateAndExpires(t *testing.T) {
	t.Parallel()
	fake := newFakeTrello(t)
	e := newEnv(t, withConfig(fake.config()))
	ada, bob := e.register("ada"), e.register("bob")
	ada.connectTrello()

	if bob.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)["connected"] != false {
		t.Error("one user sees the connection of another")
	}
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/import/trello/account", nil)

	if _, err := e.pool.Exec(context.Background(), `UPDATE trello_connections SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if ada.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)["connected"] != false {
		t.Error("an expired connection counts as connected")
	}
}

func TestConnectNeedsTheStateOfTheSameUserOnce(t *testing.T) {
	t.Parallel()
	fake := newFakeTrello(t)
	e := newEnv(t, withConfig(fake.config()))
	ada, bob := e.register("ada"), e.register("bob")
	connect := func(c *client, state string) int {
		return c.do("PUT", "/api/import/trello/connection", obj{"token": fakeTrelloToken, "state": state}, nil)
	}

	if status := connect(ada, ""); status != http.StatusBadRequest {
		t.Errorf("without a state: %d", status)
	}
	state := ada.newTrelloState()
	if status := connect(bob, state); status != http.StatusBadRequest {
		t.Errorf("the state of another user: %d", status)
	}
	if status := connect(ada, "made-up"); status != http.StatusBadRequest {
		t.Errorf("a wrong state: %d", status)
	}
	if status := connect(ada, state); status != http.StatusOK {
		t.Errorf("the right state: %d", status)
	}
	if status := connect(ada, state); status != http.StatusBadRequest {
		t.Errorf("a state can be used once: %d", status)
	}

	state = ada.newTrelloState()
	if _, err := e.pool.Exec(context.Background(), `UPDATE trello_connect_states SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if status := connect(ada, state); status != http.StatusBadRequest {
		t.Errorf("an expired state: %d", status)
	}
}

func TestConnectWithoutInstanceKeyNeedsOwnKey(t *testing.T) {
	t.Parallel()
	fake := newFakeTrello(t)
	cfg := fake.config()
	cfg.TrelloAPIKey = ""
	e := newEnv(t, withConfig(cfg))
	ada := e.register("ada")

	if key := ada.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)["api_key"]; key != "" {
		t.Fatalf("no instance key was set: %v", key)
	}
	ada.expect(http.StatusBadRequest, "PUT", "/api/import/trello/connection", obj{"token": fakeTrelloToken})
	ada.expect(http.StatusOK, "PUT", "/api/import/trello/connection", obj{"api_key": fakeTrelloKey, "token": fakeTrelloToken})
}

func TestConnectReportsUnreachableTrello(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{TrelloAPIKey: fakeTrelloKey, TrelloBaseURL: "http://127.0.0.1:1"}))
	ada := e.register("ada")
	ada.expect(http.StatusBadGateway, "PUT", "/api/import/trello/connection", obj{"token": fakeTrelloToken, "state": ada.newTrelloState()})
}
