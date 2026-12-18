package api_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// exportLimitsOf shrinks the export limits of a server; the others stay as they are.
func exportLimitsOf(change func(*api.Limits)) envOption { return withLimits(limitsOf(change)) }

// exportAsync starts the export in the background and returns what it answered.
func (c *client) exportAsync() <-chan exportResponse {
	answer := make(chan exportResponse, 1)
	go func() { answer <- c.export() }()
	return answer
}

// holdLock holds the advisory lock 7001 until the returned function is called (once or often). Rows of the
// audit log that the trigger below watches wait for it: the export blocks right at its start row
// with its slot taken, without any load.
func (e *env) holdLock() (release func()) {
	e.t.Helper()
	conn, err := e.pool.Acquire(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := conn.Exec(e.t.Context(), `SELECT pg_advisory_lock(7001)`); err != nil {
		e.t.Fatal(err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if _, err := conn.Exec(context.WithoutCancel(e.t.Context()), `SELECT pg_advisory_unlock(7001)`); err != nil {
				e.t.Error(err)
			}
			conn.Release()
		})
	}
}

// pauseExportStarts makes the start row of an export wait for holdLock.
func (e *env) pauseExportStarts() {
	e.t.Helper()
	_, err := e.pool.Exec(e.t.Context(), `
		CREATE FUNCTION pause_export() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(7001); RETURN NEW; END $$;
		CREATE TRIGGER pause_export BEFORE INSERT ON audit_log FOR EACH ROW WHEN (NEW.kind = 'account.export_started') EXECUTE FUNCTION pause_export()`)
	if err != nil {
		e.t.Fatal(err)
	}
}

// waitForBlocked waits until a statement waits for the advisory lock.
func (e *env) waitForAdvisoryLock() {
	e.t.Helper()
	waitFor(e.t, "a statement that waits for the lock", func() bool {
		var waiting int
		err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&waiting)
		return err == nil && waiting > 0
	})
}

