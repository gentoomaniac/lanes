package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

const (
	exportCaller = "11111111-1111-1111-1111-111111111111"
	exportOther  = "22222222-2222-2222-2222-222222222222"
)

func storedRow(kind, actor, targetType, targetID, details string) storedAudit {
	row := storedAudit{
		at: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC), actorKind: "person", address: "203.0.113.4",
		kind: kind, targetType: targetType, targetID: targetID, details: []byte(details),
	}
	if actor != "" {
		row.actorID = &actor
	}
	return row
}

func TestExportAuditRowKeepsOnlyWhatTheKindLists(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		row     storedAudit
		isKept  bool
		role    string
		details string
		address string
		target  string
	}{
		{
			name: "an unknown kind is left out",
			row:  storedRow("some.new_kind", exportCaller, "user", exportCaller, `{"x":1}`),
		},
		{
			name:   "an unlisted details key is dropped",
			row:    storedRow("auth.login", exportCaller, "user", exportCaller, `{"method":"password","email":"a@b.c","new_field":1}`),
			isKept: true, role: "actor", details: `{"method":"password"}`, address: "203.0.113.4", target: exportCaller,
		},
		{
			name:   "another member added to a board is no id",
			row:    storedRow("board.member_added", exportCaller, "board", "b1", `{"user_id":"`+exportOther+`","role":"editor"}`),
			isKept: true, role: "actor", details: `{"other_user":true,"role":"editor"}`, address: "203.0.113.4", target: "b1",
		},
		{
			name:   "the person themselves added keeps their id",
			row:    storedRow("board.member_added", exportCaller, "board", "b1", `{"user_id":"`+exportCaller+`","role":"editor"}`),
			isKept: true, role: "actor", details: `{"role":"editor","user_id":"` + exportCaller + `"}`, address: "203.0.113.4", target: "b1",
		},
		{
			name: "a transfer keeps the team and drops the other owner",
			row: storedRow("board.transferred", exportCaller, "board", "b1",
				`{"from":{"user_id":"`+exportCaller+`","team_id":null},"to":{"user_id":"`+exportOther+`","team_id":null},"as_admin":false}`),
			isKept: true, role: "actor", address: "203.0.113.4", target: "b1",
			details: `{"as_admin":false,"from":{"team_id":null,"user_id":"` + exportCaller + `"},"to":{"other_user":true,"team_id":null}}`,
		},
		{
			name: "a transfer to a team keeps the team id",
			row: storedRow("board.transferred", exportCaller, "board", "b1",
				`{"from":{"user_id":"`+exportCaller+`","team_id":null},"to":{"user_id":null,"team_id":"t1"}}`),
			isKept: true, role: "actor", address: "203.0.113.4", target: "b1",
			details: `{"from":{"team_id":null,"user_id":"` + exportCaller + `"},"to":{"team_id":"t1"}}`,
		},
		{
			name:   "a user created by the person has no target and no email",
			row:    storedRow("user.created", exportCaller, "user", exportOther, `{"email":"new@example.com","name":"New"}`),
			isKept: true, role: "actor", details: `{}`, address: "203.0.113.4",
		},
		{
			name:   "an admin's change of the account has no admin and no address",
			row:    storedRow("user.updated", exportOther, "user", exportCaller, `{"is_admin":{"old":false,"new":true},"extra":"x"}`),
			isKept: true, role: "target", details: `{"is_admin":{"old":false,"new":true}}`, target: exportCaller,
		},
		{
			name:   "an admin changing another account is only a kind",
			row:    storedRow("user.updated", exportCaller, "user", exportOther, `{"is_admin":{"old":false,"new":true}}`),
			isKept: true, role: "actor", details: `{}`, address: "203.0.113.4",
		},
		{
			name:   "a failed login of the account names the reason only",
			row:    storedRow("auth.login_failed", "", "user", exportCaller, `{"reason":"wrong_password"}`),
			isKept: true, role: "target", details: `{"reason":"wrong_password"}`, target: exportCaller,
		},
		{
			name: "a kind that has no target side leaves the row out",
			row:  storedRow("board.deleted", exportOther, "user", exportCaller, `{"title":"x"}`),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, isKept := exportAuditRow(c.row, exportCaller)
			if isKept != c.isKept {
				t.Fatalf("kept: %v, want %v", isKept, c.isKept)
			}
			if !isKept {
				return
			}
			details, err := json.Marshal(got.Details)
			if err != nil || string(details) != c.details {
				t.Errorf("details %s (%v), want %s", details, err, c.details)
			}
			if got.Role != c.role {
				t.Errorf("role %q, want %q", got.Role, c.role)
			}
			if (c.address == "") != (got.Address == nil) || (got.Address != nil && *got.Address != c.address) {
				t.Errorf("address %v, want %q", got.Address, c.address)
			}
			if (c.target == "") != (got.TargetID == nil) || (got.TargetID != nil && *got.TargetID != c.target) {
				t.Errorf("target %v, want %q", got.TargetID, c.target)
			}
			if got.Role == "target" && got.ActorKind != "person" {
				t.Errorf("actor kind %q on a row somebody else caused", got.ActorKind)
			}
		})
	}
}

