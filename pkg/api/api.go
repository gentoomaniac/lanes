// Package api implements the JSON HTTP API described in docs/design.md.
package api

import (
	"cmp"
	"context"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/budgets"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/linkpreview"
	"github.com/gentoomaniac/lanes/pkg/mcp"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

const (
	// csrfHeader must be present on every mutating request. Browsers only send custom
	// headers on same-origin requests (or after a CORS preflight we never grant).
	csrfHeader = "X-Requested-With"
	csrfValue  = "lanes"

	maxBodyBytes = 1 << 20
)

type Server struct {
	db  *pgxpool.Pool
	cfg config.Config
	// budgets are how many parts boards and cards may have.
	budgets budgets.Counts
	// store keeps the contents of attachments.
	store storage.Store
	mux   *http.ServeMux
	// routes are the registered endpoints, for the OpenAPI description.
	routes []route
	// openAPI is the generated description served at /api/openapi.json.
	openAPI []byte
	// ctx ends the event streams and the listener when the server shuts down.
	ctx context.Context
	// workers joins the background goroutines at shutdown.
	workers *workers
	hub     *hub
	// maxOverviewKnown is how many boards an overview stream follows; testOverviewTicks and
	// testOverviewQueried are hooks of tests, see Options.
	maxOverviewKnown int
	overviewLoads    chan struct{} // a slot for each load of what an overview stream knows
	// now is the clock of the overview deferral limit (Options.Now).
	now                 func() time.Time
	testOverviewTicks   func() <-chan time.Time
	testOverviewQueried func(userID string)
	// testOverviewHintTicks and testOverviewResolved are hooks of tests for the resolving of hints.
	testOverviewHintTicks func() <-chan time.Time
	testOverviewResolved  func()
	// afterAccessCheck is nil in production. A test sets it (export_test.go) to act between the
	// access check of a handler and what follows it, see pause.
	afterAccessCheck func(ctx context.Context)
	// metrics are the Prometheus series served at /metrics, see metrics.go.
	metrics    *metrics
	statsCache statsCache
	// startedAt is when the server was created, for the uptime of the admin overview.
	startedAt time.Time
	// trustedProxies are the proxies whose X-Forwarded-For is believed, see client_ip.go.
	trustedProxies config.TrustedProxies
	// summaryBuild bounds and instruments the build of a summary email, see daily_summary_content.go.
	summaryBuild summaryBuildSettings
	// mailLimit caps the emails one user can make the server send, see ratelimit.go.
	mailLimit *rateLimiter
	// signOutMails caps the "signed out everywhere" mails per user, see sign_out_everywhere.go.
	signOutMails *rateLimiter
	// twoFactorMails caps the mails about the second step per user, see two_factor.go.
	twoFactorMails *rateLimiter
	// mailConfirmations caps the address confirmation mails per user and day, see notification_mail.go.
	mailConfirmations *rateLimiter
	// unsubscribeByIP caps the requests to the unsubscribe link of mail copies per client address.
	unsubscribeByIP *rateLimiter
	// tokenLimit caps the requests of one API token, see api_tokens.go.
	tokenLimit *rateLimiter
	// resetByUser and resetByIP cap the "forgot password" requests, see password_reset.go.
	resetByUser, resetByIP, resetAttemptsByIP *rateLimiter
	// passwordChecks caps, per account, the requests that verify the current password, see takePasswordCheck.
	passwordChecks *rateLimiter
	// anonymousReadsByIP caps what logged-out visitors read of world boards, see routePublicRead.
	anonymousReadsByIP *rateLimiter
	// loginByAddress, loginByAccount and loginByUnknownEmail count the failed logins, see
	// login_throttle.go.
	loginByAddress, loginByAccount, loginByUnknownEmail *rateLimiter
	throttleLog                                         *throttleLogger
	// twoFactorStartsByAccount and twoFactorStartsByAddress count the second login steps that were
	// started, twoFactorWrongByAccount, twoFactorWrongByAddress and twoFactorWrongDaily the codes
	// that were tried, and twoFactorAudit the audit rows of refusals; see two_factor_login.go.
	twoFactorStartsByAccount, twoFactorStartsByAddress                    *rateLimiter
	twoFactorWrongByAccount, twoFactorWrongByAddress, twoFactorWrongDaily *rateLimiter
	twoFactorAudit                                                        *refusalAudit
	// registrationsByAddress caps the sign-ups, see register.
	registrationsByAddress *rateLimiter
	// oidcByAddress caps the starts and callbacks of single sign-on, oidcDiscovery caches the
	// provider's keys and endpoints, see oidc.go.
	oidcByAddress *rateLimiter
	oidcDiscovery oidcDiscovery
	// isRPLogoutReconciled is false until the stored ID tokens agree with the sign-out setting
	// (see reconcileRPLogout); no token is stored or used before.
	isRPLogoutReconciled atomic.Bool
	// afterLogoutCommit is a hook for tests, see Options.
	afterLogoutCommit func()
	// afterStreamAuthenticated is a hook for tests, see Options.
	afterStreamAuthenticated func()
	// googleIssuer is Google's OIDC issuer, replaced in tests.
	googleIssuer string
	// github holds GitHub's addresses, replaced in tests.
	github GitHubEndpoints
	// loginLocks serialise the logins of one email.
	loginLocks *emailLocks
	// hashSlots holds a token while a bcrypt hash or compare runs, see hash_slots.go.
	hashSlots    chan struct{}
	hashSlotWait time.Duration
	// anonymousBoardReads holds a token while a logged-out visitor's board view runs, see
	// gateAnonymousBoardRead.
	anonymousBoardReads       chan struct{}
	anonymousBoardReadWait    time.Duration
	anonymousBoardSendTimeout time.Duration
	// listCleanupBoardTimeout is how long the list clean-up works on a board; nil: the default.
	// Tests set it to give a blocked board less time than the others.
	listCleanupBoardTimeout func(boardID string) time.Duration
	// bodyReadTimeout and uploadReadTimeout are the absolute deadlines for reading request
	// bodies, see wrap.
	bodyReadTimeout, uploadReadTimeout time.Duration
	// fileImports, fileImportStarts and fileImportDeadline limit the Trello export files that are
	// imported or previewed within a request, see file_import_gate.go.
	fileImports        *userGate
	fileImportStarts   *rateLimiter
	fileImportDeadline time.Duration
	// boardCopies, boardCopyStarts and boardCopyDeadline limit the copies of template boards,
	// see templates.go.
	boardCopies       *userGate
	boardCopyStarts   *rateLimiter
	boardCopyDeadline time.Duration
	// exports, exportStarts and exportRefusals limit the personal data exports, see
	// personal_export.go; exportLimits holds their numbers.
	exports        *userGate
	exportStarts   *rateLimiter
	exportRefusals *rateLimiter
	exportLimits   limits
	// cardCopyStarts limits the cards made from template cards.
	cardCopyStarts *rateLimiter
	// slugRenames limits the slugs a user tries to take, see board_slugs.go.
	slugRenames *rateLimiter
	// avatarSlots limits the pictures decoded at once, avatarLimit how often one user uploads.
	avatarSlots    chan struct{}
	avatarSlotWait time.Duration
	avatarLimit    *rateLimiter
	// avatarUploadTimeout is how long a client has to send the whole picture.
	avatarUploadTimeout time.Duration
	// typingByUserAndPlace lets one typing event per TypingInterval through for a user and place: the channel itself or one of its threads.
	typingByUserAndPlace *rateLimiter
	// typingByUser caps the typing events of one user over all places, so that many threads do not
	// add up to a flood.
	typingByUser *rateLimiter
	// twoFactorAEAD is the cipher of the two-step key once it is loaded, see twoFactorCipher.
	twoFactorAEAD atomic.Pointer[cipher.AEAD]
	// trelloQueue holds the account imports that wait for a worker, see trello_import.go.
	trelloQueue chan *trelloImportJob
	// trelloStartLimit caps how often one user can start account imports.
	trelloStartLimit *rateLimiter
	// previews holds the link preview addresses that wait for a worker, see link_previews.go.
	previews *linkPreviewJobs
	// push sends Web Push notifications, see push_sender.go.
	push *pushDeliverer
	// passwordCost is the bcrypt cost of new password hashes.
	passwordCost int
	// lastActive throttles the writes of users.last_active_at, see last_active.go.
	lastActive *touchTracker
	// sessionTouches throttles the writes of sessions.last_used_at, see session_touch.go.
	sessionTouches *touchTracker
	// downloadBytesPerImport and downloadBytesPerDay are the download budgets of Trello imports.
	downloadBytesPerImport, downloadBytesPerDay int64
}

// App is the API handler together with the background workers behind it.
type App struct {
	http.Handler
	workers *workers
	server  *Server
}

// Wait returns when the background workers have ended, with nil, or when ctx ends, with the
// names of those still running. Cancel the context given to New first: they run until it ends.
func (a *App) Wait(ctx context.Context) []string {
	return a.workers.wait(ctx)
}

// New returns the API handler. Live updates (see events.go) and the background workers run
// until ctx is done; Wait joins the workers.
func New(ctx context.Context, pool *pgxpool.Pool, cfg config.Config, store storage.Store) *App {
	return newHandler(ctx, pool, cfg, store, Options{})
}

// Options are the settings that only tests change; the zero value of a field means the
// production setting.
type Options struct {
	// Fetcher fetches link previews; tests give one that can reach their local servers.
	Fetcher *linkpreview.Fetcher
	// Limits are the abuse limits, which tests shrink for one server.
	Limits limits
	// Budgets are how many parts boards and cards may have, which tests shrink for one server.
	Budgets budgets.Counts
	// PasswordCost is the bcrypt cost of new password hashes; tests lower it, because bcrypt under
	// the race detector dominated the run time of the suite.
	PasswordCost int
	// DownloadBytesPerImport and DownloadBytesPerDay are the download budgets of Trello imports.
	DownloadBytesPerImport, DownloadBytesPerDay int64
	// PreviewFetchesPerBoardHour is the hourly quota of link preview fetches of one board.
	PreviewFetchesPerBoardHour int
	// NoWorkers leaves out the background workers: notification jobs, Trello imports and their
	// cleanup, link preview fetches. Most tests need none of them; they start per server.
	NoWorkers bool
	// PushForTests starts the push sender, which NoWorkers leaves out, with a client, a clock and
	// timers of the test's own.
	PushForTests *PushTestHooks
	// GoogleIssuer replaces Google's OIDC issuer address, so that tests can sign in with a fake.
	GoogleIssuer string
	// GitHubEndpoints replace GitHub's addresses, so that tests can sign in with a fake.
	GitHubEndpoints GitHubEndpoints
	// Now is the clock of the last-active tracking and of the time an overview stream may wait for
	// a slot to load again; tests give a fake one. Nil: the real clock.
	Now func() time.Time
	// AfterLogoutCommit runs after a logout has committed and before its answer is built, so that
	// a test can change the settings in between.
	AfterLogoutCommit func()
	// OverviewTicks replaces the timer that flushes an overview stream: it is called once for each
	// stream and returns the channel whose values trigger its flushes, so that a test decides when
	// they happen. Nil: a flush every overviewWindow.
	OverviewTicks func() <-chan time.Time
	// OverviewQueried is called with the user whenever an overview stream loads the boards its
	// user knows, so that a test can count the queries. OverviewKnownCap is how many boards a
	// stream follows (0: the default).
	OverviewQueried  func(userID string)
	OverviewKnownCap int
	// OverviewLoadSlots is how many loads of what streams know run at once (0: the default).
	OverviewLoadSlots int
	// OverviewHintTicks replaces the timer that resolves the overview hints (called once, returns
	// the channel whose values trigger it), OverviewResolved is called for each query it runs.
	OverviewHintTicks func() <-chan time.Time
	OverviewResolved  func()
	// AfterStreamAuthenticated runs in an event stream request after it authenticated and before
	// it subscribes, so that a test can end the session in between.
	AfterStreamAuthenticated func()
}

// NewWithOptions is New with the settings that only tests change.
func NewWithOptions(ctx context.Context, pool *pgxpool.Pool, cfg config.Config, store storage.Store, opts Options) *App {
	return newHandler(ctx, pool, cfg, store, opts)
}

func newHandler(ctx context.Context, pool *pgxpool.Pool, cfg config.Config, store storage.Store, opts Options) *App {
	if opts.Fetcher == nil {
		opts.Fetcher = linkpreview.New(fetcherOptions...)
	}
	if opts.Limits == (limits{}) {
		opts.Limits = defaultLimits()
	}
	if opts.Budgets == (budgets.Counts{}) {
		opts.Budgets = budgets.Default()
	}
	if opts.PasswordCost == 0 {
		opts.PasswordCost = bcrypt.DefaultCost
	}
	if opts.GoogleIssuer == "" {
		opts.GoogleIssuer = defaultGoogleIssuer
	}
	if opts.GitHubEndpoints == (GitHubEndpoints{}) {
		opts.GitHubEndpoints = defaultGitHubEndpoints
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	lim := opts.Limits
	if opts.DownloadBytesPerImport == 0 {
		opts.DownloadBytesPerImport = defaultDownloadBytesPerImport
	}
	if opts.DownloadBytesPerDay == 0 {
		opts.DownloadBytesPerDay = defaultDownloadBytesPerDay
	}
	if opts.PreviewFetchesPerBoardHour == 0 {
		opts.PreviewFetchesPerBoardHour = defaultLinkPreviewFetchesPerBoardHour
	}
	s := &Server{
		db: pool, cfg: cfg, budgets: opts.Budgets, store: store, mux: http.NewServeMux(), ctx: ctx, hub: newHub(), workers: newWorkers(), metrics: newMetrics(cfg), startedAt: time.Now(),
		mailLimit:                 newRateLimiter(mailsPerUserPerHour, rateWindow),
		signOutMails:              newRateLimiter(signOutMailsPerUserPerHour, rateWindow),
		twoFactorMails:            newRateLimiter(twoFactorMailsPerUserPerHour, rateWindow),
		mailConfirmations:         newAccountRateLimiter(mailConfirmationsPerUserPerDay, mailConfirmationWindow),
		unsubscribeByIP:           newRateLimiter(unsubscribesPerAddressPerHour, rateWindow),
		tokenLimit:                newRateLimiter(tokenRequestsPerWindow, tokenRateWindow),
		resetByUser:               newRateLimiter(resetMailsPerUserPerHour, rateWindow),
		resetByIP:                 newRateLimiter(resetRequestsPerIPPerHour, rateWindow),
		passwordChecks:            newAccountRateLimiter(passwordChecksPerUserPerHour, rateWindow),
		resetAttemptsByIP:         newRateLimiter(resetAttemptsPerIPPerHour, rateWindow),
		anonymousReadsByIP:        newRateLimiter(lim.AnonymousReadsPerAddressPerMinute, time.Minute),
		loginByAddress:            newKeepingRateLimiter(lim.LoginFailuresPerAddress, lim.LoginWindow),
		loginByAccount:            newAccountRateLimiter(lim.LoginFailuresPerAccount, lim.LoginWindow),
		loginByUnknownEmail:       newKeepingRateLimiter(lim.LoginFailuresPerAccount, lim.LoginWindow),
		throttleLog:               newThrottleLogger(log.Logger, lim.LoginWindow),
		twoFactorStartsByAccount:  newAccountRateLimiter(lim.TwoFactorStartsPerAccount, lim.LoginWindow),
		twoFactorStartsByAddress:  newKeepingRateLimiter(lim.TwoFactorStartsPerAddress, lim.LoginWindow),
		twoFactorWrongByAccount:   newAccountRateLimiter(lim.TwoFactorWrongPerAccount, lim.LoginWindow),
		twoFactorWrongByAddress:   newKeepingRateLimiter(lim.TwoFactorWrongPerAddress, lim.LoginWindow),
		twoFactorWrongDaily:       newAccountRateLimiter(lim.TwoFactorWrongPerAccountDay, twoFactorDay),
		twoFactorAudit:            newRefusalAudit(lim.LoginWindow),
		oidcByAddress:             newRateLimiter(oidcRequestsPerAddressPerHour, rateWindow),
		googleIssuer:              opts.GoogleIssuer,
		github:                    opts.GitHubEndpoints,
		loginLocks:                newEmailLocks(),
		registrationsByAddress:    newKeepingRateLimiter(lim.RegistrationsPerAddress, rateWindow),
		hashSlots:                 make(chan struct{}, lim.HashSlots),
		hashSlotWait:              lim.HashSlotWait,
		anonymousBoardReads:       make(chan struct{}, lim.AnonymousBoardReadSlots),
		anonymousBoardReadWait:    lim.AnonymousBoardReadWait,
		bodyReadTimeout:           lim.BodyReadTimeout,
		uploadReadTimeout:         lim.UploadReadTimeout,
		fileImports:               newFileImportGate(lim),
		fileImportStarts:          newRateLimiter(lim.FileImportsPerUserPerHour, rateWindow),
		fileImportDeadline:        lim.FileImportDeadline,
		boardCopies:               newUserGate(lim.BoardCopySlots, lim.BoardCopyQueue, lim.BoardCopyWait, errBoardCopyRunning),
		boardCopyStarts:           newRateLimiter(lim.BoardCopiesPerUserPerHour, rateWindow),
		boardCopyDeadline:         lim.BoardCopyDeadline,
		exports:                   newUserGate(lim.ExportSlots, lim.ExportQueue, lim.ExportWait, errExportRunning),
		exportStarts:              newRateLimiter(lim.ExportPerHour, rateWindow),
		exportRefusals:            newRateLimiter(1, rateWindow),
		exportLimits:              lim,
		cardCopyStarts:            newRateLimiter(lim.CardCopiesPerUserPerHour, rateWindow),
		slugRenames:               newRateLimiter(lim.SlugRenamesPerUserPerHour, rateWindow),
		avatarSlots:               make(chan struct{}, maxConcurrentAvatarUploads),
		avatarSlotWait:            avatarSlotWait,
		avatarLimit:               newRateLimiter(avatarUploadsPerWindow, avatarUploadWindow),
		avatarUploadTimeout:       lim.AvatarUploadTimeout,
		typingByUserAndPlace:      newRateLimiter(1, lim.TypingInterval),
		typingByUser:              newAccountRateLimiter(typingEventsPerUserPerSecond, time.Second),
		trelloQueue:               make(chan *trelloImportJob, maxQueuedTrelloImports),
		trelloStartLimit:          newRateLimiter(trelloImportsPerUserPerHour, rateWindow),
		trustedProxies:            cfg.TrustedProxies,
		passwordCost:              opts.PasswordCost,
		lastActive:                newTouchTracker(lastActiveInterval, opts.Now),
		sessionTouches:            newTouchTracker(sessionTouchInterval, opts.Now),
		downloadBytesPerImport:    opts.DownloadBytesPerImport,
		downloadBytesPerDay:       opts.DownloadBytesPerDay,
		anonymousBoardSendTimeout: lim.AnonymousBoardSendTimeout,
	}
	s.loginByUnknownEmail.maxKeys = lim.LoginUnknownEmailKeys
	s.afterLogoutCommit = opts.AfterLogoutCommit
	s.testOverviewTicks, s.testOverviewQueried = opts.OverviewTicks, opts.OverviewQueried
	s.testOverviewHintTicks, s.testOverviewResolved = opts.OverviewHintTicks, opts.OverviewResolved
	s.maxOverviewKnown = cmp.Or(opts.OverviewKnownCap, defaultMaxOverviewKnown)
	s.overviewLoads = make(chan struct{}, cmp.Or(opts.OverviewLoadSlots, maxConcurrentOverviewLoads))
	s.now = opts.Now
	s.afterStreamAuthenticated = opts.AfterStreamAuthenticated
	s.previews = newLinkPreviewJobs(opts.Fetcher, opts.PreviewFetchesPerBoardHour)
	s.push = newPushDeliverer(s, opts.PushForTests)
	if !opts.NoWorkers || opts.PushForTests != nil {
		s.push.start(ctx) // before the listener: the hub's callback is not changed once it runs
	}
	s.workers.start("event listener", func() { s.hub.listen(ctx, pool) })
	s.workers.start("overview hints", func() { s.resolveOverviewHints(ctx) })
	if !opts.NoWorkers {
		s.workers.start("notification jobs", func() { runNotificationJobs(ctx, pool, s.metrics) })
		s.workers.start("mail digests", func() { s.runMailDigests(ctx) })
		s.workers.start("daily summaries", func() { s.runDailySummaries(ctx) })
		s.startTrelloImportWorkers(ctx)
		s.startLinkPreviewWorkers(ctx)
		s.workers.start("Trello cleanup", func() { s.cleanUpTrello(ctx) })
		s.workers.start("audit log cleanup", func() { s.cleanUpAuditLog(ctx) })
		s.workers.start("expired session sweep", func() { s.sweepExpiredSessions(ctx) })
		s.workers.start("stale OIDC ID token sweep", func() { s.sweepStaleIDTokens(ctx) })
		s.workers.start("list clean-up", func() { s.runListCleanups(ctx) })
		s.workers.start("draft attachment cleanup", func() { s.cleanUpDraftAttachments(ctx) })
	}
	s.reconcileRPLogout(ctx)
	s.registerRoutes()
	s.registerServerMetrics()
	// Not a Server.handle route either: /metrics is no part of the JSON API and checks its own token.
	s.mux.HandleFunc("GET /metrics", s.serveMetrics(s.metrics.handler()))
	// Not a Server.handle route: it is no part of the JSON API (openapi.json) and does its own
	// token check. The MCP tools call this very mux, so they pass the same auth and permissions.
	s.mux.Handle("/mcp", mcp.NewHTTPHandler(s.mux, mcp.RequestTimeout, s.clientIP))
	// The opt-in /mcp/live adds live updates for clients of MCP 2026-07-28 and later; /mcp stays as it is.
	s.mux.Handle("/mcp/live", mcp.NewLiveHTTPHandler(s.mux, mcp.RequestTimeout, s.clientIP))
	return &App{Handler: s.mux, workers: s.workers, server: s}
}

// registerRoutes puts every endpoint on the mux and generates the OpenAPI description of them;
// openapi_test.go calls it on a bare server.
func (s *Server) registerRoutes() {
	s.routeOpen("GET /api/healthz", s.health)
	s.handle("GET /api/openapi.json", true, s.serveOpenAPI)
	s.registerAuthRoutes()
	s.registerOIDCRoutes()
	s.registerAPITokenRoutes()
	s.registerBotRoutes()
	s.registerSudoRoutes()
	s.registerSignOutEverywhereRoutes()
	s.registerTwoFactorRoutes()
	s.registerSessionRoutes()
	s.registerPersonalExportRoutes()
	s.registerPasswordResetRoutes()
	s.registerAdminRoutes()
	s.registerAdminOverviewRoutes()
	s.registerAdminUserRoutes()
	s.registerAdminAuditRoutes()
	s.registerAdminBoardRoutes()
	s.registerInviteRoutes()
	s.registerTeamRoutes()
	s.registerBoardRoutes()
	s.registerBoardOwnershipRoutes()
	s.registerListRoutes()
	s.registerListAutomationRoutes()
	s.registerListCleanupRoutes()
	s.registerArchiveRoutes()
	s.registerCardRoutes()
	s.registerCardLabelMemberRoutes()
	s.registerLinkTypeRoutes()
	s.registerLinkRoutes()
	s.registerChecklistRoutes()
	s.registerCommentRoutes()
	s.registerReactionRoutes()
	s.registerCardActivityRoutes()
	s.registerBoardActivityRoutes()
	s.registerBoardLogRoutes()
	s.registerMyFeedRoutes()
	s.registerMyFileRoutes()
	s.registerAttachmentRoutes()
	s.registerAvatarRoutes()
	s.registerLinkPreviewRoutes()
	s.registerLinkPreviewDismissalRoutes()
	s.registerLinkPreviewAdminRoutes()
	s.registerSearchRoutes()
	s.registerInboxRoutes()
	s.registerEventRoutes()
	s.registerBoardAccessRoutes()
	s.registerRefRoutes()
	s.registerNotificationRoutes()
	s.registerPushRoutes()
	s.registerNotificationMailRoutes()
	s.registerNotificationMailLinkRoutes()
	s.registerChatRoutes()
	s.registerTrelloImportRoutes()
	s.registerTrelloAccountRoutes()
	s.registerTrelloBoardRoutes()
	s.registerTrelloImportJobRoutes()
	var err error
	if s.openAPI, err = buildOpenAPI(s.routes, operationDocs); err != nil {
		panic("openapi: " + err.Error())
	}
}

// handler is an API endpoint. me is nil for logged-out visitors on open routes.
type handler func(w http.ResponseWriter, r *http.Request, me *user) error

// routeOpen registers an endpoint that also serves logged-out visitors.
func (s *Server) routeOpen(pattern string, h handler) {
	s.handle(pattern, true, s.wrap(h, false, fixedLimit(maxBodyBytes), s.bodyReadTimeout))
}

// routePublicRead registers a read-only endpoint of board content, which logged-out visitors may
// call for world boards. Only GET is allowed here, so that nothing can change without a login,
// and visitors are limited per address, which logged-in users are not.
func (s *Server) routePublicRead(pattern string, h handler) {
	if !strings.HasPrefix(pattern, http.MethodGet+" ") {
		panic("routePublicRead is for GET endpoints only: " + pattern)
	}
	limited := func(w http.ResponseWriter, r *http.Request, me *user) error {
		if me == nil && !s.anonymousReadsByIP.allow(s.clientIP(r), 1) {
			return errTooManyRequests
		}
		return h(w, r, me)
	}
	s.handle(pattern, true, s.wrap(limited, false, fixedLimit(maxBodyBytes), s.bodyReadTimeout))
}

// routeAuthed registers an endpoint that needs a logged-in user.
func (s *Server) routeAuthed(pattern string, h handler) {
	s.handle(pattern, false, s.wrap(h, true, fixedLimit(maxBodyBytes), s.bodyReadTimeout))
}

// routeUpload registers a logged-in endpoint that takes a file upload, so its body may be as
// large as the upload limit setting allows; the limit is read per request, so an admin's
// change applies at once.
func (s *Server) routeUpload(pattern string, h handler) {
	s.handle(pattern, false, s.wrap(h, true, func(r *http.Request) (int64, error) {
		maxFileBytes, err := s.maxUploadBytes(r.Context(), s.db)
		return maxFileBytes + maxBodyBytes, err
	}, s.uploadReadTimeout))
}

// routeUploadUpTo is routeUpload for a file with its own fixed size limit; the body may exceed it
// by maxBodyBytes for the rest of the form.
func (s *Server) routeUploadUpTo(pattern string, h handler, maxFileBytes int64) {
	s.handle(pattern, false, s.wrap(h, true, fixedLimit(maxFileBytes+maxBodyBytes), s.uploadReadTimeout))
}

// handle registers the route and records it for the OpenAPI description. Every route goes
// through it.
func (s *Server) handle(pattern string, open bool, h http.HandlerFunc) {
	s.mux.HandleFunc(pattern, h)
	s.routes = append(s.routes, route{pattern: pattern, open: open})
}

// bodyLimit says how many bytes the body of a request may have.
type bodyLimit func(r *http.Request) (int64, error)

func fixedLimit(bytes int64) bodyLimit {
	return func(*http.Request) (int64, error) { return bytes, nil }
}

// wrap serves h with a limit on the size of the request body and an absolute deadline for
// receiving it: a client that sends its body slowly, or stops, is cut off after readTimeout
// instead of holding the handler (the server itself has no read timeout, because event streams
// live long). Requests without a body, such as the event stream, have no deadline.
func (s *Server) wrap(h handler, loginRequired bool, limit bodyLimit, readTimeout time.Duration) http.HandlerFunc {
	return withRequestLog(&log.Logger, s.metrics, func(w http.ResponseWriter, r *http.Request) {
		maxBody, err := limit(r)
		if err == nil {
			r.Body = limitedBody(w, r, maxBody, readTimeout)
			err = s.serve(w, r, h, loginRequired)
		}
		if err != nil {
			writeError(w, r, err)
		}
	})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, h handler, loginRequired bool) error {
	// What answers depend on who asks, so no shared cache may keep them and the browser must not
	// keep what a user may lose access to. Attachments of world boards are the one exception.
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Vary", "Cookie, Authorization")
	r = r.WithContext(withClientAddress(withAccessLog(r.Context()), s.clientIP(r)))
	auth, err := s.authenticate(r)
	if err != nil {
		return err
	}
	// Browsers attach cookies on their own, so a cookie session needs the CSRF header. A bearer
	// token is sent on purpose by the caller and is not, hence no check for it.
	isMutation := r.Method != http.MethodGet && r.Method != http.MethodHead
	if isMutation && !auth.usesToken() && r.Header.Get(csrfHeader) != csrfValue {
		return newError(http.StatusForbidden, "missing "+csrfHeader+": "+csrfValue+" header")
	}
	if auth.usesToken() {
		if err := s.admitToken(w, r, auth); err != nil {
			return err
		}
	}
	me := auth.user
	if me != nil {
		s.touchLastActive(r.Context(), me.ID)
		s.touchSession(r, auth.sessionID)
	}
	r = withAuth(r, auth)
	if loginRequired && me == nil {
		return errUnauthorized
	}
	if me != nil && me.MustChangePassword && !allowedWhilePasswordChangeIsDue[r.Pattern] {
		return newError(http.StatusForbidden, errPasswordChangeRequired)
	}
	return h(w, r, me)
}

const errPasswordChangeRequired = "password change required"

// allowedWhilePasswordChangeIsDue are the routes a user with must_change_password may call:
// read the profile, change the password (patchMe refuses everything else) and log out.
var allowedWhilePasswordChangeIsDue = map[string]bool{
	"GET /api/me":           true,
	"PATCH /api/me":         true,
	"POST /api/auth/logout": true,
}

type statusResponse struct {
	Status string `json:"status"`
}

func (s *Server) health(w http.ResponseWriter, r *http.Request, _ *user) error {
	if err := s.db.Ping(r.Context()); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, statusResponse{Status: "ok"})
	return nil
}

// apiError is an error with an HTTP status that is safe to show to the client.
type apiError struct {
	status  int
	message string
	// code is a stable name for errors a client acts on, empty for the others.
	code string
	// retryAfter is sent as Retry-After when it is set.
	retryAfter time.Duration
}

func (e *apiError) Error() string { return e.message }

func newError(status int, message string) *apiError {
	return &apiError{status: status, message: message}
}

var (
	errUnauthorized = newError(http.StatusUnauthorized, "login required")
	errForbidden    = newError(http.StatusForbidden, "not allowed")
	errNotFound     = newError(http.StatusNotFound, "not found")
	// errFileDeleted answers the download of a file that was cleaned up, to those who may read it.
	errFileDeleted = newError(http.StatusGone, "this file was deleted")
)

func badRequest(message string) *apiError {
	return newError(http.StatusBadRequest, message)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *apiError
	switch code := pgErrorCode(err); {
	case errors.As(err, &apiErr):
	case errors.Is(err, pgx.ErrNoRows):
		apiErr = errNotFound
	case errors.Is(err, storage.ErrInsufficientStorage):
		apiErr = newError(http.StatusInsufficientStorage, "the server is low on disk space and cannot store more files; tell an administrator")
	case code == pgForeignKeyViolation:
		// A row this request refers to was deleted while it ran.
		apiErr = errNotFound
	case code == pgUniqueViolation:
		apiErr = newError(http.StatusConflict, "already exists")
	case isBusy(err):
		apiErr = newError(http.StatusServiceUnavailable, "busy, try again")
	default:
		// The route pattern, not the path: paths can hold secrets (invite tokens).
		log.Error().Err(err).Str("route", r.Pattern).Msg("request failed")
		apiErr = newError(http.StatusInternalServerError, "internal error")
	}
	body := map[string]string{"error": apiErr.message}
	if apiErr.code != "" {
		body["code"] = apiErr.code
	}
	if apiErr.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(apiErr.retryAfter.Seconds()))))
	}
	writeJSON(w, apiErr.status, body)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Error().Err(err).Msg("write response")
	}
}

func readJSON(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		return badRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

// pathID returns the UUID in the named path wildcard in the database's spelling (lower case);
// anything else is a 404 so that malformed ids never reach the database.
func pathID(r *http.Request, name string) (string, error) {
	return parseID(r.PathValue(name))
}

// parseID is pathID for ids that come from somewhere else, such as a query or JSON body. The one
// way to read an id of a request: it returns the id the way the database spells it, so that
// comparing it with ids from the database, or with each other, does not depend on the case the
// client used. Use the returned id, not the text that was parsed.
func parseID(id string) (string, error) {
	var parsed pgtype.UUID
	if err := parsed.Scan(id); err != nil {
		return "", errNotFound
	}
	return parsed.String(), nil
}

// optional distinguishes a JSON field that is absent (Set false) from one that is null
// (Set true, Value nil), so PATCH can clear nullable columns.
type optional[T any] struct {
	Set   bool
	Value *T
}

func (o *optional[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	return json.Unmarshal(data, &o.Value)
}
