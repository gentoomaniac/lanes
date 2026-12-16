package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// settingRow is the audit row of the change of a server setting.
func (e *env) settingRow(key string) auditRecord {
	e.t.Helper()
	var found []auditRecord
	for _, row := range e.auditRows("setting.changed") {
		if row.TargetID == key {
			found = append(found, row)
		}
	}
	if len(found) != 1 {
		e.t.Fatalf("%d audit rows for setting %s: %v", len(found), key, found)
	}
	return found[0]
}

func TestAuditLogRecordsServerSettingChangesWithOldAndNewValue(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")

	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": "invite", "max_upload_mb": 5})
	row := e.settingRow("registration_mode")
	change := row.Details
	if change["old"] != nil || change["new"] != "invite" || row.TargetType != "setting" || *row.ActorID != admin.id {
		t.Fatalf("registration_mode row: %+v", row)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": "admin", "max_upload_mb": 5})
	var modes []auditRecord
	for _, row := range e.auditRows("setting.changed") {
		if row.TargetID == "registration_mode" {
			modes = append(modes, row)
		}
	}
	if len(modes) != 2 || modes[1].Details["old"] != "invite" || modes[1].Details["new"] != "admin" {
		t.Fatalf("second change: %+v", modes)
	}
	if rows := e.auditRows("setting.changed"); len(rows) != 3 { // the unchanged max_upload_mb added nothing
		t.Fatalf("%d setting rows, want 3: %+v", len(rows), rows)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"audit_retention_days": 30})
	if row := e.settingRow("audit_retention_days"); row.Details["new"] != float64(30) {
		t.Fatalf("retention row: %+v", row)
	}
	bob.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"registration_mode": "open"})
}

func TestAuditLogNeverKeepsSecretSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{
		"smtp_host": "mail.example.com", "smtp_password": "smtp-secret-value",
		"oidc_issuer": "https://id.example.com", "oidc_client_id": "lanes", "oidc_client_secret": "oidc-secret-value",
	})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_password": "another-smtp-secret"})

	for _, key := range []string{"oidc_client_secret"} {
		if row := e.settingRow(key); row.Details["changed"] != true || len(row.Details) != 1 {
			t.Fatalf("%s row: %+v", key, row)
		}
	}
	if passwordRows := len(e.auditRows("setting.changed")); passwordRows < 4 {
		t.Fatalf("only %d setting rows", passwordRows)
	}
	if row := e.settingRow("smtp_host"); row.Details["new"] != "mail.example.com" {
		t.Fatalf("host row: %+v", row)
	}
	text := e.auditText()
	for _, secret := range []string{"smtp-secret-value", "oidc-secret-value", "another-smtp-secret"} {
		if strings.Contains(text, secret) {
			t.Fatalf("the audit log holds %q", secret)
		}
	}
}

func TestAuditLogRecordsAdminChangesOfUsers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")

	created := admin.expect(http.StatusCreated, "POST", "/api/admin/users", obj{"email": "eve@example.com", "name": "Eve", "password": "temporary-pass"})
	if row := e.onlyAuditRow("user.created"); row.TargetID != id(created) || *row.ActorID != admin.id {
		t.Fatalf("created row: %+v", row)
	}

	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"is_admin": true, "storage_limit_mb": 7})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"is_admin": false, "deactivated": true, "password": "set-by-the-admin"})
	rows := e.auditRows("user.updated")
	if len(rows) != 2 {
		t.Fatalf("%d user.updated rows", len(rows))
	}
	first, second := rows[0].Details, rows[1].Details
	if objOf(t, first, "is_admin")["new"] != true || objOf(t, first, "storage_limit_mb")["new"] != float64(7) || objOf(t, first, "storage_limit_mb")["old"] != nil {
		t.Fatalf("first change: %v", first)
	}
	if objOf(t, second, "is_admin")["old"] != true || objOf(t, second, "deactivated")["new"] != true || second["password_set"] != true || second["sessions_revoked"] != true {
		t.Fatalf("second change: %v", second)
	}
	if rows[1].TargetID != bob.id {
		t.Fatalf("target: %+v", rows[1])
	}
	if strings.Contains(e.auditText(), "set-by-the-admin") || strings.Contains(e.auditText(), "temporary-pass") {
		t.Fatal("a password reached the audit log")
	}
}

func TestAuditLogRecordsAdminBoardChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")
	board := bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Secret plans"})

	admin.expect(http.StatusOK, "POST", "/api/admin/boards/"+id(board)+"/join", nil)
	if row := e.onlyAuditRow("board.admin_joined"); row.TargetID != id(board) || *row.ActorID != admin.id {
		t.Fatalf("join row: %+v", row)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+id(board), obj{"visibility": "instance", "archived": true})
	if row := e.onlyAuditRow("board.visibility_changed"); row.Details["old"] != "members" || row.Details["new"] != "instance" || row.Details["as_admin"] != true {
		t.Fatalf("visibility row: %+v", row)
	}
	e.onlyAuditRow("board.archived")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+id(board), obj{"archived": false, "owner_user_id": admin.id})
	e.onlyAuditRow("board.restored")
	if row := e.onlyAuditRow("board.transferred"); row.Details["as_admin"] != true || objOf(t, row.Details, "to")["user_id"] != admin.id || objOf(t, row.Details, "from")["user_id"] != bob.id {
		t.Fatalf("transfer row: %+v", row)
	}
	if rows := e.auditRows("board.admin_joined"); len(rows) != 2 {
		t.Fatalf("a transfer to the admin is a join as well: %+v", rows)
	}
	admin.expectStatus(http.StatusNoContent, "DELETE", "/api/admin/boards/"+id(board), nil)
	if row := e.onlyAuditRow("board.deleted"); row.Details["title"] != "Secret plans" || row.Details["as_admin"] != true {
		t.Fatalf("delete row: %+v", row)
	}
}

func TestAuditLogRecordsBoardTeamAndMembershipChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	board := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"})
	boardPath := "/api/boards/" + id(board)

	ada.expect(http.StatusOK, "PATCH", boardPath, obj{"title": "Renamed", "visibility": "instance"})
	ada.expect(http.StatusOK, "PATCH", boardPath, obj{"activity_visibility": obj{"viewers": true}})
	ada.expect(http.StatusOK, "PATCH", boardPath, obj{"archived": true})
	if rows := e.auditRows("board.visibility_changed"); len(rows) != 1 || rows[0].Details["as_admin"] != false || *rows[0].ActorID != ada.id {
		t.Fatalf("visibility rows: %+v", rows)
	}
	activity := e.onlyAuditRow("board.activity_visibility_changed")
	if objOf(t, activity.Details, "old")["viewers"] != false || objOf(t, activity.Details, "new")["viewers"] != true {
		t.Fatalf("activity row: %+v", activity)
	}
	e.onlyAuditRow("board.archived")
	if rows := e.auditRows(""); countKinds(rows, "board.") != 3 { // the rename is not audited
		t.Fatalf("board rows: %+v", rows)
	}

	ada.expect(http.StatusCreated, "POST", boardPath+"/members", obj{"user_id": bob.id, "role": "viewer"})
	ada.expect(http.StatusOK, "PATCH", boardPath+"/members/"+bob.id, obj{"role": "editor"})
	if row := e.onlyAuditRow("board.member_role_changed"); objOf(t, row.Details, "role")["old"] != "viewer" || objOf(t, row.Details, "role")["new"] != "editor" {
		t.Fatalf("member role row: %+v", row)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", boardPath+"/members/"+bob.id, nil)
	e.onlyAuditRow("board.member_added")
	e.onlyAuditRow("board.member_removed")

	team := ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"})
	teamPath := "/api/teams/" + id(team)
	e.onlyAuditRow("team.created")
	ada.expect(http.StatusOK, "PATCH", teamPath, obj{"name": "Crew 2"})
	if row := e.onlyAuditRow("team.updated"); objOf(t, row.Details, "name")["old"] != "Crew" || objOf(t, row.Details, "name")["new"] != "Crew 2" {
		t.Fatalf("team row: %+v", row)
	}
	ada.expect(http.StatusCreated, "POST", teamPath+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expect(http.StatusOK, "PATCH", teamPath+"/members/"+bob.id, obj{"role": "admin"})
	if row := e.onlyAuditRow("team.member_role_changed"); objOf(t, row.Details, "role")["old"] != "member" || objOf(t, row.Details, "role")["new"] != "admin" {
		t.Fatalf("team member row: %+v", row)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", teamPath+"/members/"+bob.id, nil)
	e.onlyAuditRow("team.member_added")
	e.onlyAuditRow("team.member_removed")

	ada.expect(http.StatusCreated, "POST", boardPath+"/teams", obj{"team_id": id(team), "role": "viewer"})
	ada.expect(http.StatusOK, "PATCH", boardPath+"/teams/"+id(team), obj{"role": "editor"})
	ada.expectStatus(http.StatusNoContent, "DELETE", boardPath+"/teams/"+id(team), nil)
	e.onlyAuditRow("board.team_added")
	e.onlyAuditRow("board.team_role_changed")
	e.onlyAuditRow("board.team_removed")

	ada.expect(http.StatusOK, "POST", boardPath+"/transfer", obj{"user_id": bob.id})
	if row := e.onlyAuditRow("board.transferred"); row.Details["as_admin"] != false {
		t.Fatalf("transfer row: %+v", row)
	}
	bob.expectStatus(http.StatusNoContent, "DELETE", boardPath, nil)
	e.onlyAuditRow("board.deleted")
	ada.expectStatus(http.StatusNoContent, "DELETE", teamPath, nil)
	if row := e.onlyAuditRow("team.deleted"); row.Details["name"] != "Crew 2" {
		t.Fatalf("team delete row: %+v", row)
	}
}

func countKinds(rows []auditRecord, prefix string) int {
	n := 0
	for _, row := range rows {
		if strings.HasPrefix(row.Kind, prefix) {
			n++
		}
	}
	return n
}
