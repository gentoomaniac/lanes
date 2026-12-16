package api

import (
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func TestExpiredAuditRowsAreDeletedByTheRetentionSetting(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	for _, age := range []string{"10 days", "400 days", "2 days"} {
		_, err := pool.Exec(ctx, `INSERT INTO audit_log (at, actor_kind, kind) VALUES (now() - $1::interval, 'anonymous', 'test.row')`, age)
		if err != nil {
			t.Fatal(err)
		}
	}
	remaining := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if deleted, err := s.deleteExpiredAuditRows(ctx); err != nil || deleted != 1 || remaining() != 2 {
		t.Fatalf("default retention: deleted %d, %d left, %v", deleted, remaining(), err)
	}
	set := func(days int) {
		t.Helper()
		_, err := pool.Exec(ctx, `INSERT INTO server_settings (key, value) VALUES ($1, to_jsonb($2::int))
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, settingAuditRetentionDays, days)
		if err != nil {
			t.Fatal(err)
		}
	}
	set(5)
	if deleted, err := s.deleteExpiredAuditRows(ctx); err != nil || deleted != 1 || remaining() != 1 {
		t.Fatalf("5 days: deleted %d, %d left, %v", deleted, remaining(), err)
	}
	set(0)
	if _, err := pool.Exec(ctx, `UPDATE audit_log SET at = now() - interval '9000 days'`); err != nil {
		t.Fatal(err)
	}
	if deleted, err := s.deleteExpiredAuditRows(ctx); err != nil || deleted != 0 || remaining() != 1 {
		t.Fatalf("0 keeps everything: deleted %d, %d left, %v", deleted, remaining(), err)
	}
}
