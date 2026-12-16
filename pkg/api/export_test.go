package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/storage"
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

// Options are the settings that tests change, see options.
type Options = options

// NewWithOptions is New with the settings that only tests change.
func NewWithOptions(ctx context.Context, pool *pgxpool.Pool, cfg config.Config, store storage.Store, opts Options) http.Handler {
	return newHandler(ctx, pool, cfg, store, opts)
}

// Limits are the abuse limits of the server; tests shrink them per server instead of per process.
type Limits = limits

// DefaultLimits are the limits of a real server.
var DefaultLimits = defaultLimits

// LimitLinkPreviewsPerBoard changes the hourly fetch quota of a board for one test.
func LimitLinkPreviewsPerBoard(t *testing.T, limit int) {
	t.Helper()
	old := linkPreviewFetchesPerBoardHour
	linkPreviewFetchesPerBoardHour = limit
	t.Cleanup(func() { linkPreviewFetchesPerBoardHour = old })
}

// ExtractLinkURLs exposes the link address extraction of cards.
var ExtractLinkURLs = extractLinkURLs
