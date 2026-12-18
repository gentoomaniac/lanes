package api_test

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
)

func TestPersonalExportHoldsNothingOfOtherPeople(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	file := string(f.ada.export().body)

	for _, leaked := range []string{
		"zebulon", "Zebulon", "quillfeather", "Quillfeather", f.zebulon.id, f.quillfeather.id,
		"zebulon@example.com", "quillfeather@example.com", "temporary-pass",
		"zebulon-secret-comment", "zebulon-chat-line", "zebulon-left-comment",
	} {
		if strings.Contains(file, leaked) {
			t.Errorf("the export of ada holds %q:\n%s", leaked, file)
		}
	}
	for _, own := range []string{"ada-comment-one", "ada-chat-line", "ada@example.com", f.ada.id} {
		if !strings.Contains(file, own) {
			t.Errorf("the export of ada lacks %q", own)
		}
	}
}

// The new person made by an admin, and their team and board memberships, are not in the file of
// that admin, in none of the three kinds of audit rows that mention them.
func TestPersonalExportOfAnAdminKeepsTheKindsOfTheirChangesAndNotTheOtherPerson(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	kinds := map[string]bool{}
	for _, row := range objsOf(t, f.ada.exportFile(), "audit") {
		kinds[strOf(t, row, "kind")] = true
		for key, value := range objOf(t, row, "details") {
			if strings.Contains(strings.ToLower(key), "email") || value == f.quillfeather.id {
				t.Errorf("audit row %v keeps %s: %v", row["kind"], key, value)
			}
		}
	}
	for _, kind := range []string{"user.created", "team.member_added", "board.member_added"} {
		if !kinds[kind] {
			t.Errorf("no %s row in %v", kind, kinds)
		}
	}
}

// Content of a board the person was removed from, and what they wrote there, is gone from their
// file; the notifications about it too.
func TestPersonalExportLeavesOutABoardThePersonLeft(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	file := f.ada.exportFile()
	text := string(f.ada.export().body)

	for _, left := range []string{f.leftBoard, f.leftCard, "Left behind", "Left card", "ada-left-comment", "ada-left-chat"} {
		if strings.Contains(text, left) {
			t.Errorf("the export holds %q of the board ada left", left)
		}
	}
	for _, membership := range objsOf(t, file, "board_memberships") {
		if membership["board_id"] == f.leftBoard {
			t.Errorf("membership of the left board: %v", membership)
		}
	}
	if len(objsOf(t, file, "notifications")) != 1 {
		t.Errorf("notifications: %v (the one about the left board must be gone)", file["notifications"])
	}

	// A member again: what they wrote there comes back.
	f.zebulon.expect(http.StatusCreated, "POST", "/api/boards/"+f.leftBoard+"/members", obj{"user_id": f.ada.id, "role": "viewer"})
	again := string(f.ada.export().body)
	for _, back := range []string{"ada-left-comment", "ada-left-chat"} {
		if !strings.Contains(again, back) {
			t.Errorf("a member again, %q is still out", back)
		}
	}
}

// A person's inbox cards and comments on them are card content, which the export leaves out.
func TestPersonalExportLeavesOutThePersonalInbox(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	inbox := f.ada.expect(http.StatusCreated, "POST", "/api/inbox/cards", obj{"title": "inbox-card-title"})
	f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+id(inbox)+"/comments", obj{"body": "inbox-comment"})

	text := string(f.ada.export().body)
	for _, left := range []string{"inbox-card-title", "inbox-comment", id(inbox)} {
		if strings.Contains(text, left) {
			t.Errorf("the inbox is in the export: %q", left)
		}
	}
}

func TestPersonalExportNeverHoldsSecrets(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	ctx := t.Context()
	secrets := []string{f.adaToken, f.pushEndpoint, f.ada.sessionCookie().Value}

	var tokenHash, p256dh, pushAuth, sessionHash []byte
	var prefix, passwordHash string
	err := f.e.pool.QueryRow(ctx, `SELECT token_hash, prefix FROM api_tokens WHERE user_id = $1`, f.ada.id).Scan(&tokenHash, &prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.e.pool.QueryRow(ctx, `SELECT p256dh, auth FROM push_subscriptions WHERE user_id = $1`, f.ada.id).Scan(&p256dh, &pushAuth); err != nil {
		t.Fatal(err)
	}
	if err := f.e.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, f.ada.id).Scan(&passwordHash); err != nil {
		t.Fatal(err)
	}
	if err := f.e.pool.QueryRow(ctx, `SELECT token_hash FROM sessions WHERE user_id = $1`, f.ada.id).Scan(&sessionHash); err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, prefix, passwordHash)
	for _, raw := range [][]byte{tokenHash, p256dh, pushAuth, sessionHash} {
		secrets = append(secrets, hex.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw), base64.StdEncoding.EncodeToString(raw))
	}

	file := string(f.ada.export().body)
	for _, secret := range secrets {
		if strings.Contains(file, secret) {
			t.Errorf("the export holds the secret %q", secret)
		}
	}
	for _, key := range []string{"password_hash", "token_hash", "endpoint", "p256dh", "prefix", "subject"} {
		if strings.Contains(file, `"`+key+`"`) {
			t.Errorf("the export has a %q key", key)
		}
	}
}

func TestPersonalExportNeedsTheSessionAndTheConfirmedPassword(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	e := f.e

	e.newClient().expectStatus(http.StatusUnauthorized, "POST", "/api/me/export", nil)
	if status, _ := f.ada.send("POST", "/api/me/export", nil, false, nil); status != http.StatusForbidden {
		t.Errorf("without the CSRF header: status %d", status)
	}
	if status, body := e.withToken(f.adaToken, "POST", "/api/me/export", nil); status != http.StatusForbidden {
		t.Errorf("with an API token: status %d %v", status, body)
	}

	e.endSudo()
	var refused obj
	if status := f.ada.do("POST", "/api/me/export", nil, &refused); status != http.StatusForbidden || refused["code"] != "password_required" {
		t.Fatalf("without sudo: %d %v", status, refused)
	}
	if kinds := e.exportAuditKinds(); len(kinds) != 0 {
		t.Errorf("a refusal for the password is no audit row: %v", kinds)
	}
	f.ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": f.ada.password})
	f.ada.exportFile()
}

// exportAuditKinds lists the kinds of the export rows of the audit log, oldest first.
func (e *env) exportAuditKinds() []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT kind FROM audit_log WHERE kind LIKE 'account.export%' ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var kinds []string
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			e.t.Fatal(err)
		}
		kinds = append(kinds, kind)
	}
	return kinds
}
