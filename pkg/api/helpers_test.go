package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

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
	// app is the server under test, for the hooks of export_test.go.
	app *api.App
	// filesDir is where the server stores attachments.
	filesDir string
	accounts int
}

func TestMain(m *testing.M) { dbtest.Run(m) }

// openRegistration is the configuration newEnv starts with.
var openRegistration = config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}

// envSetup is what newEnv starts the server with.
type envSetup struct {
	cfg  config.Config
	opts api.Options
}

// envOption changes how newEnv sets the server up.
type envOption func(*envSetup)

// newEnv starts a server on a fresh database. By default registration is open, uploads may be 1 MB,
// the background workers are off and passwords are hashed at the lowest cost, which keeps the
// fixtures fast; the options change that.
func newEnv(t *testing.T, options ...envOption) *env {
	t.Helper()
	setup := envSetup{
		cfg:  openRegistration,
		opts: api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true},
	}
	for _, option := range options {
		option(&setup)
	}
	pool := dbtest.New(t)
	filesDir := t.TempDir()
	store, err := storage.NewFilesystem(filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	app := api.NewWithOptions(t.Context(), pool, setup.cfg, store, setup.opts)
	server := httptest.NewServer(app)
	t.Cleanup(server.Close)
	return &env{t: t, url: server.URL, pool: pool, app: app, filesDir: filesDir}
}

// withConfig replaces the whole server configuration, the default included.
func withConfig(cfg config.Config) envOption {
	return func(s *envSetup) { s.cfg = cfg }
}

// withLimits replaces the abuse limits; limitsOf builds them from the defaults.
func withLimits(lim api.Limits) envOption {
	return func(s *envSetup) { s.opts.Limits = lim }
}

// withOptions changes the server options not covered by the other options.
func withOptions(change func(*api.Options)) envOption {
	return func(s *envSetup) { change(&s.opts) }
}

// withWorkers runs the background workers, which the tests of link previews and Trello imports
// need, with the link preview fetcher given (nil: the server's own).
func withWorkers(fetcher *linkpreview.Fetcher) envOption {
	return func(s *envSetup) { s.opts.NoWorkers, s.opts.Fetcher = false, fetcher }
}

// withProductionPasswordCost hashes passwords as a real server does, for the tests of the hashing itself.
func withProductionPasswordCost() envOption {
	return func(s *envSetup) { s.opts.PasswordCost = bcrypt.DefaultCost }
}

// trelloDownloadLimits sets the download budgets of Trello imports.
func trelloDownloadLimits(perImport, perDay int64) envOption {
	return withOptions(func(o *api.Options) { o.DownloadBytesPerImport, o.DownloadBytesPerDay = perImport, perDay })
}

// limitsOf is the default limits with the given changes, so that a test names only what it shrinks.
func limitsOf(change func(*api.Limits)) api.Limits {
	lim := api.DefaultLimits()
	change(&lim)
	return lim
}

// testTransport is the transport of every client the tests build. It is not http.DefaultTransport,
// whose idle connections httptest.Server.Close closes: with the tests in parallel, that cancelled
// another test's request that waited for a connection ("CloseIdleConnections called").
var testTransport = http.DefaultTransport.(*http.Transport).Clone()

// plainClient is a client without cookies on testTransport.
func plainClient() *http.Client { return &http.Client{Transport: testTransport} }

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
	// userAgent is sent as User-Agent when set.
	userAgent string
}

func (e *env) newClient() *client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return &client{t: e.t, url: e.url, pool: e.pool, http: &http.Client{Jar: jar, Transport: testTransport}}
}

// register creates the account "<name>@example.com" and returns a logged-in client.
func (e *env) register(name string) *client {
	e.t.Helper()
	c := e.newClient()
	user := c.expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": name + "@example.com", "name": name, "password": "password-" + name})
	c.id = strOf(e.t, user, "id")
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
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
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

// The accessors read a field of a decoded JSON object and fail the test, naming the key, when it
// is missing or has another type: a plain type assertion would panic without saying which field.

// strOf returns the string under key.
func strOf(t testing.TB, o obj, key string) string {
	t.Helper()
	s, ok := o[key].(string)
	if !ok {
		t.Fatalf("%q is %T (%v), want a string, in %v", key, o[key], o[key], o)
	}
	return s
}

// numOf returns the number under key; JSON numbers decode to float64.
func numOf(t testing.TB, o obj, key string) float64 {
	t.Helper()
	n, ok := o[key].(float64)
	if !ok {
		t.Fatalf("%q is %T (%v), want a number, in %v", key, o[key], o[key], o)
	}
	return n
}

// objOf returns the object under key.
func objOf(t testing.TB, o obj, key string) obj {
	t.Helper()
	sub, ok := o[key].(obj)
	if !ok {
		t.Fatalf("%q is %T (%v), want an object, in %v", key, o[key], o[key], o)
	}
	return sub
}

// listOf returns the array under key.
func listOf(t testing.TB, o obj, key string) []any {
	t.Helper()
	list, ok := o[key].([]any)
	if !ok {
		t.Fatalf("%q is %T (%v), want an array, in %v", key, o[key], o[key], o)
	}
	return list
}

// objsOf returns the array of objects under key.
func objsOf(t testing.TB, o obj, key string) []obj {
	t.Helper()
	var objs []obj
	for i, item := range listOf(t, o, key) {
		sub, ok := item.(obj)
		if !ok {
			t.Fatalf("%q[%d] is %T (%v), want an object", key, i, item, item)
		}
		objs = append(objs, sub)
	}
	return objs
}

func id(o obj) string {
	s, ok := o["id"].(string)
	if !ok {
		panic(fmt.Sprintf(`"id" is %T (%v), want a string, in %v`, o["id"], o["id"], o))
	}
	return s
}

// waitTimeout is how long waitFor lets something take that happens in the background. It only
// matters when a test fails, so it is generous for a slow machine.
const waitTimeout = 30 * time.Second

// waitFor polls until the condition holds and fails the test when it takes longer than waitTimeout.
func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	waitForState(t, what, func() (bool, any) { return condition(), nil })
}

