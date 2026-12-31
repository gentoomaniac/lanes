package api

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	dto "github.com/prometheus/client_model/go"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/mail"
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

// EnableTwoFactor turns two-step on for the user the way the enrolment will: the secret sealed,
// enabled_at set, and the recovery codes stored as hashes. The codes are given in their normalised
// form (upper case, no hyphens).
func EnableTwoFactor(ctx context.Context, pool *pgxpool.Pool, userID string, secret []byte, recoveryCodes []string) error {
	s := &Server{db: pool}
	aead, err := s.twoFactorCipher(ctx)
	if err != nil {
		return err
	}
	sealed, err := sealTwoFactorSecret(aead, userID, secret)
	if err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `INSERT INTO user_two_factor (user_id, secret, enabled_at) VALUES ($1, $2, now())`, userID, sealed); err != nil {
		return err
	}
	for _, code := range recoveryCodes {
		if _, err := tx.Exec(ctx, `INSERT INTO two_factor_recovery_codes (user_id, code_hash) VALUES ($1, $2)`, userID, hashToken(code)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// DeleteExpiredLoginChallenges is the sweep of the second login steps nobody finished.
func DeleteExpiredLoginChallenges(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	return (&Server{db: pool}).deleteExpiredLoginChallenges(ctx)
}

// DeleteStaleEnrolments is the sweep of two-step setups nobody confirmed.
func DeleteStaleEnrolments(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	return (&Server{db: pool}).deleteStaleEnrolments(ctx)
}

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

// SweepListCleanupsWithin is SweepListCleanups with the time for each board set by boardTimeout.
func SweepListCleanupsWithin(ctx context.Context, pool *pgxpool.Pool, boardTimeout func(boardID string) time.Duration) error {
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

// BuildSummaryMail is the summary mail of a user as the job builds it for a claim at now whose
// previous summary was prevAt, or nil when there is nothing to send. The mail links to
// https://lanes.example.com.
func BuildSummaryMail(ctx context.Context, pool *pgxpool.Pool, userID string, now time.Time, prevAt *time.Time) (*mail.Message, error) {
	return BuildSummaryMailWith(ctx, pool, userID, now, prevAt, SummaryBuildOptions{})
}

// SummaryBuildOptions change the limits of a build, and run something between the build and the
// check right before sending.
type SummaryBuildOptions struct {
	Timeout, StatementTimeout time.Duration
	AfterBuild                func()
}

// ErrSummaryTooSlow is what a build that exceeded its limits returns.
var ErrSummaryTooSlow = errSummaryTooSlow

// ErrSummaryChoicesChanged is what a build returns when the person changed what the summary holds
// while it was built.
var ErrSummaryChoicesChanged = errSummaryChoicesChanged

func BuildSummaryMailWith(ctx context.Context, pool *pgxpool.Pool, userID string, now time.Time, prevAt *time.Time, options SummaryBuildOptions) (*mail.Message, error) {
	s := &Server{db: pool, summaryBuild: summaryBuildSettings{timeout: options.Timeout, statementTimeout: options.StatementTimeout, afterBuild: options.AfterBuild}}
	m := &mailer{publicURL: "https://lanes.example.com"}
	return s.dailySummaryMail(ctx, m, []byte("a key for the tests, 32 bytes long"), &dailySummaryClaim{userID: userID, at: now, prevAt: prevAt})
}

// SummaryRunner sends the summaries of a database the way the job does every minute, for a
// clock the test sets.
type SummaryRunner struct{ summarizer *dailySummarizer }

func NewSummaryRunner(pool *pgxpool.Pool, cfg config.Config) *SummaryRunner {
	return &SummaryRunner{summarizer: newDailySummarizer(&Server{db: pool, cfg: cfg, metrics: newMetrics(cfg)})}
}

// LimitBuildTo makes the build of a summary give up after the times.
func (r *SummaryRunner) LimitBuildTo(total, statement time.Duration) {
	r.summarizer.s.summaryBuild = summaryBuildSettings{timeout: total, statementTimeout: statement}
}

// OnBuilt makes the job run fn between the build of a summary and the check before sending.
func (r *SummaryRunner) OnBuilt(fn func()) { r.summarizer.s.summaryBuild.afterBuild = fn }

// JobRuns is how often the job counted a result (a run's, or "too slow" for one summary).
func (r *SummaryRunner) JobRuns(result string) float64 {
	var metric dto.Metric
	if err := r.summarizer.s.metrics.jobRuns.WithLabelValues("daily summaries", result).Write(&metric); err != nil {
		panic(err)
	}
	return metric.GetCounter().GetValue()
}

// LimitTo makes a run serve at most n users.
func (r *SummaryRunner) LimitTo(n int) { r.summarizer.perRun = n }

// RunAt is one run of the job at the time.
func (r *SummaryRunner) RunAt(ctx context.Context, now time.Time) error {
	r.summarizer.clock = func(context.Context) (time.Time, error) { return now, nil }
	return r.summarizer.run(ctx)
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

// SetAfterAccessCheck makes the server of the app run hook between the access check of a handler
// and what follows (see Server.pause). The hook does not run inside itself: the request it sends
// passes the same points. It is removed when the test ends.
func SetAfterAccessCheck(t testing.TB, app *App, hook func(ctx context.Context)) {
	var isRunning atomic.Bool
	app.server.afterAccessCheck = func(ctx context.Context) {
		if isRunning.CompareAndSwap(false, true) {
			defer isRunning.Store(false)
			hook(ctx)
		}
	}
	t.Cleanup(func() { app.server.afterAccessCheck = nil })
}

// BoardLogKinds are the activity kinds the board log shows.
func BoardLogKinds() []string {
	kinds := make([]string, len(boardLogKinds))
	for i, kind := range boardLogKinds {
		kinds[i] = string(kind)
	}
	return kinds
}
