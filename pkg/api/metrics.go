package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/config"
)

const (
	// statsCacheTTL is how long the instance counts are reused: they cost a scan of the users,
	// boards, cards and attachments, which a scrape every few seconds must not repeat.
	statsCacheTTL = 30 * time.Second
	// statsTimeout bounds the query of a scrape, so that a slow database cannot hang it.
	statsTimeout = 5 * time.Second
)

// metrics are the Prometheus series of one server. Each server has its own registry, because
// tests start many servers in one process.
type metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	inFlight prometheus.Gauge
	jobRuns  *prometheus.CounterVec
	// deliveries counts the notifications sent outside the app, by channel and outcome.
	deliveries *prometheus.CounterVec
	// logins counts the sign-in attempts that reached a check, by method and outcome.
	logins *prometheus.CounterVec
	// twoFactorRefusals counts the second login steps that were refused, by reason.
	twoFactorRefusals *prometheus.CounterVec
	// overviewFrames counts the frames of the overview streams, overviewReloads the loads of what
	// an overview stream knows (after a hint or an event that can take a board away), by topic.
	overviewFrames, overviewReloads *prometheus.CounterVec
}

func newMetrics(cfg config.Config) *metrics {
	m := &metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lanes_http_requests_total", Help: "Answered HTTP requests by route pattern, method and status.",
		}, []string{"route", "method", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "lanes_http_request_duration_seconds", Help: "Time to answer an HTTP request by route pattern.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", "method"}),
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "lanes_http_requests_in_flight", Help: "HTTP requests being answered, live streams included.",
		}),
		jobRuns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lanes_job_runs_total", Help: "Runs of the background jobs by job and result (ok, error, or the final status of a Trello import).",
		}, []string{"job", "result"}),
		deliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lanes_notification_deliveries_total", Help: "Notifications sent outside the app by channel (push, mail, summary) and outcome (sent, failed, dropped).",
		}, []string{"channel", "outcome"}),
		logins: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lanes_logins_total", Help: "Sign-in attempts by method (password, oidc) and outcome (success, failure); attempts refused by a rate limit are not counted.",
		}, []string{"method", "outcome"}),
		twoFactorRefusals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lanes_two_factor_refusals_total", Help: "Second login steps that were refused, by reason (throttled, no_challenge, wrong_code, code_used, factor_off).",
		}, []string{"reason"}),
		overviewFrames: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lanes_overview_frames_total", Help: "Frames sent by the overview live streams by topic (boards, cards).",
		}, []string{"topic"}),
		overviewReloads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lanes_overview_reloads_total", Help: "Loads of the boards an overview live stream follows, after a hint or an event that can take a board away, by topic.",
		}, []string{"topic"}),
	}
	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "lanes_build_info", Help: "The running build; the value is always 1.",
	}, []string{"version", "commit"})
	buildInfo.WithLabelValues(cfg.BuildVersion, cfg.BuildCommit).Set(1)
	m.registry.MustRegister(
		m.requests, m.duration, m.inFlight, m.jobRuns, m.deliveries, m.logins, m.twoFactorRefusals, m.overviewFrames, m.overviewReloads, buildInfo,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return m
}

// jobRan counts one run of a background job.
func (m *metrics) jobRan(job, result string) {
	m.jobRuns.WithLabelValues(job, result).Inc()
}

// loginRan counts one sign-in attempt.
func (m *metrics) loginRan(method, outcome string) {
	m.logins.WithLabelValues(method, outcome).Inc()
}

// twoFactorRefused counts one refused second login step.
func (m *metrics) twoFactorRefused(reason string) {
	m.twoFactorRefusals.WithLabelValues(reason).Inc()
}

// resultOf is the result label of a job that either worked or failed.
func resultOf(err error) string {
	if err != nil {
		return "error"
	}
	return "ok"
}

// observeRequest records an answered request; route is the pattern, never the path with its ids.
func (m *metrics) observeRequest(route, method string, status int, took time.Duration) {
	m.requests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(route, method).Observe(took.Seconds())
}

