package api_test

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// auditRecord is a row of the audit log as the tests read it from the database.
type auditRecord struct {
	ActorID    *string
	ActorKind  string
	Address    string
	Kind       string
	TargetType string
	TargetID   string
	Details    map[string]any
}

// auditRows returns the rows of the kind, oldest first; an empty kind returns all rows.
func (e *env) auditRows(kind string) []auditRecord {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(),
		`SELECT actor_id, actor_kind, address, kind, target_type, target_id, details FROM audit_log
		 WHERE $1 = '' OR kind = $1 ORDER BY id`, kind)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var found []auditRecord
	for rows.Next() {
		var rec auditRecord
		var raw []byte
		if err := rows.Scan(&rec.ActorID, &rec.ActorKind, &rec.Address, &rec.Kind, &rec.TargetType, &rec.TargetID, &raw); err != nil {
			e.t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &rec.Details); err != nil {
			e.t.Fatal(err)
		}
		found = append(found, rec)
	}
	return found
}

// onlyAuditRow fails unless there is exactly one row of the kind.
func (e *env) onlyAuditRow(kind string) auditRecord {
	e.t.Helper()
	rows := e.auditRows(kind)
	if len(rows) != 1 {
		e.t.Fatalf("%d audit rows of kind %s, want 1: %v", len(rows), kind, rows)
	}
	return rows[0]
}