// Every audit kind of the package is either exported through the allow-list or left out on
// purpose: a new kind cannot reach the file by being forgotten.
func TestEveryAuditKindIsListedForTheExport(t *testing.T) {
	t.Parallel()
	known := map[string]bool{}
	for _, kind := range auditKindConstants(t) {
		known[kind] = true
		_, isListed := exportAuditKinds[kind]
		_, isLeftOut := exportAuditKindsLeftOut[kind]
		if isListed == isLeftOut {
			t.Errorf("audit kind %q must be in exactly one of exportAuditKinds and exportAuditKindsLeftOut", kind)
		}
	}
	for _, listed := range []map[string]bool{keysOf(exportAuditKinds), keysOf(exportAuditKindsLeftOut)} {
		for kind := range listed {
			if !known[kind] {
				t.Errorf("the export lists %q, which is no audit kind constant", kind)
			}
		}
	}
}

func keysOf[V any](m map[string]V) map[string]bool {
	keys := map[string]bool{}
	for key := range m {
		keys[key] = true
	}
	return keys
}

var auditKindPattern = regexp.MustCompile(`^[a-z_]+\.[a-z_]+$`)

// auditKindConstants reads the constants named audit... with a "family.name" string value from
// the package's source files.
func auditKindConstants(t *testing.T) []string {
	t.Helper()
	packages, err := parser.ParseDir(token.NewFileSet(), ".", func(info fs.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, pkg := range packages {
		for _, file := range pkg.Files {
			for _, declaration := range file.Decls {
				general, ok := declaration.(*ast.GenDecl)
				if !ok || general.Tok != token.CONST {
					continue
				}
				for _, spec := range general.Specs {
					constant := spec.(*ast.ValueSpec)
					for i, name := range constant.Names {
						if !strings.HasPrefix(name.Name, "audit") || i >= len(constant.Values) {
							continue
						}
						literal, ok := constant.Values[i].(*ast.BasicLit)
						if !ok || literal.Kind != token.STRING {
							continue
						}
						if value, err := strconv.Unquote(literal.Value); err == nil && auditKindPattern.MatchString(value) {
							kinds = append(kinds, value)
						}
					}
				}
			}
		}
	}
	if len(kinds) < 40 {
		t.Fatalf("found only %d audit kind constants, the scan is broken", len(kinds))
	}
	return kinds
}

// A column of users that is neither exported nor left out on purpose fails here, so a new
// personal column cannot be forgotten.
func TestEveryColumnOfUsersIsInTheExportOrLeftOut(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	rows, err := pool.Query(t.Context(), `SELECT column_name FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'users'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			t.Fatal(err)
		}
		columns[column] = true
		_, isExported := exportedUserColumns[column]
		_, isLeftOut := exportLeftOutUserColumns[column]
		if isExported == isLeftOut {
			t.Errorf("users.%s must be in exactly one of exportedUserColumns and exportLeftOutUserColumns (see personal_export_sections.go)", column)
		}
	}
	for _, listed := range []map[string]bool{keysOf(exportedUserColumns), keysOf(exportLeftOutUserColumns)} {
		for column := range listed {
			if !columns[column] {
				t.Errorf("the export lists users.%s, which does not exist", column)
			}
		}
	}
}

// The same for every column that refers to a user, which is where the data of a person hides in
// the tables of other things.
func TestEveryReferenceToAUserIsInTheExportOrLeftOut(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	rows, err := pool.Query(t.Context(),
		`SELECT DISTINCT c.conrelid::regclass::text || '.' || a.attname
		 FROM pg_constraint c JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		 WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	references := map[string]bool{}
	for rows.Next() {
		var reference string
		if err := rows.Scan(&reference); err != nil {
			t.Fatal(err)
		}
		references[reference] = true
		_, isExported := exportedUserRefs[reference]
		_, isLeftOut := exportLeftOutUserRefs[reference]
		if isExported == isLeftOut {
			t.Errorf("%s refers to a user and must be in exactly one of exportedUserRefs and exportLeftOutUserRefs (see personal_export_sections.go)", reference)
		}
	}
	for _, listed := range []map[string]bool{keysOf(exportedUserRefs), keysOf(exportLeftOutUserRefs)} {
		for reference := range listed {
			if !references[reference] {
				t.Errorf("the export lists %s, which refers to no user", reference)
			}
		}
	}
	if len(slices.Collect(maps.Keys(references))) < 30 {
		t.Fatalf("found only %d references to users", len(references))
	}
}