// registerServerMetrics adds the series that read the server's own state at scrape time: the
// open live streams, the database pool and the instance counts.
func (s *Server) registerServerMetrics() {
	s.metrics.registry.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "lanes_event_streams_open", Help: "Open live event streams (Server-Sent Events).",
		}, s.hub.openStreams),
		poolCollector{s.db},
		&statsCollector{s: s},
	)
}

// serveMetrics answers GET /metrics. The endpoint does not exist (404) until METRICS_TOKEN is
// set, so a server nobody scrapes shows nothing; with it, the token must come as a bearer token.
func (s *Server) serveMetrics(handler http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.MetricsToken == "" {
			http.NotFound(w, r)
			return
		}
		given, hasPrefix := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !hasPrefix || !tokensEqual(given, s.cfg.MetricsToken) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	}
}

// tokensEqual compares in constant time; hashing first hides the length of the real token.
func tokensEqual(a, b string) bool {
	hashA, hashB := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(hashA[:], hashB[:]) == 1
}

// handler is the Prometheus exposition of the registry.
func (m *metrics) handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// poolCollector exposes the statistics of the database connection pool.
type poolCollector struct {
	pool *pgxpool.Pool
}

var (
	poolConnsDesc    = prometheus.NewDesc("lanes_db_pool_connections", "Database connections by state (acquired, idle).", []string{"state"}, nil)
	poolMaxDesc      = prometheus.NewDesc("lanes_db_pool_max_connections", "Largest size of the database pool.", nil, nil)
	poolAcquiresDesc = prometheus.NewDesc("lanes_db_pool_acquires_total", "Connections taken from the pool.", nil, nil)
	poolWaitsDesc    = prometheus.NewDesc("lanes_db_pool_waits_total", "Takes that had to wait because no connection was idle.", nil, nil)
	poolWaitTimeDesc = prometheus.NewDesc("lanes_db_pool_acquire_seconds_total", "Time spent taking connections from the pool.", nil, nil)
)

func (c poolCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{poolConnsDesc, poolMaxDesc, poolAcquiresDesc, poolWaitsDesc, poolWaitTimeDesc} {
		ch <- desc
	}
}

