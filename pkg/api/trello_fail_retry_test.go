package api

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestFailingAnImportNeverDeletesFilesOfARolledBackAttempt: the first attempt of the transaction
// finds staged files and is aborted as a deadlock; before the retry the import finishes and its
// files become committed attachments. The retry finds nothing to fail, and so nothing to delete.
func TestFailingAnImportNeverDeletesFilesOfARolledBackAttempt(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()

	var userID, importID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ('u@example.com', 'u', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	err := pool.QueryRow(ctx,
		`INSERT INTO trello_imports (user_id, status, boards, owner, staged_keys) VALUES ($1, 'running', '[]', 'test', '{file-1}') RETURNING id`,
		userID).Scan(&importID)
	if err != nil {
		t.Fatal(err)
	}

	var staged []string
	var isFailed bool
	attempts := 0
	err = s.inTx(ctx, func(tx pgx.Tx) (err error) {
		attempts++
		if attempts == 2 {
			// The import finished for real between the attempts: its files belong to a board now.
			mustExec(t, pool, `UPDATE trello_imports SET status = 'done', staged_keys = '{}' WHERE id = $1`, importID)
		}
		staged, isFailed, err = failTrelloImportIn(ctx, tx, importID, "gone", false)
		if err == nil && attempts == 1 {
			if len(staged) != 1 || !isFailed {
				t.Errorf("the first attempt found %v, %v", staged, isFailed)
			}
			return &pgconn.PgError{Code: "40P01"}
		}
		return err
	})
	if err != nil || attempts != 2 {
		t.Fatalf("error %v after %d attempts", err, attempts)
	}
	if len(staged) != 0 || isFailed {
		t.Fatalf("the retry reports staged files %v and failed %v from the attempt that was rolled back", staged, isFailed)
	}
}
