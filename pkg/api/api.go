// Package api implements the JSON HTTP API described in docs/design.md.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	mathrand "math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

	// anonymousReadsPerIPPerMinute is how many requests for world boards one address may make
	// without logging in: far more than a person opening boards needs (a board view, its cards
	// and covers), little enough to stop a crawler from walking the instance.
	anonymousReadsPerIPPerMinute = 600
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
	// metrics are the Prometheus series served at /metrics, see metrics.go.
	metrics    *metrics
	statsCache statsCache
	// startedAt is when the server was created, for the uptime of the admin overview.
	startedAt time.Time
	// trustedProxies are the proxies whose X-Forwarded-For is believed, see client_ip.go.
	trustedProxies config.TrustedProxies
	// mailLimit caps the emails one user can make the server send, see ratelimit.go.
	mailLimit *rateLimiter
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
	// registrationsByAddress caps the sign-ups, see register.
	registrationsByAddress *rateLimiter
	// oidcByAddress caps the starts and callbacks of single sign-on, oidcDiscovery caches the
	// provider's keys and endpoints, see oidc.go.
	oidcByAddress *rateLimiter
	oidcDiscovery oidcDiscovery
	// googleIssuer is Google's OIDC issuer, replaced in tests.
	googleIssuer string
	// github holds GitHub's addresses, replaced in tests.
	github GitHubEndpoints
	// loginLocks serialise the logins of one email.
	loginLocks *emailLocks
	// hashSlots holds a token while a bcrypt hash or compare runs, see hash_slots.go.
	hashSlots    chan struct{}
	hashSlotWait time.Duration
	// bodyReadTimeout and uploadReadTimeout are the absolute deadlines for reading request
	// bodies, see wrap.
	bodyReadTimeout, uploadReadTimeout time.Duration
	// fileImports, fileImportStarts and fileImportDeadline limit the Trello export files that are
	// imported or previewed within a request, see file_import_gate.go.
	fileImports        *fileImportGate
	fileImportStarts   *rateLimiter
	fileImportDeadline time.Duration
	// avatarSlots limits the pictures decoded at once, avatarLimit how often one user uploads.
	avatarSlots    chan struct{}
	avatarSlotWait time.Duration
	avatarLimit    *rateLimiter
	// trelloQueue holds the account imports that wait for a worker, see trello_import.go.
	trelloQueue chan *trelloImportJob
	// trelloStartLimit caps how often one user can start account imports.
	trelloStartLimit *rateLimiter
	// previews holds the link preview addresses that wait for a worker, see link_previews.go.
	previews *linkPreviewJobs
	// passwordCost is the bcrypt cost of new password hashes.
	passwordCost int
	// lastActive throttles the writes of users.last_active_at, see last_active.go.
	lastActive *lastActiveTracker
	// downloadBytesPerImport and downloadBytesPerDay are the download budgets of Trello imports.
	downloadBytesPerImport, downloadBytesPerDay int64
}