func (c poolCollector) Collect(ch chan<- prometheus.Metric) {
	st := c.pool.Stat()
	ch <- prometheus.MustNewConstMetric(poolConnsDesc, prometheus.GaugeValue, float64(st.AcquiredConns()), "acquired")
	ch <- prometheus.MustNewConstMetric(poolConnsDesc, prometheus.GaugeValue, float64(st.IdleConns()), "idle")
	ch <- prometheus.MustNewConstMetric(poolMaxDesc, prometheus.GaugeValue, float64(st.MaxConns()))
	ch <- prometheus.MustNewConstMetric(poolAcquiresDesc, prometheus.CounterValue, float64(st.AcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolWaitsDesc, prometheus.CounterValue, float64(st.EmptyAcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolWaitTimeDesc, prometheus.CounterValue, st.AcquireDuration().Seconds())
}

// instanceStats are the numbers of the whole instance, for /metrics and the admin Overview.
type instanceStats struct {
	ActiveUsers      int64 `json:"active_users"`
	DeactivatedUsers int64 `json:"deactivated_users"`
	// UsersSeen7d and UsersSeen30d count the active people who made an authenticated request
	// in the window, by users.last_active_at.
	UsersSeen7d  int64 `json:"users_seen_7d"`
	UsersSeen30d int64 `json:"users_seen_30d"`
	Boards       int64 `json:"boards"`
	Cards        int64 `json:"cards"`
	// FileBytes is what attachments, background photos and the link preview cache store.
	FileBytes     int64 `json:"file_bytes"`
	DatabaseBytes int64 `json:"database_bytes"`
}

func (s *Server) loadInstanceStats(ctx context.Context) (instanceStats, error) {
	var st instanceStats
	err := s.db.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM users WHERE NOT deactivated AND NOT is_bot),
		       (SELECT count(*) FROM users WHERE deactivated AND NOT is_bot),
		       (SELECT count(*) FROM users WHERE NOT deactivated AND NOT is_bot AND last_active_at > now() - interval '7 days'),
		       (SELECT count(*) FROM users WHERE NOT deactivated AND NOT is_bot AND last_active_at > now() - interval '30 days'),
		       (SELECT count(*) FROM boards WHERE kind = 'board'),
		       (SELECT count(*) FROM cards c JOIN boards b ON b.id = c.board_id WHERE b.kind = 'board'),
		       (SELECT coalesce(sum(size_bytes), 0) FROM attachments)
		         + (SELECT coalesce(sum(size_bytes), 0) FROM background_photos)
		         + (SELECT coalesce(sum(size_bytes), 0) FROM link_previews),
		       pg_database_size(current_database())`).
		Scan(&st.ActiveUsers, &st.DeactivatedUsers, &st.UsersSeen7d, &st.UsersSeen30d, &st.Boards, &st.Cards, &st.FileBytes, &st.DatabaseBytes)
	return st, err
}

// statsCache keeps the last instance counts for statsCacheTTL.
type statsCache struct {
	mu     sync.Mutex
	loaded time.Time
	stats  instanceStats
}

// statsCollector exposes the instance counts, read from the cache at scrape time.
type statsCollector struct {
	s *Server
}

var (
	usersDesc         = prometheus.NewDesc("lanes_users", "People by state (active, deactivated); bots are not counted.", []string{"state"}, nil)
	usersSeenDesc     = prometheus.NewDesc("lanes_users_seen", "Active people who made a request within the window (7d, 30d); bots are not counted.", []string{"window"}, nil)
	boardsDesc        = prometheus.NewDesc("lanes_boards", "Boards, archived ones included.", nil, nil)
	cardsDesc         = prometheus.NewDesc("lanes_cards", "Cards, archived ones included.", nil, nil)
	fileBytesDesc     = prometheus.NewDesc("lanes_file_bytes", "Bytes of attachments, background photos and link preview pictures.", nil, nil)
	databaseBytesDesc = prometheus.NewDesc("lanes_database_bytes", "Size of the database.", nil, nil)
)

func (c *statsCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{usersDesc, usersSeenDesc, boardsDesc, cardsDesc, fileBytesDesc, databaseBytesDesc} {
		ch <- desc
	}
}

func (c *statsCollector) Collect(ch chan<- prometheus.Metric) {
	cache := &c.s.statsCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if time.Since(cache.loaded) > statsCacheTTL {
		ctx, cancel := context.WithTimeout(c.s.ctx, statsTimeout)
		defer cancel()
		stats, err := c.s.loadInstanceStats(ctx)
		if err != nil {
			// The series are left out of this scrape rather than failing all of it.
			log.Error().Err(err).Msg("load instance counts for /metrics")
			return
		}
		cache.stats, cache.loaded = stats, time.Now()
	}
	st := cache.stats
	ch <- prometheus.MustNewConstMetric(usersDesc, prometheus.GaugeValue, float64(st.ActiveUsers), "active")
	ch <- prometheus.MustNewConstMetric(usersDesc, prometheus.GaugeValue, float64(st.DeactivatedUsers), "deactivated")
	ch <- prometheus.MustNewConstMetric(usersSeenDesc, prometheus.GaugeValue, float64(st.UsersSeen7d), "7d")
	ch <- prometheus.MustNewConstMetric(usersSeenDesc, prometheus.GaugeValue, float64(st.UsersSeen30d), "30d")
	ch <- prometheus.MustNewConstMetric(boardsDesc, prometheus.GaugeValue, float64(st.Boards))
	ch <- prometheus.MustNewConstMetric(cardsDesc, prometheus.GaugeValue, float64(st.Cards))
	ch <- prometheus.MustNewConstMetric(fileBytesDesc, prometheus.GaugeValue, float64(st.FileBytes))
	ch <- prometheus.MustNewConstMetric(databaseBytesDesc, prometheus.GaugeValue, float64(st.DatabaseBytes))
}
