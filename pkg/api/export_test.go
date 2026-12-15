package api

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// LimitTrelloDownloads shrinks the download budgets of the Trello import for one test.
func LimitTrelloDownloads(t *testing.T, perImport, perDay int64) {
	t.Helper()
	oldPerImport, oldPerDay := maxDownloadBytesPerImport, maxDownloadBytesPerDay
	maxDownloadBytesPerImport, maxDownloadBytesPerDay = perImport, perDay
	t.Cleanup(func() { maxDownloadBytesPerImport, maxDownloadBytesPerDay = oldPerImport, oldPerDay })
}

// ReserveTrelloDailyBytes reserves bytes from the day's download budget, like an import does.
func ReserveTrelloDailyBytes(ctx context.Context, pool *pgxpool.Pool, bytes int64) (bool, error) {
	job := &trelloImportJob{s: &Server{db: pool}}
	_, isReserved, err := job.reserveDailyBytes(ctx, bytes)
	return isReserved, err
}
