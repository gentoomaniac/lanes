package api

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestInTxRunsAgainAfterADeadlock: a transaction that Postgres aborts as a deadlock runs again
// and succeeds, and the failed attempt left nothing behind.
func TestInTxRunsAgainAfterADeadlock(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}

	for _, code := range []string{"40P01", "40001"} {
		attempts := 0
		err := s.inTx(t.Context(), func(tx pgx.Tx) error {
			attempts++
			if _, err := tx.Exec(t.Context(), `INSERT INTO teams (name) VALUES ($1)`, "attempt "+code); err != nil {
				return err
			}
			if attempts == 1 {
				return &pgconn.PgError{Code: code}
			}
			return nil
		})
		if err != nil || attempts != 2 {
			t.Fatalf("%s: error %v after %d attempts, want success on the second", code, err, attempts)
		}
		var teams int
		mustScan(t, pool, `SELECT count(*) FROM teams WHERE name = '`+"attempt "+code+`'`, &teams)
		if teams != 1 {
			t.Errorf("%s: %d rows written, want only the successful attempt's", code, teams)
		}
	}
}

func TestInTxGivesUpAfterThreeDeadlocksAndNeverRetriesOtherErrors(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}

	attempts := 0
	err := s.inTx(t.Context(), func(pgx.Tx) error {
		attempts++
		return &pgconn.PgError{Code: "40P01"}
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || attempts != maxTxAttempts {
		t.Fatalf("error %v after %d attempts, want the deadlock after %d", err, attempts, maxTxAttempts)
	}

	attempts = 0
	err = s.inTx(t.Context(), func(pgx.Tx) error {
		attempts++
		return errForbidden
	})
	if !errors.Is(err, errForbidden) || attempts != 1 {
		t.Fatalf("a refusal ran %d times: %v", attempts, err)
	}
}
