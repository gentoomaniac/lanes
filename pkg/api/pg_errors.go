package api

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// The SQLSTATE codes of the Postgres errors the API reacts to.
const (
	pgForeignKeyViolation  = "23503"
	pgUniqueViolation      = "23505"
	pgSerializationFailure = "40001"
	pgDeadlockDetected     = "40P01"
	pgLockNotAvailable     = "55P03"
	pgQueryCanceled        = "57014"
)

// pgErrorCode is the SQLSTATE of a Postgres error, empty for any other error.
func pgErrorCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func isUniqueViolation(err error) bool {
	return pgErrorCode(err) == pgUniqueViolation
}

// isRetryable is true for the errors Postgres reports for a transaction it aborted to resolve
// a conflict: deadlock_detected and serialization_failure.
func isRetryable(err error) bool {
	code := pgErrorCode(err)
	return code == pgDeadlockDetected || code == pgSerializationFailure
}

// isBusy is true for Postgres errors that a retry usually cures: a deadlock Postgres broke up
// and a lock or statement timeout.
func isBusy(err error) bool {
	code := pgErrorCode(err)
	return code == pgDeadlockDetected || code == pgLockNotAvailable || code == pgQueryCanceled
}
