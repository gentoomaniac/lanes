package api

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func TestLockedTableFindsTheRowsAStatementLocks(t *testing.T) {
	t.Parallel()
	tests := []struct{ query, want string }{
		{`SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, "users"},
		{`SELECT 1 FROM teams WHERE id = $1 FOR SHARE`, "teams"},
		{`SELECT 1 FROM boards b WHERE b.id = ANY($1) ORDER BY b.id FOR NO KEY UPDATE`, "boards"},
		{`SELECT u.id FROM external_identities i JOIN users u ON u.id = i.user_id FOR NO KEY UPDATE OF u`, "users"},
		{`select 1 from users where id = $1 for update`, "users"},
		{"SELECT 1 FROM users WHERE id = $1\n\tFOR\n\tKEY   SHARE", "users"},
		{`SELECT 1 FROM public.users WHERE id = $1 FOR UPDATE`, "users"},
		{`SELECT 1 FROM "users" WHERE id = $1 FOR UPDATE`, "users"},
		{`WITH x AS (SELECT 1) SELECT 1 FROM x, boards b WHERE true FOR UPDATE OF b`, "boards"},
		{`WITH x AS (SELECT id FROM cards) SELECT 1 FROM x JOIN teams t ON true FOR UPDATE`, "teams"},
		{`SELECT 1 FROM sessions s JOIN users u ON u.id = s.user_id FOR UPDATE`, "users"},
		{`SELECT 1 FROM sessions s JOIN users u ON u.id = s.user_id FOR UPDATE OF s, u`, "users"},
		{`SELECT p.id FROM background_photos p JOIN boards b ON b.id = $2 FOR SHARE OF p`, ""},
		{`SELECT 1 FROM checklist_items ci WHERE ci.id = $1 FOR UPDATE OF ci`, ""},
		{`SELECT 1 FROM cards WHERE id = $1 FOR KEY SHARE`, ""},
		{`SELECT 1 FROM users WHERE id = $1`, ""},
		{`SELECT 1 FROM users WHERE name = 'FOR UPDATE'`, ""},
		{`SELECT 1 FROM sessions WHERE note = 'from users' FOR UPDATE`, ""},
	}
	for _, test := range tests {
		if got := lockedTable(test.query); got != test.want {
			t.Errorf("%s: locks %q, want %q", test.query, got, test.want)
		}
	}
}

// A transaction cannot lock a user, a team or a board after its plan, unless it says so, and it
// can lock whatever else.
func TestPlannedTransactionRefusesLateLocks(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()

	for _, lock := range []string{
		`SELECT 1 FROM users FOR UPDATE`,
		`SELECT 1 FROM teams FOR SHARE`,
		`SELECT 1 FROM boards FOR UPDATE`,
	} {
		for name, statement := range map[string]func(tx pgx.Tx) error{
			"Exec":     func(tx pgx.Tx) error { _, err := tx.Exec(ctx, lock); return err },
			"Query":    func(tx pgx.Tx) error { _, err := tx.Query(ctx, lock); return err },
			"QueryRow": func(tx pgx.Tx) error { var one int; return tx.QueryRow(ctx, lock).Scan(&one) },
		} {
			err := s.inTx(ctx, statement)
			if err == nil || !strings.Contains(err.Error(), "after the plan") {
				t.Errorf("%s of %q: error %v, want a refused late lock", name, lock, err)
			}
		}
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			allowLateLocks(tx)
			_, err := tx.Exec(ctx, lock)
			return err
		})
		if err != nil {
			t.Errorf("%q after allowLateLocks: %v", lock, err)
		}
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT 1 FROM sessions FOR UPDATE`)
		return err
	})
	if err != nil {
		t.Errorf("a lock on another table: %v", err)
	}
}

// disableBotsOf runs inside the plan of patchUser, which holds the bots already: it must not lock
// users itself (the guard of plannedTx refuses that) and must only touch the owner's active bots.
func TestDisableBotsOfTakesNoLateLocks(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	ownerID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('o@example.com', 'o', 'x') RETURNING id`)
	botID := insertReturningID(t, pool,
		`INSERT INTO users (email, name, password_hash, is_bot, bot_owner_user_id) VALUES ('b@bots.invalid', 'b', '!', true, $1) RETURNING id`, ownerID)
	otherOwnerID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('p@example.com', 'p', 'x') RETURNING id`)
	otherBotID := insertReturningID(t, pool,
		`INSERT INTO users (email, name, password_hash, is_bot, bot_owner_user_id) VALUES ('c@bots.invalid', 'c', '!', true, $1) RETURNING id`, otherOwnerID)

	err := s.inTxPlanned(ctx, txPlan{Users: rowLocks{ownerID: lockUpdate, botID: lockUpdate}}, func(tx pgx.Tx) error {
		return disableBotsOf(ctx, tx, ownerID)
	})
	if err != nil {
		t.Fatal(err)
	}
	var isBotDeactivated, isOtherBotDeactivated bool
	err = pool.QueryRow(ctx, `SELECT (SELECT deactivated FROM users WHERE id = $1), (SELECT deactivated FROM users WHERE id = $2)`,
		botID, otherBotID).Scan(&isBotDeactivated, &isOtherBotDeactivated)
	if err != nil {
		t.Fatal(err)
	}
	if !isBotDeactivated || isOtherBotDeactivated {
		t.Errorf("owner's bot deactivated: %v, somebody else's bot: %v", isBotDeactivated, isOtherBotDeactivated)
	}
}
