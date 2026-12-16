package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/linkpreview"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// obj is a decoded JSON object.
type obj = map[string]any

// env is a running API on a fresh database.
type env struct {
	t    *testing.T
	url  string
	pool *pgxpool.Pool
	// filesDir is where the server stores attachments.
	filesDir string
	accounts int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWithConfig(t, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1})
}

func newEnvWithConfig(t *testing.T, cfg config.Config) *env {
	t.Helper()
	return newEnvWithOptions(t, cfg, api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true})
}

// newEnvWithWorkers is newEnvWithConfig with the background workers running, which the tests of
// link previews and Trello imports need, and the link preview fetcher given (nil: the server's own).
// tweaks change the options last.
func newEnvWithWorkers(t *testing.T, cfg config.Config, fetcher *linkpreview.Fetcher, tweaks ...func(*api.Options)) *env {
	t.Helper()
	opts := api.Options{Fetcher: fetcher, PasswordCost: bcrypt.MinCost}
	for _, tweak := range tweaks {
		tweak(&opts)
	}
	return newEnvWithOptions(t, cfg, opts)
}

// trelloDownloadLimits sets the download budgets of Trello imports.
func trelloDownloadLimits(perImport, perDay int64) func(*api.Options) {
	return func(o *api.Options) { o.DownloadBytesPerImport, o.DownloadBytesPerDay = perImport, perDay }
}

// newEnvWithLimits is newEnvWithConfig with the abuse limits given.
func newEnvWithLimits(t *testing.T, cfg config.Config, lim api.Limits) *env {
	t.Helper()
	return newEnvWithOptions(t, cfg, api.Options{Limits: lim, PasswordCost: bcrypt.MinCost})
}

// newEnvWithOptions is newEnvWithConfig with exactly the options given: a zero PasswordCost is
// the production cost, unlike in the other helpers, which make the fixtures cheap.
func newEnvWithOptions(t *testing.T, cfg config.Config, opts api.Options) *env {
	t.Helper()
	pool := dbtest.New(t)
	filesDir := t.TempDir()
	store, err := storage.NewFilesystem(filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewWithOptions(t.Context(), pool, cfg, store, opts))
	t.Cleanup(server.Close)
	return &env{t: t, url: server.URL, pool: pool, filesDir: filesDir}
}

// client is one browser: it keeps its own cookies.
type client struct {
	t    *testing.T
	url  string
	http *http.Client
	// pool is the server's database, which the helpers of the event streams send events through.
	pool *pgxpool.Pool
	id   string
	// password is the one register gave the account.
	password string
	// clientID is sent as X-Client-Id when set, like a browser tab does.
	clientID string
	// forwardedFor is sent as X-Forwarded-For when set, like a reverse proxy does.
	forwardedFor string
}

func (e *env) newClient() *client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return &client{t: e.t, url: e.url, pool: e.pool, http: &http.Client{Jar: jar}}
}

// register creates the account "<name>@example.com" and returns a logged-in client.
func (e *env) register(name string) *client {
	e.t.Helper()
	c := e.newClient()
	user := c.expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": name + "@example.com", "name": name, "password": "password-" + name})
	c.id = user["id"].(string)
	c.password = "password-" + name
	c.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": c.password})
	return c
}

// nextAccount numbers the accounts a test makes up, so that their names do not clash.
func (e *env) nextAccount() int {
	e.accounts++
	return e.accounts
}

// login is a new browser that logs in as "<name>@example.com": its session is not in sudo mode.
func (e *env) login(name string) *client {
	e.t.Helper()
	c := e.newClient()
	c.password = "password-" + name
	c.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": name + "@example.com", "password": c.password})
	return c
}

// endSudo lets the sudo windows of all sessions run out.
func (e *env) endSudo() {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE sessions SET sudo_until = now() - interval '1 second'`); err != nil {
		e.t.Fatal(err)
	}
}

// do sends the request with the CSRF header and decodes the JSON response (if any) into out.
func (c *client) do(method, path string, body any, out any) int {
	c.t.Helper()
	status, _ := c.send(method, path, body, true, out)
	return status
}

func (c *client) send(method, path string, body any, withCSRF bool, out any) (int, *http.Response) {
	c.t.Helper()
	var reader bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&reader).Encode(body); err != nil {
			c.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, c.url+path, &reader)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.clientID != "" {
		req.Header.Set("X-Client-Id", c.clientID)
	}
	if c.forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", c.forwardedFor)
	}
	if withCSRF {
		req.Header.Set("X-Requested-With", "lanes")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			c.t.Fatalf("%s %s: decode response: %v", method, path, err)
		}
	}
	return resp.StatusCode, resp
}

// expect sends the request, fails unless the status matches and returns the JSON object.
func (c *client) expect(status int, method, path string, body any) obj {
	c.t.Helper()
	var out obj
	if got := c.do(method, path, body, &out); got != status {
		c.t.Fatalf("%s %s: status %d, want %d (%v)", method, path, got, status, out)
	}
	return out
}

// expectList is expect for endpoints that return a JSON array.
func (c *client) expectList(status int, method, path string, body any) []obj {
	c.t.Helper()
	var out []obj
	if got := c.do(method, path, body, &out); got != status {
		c.t.Fatalf("%s %s: status %d, want %d", method, path, got, status)
	}
	return out
}

// expectStatus is expect for responses whose body does not matter.
func (c *client) expectStatus(status int, method, path string, body any) {
	c.t.Helper()
	if got := c.do(method, path, body, nil); got != status {
		c.t.Fatalf("%s %s: status %d, want %d", method, path, got, status)
	}
}

func id(o obj) string { return o["id"].(string) }

func path(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// makeWorld is the body that makes a board public; registered clients are in sudo mode.
func (c *client) makeWorld() obj {
	return obj{"visibility": "world"}
}