// auditText is everything the audit log holds, to search for secrets.
func (e *env) auditText() string {
	e.t.Helper()
	var text string
	err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce(string_agg(row_to_json(a)::text, ' '), '') FROM audit_log a`).Scan(&text)
	if err != nil {
		e.t.Fatal(err)
	}
	return text
}

func TestAuditLogRecordsLoginsAndTheirFailures(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	registered := e.onlyAuditRow("account.registered")
	if registered.ActorID == nil || *registered.ActorID != ada.id || registered.TargetID != ada.id ||
		registered.Details["first_account"] != true || registered.Address == "" {
		t.Fatalf("registration row: %+v", registered)
	}

	e.login("ada")
	login := e.auditRows("auth.login")
	if len(login) != 1 || login[0].ActorKind != "person" || *login[0].ActorID != ada.id || login[0].Details["method"] != "password" {
		t.Fatalf("login rows: %+v", login)
	}

	anonymous := e.newClient()
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "Ada@Example.com", "password": "not-the-password"})
	// A password typed into the email field looks like an address.
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "p@ssword123-typed", "password": "x-password"})
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": " P@ssword123-typed", "password": "x-password"})
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "other@example.com", "password": "x-password"})
	failed := e.auditRows("auth.login_failed")
	if len(failed) != 4 {
		t.Fatalf("failed login rows: %+v", failed)
	}
	if f := failed[0]; f.ActorID != nil || f.ActorKind != "anonymous" || f.Details["reason"] != "wrong_password" ||
		f.TargetType != "user" || f.TargetID != ada.id || len(f.Details) != 1 {
		t.Fatalf("wrong password row names the account and keeps no typed text: %+v", f)
	}
	for _, f := range failed[1:] {
		if f.Details["reason"] != "unknown_email" || f.TargetID != "" || len(f.Details) != 1 {
			t.Fatalf("an unknown address leaves nothing derived from the typed text: %+v", f)
		}
	}
	text := e.auditText()
	for _, typed := range []string{"not-the-password", "x-password", "ssword123", "other@example.com", "ada@example.com"} {
		if strings.Contains(strings.ToLower(text), typed) {
			t.Fatalf("typed text %q reached the audit log: %s", typed, text)
		}
	}
}

func TestAuditLogRecordsOneRowPerThrottleWindow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	anonymous := e.newClient()
	for range 40 {
		anonymous.do("POST", "/api/auth/login", obj{"email": "ada@example.com", "password": "wrong-password"}, nil)
	}
	throttled := e.auditRows("auth.login_throttled")
	if len(throttled) == 0 || len(throttled) > 2 {
		t.Fatalf("%d throttle rows for one flood, want one per limit", len(throttled))
	}
	if _, kept := throttled[0].Details["email"]; kept {
		t.Fatalf("a throttle row keeps the email: %+v", throttled[0])
	}
}

func TestAuditLogRecordsSessionPasswordAndTokenEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	if row := e.onlyAuditRow("auth.sudo"); *row.ActorID != ada.id {
		t.Fatalf("sudo row: %+v", row)
	}
	ada.expect(http.StatusForbidden, "POST", "/api/me/sudo", obj{"password": "wrong-password"})
	if row := e.onlyAuditRow("auth.sudo_failed"); row.TargetID != ada.id {
		t.Fatalf("failed sudo row: %+v", row)
	}

	created := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "ci", "scope": "read"})
	secret := strOf(t, created, "token")
	tokenRow := e.onlyAuditRow("token.created")
	if tokenRow.TargetID != id(created) || tokenRow.Details["name"] != "ci" || tokenRow.Details["scope"] != "read" || *tokenRow.ActorID != ada.id {
		t.Fatalf("token row: %+v", tokenRow)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/me/tokens/"+id(created), nil)
	if row := e.onlyAuditRow("token.revoked"); row.TargetID != id(created) {
		t.Fatalf("revoked token row: %+v", row)
	}

	bot := ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "robot"})
	botToken := ada.expect(http.StatusCreated, "POST", "/api/bots/"+id(bot)+"/tokens", obj{"name": "b"})
	ada.expect(http.StatusOK, "PATCH", "/api/bots/"+id(bot), obj{"disabled": true})
	if row := e.onlyAuditRow("bot.created"); row.TargetID != id(bot) || row.Details["name"] != "robot" {
		t.Fatalf("bot row: %+v", row)
	}
	if row := e.onlyAuditRow("bot.updated"); objOf(t, row.Details, "disabled")["new"] != true {
		t.Fatalf("bot update row: %+v", row)
	}

	ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "a-new-password", "current_password": ada.password})
	if row := e.onlyAuditRow("password.changed"); row.TargetID != ada.id || *row.ActorID != ada.id {
		t.Fatalf("password row: %+v", row)
	}

	ada.expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil)
	if row := e.onlyAuditRow("auth.logout"); *row.ActorID != ada.id {
		t.Fatalf("logout row: %+v", row)
	}

	// A reset link as the mail would carry it: only its hash is in the database.
	link := strings.Repeat("r", 43)
	hash := sha256.Sum256([]byte(link))
	if _, err := e.pool.Exec(t.Context(),
		`INSERT INTO password_resets (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hash[:], ada.id); err != nil {
		t.Fatal(err)
	}
	e.newClient().expectStatus(http.StatusNoContent, "POST", "/api/auth/reset", obj{"token": link, "password": "after-the-reset"})
	if row := e.onlyAuditRow("password.reset"); row.TargetID != ada.id || *row.ActorID != ada.id {
		t.Fatalf("reset row: %+v", row)
	}

	text := e.auditText()
	for _, secretText := range []string{secret, strOf(t, botToken, "token"), "a-new-password", "after-the-reset", ada.password, link} {
		if strings.Contains(text, secretText) {
			t.Fatalf("the audit log holds a secret: %q", secretText)
		}
	}
}

func TestAuditLogRecordsInvitesAndSignUps(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	e.setRegistrationMode(admin, "invite")

	invite := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"max_uses": 2})
	if row := e.onlyAuditRow("invite.created"); row.TargetID != id(invite) || row.Details["max_uses"] != float64(2) || *row.ActorID != admin.id {
		t.Fatalf("invite row: %+v", row)
	}
	e.signup(http.StatusCreated, "bob", strOf(t, invite, "token"))
	claimed := e.onlyAuditRow("invite.claimed")
	if claimed.TargetID != id(invite) || claimed.ActorKind != "anonymous" {
		t.Fatalf("claim row: %+v", claimed)
	}
	registered := e.auditRows("account.registered")
	if len(registered) != 2 || registered[1].Details["invite_id"] != id(invite) || registered[1].Details["first_account"] != false {
		t.Fatalf("registrations: %+v", registered)
	}
	admin.expectStatus(http.StatusNoContent, "DELETE", "/api/invites/"+id(invite), nil)
	admin.expectStatus(http.StatusNoContent, "DELETE", "/api/invites/"+id(invite), nil)
	if row := e.onlyAuditRow("invite.revoked"); row.TargetID != id(invite) {
		t.Fatalf("revoke row: %+v", row)
	}
	if text := e.auditText(); strings.Contains(text, strOf(t, invite, "token")) {
		t.Fatal("the invite link's secret is in the audit log")
	}
}

func TestAuditLogIsForInstanceAdminsOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")

	bob.expect(http.StatusForbidden, "GET", "/api/admin/audit-log", nil)
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/admin/audit-log", nil)
	page := admin.expect(http.StatusOK, "GET", "/api/admin/audit-log", nil)
	if len(listOf(t, page, "entries")) == 0 {
		t.Fatalf("the admin sees no entries: %v", page)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE users SET is_admin = true WHERE id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}
	bob.expect(http.StatusOK, "GET", "/api/admin/audit-log", nil)
}

func TestAuditLogFiltersAndPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")
	for range 3 {
		e.newClient().do("POST", "/api/auth/login", obj{"email": "bob@example.com", "password": "wrong-password"}, nil)
	}
	// Spread the rows over time so that the cursor has to cope with equal and different times.
	if _, err := e.pool.Exec(t.Context(), `UPDATE audit_log SET at = now() - make_interval(mins => (id % 4)::int)`); err != nil {
		t.Fatal(err)
	}

	var all []any
	cursor := ""
	for pages := 0; ; pages++ {
		page := admin.expect(http.StatusOK, "GET", "/api/admin/audit-log?limit=2&cursor="+cursor, nil)
		all = append(all, listOf(t, page, "entries")...)
		next, _ := page["next_cursor"].(string)
		if next == "" {
			break
		}
		if pages > 20 {
			t.Fatal("paging does not end")
		}
		cursor = next
	}
	var total int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_log`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	seen := map[float64]bool{}
	for i, entry := range all {
		rowID := numOf(t, entry.(obj), "id")
		if seen[rowID] {
			t.Fatalf("row %v listed twice", rowID)
		}
		seen[rowID] = true
		if i > 0 && strOf(t, entry.(obj), "at") > strOf(t, all[i-1].(obj), "at") {
			t.Fatalf("not newest first at %d", i)
		}
	}
	if len(all) != total {
		t.Fatalf("paging listed %d of %d rows", len(all), total)
	}

	count := func(query string) int {
		t.Helper()
		return len(listOf(t, admin.expect(http.StatusOK, "GET", "/api/admin/audit-log?"+query, nil), "entries"))
	}
	if n := count("kind=auth.login_failed"); n != 3 {
		t.Fatalf("kind filter: %d", n)
	}
	if n := count("kind=auth."); n < 5 {
		t.Fatalf("family filter: %d", n)
	}
	if n := count("actor=" + bob.id); n != 2 { // registered and sudo
		t.Fatalf("actor filter: %d", n)
	}
	if n := count("target_type=user&target_id=" + strings.ToUpper(bob.id)); n < 5 {
		t.Fatalf("target filter: %d", n)
	}
	if n := count("from=2999-01-01T00:00:00Z"); n != 0 {
		t.Fatalf("from filter: %d", n)
	}
	if n := count("to=2000-01-01T00:00:00Z"); n != 0 {
		t.Fatalf("to filter: %d", n)
	}
	admin.expect(http.StatusBadRequest, "GET", "/api/admin/audit-log?from=yesterday", nil)
	admin.expect(http.StatusBadRequest, "GET", "/api/admin/audit-log?cursor=junk", nil)
	admin.expect(http.StatusNotFound, "GET", "/api/admin/audit-log?actor=junk", nil)
}
