package api

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ReserveTrelloDailyBytes reserves bytes from the day's download budget, like an import does.
func ReserveTrelloDailyBytes(ctx context.Context, pool *pgxpool.Pool, dailyBudget, bytes int64) (bool, error) {
	job := &trelloImportJob{s: &Server{db: pool, downloadBytesPerDay: dailyBudget}}
	_, isReserved, err := job.reserveDailyBytes(ctx, bytes)
	return isReserved, err
}

// Limits are the abuse limits of the server; tests shrink them per server instead of per process.
type Limits = limits

// DefaultLimits are the limits of a real server.
var DefaultLimits = defaultLimits

// ExtractLinkURLs exposes the link address extraction of cards.
var ExtractLinkURLs = extractLinkURLs

// LowerMaxWorkspaceCards lowers the limit of the workspace cards until the returned function is
// called. The test using it must not run in parallel with others that list workspace cards.
func LowerMaxWorkspaceCards(limit int) (restore func()) {
	previous := maxWorkspaceCards
	maxWorkspaceCards = limit
	return func() { maxWorkspaceCards = previous }
}

// ReactionGroupsFor is how many groups of reactions of the card or comment (column card_id or
// comment_id) reactionsOf shows the reader, "" for a visitor who is not logged in.
func ReactionGroupsFor(ctx context.Context, pool *pgxpool.Pool, column, itemID, readerID string) (int, error) {
	groups, err := reactionsOfOne(ctx, pool, column, itemID, readerID)
	return len(groups), err
}

// RoutePatterns lists the registered routes ("GET /api/cards/{id}") of a server that has them all.
func RoutePatterns() []string {
	var patterns []string
	for _, rt := range registeredServer().routes {
		patterns = append(patterns, rt.pattern)
	}
	return patterns
}