// exportRows returns the details of the audit rows of that kind, oldest first.
func (e *env) exportRows(kind string) []obj {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT details FROM audit_log WHERE kind = $1 ORDER BY id`, kind)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var all []obj
	for rows.Next() {
		var details obj
		if err := rows.Scan(&details); err != nil {
			e.t.Fatal(err)
		}
		all = append(all, details)
	}
	return all
}

// waitForExportRow waits for the end row of an export, which is written after the response.
func (e *env) waitForExportRow(kind string) obj {
	e.t.Helper()
	var found obj
	waitFor(e.t, "the audit row "+kind, func() bool {
		if rows := e.exportRows(kind); len(rows) > 0 {
			found = rows[len(rows)-1]
			return true
		}
		return false
	})
	return found
}

func TestPersonalExportRecordsItsStartAndItsEnd(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	got := f.ada.export()
	if got.status != http.StatusOK {
		t.Fatalf("export: %d", got.status)
	}
	ended := f.e.waitForExportRow("account.exported")
	if kinds := f.e.exportAuditKinds(); strings.Join(kinds, ",") != "account.export_started,account.exported" {
		t.Errorf("rows: %v", kinds)
	}
	var file obj
	if err := json.Unmarshal(got.body, &file); err != nil {
		t.Fatal(err)
	}
	if numOf(t, ended, "bytes") != float64(len(got.body)) {
		t.Errorf("bytes %v, the file has %d", ended["bytes"], len(got.body))
	}
	rows := objOf(t, ended, "rows")
	for section, count := range objOf(t, objOf(t, file, "meta"), "rows") {
		if rows[section] != count || count != float64(len(listOf(t, file, section))) {
			t.Errorf("section %s: row says %v, meta %v, file %d", section, rows[section], count, len(listOf(t, file, section)))
		}
	}
	// The export's own rows are not in the file it writes.
	if strings.Contains(string(got.body), "account.export") {
		t.Errorf("the export holds its own audit rows")
	}
}

func TestPersonalExportIsRefusedWhenItsStartCannotBeRecorded(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	_, err := f.e.pool.Exec(t.Context(), `
		CREATE FUNCTION refuse_export() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no audit'; END $$;
		CREATE TRIGGER refuse_export BEFORE INSERT ON audit_log FOR EACH ROW WHEN (NEW.kind = 'account.export_started') EXECUTE FUNCTION refuse_export()`)
	if err != nil {
		t.Fatal(err)
	}
	got := f.ada.export()
	if got.status != http.StatusInternalServerError || strings.Contains(string(got.body), "lanes-personal-export") || got.header.Get("Content-Disposition") != "" {
		t.Fatalf("export without an audit row: %d %s %v", got.status, got.body, got.header)
	}
}

func TestPersonalExportAllowsThreeStartsPerHour(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	for range 3 {
		f.ada.exportFile()
	}
	got := f.ada.export()
	if got.status != http.StatusTooManyRequests || got.header.Get("Retry-After") == "" {
		t.Fatalf("the 4th export: %d %v", got.status, got.header)
	}
	if status := f.zebulon.export().status; status != http.StatusOK {
		t.Errorf("another person's export: %d", status)
	}
	f.e.waitForExportRow("account.export_refused")
	if refused := f.e.exportRows("account.export_refused"); len(refused) != 1 || refused[0]["reason"] != "limit" {
		t.Errorf("refusal rows: %v", refused)
	}
	f.ada.export()
	if refused := f.e.exportRows("account.export_refused"); len(refused) != 1 {
		t.Errorf("a repeated refusal in the hour is one row: %v", refused)
	}
}

func TestPersonalExportRunsOnceAtATimePerPersonAndInFewSlots(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) { l.ExportSlots, l.ExportQueue = 1, 0 }))
	f.e.pauseExportStarts()
	release := f.e.holdLock()
	defer release()

	first := f.ada.exportAsync()
	f.e.waitForAdvisoryLock()
	if status := f.ada.export().status; status != http.StatusTooManyRequests {
		t.Errorf("a second export of the same person: %d", status)
	}
	if status := f.zebulon.export().status; status != http.StatusServiceUnavailable {
		t.Errorf("an export of another person while the slot is taken: %d", status)
	}
	release()
	if got := <-first; got.status != http.StatusOK || got.err != nil {
		t.Fatalf("the first export: %d %v", got.status, got.err)
	}
	if status := f.zebulon.export().status; status != http.StatusOK {
		t.Errorf("the slot is free again: %d", status)
	}
	reasons := map[any]bool{}
	for _, row := range f.e.exportRows("account.export_refused") {
		reasons[row["reason"]] = true
	}
	if !reasons["limit"] || !reasons["busy"] {
		t.Errorf("refusal reasons: %v", reasons)
	}
}

// A start row that cannot be written in time ends the export and frees its slot.
func TestPersonalExportReleasesItsSlotWhenTheStartRowStalls(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) {
		l.ExportSlots, l.ExportQueue, l.ExportTimeout = 1, 0, 400*time.Millisecond
	}))
	f.e.pauseExportStarts()
	release := f.e.holdLock()
	defer release()

	if got := f.ada.export(); got.status != http.StatusInternalServerError || strings.Contains(string(got.body), "complete") {
		t.Fatalf("export whose start row stalls: %d %s", got.status, got.body)
	}
	release()
	if status := f.zebulon.export().status; status != http.StatusOK {
		t.Errorf("the slot is free after the timeout: %d", status)
	}
}

func TestPersonalExportWaitsInTheQueueForASlotAndThenGivesUp(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) {
		l.ExportSlots, l.ExportQueue, l.ExportWait = 1, 1, 300*time.Millisecond
	}))
	f.e.pauseExportStarts()
	release := f.e.holdLock()
	defer release()

	first := f.ada.exportAsync()
	f.e.waitForAdvisoryLock()
	started := time.Now()
	if status := f.zebulon.export().status; status != http.StatusServiceUnavailable || time.Since(started) < 250*time.Millisecond {
		t.Errorf("a waiting export gives up with 503 after the wait: %d after %v", status, time.Since(started))
	}
	release()
	<-first
}

func TestPersonalExportCutsASectionAtItsRowCapAndStaysComplete(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) { l.ExportRowCap, l.ExportAuditRowCap = 2, 3 }))
	card := createCard(f.ada, createList(f.ada, f.teamBoard, "More"), "More cards")
	for _, text := range []string{"cap-one", "cap-two", "cap-three"} {
		f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": text})
	}

	file := f.ada.exportFile()
	comments := objsOf(t, file, "comments")
	if len(comments) != 2 || comments[0]["body"] != "cap-three" || comments[1]["body"] != "cap-two" || file["comments_truncated"] != true {
		t.Errorf("comments: %v truncated %v", comments, file["comments_truncated"])
	}
	if len(objsOf(t, file, "audit")) != 3 || file["audit_truncated"] != true {
		t.Errorf("audit rows: %d truncated %v", len(objsOf(t, file, "audit")), file["audit_truncated"])
	}
	meta := objOf(t, file, "meta")
	if got := fmt.Sprint(meta["truncated"]); got != "[comments audit]" || meta["complete"] != true {
		t.Errorf("meta: %v", meta)
	}
	ended := f.e.waitForExportRow("account.exported")
	if got := fmt.Sprint(ended["truncated"]); got != "[comments audit]" {
		t.Errorf("end row: %v", ended)
	}
}

// fillComments inserts n comments of size bytes for the person, directly, to make a large file.
func (e *env) fillComments(userID, boardID string, n, size int) {
	e.t.Helper()
	_, err := e.pool.Exec(e.t.Context(),
		`INSERT INTO comments (card_id, user_id, body)
		 SELECT (SELECT id FROM cards WHERE board_id = $2 LIMIT 1), $1, repeat('x', $4) FROM generate_series(1, $3)`,
		userID, boardID, n, size)
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestPersonalExportFailsAtTheByteCapAndNeverLooksComplete(t *testing.T) {
	t.Parallel()
	t.Run("before anything was sent", func(t *testing.T) {
		t.Parallel()
		f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) { l.ExportMaxBytes = 2000 }))
		got := f.ada.export()
		if got.status != http.StatusInternalServerError || strings.Contains(string(got.body), "complete") {
			t.Fatalf("export over the cap: %d %s", got.status, got.body)
		}
		if row := f.e.waitForExportRow("account.export_failed"); row["reason"] != "bytes_cap" {
			t.Errorf("end row: %v", row)
		}
	})
	t.Run("after the first bytes went out", func(t *testing.T) {
		t.Parallel()
		f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) { l.ExportMaxBytes = 100_000 }))
		f.e.fillComments(f.ada.id, f.teamBoard, 12, 10_000)
		got := f.ada.export()
		if got.err == nil || strings.Contains(string(got.body), `"complete"`) {
			t.Fatalf("the cut file ended cleanly: %v, %d bytes, complete: %v", got.err, len(got.body), strings.Contains(string(got.body), `"complete"`))
		}
		row := f.e.waitForExportRow("account.export_failed")
		if row["reason"] != "bytes_cap" || numOf(t, row, "bytes") > 100_000 {
			t.Errorf("end row: %v", row)
		}
		if kinds := f.e.exportAuditKinds(); strings.Contains(strings.Join(kinds, ","), "account.exported") {
			t.Errorf("rows: %v", kinds)
		}
	})
}

// holdTable holds a table so that the export's query of it waits, and returns the way to let go.
func (e *env) holdTable(table string) (release func()) {
	e.t.Helper()
	tx, err := e.pool.Begin(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := tx.Exec(e.t.Context(), `LOCK TABLE `+table+` IN ACCESS EXCLUSIVE MODE`); err != nil {
		e.t.Fatal(err)
	}
	return func() { _ = tx.Rollback(context.WithoutCancel(e.t.Context())) } // a second rollback does nothing
}

func TestPersonalExportStopsAtItsTimeout(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) { l.ExportTimeout = 400 * time.Millisecond }))
	release := f.e.holdTable("external_identities")
	defer release()

	got := f.ada.export()
	if got.status != http.StatusInternalServerError || strings.Contains(string(got.body), "complete") {
		t.Fatalf("export that times out: %d %s", got.status, got.body)
	}
	if row := f.e.waitForExportRow("account.export_failed"); row["reason"] != "query" {
		t.Errorf("end row: %v", row)
	}
	release()
	f.ada.exportFile()
}

func TestPersonalExportOfACancelledRequestStopsItsQueries(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) { l.ExportSlots, l.ExportQueue = 1, 0 }))
	release := f.e.holdTable("external_identities")
	defer release()

	ctx, cancel := context.WithCancel(t.Context())
	request, err := http.NewRequestWithContext(ctx, "POST", f.ada.url+"/api/me/export", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Requested-With", "lanes")
	failed := make(chan error, 1)
	go func() {
		_, err := f.ada.http.Do(request)
		failed <- err
	}()
	f.e.waitForTableLock("external_identities")
	cancel()
	if err := <-failed; err == nil {
		t.Fatal("the cancelled request answered")
	}
	f.e.waitForExportRow("account.export_cancelled")
	// The slot is free and the query is gone, so the table can be locked again by someone else.
	release()
	f.zebulon.exportFile()
}

// waitForTableLock waits until a query waits for a lock on the table.
func (e *env) waitForTableLock(table string) {
	e.t.Helper()
	waitFor(e.t, "a query that waits for "+table, func() bool {
		var waiting int
		err := e.pool.QueryRow(e.t.Context(),
			`SELECT count(*) FROM pg_locks WHERE locktype = 'relation' AND NOT granted AND relation = $1::regclass AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`, table).Scan(&waiting)
		return err == nil && waiting > 0
	})
}

// A client that does not read cannot keep its slot: the write deadline ends the export, whatever
// the protocol.
func TestPersonalExportOfAClientThatDoesNotReadEndsAtTheWriteDeadline(t *testing.T) {
	t.Parallel()
	t.Run("HTTP/1.1", func(t *testing.T) {
		t.Parallel()
		f := newExportFixture(t, exportLimitsOf(func(l *api.Limits) {
			l.ExportSlots, l.ExportQueue, l.ExportWriteTimeout = 1, 0, time.Second
		}))
		f.e.fillComments(f.ada.id, f.teamBoard, 330, 60_000)
		address := strings.TrimPrefix(f.e.url, "http://")
		conn, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		request := "POST /api/me/export HTTP/1.1\r\nHost: " + address + "\r\nX-Requested-With: lanes\r\nContent-Length: 0\r\nCookie: " +
			f.ada.sessionCookie().Name + "=" + f.ada.sessionCookie().Value + "\r\n\r\n"
		if _, err := conn.Write([]byte(request)); err != nil {
			t.Fatal(err)
		}
		row := f.e.waitForExportRow("account.export_failed")
		if row["reason"] != "write_deadline" {
			t.Errorf("end row: %v", row)
		}
		if status := f.zebulon.export().status; status != http.StatusOK {
			t.Errorf("the slot is free after the deadline: %d", status)
		}
	})

	// The client's socket is not read any more after the first bytes, so the server's data frame
	// stays blocked: the stream reset of the write deadline would queue behind it, and only the
	// connection watchdog frees the handler.
	t.Run("HTTP/2", func(t *testing.T) {
		t.Parallel()
		pool := dbtest.New(t)
		register := newTLSEnv(t, pool, exportLimitsOf(func(l *api.Limits) {
			l.ExportSlots, l.ExportQueue, l.ExportWriteTimeout = 1, 0, time.Second
		}))
		ada, zebulon := register("ada"), register("zebulon")
		e := &env{t: t, pool: pool}
		boardID := createBoard(ada, obj{"title": "Big"})
		createCard(ada, createList(ada, boardID, "L"), "C")
		e.fillComments(ada.id, boardID, 330, 60_000)

		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		stalled := &client{t: t, url: ada.url, pool: pool, http: &http.Client{Jar: ada.http.Jar, Transport: stallingTransport(release)}}
		request, err := http.NewRequest("POST", ada.url+"/api/me/export", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-Requested-With", "lanes")
		response, err := stalled.http.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.ProtoMajor != 2 {
			t.Fatalf("the test did not run over HTTP/2: %s", response.Proto)
		}
		row := e.waitForExportRow("account.export_failed")
		if row["reason"] != "write_deadline" {
			t.Errorf("end row: %v", row)
		}
		if status := zebulon.export().status; status != http.StatusOK {
			t.Errorf("the slot is free after the deadline: %d", status)
		}
	})
}

// stallingConn reads the first bytes of its connection and then never again, like a client whose
// socket nobody reads; release lets the blocked read go.
type stallingConn struct {
	net.Conn
	budget  atomic.Int64
	release <-chan struct{}
}

func (c *stallingConn) Read(p []byte) (int, error) {
	left := c.budget.Load()
	if left <= 0 {
		<-c.release
		return 0, net.ErrClosed
	}
	if int64(len(p)) > left {
		p = p[:left]
	}
	n, err := c.Conn.Read(p)
	c.budget.Add(-int64(n))
	return n, err
}

// stallingTransport speaks HTTP/2 over a connection that stops being read after 100 kB.
func stallingTransport(release <-chan struct{}) *http.Transport {
	return &http.Transport{
		ForceAttemptHTTP2: true,
		DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			raw, err := (&net.Dialer{}).DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			if tcp, ok := raw.(*net.TCPConn); ok {
				_ = tcp.SetReadBuffer(4096) // so that the server's frames fill the socket early
			}
			stalling := &stallingConn{Conn: raw, release: release}
			stalling.budget.Store(100_000)
			conn := tls.Client(stalling, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2"}}) //nolint:gosec // a test server
			if err := conn.HandshakeContext(ctx); err != nil {
				return nil, err
			}
			return conn, nil
		},
	}
}

// newTLSEnv starts a server over HTTPS with HTTP/2, with the connection known to the handlers
// as in the real server, and returns the way to register an account on it (in sudo mode).
func newTLSEnv(t *testing.T, pool *pgxpool.Pool, option envOption) (register func(name string) *client) {
	t.Helper()
	setup := envSetup{cfg: openRegistration, opts: api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true}}
	option(&setup)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(api.NewWithOptions(t.Context(), pool, setup.cfg, store, setup.opts))
	server.EnableHTTP2 = true
	server.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context { return api.WithConnection(ctx, conn) }
	server.StartTLS()
	t.Cleanup(server.Close)
	return func(name string) *client {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		httpClient := &http.Client{Transport: server.Client().Transport, Jar: jar} // server.Client() is one shared client
		c := &client{t: t, url: server.URL, pool: pool, http: httpClient}
		user := c.expect(http.StatusCreated, "POST", "/api/auth/register", obj{"email": name + "@example.com", "name": name, "password": "password-" + name})
		c.id, c.password = id(user), "password-"+name
		c.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": c.password})
		return c
	}
}
