package api

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/config"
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

// LowerWorkspaceQueryTimeout sets the query deadline of the workspace views until the returned
// function is called. The test using it must not run in parallel with others that use them.
func LowerWorkspaceQueryTimeout(timeout time.Duration) (restore func()) {
	previous := workspaceQueryTimeout
	workspaceQueryTimeout = timeout
	return func() { workspaceQueryTimeout = previous }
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

// SweepListCleanups runs the clean-up of the lists as the worker does, until no board has a card
// left to archive or ctx ends.
func SweepListCleanups(ctx context.Context, pool *pgxpool.Pool) error {
	return (&Server{db: pool}).sweepListCleanups(ctx)
}

// SweepListCleanupsWithin is SweepListCleanups with a shorter time for each board.
func SweepListCleanupsWithin(ctx context.Context, pool *pgxpool.Pool, boardTimeout time.Duration) error {
	return (&Server{db: pool, listCleanupBoardTimeout: boardTimeout}).sweepListCleanups(ctx)
}

// ListCleanupRound runs one round of the sweep: the boards it worked on, and those of them that
// are finished for the run.
func ListCleanupRound(ctx context.Context, pool *pgxpool.Pool, dropped []string) (boards, finished []string, err error) {
	return (&Server{db: pool}).listCleanupRound(ctx, dropped)
}

// CleanUpListBoard archives the overdue cards of one board, as a round does, whatever the hint of
// the round would have said, and returns how many.
func CleanUpListBoard(ctx context.Context, pool *pgxpool.Pool, boardID string) (int, error) {
	return (&Server{db: pool}).cleanUpListBoard(ctx, boardID)
}

// RecordActivityWithoutActor writes an entry nobody made, as the automation of a team board does,
// for the card (empty for none) of the board.
func RecordActivityWithoutActor(ctx context.Context, pool *pgxpool.Pool, boardID, cardID, kind string, data any, exceptUsers []string) error {
	entry := activityEntry{BoardID: &boardID, Kind: activityKind(kind), Data: data, ExceptUsers: exceptUsers}
	if cardID != "" {
		entry.CardID = &cardID
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := recordActivity(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// MailDigestRunner sends the mail digests of a database the way the job does every minute.
type MailDigestRunner struct{ digester *mailDigester }

func NewMailDigestRunner(pool *pgxpool.Pool, cfg config.Config) *MailDigestRunner {
	return &MailDigestRunner{digester: newMailDigester(&Server{db: pool, cfg: cfg, metrics: newMetrics(cfg)})}
}

// Run is one run of the job.
func (r *MailDigestRunner) Run(ctx context.Context) error { return r.digester.run(ctx) }

// UnsubscribeToken is the token the mails of a scope ("copies" or "summary") carry for a user.
func UnsubscribeToken(ctx context.Context, pool *pgxpool.Pool, scope, userID, address string) (string, error) {
	s := &Server{db: pool}
	key, err := s.mailLinkKey(ctx)
	if err != nil {
		return "", err
	}
	scopes := map[string]unsubscribeScope{"copies": copiesUnsubscribe, "summary": summaryUnsubscribe}
	return newUnsubscribeToken(scopes[scope], key, userID, address)
}

// SummaryClaimer claims the users who are due for a summary, as the job does with every tick.
type SummaryClaimer struct{ s *Server }

func NewSummaryClaimer(pool *pgxpool.Pool) *SummaryClaimer {
	return &SummaryClaimer{s: &Server{db: pool}}
}

// SummaryClaim is a user a claim picked.
type SummaryClaim struct {
	UserID string
	// PrevAt is the claim the picked one replaced.
	PrevAt *time.Time
	claim  *dailySummaryClaim
}

// Claim picks one user who is due at now; it returns nil when nobody is.
func (c *SummaryClaimer) Claim(ctx context.Context, now time.Time) (*SummaryClaim, error) {
	claim, err := c.s.claimDailySummary(ctx, now)
	if claim == nil || err != nil {
		return nil, err
	}
	return &SummaryClaim{UserID: claim.userID, PrevAt: claim.prevAt, claim: claim}, nil
}

// Release gives the claim back, as a failed mail does.
func (c *SummaryClaimer) Release(ctx context.Context, claim *SummaryClaim, retryAt time.Time) error {
	return c.s.releaseDailySummary(ctx, claim.claim, retryAt)
}