// App is the API handler together with the background workers behind it.
type App struct {
	http.Handler
	workers *workers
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
	// GoogleIssuer replaces Google's OIDC issuer address, so that tests can sign in with a fake.
	GoogleIssuer string
	// GitHubEndpoints replace GitHub's addresses, so that tests can sign in with a fake.
	GitHubEndpoints GitHubEndpoints
	// Now is the clock of the last-active tracking; tests give a fake one. Nil: the real clock.
	Now func() time.Time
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
		mailLimit:              newRateLimiter(mailsPerUserPerHour, rateWindow),
		tokenLimit:             newRateLimiter(tokenRequestsPerWindow, tokenRateWindow),
		resetByUser:            newRateLimiter(resetMailsPerUserPerHour, rateWindow),
		resetByIP:              newRateLimiter(resetRequestsPerIPPerHour, rateWindow),
		passwordChecks:         newAccountRateLimiter(passwordChecksPerUserPerHour, rateWindow),
		resetAttemptsByIP:      newRateLimiter(resetAttemptsPerIPPerHour, rateWindow),
		anonymousReadsByIP:     newRateLimiter(anonymousReadsPerIPPerMinute, time.Minute),
		loginByAddress:         newKeepingRateLimiter(lim.LoginFailuresPerAddress, lim.LoginWindow),
		loginByAccount:         newAccountRateLimiter(lim.LoginFailuresPerAccount, lim.LoginWindow),
		loginByUnknownEmail:    newKeepingRateLimiter(lim.LoginFailuresPerAccount, lim.LoginWindow),
		throttleLog:            newThrottleLogger(log.Logger, lim.LoginWindow),
		oidcByAddress:          newRateLimiter(oidcRequestsPerAddressPerHour, rateWindow),
		googleIssuer:           opts.GoogleIssuer,
		github:                 opts.GitHubEndpoints,
		loginLocks:             newEmailLocks(),
		registrationsByAddress: newKeepingRateLimiter(lim.RegistrationsPerAddress, rateWindow),
		hashSlots:              make(chan struct{}, lim.HashSlots),
		hashSlotWait:           lim.HashSlotWait,
		bodyReadTimeout:        lim.BodyReadTimeout,
		uploadReadTimeout:      lim.UploadReadTimeout,
		fileImports:            newFileImportGate(lim),
		fileImportStarts:       newRateLimiter(lim.FileImportsPerUserPerHour, rateWindow),
		fileImportDeadline:     lim.FileImportDeadline,
		avatarSlots:            make(chan struct{}, maxConcurrentAvatarUploads),
		avatarSlotWait:         avatarSlotWait,
		avatarLimit:            newRateLimiter(avatarUploadsPerWindow, avatarUploadWindow),
		trelloQueue:            make(chan *trelloImportJob, maxQueuedTrelloImports),
		trelloStartLimit:       newRateLimiter(trelloImportsPerUserPerHour, rateWindow),
		trustedProxies:         cfg.TrustedProxies,
		passwordCost:           opts.PasswordCost,
		lastActive:             newLastActiveTracker(lastActiveInterval, opts.Now),
		downloadBytesPerImport: opts.DownloadBytesPerImport,
		downloadBytesPerDay:    opts.DownloadBytesPerDay,
	}
	s.loginByUnknownEmail.maxKeys = lim.LoginUnknownEmailKeys
	s.previews = newLinkPreviewJobs(opts.Fetcher, opts.PreviewFetchesPerBoardHour)
	s.workers.start("event listener", func() { s.hub.listen(ctx, pool) })
	if !opts.NoWorkers {
		s.workers.start("notification jobs", func() { runNotificationJobs(ctx, pool, s.metrics) })
		s.startTrelloImportWorkers(ctx)
		s.startLinkPreviewWorkers(ctx)
		s.workers.start("Trello cleanup", func() { s.cleanUpTrello(ctx) })
		s.workers.start("audit log cleanup", func() { s.cleanUpAuditLog(ctx) })
		s.workers.start("draft attachment cleanup", func() { s.cleanUpDraftAttachments(ctx) })
	}
	s.registerRoutes()
	s.registerServerMetrics()
	// Not a Server.handle route either: /metrics is no part of the JSON API and checks its own token.
	s.mux.HandleFunc("GET /metrics", s.serveMetrics(s.metrics.handler()))
	// Not a Server.handle route: it is no part of the JSON API (openapi.json) and does its own
	// token check. The MCP tools call this very mux, so they pass the same auth and permissions.
	s.mux.Handle("/mcp", mcp.NewHTTPHandler(s.mux, mcp.RequestTimeout, s.clientIP))
	return &App{Handler: s.mux, workers: s.workers}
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
	s.registerMyFeedRoutes()
	s.registerAttachmentRoutes()
	s.registerAvatarRoutes()
	s.registerLinkPreviewRoutes()
	s.registerSearchRoutes()
	s.registerEventRoutes()
	s.registerBoardAccessRoutes()
	s.registerNotificationRoutes()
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
)

func badRequest(message string) *apiError {
	return newError(http.StatusBadRequest, message)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *apiError
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &apiErr):
	case errors.Is(err, pgx.ErrNoRows):
		apiErr = errNotFound
	case errors.Is(err, storage.ErrInsufficientStorage):
		apiErr = newError(http.StatusInsufficientStorage, "the server is low on disk space and cannot store more files; tell an administrator")
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		// A row this request refers to was deleted while it ran.
		apiErr = errNotFound
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		apiErr = newError(http.StatusConflict, "already exists")
	case errors.As(err, &pgErr) && isBusyCode(pgErr.Code):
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