// waitForState is waitFor for a condition that also returns what it saw, which the failure shows.
func waitForState(t *testing.T, what string, condition func() (bool, any)) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		done, seen := condition()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s, last saw: %v", what, seen)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// quietPeriod is how long settle waits.
const quietPeriod = 300 * time.Millisecond

// settle gives the server's background work time to run, for a test that asserts that nothing
// happens (no second fetch, no mail) or whose effect nothing observable marks. There is nothing to
// poll for in those cases, so the wait is a guess: it can only let a wrong "nothing" pass, never
// fail a right one. why says what should not happen; it shows in the log of a failing test.
func settle(t *testing.T, why string) {
	t.Helper()
	t.Logf("waiting %v: %s", quietPeriod, why)
	time.Sleep(quietPeriod)
}

// waitForLockWaits returns once n transactions of the test database wait for a lock: the test then
// knows that they reached their lock, without guessing how long that takes.
func waitForLockWaits(t *testing.T, e *env, n int) {
	t.Helper()
	waitForState(t, fmt.Sprintf("%d transactions to wait for a lock", n), func() (bool, any) {
		var waiting int
		err := e.pool.QueryRow(t.Context(),
			`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		return waiting >= n, waiting
	})
}

// createBoard creates a board with the given fields (at least a title) and returns its id.
func createBoard(c *client, fields obj) string {
	c.t.Helper()
	return id(c.expect(http.StatusCreated, "POST", "/api/boards", fields))
}

// createList adds a list to the board and returns its id.
func createList(c *client, boardID, title string) string {
	c.t.Helper()
	return id(c.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/lists", obj{"title": title}))
}

// createCard adds a card to the list and returns its id.
func createCard(c *client, listID, title string) string {
	c.t.Helper()
	return id(c.expect(http.StatusCreated, "POST", "/api/lists/"+listID+"/cards", obj{"title": title}))
}

func path(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// makeWorld is the body that makes a board public; registered clients are in sudo mode.
func (c *client) makeWorld() obj {
	return obj{"visibility": "world"}
}

// boardFixture is a board with two lists, used by the card tests.
type boardFixture struct {
	owner         *client
	boardID       string
	todo, done    string
	boardViewPath string
}

func newBoardFixture(e *env) boardFixture {
	owner := e.register("owner")
	boardID := createBoard(owner, obj{"title": "Work"})
	return boardFixture{
		owner:         owner,
		boardID:       boardID,
		todo:          createList(owner, boardID, "To do"),
		done:          createList(owner, boardID, "Done"),
		boardViewPath: "/api/boards/" + boardID,
	}
}

func (f boardFixture) addCard(listID, title string) string {
	return createCard(f.owner, listID, title)
}

// cardTitles returns the titles of a list's cards in board-view order.
func (f boardFixture) cardTitles(listID string) []string {
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	titles := []string{}
	for _, card := range objsOf(f.owner.t, view, "cards") {
		if card["list_id"] == listID {
			titles = append(titles, strOf(f.owner.t, card, "title"))
		}
	}
	return titles
}

// addBoardMember makes the user a board member with the given role.
func (f boardFixture) addBoardMember(user *client, role string) {
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": user.id, "role": role})
}

// count runs a query that returns one number, such as SELECT count(*), against the database.
func (e *env) count(query string, args ...any) (n int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// notificationKindsShownTo returns the kinds of the notifications the API shows the client, newest
// first; env.notificationKindsInDB reads them from the database instead, oldest first.
func notificationKindsShownTo(c *client) []string {
	kinds := []string{}
	for _, n := range notificationsOf(c, "") {
		kinds = append(kinds, strOf(c.t, n, "kind"))
	}
	return kinds
}

// notificationKindsInDB returns the activity kinds of the user's notifications, oldest first.
func (e *env) notificationKindsInDB(userID string) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(),
		`SELECT a.kind FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 ORDER BY n.id`, userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	kinds := []string{}
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			e.t.Fatal(err)
		}
		kinds = append(kinds, kind)
	}
	return kinds
}

func countKind(kinds []string, kind string) int {
	count := 0
	for _, k := range kinds {
		if k == kind {
			count++
		}
	}
	return count
}

// bodiesOf returns the bodies of the items under key (messages, comments) of a page, in page order.
func bodiesOf(t testing.TB, page obj, key string) []string {
	t.Helper()
	var out []string
	for _, item := range objsOf(t, page, key) {
		out = append(out, strOf(t, item, "body"))
	}
	return out
}
