package api_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

// newPushEnvWith is a server whose public URL is https, which push needs, started with the options.
func newPushEnvWith(t *testing.T, options ...envOption) *env {
	t.Helper()
	cfg := openRegistration
	cfg.PublicURL = "https://lanes.example.com"
	return newEnv(t, append([]envOption{withConfig(cfg)}, options...)...)
}

// newPushEnv is newPushEnvWith with changes to the configuration.
func newPushEnv(t *testing.T, change ...func(*config.Config)) *env {
	t.Helper()
	cfg := openRegistration
	cfg.PublicURL = "https://lanes.example.com"
	for _, apply := range change {
		apply(&cfg)
	}
	return newEnv(t, withConfig(cfg))
}

func (e *env) storedSettingKeys(prefix string) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT key FROM server_settings WHERE key LIKE $1 ORDER BY key`, prefix+"%")
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			e.t.Fatal(err)
		}
		keys = append(keys, key)
	}
	return keys
}

func TestPushConfigIsOffWithoutAnHTTPSPublicURL(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	answer := ada.expect(http.StatusOK, "GET", "/api/me/push/config", nil)

	if answer["enabled"] != false || answer["vapid_public_key"] != "" || len(e.storedSettingKeys("vapid_")) != 0 {
		t.Fatalf("config = %v, stored keys %v", answer, e.storedSettingKeys("vapid_"))
	}
	ada.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"push_enabled": true})
	ada.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"push_enabled": true, "public_url": "https://lanes.example.com"})
}

func TestPushIsOnByDefaultWithAnHTTPSPublicURLAndTheEnvironmentOrAnAdminTurnsItOff(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	if ada.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["push_enabled"] != true {
		t.Fatal("push is not on by default with an https public URL")
	}

	ada.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"push_enabled": false})
	if config := ada.expect(http.StatusOK, "GET", "/api/me/push/config", nil); config["enabled"] != false {
		t.Fatalf("config after turning push off: %v", config)
	}

	fromEnvironment := newPushEnv(t, func(c *config.Config) { c.PushEnabled = "false" })
	bob := fromEnvironment.register("bob")
	if bob.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["push_enabled"] != false {
		t.Fatal("PUSH_ENABLED=false did not turn push off")
	}
	bob.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"push_enabled": true})
	if bob.expect(http.StatusOK, "GET", "/api/me/push/config", nil)["enabled"] != true {
		t.Fatal("a stored choice must win over PUSH_ENABLED")
	}
}

func TestPushConfigCreatesTheKeyPairOnceAndKeepsTheSecretToItself(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	if keys := e.storedSettingKeys("vapid_"); len(keys) != 0 {
		t.Fatalf("a fresh database has VAPID rows: %v", keys)
	}

	var wg sync.WaitGroup
	configs := make([]obj, 6)
	for i := range configs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			configs[i] = ada.expect(http.StatusOK, "GET", "/api/me/push/config", nil)
		}()
	}
	wg.Wait()

	public := strOf(t, configs[0], "vapid_public_key")
	raw, err := base64.RawURLEncoding.DecodeString(public)
	if err != nil || len(raw) != 65 || raw[0] != 4 {
		t.Fatalf("the public key is not an uncompressed P-256 point: %q, %v", public, err)
	}
	sum := sha256.Sum256(raw)
	wantKeyID := hex.EncodeToString(sum[:])[:8]
	for _, config := range configs {
		if config["enabled"] != true || config["vapid_public_key"] != public || config["key_id"] != wantKeyID {
			t.Fatalf("config = %v, want key %s with id %s", config, public, wantKeyID)
		}
	}
	if keys := e.storedSettingKeys("vapid_"); len(keys) != 2 {
		t.Fatalf("stored rows: %v", keys)
	}

	var private string
	if err := e.pool.QueryRow(t.Context(), `SELECT value #>> '{}' FROM server_settings WHERE key = 'vapid_private_key'`).Scan(&private); err != nil {
		t.Fatal(err)
	}
	settings := ada.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if settings["vapid_key_id"] != wantKeyID {
		t.Errorf("vapid_key_id = %v, want %s", settings["vapid_key_id"], wantKeyID)
	}
	for _, answer := range append(configs, settings) {
		for _, value := range answer {
			if text, ok := value.(string); ok && strings.Contains(text, private) {
				t.Errorf("the private key is in an answer: %v", answer)
			}
		}
	}
	if _, isField := settings["vapid_private_key"]; isField {
		t.Error("the settings API has a VAPID private key field")
	}
	for _, row := range e.auditRows("setting.changed") {
		if strings.HasPrefix(row.TargetID, "vapid_") {
			t.Errorf("a key creation was audited as a setting change: %+v", row)
		}
	}
}

func TestPushRoutesAreForSessionsOnly(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	token := createToken(t, ada, "script", nil)

	if status, _ := e.withToken(token, "GET", "/api/me/push/config", nil); status != http.StatusForbidden {
		t.Errorf("push config with a token: %d, want 403", status)
	}
	ada.expect(http.StatusOK, "GET", "/api/me/push/config", nil)
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/me/push/config", nil)
}

func TestResettingTheKeysNeedsAnAdminAndThePasswordAndIsAudited(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	before := strOf(t, ada.expect(http.StatusOK, "GET", "/api/me/push/config", nil), "key_id")

	bob.expect(http.StatusForbidden, "POST", "/api/admin/push/reset-keys", nil)
	e.endSudo()
	if answer := ada.expect(http.StatusForbidden, "POST", "/api/admin/push/reset-keys", nil); answer["code"] != "password_required" {
		t.Fatalf("without the password: %v", answer)
	}
	if got := strOf(t, ada.expect(http.StatusOK, "GET", "/api/me/push/config", nil), "key_id"); got != before {
		t.Fatalf("a refused reset changed the key: %s", got)
	}

	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	reset := ada.expect(http.StatusOK, "POST", "/api/admin/push/reset-keys", nil)

	after := strOf(t, ada.expect(http.StatusOK, "GET", "/api/me/push/config", nil), "key_id")
	if after == before || reset["vapid_key_id"] != after {
		t.Fatalf("key id before %s, after %s, reset answered %v", before, after, reset)
	}
	row := e.onlyAuditRow("push.keys_rotated")
	if row.Details["old_key_id"] != before || row.Details["new_key_id"] != after {
		t.Errorf("audit details: %v", row.Details)
	}
	if keys := e.storedSettingKeys("vapid_"); len(keys) != 2 {
		t.Errorf("stored rows after the reset: %v", keys)
	}
}