// isBusyCode is true for Postgres errors that a retry usually cures: a deadlock Postgres broke up
// (40P01) and a lock or statement timeout (55P03, 57014).
func isBusyCode(code string) bool {
	return code == "40P01" || code == "55P03" || code == "57014"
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

// pathID returns the UUID in the named path wildcard; anything else is a 404 so that
// malformed ids never reach the database.
func pathID(r *http.Request, name string) (string, error) {
	return parseID(r.PathValue(name))
}

// parseID is pathID for ids that come from somewhere else, such as a query or JSON body.
func parseID(id string) (string, error) {
	var parsed pgtype.UUID
	if err := parsed.Scan(id); err != nil {
		return "", errNotFound
	}
	return id, nil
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

// maxTxAttempts is how often inTx runs a transaction that Postgres aborted as a deadlock or a
// serialization failure.
const maxTxAttempts = 3

// inTx runs fn in a transaction that is rolled back if fn fails. A transaction that Postgres
// aborts as a deadlock (40P01) or a serialization failure (40001) runs again, up to
// maxTxAttempts times, after a short random pause: the callers only change the database inside
// fn (files, events and mail follow after it), so running it again is safe. fn must set what it
// reports to the caller, not add to it.
func (s *Server) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return s.inTxWithLocks(ctx, nil, fn)
}

// inTxLockingUsers is inTx that first locks the given users FOR KEY SHARE, together and in id
// order, as the first thing: a transaction that writes rows referencing two users (an actor and
// the person it adds, mentions or imports) would otherwise take their foreign key locks one at a
// time, in the order of its inserts, and deadlock with patchUser, which locks users in id order.
func (s *Server) inTxLockingUsers(ctx context.Context, userIDs []string, fn func(tx pgx.Tx) error) error {
	locks := make(userLocks, len(userIDs))
	for _, id := range userIDs {
		locks[strings.ToLower(id)] = lockKeyShare
	}
	return s.inTxWithLocks(ctx, locks, fn)
}

// userLocks says which row lock a transaction takes on which users before it does anything else.
type userLocks map[string]string

// lockNone in userLocks leaves the row to the transaction's own locking (patchUser locks all
// admins itself and must not hold its own row before that). That transaction also calls
// recheckAuthentication itself once its user rows are locked: the session lock comes after all
// user locks.
const lockNone = ""

// lockRank orders the row locks by strength.
var lockRank = map[string]int{lockNone: 0, lockKeyShare: 1, lockShare: 2, lockNoKeyUpdate: 3, lockUpdate: 4}

// inTxWithLocks is inTxLockingUsers with a lock mode per user. The acting account of the request
// is always locked, at least FOR SHARE (recheckAuthentication relies on it), so a handler that
// updates the actor's own row, which would be an upgrade of that lock and deadlock with a second
// request of the same user, names the actor here with FOR NO KEY UPDATE.
func (s *Server) inTxWithLocks(ctx context.Context, locks userLocks, fn func(tx pgx.Tx) error) error {
	merged := make(userLocks, len(locks)+1)
	for id, mode := range locks {
		merged[strings.ToLower(id)] = mode
	}
	if actor := authOf(ctx).user; actor != nil {
		if mode, isNamed := merged[actor.ID]; !isNamed || (mode != lockNone && lockRank[mode] < lockRank[lockShare]) {
			merged[actor.ID] = lockShare
		}
	}
	locks = merged
	var err error
	for attempt := 1; ; attempt++ {
		err = s.runTx(ctx, locks, fn)
		if !isRetryable(err) || attempt == maxTxAttempts {
			return err
		}
		pause := time.Duration(5+mathrand.IntN(20*attempt)) * time.Millisecond
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return err
		}
	}
}

// isRetryable is true for the errors Postgres reports for a transaction it aborted to resolve
// a conflict: deadlock_detected and serialization_failure.
func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "40P01" || pgErr.Code == "40001")
}

// recheckIsDeferred is true for a transaction that leaves its actor's row to its own locking
// (lockNone) and so calls recheckAuthentication itself, after its user locks.
func recheckIsDeferred(ctx context.Context, locks userLocks) bool {
	actor := authOf(ctx).user
	if actor == nil {
		return false
	}
	mode, isNamed := locks[actor.ID]
	return isNamed && mode == lockNone
}

func (s *Server) runTx(ctx context.Context, locks userLocks, fn func(tx pgx.Tx) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lockUsersWithModes(ctx, tx, locks); err != nil {
		return err
	}
	// The access the request was granted is checked again before anything changes, also by
	// transactions that do not lock their board (those that do check again under the lock). It
	// cannot be after fn: a change may take away the actor's own access, like leaving a board.
	if !recheckIsDeferred(ctx, locks) {
		if err := recheckAuthentication(ctx, tx); err != nil {
			return err
		}
	}
	if err := recheckAccess(ctx, tx, ""); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
