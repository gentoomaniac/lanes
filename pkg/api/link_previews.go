package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/linkpreview"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

const (
	// maxCardPreviews is how many addresses of a card get a preview.
	maxCardPreviews = 3

	linkPreviewTTL        = 7 * 24 * time.Hour
	linkPreviewFailureTTL = 24 * time.Hour
	// unusedPreviewGrace is how long a preview nobody links to any more is kept.
	unusedPreviewGrace = 24 * time.Hour

	linkPreviewWorkers = 2
	// linkPreviewQueueSize bounds the addresses waiting for a worker; the sweep finds what was
	// dropped when the queue was full.
	linkPreviewQueueSize = 256
	// linkPreviewFetchesPerMinute caps how many pages this instance fetches, so that a flood of
	// cards cannot make it a crawler; a job over the limit waits for its turn.
	linkPreviewFetchesPerMinute = 60
	linkPreviewFetchTimeout     = 30 * time.Second
	linkPreviewSweepInterval    = 10 * time.Minute
	// linkPreviewSweepBatch is how many cards or addresses one sweep step handles.
	linkPreviewSweepBatch = 200

	// maxStoredPreviewImage is the limit for the file store; the fetcher already limits images.
	maxStoredPreviewImage = 5 << 20
	// The setting link_preview_image_max_kb is the size above which a picture is not stored. Its
	// default is the largest the store takes, so nothing changes until an admin lowers it.
	defaultLinkPreviewImageMaxKB = maxStoredPreviewImage >> 10
	minLinkPreviewImageMaxKB     = 16

	defaultLinkPreviewCacheMB = 1024
	// minLinkPreviewCacheMB and maxLinkPreviewCacheMB bound the cache size setting.
	minLinkPreviewCacheMB = 1
	maxLinkPreviewCacheMB = 1 << 20
	// evictionBatch is how many cache entries one eviction step deletes.
	evictionBatch = 50
	// previewUseGrace keeps the last-use time from being written on every image request.
	previewUseGrace = time.Hour
)

// defaultLinkPreviewFetchesPerBoardHour caps the addresses first fetched or refreshed for one
// board per hour, so that one board cannot use up the instance limit.
const defaultLinkPreviewFetchesPerBoardHour = 100

// previewJob is an address to fetch for a board. Previews are cached per board: what one board
// fetched is never shown on another.
type previewJob struct {
	BoardID string
	URL     string
}

// jobState is where a job is between the queue and the end of its fetch; a job without a state
// is not known to the queue.
type jobState int

const (
	jobWaiting jobState = iota + 1
	jobRunning
	jobRunningAgain
)

// linkPreviewJobs holds the jobs that wait for a worker, and tracks the running ones with their
// "requested again" mark.
type linkPreviewJobs struct {
	fetcher *linkpreview.Fetcher
	queue   chan previewJob
	// instanceLimit paces all fetches of this instance, boardLimit those of one board.
	instanceLimit, boardLimit *rateLimiter

	mu     sync.Mutex
	states map[previewJob]jobState

	// sweepNow wakes the sweep before its interval is over.
	sweepNow chan struct{}
}

func newLinkPreviewJobs(fetcher *linkpreview.Fetcher, fetchesPerBoardHour int) *linkPreviewJobs {
	return &linkPreviewJobs{
		fetcher:       fetcher,
		queue:         make(chan previewJob, linkPreviewQueueSize),
		instanceLimit: newRateLimiter(linkPreviewFetchesPerMinute, time.Minute),
		boardLimit:    newRateLimiter(fetchesPerBoardHour, time.Hour),
		states:        map[previewJob]jobState{},
		sweepNow:      make(chan struct{}, 1),
	}
}

// fetcherOptions change how the server's fetcher connects. It is empty in every normal build; the
// e2e build tag (link_previews_e2e.go) adds the address of the browser test's page server.
var fetcherOptions []linkpreview.Option

// linkPreview is what a card shows for one address. The picture and the icon are served by
// GET /api/cards/{id}/link-preview-image. The content is that of a public page fetched without
// credentials, once per board.
type linkPreview struct {
	// URL is the normalised address.
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	SiteName    string `json:"site_name"`
	HasImage    bool   `json:"has_image"`
	HasFavicon  bool   `json:"has_favicon"`
	// IsTitle tells that the card's title is just this address.
	IsTitle bool `json:"is_title" db:"-"`
}

const (
	linkPreviewColumns = `p.url, p.title, p.description, p.site_name, p.image_key IS NOT NULL AS has_image,
		p.favicon_key IS NOT NULL AS has_favicon`
	// linkPreviewMatch picks the previews of card c that can be shown: fetched for its own board,
	// not expired, and with something to show (a failed fetch has neither title nor picture).
	linkPreviewMatch = `p.board_id = c.board_id AND p.url = ANY(c.link_urls) AND p.expires_at > now()
		AND ` + boardShowsPreviewsSQL + `
		AND (p.title <> '' OR p.image_key IS NOT NULL)`
	// firstLinkPreviewSQL is a column of queryCards: the first preview of the card as JSON, or NULL.
	firstLinkPreviewSQL = `(SELECT to_json(q) FROM (SELECT ` + linkPreviewColumns + ` FROM link_previews p
		WHERE ` + linkPreviewMatch + ` ORDER BY array_position(c.link_urls, p.url) LIMIT 1) q)`
)

// boardShowsPreviewsSQL is the condition on a card c whose board has previews on. Rows of a board
// that turned them off stay until the sweep deletes them, and are not served meanwhile.
const boardShowsPreviewsSQL = `EXISTS (SELECT 1 FROM boards pb WHERE pb.id = c.board_id AND pb.link_previews_enabled)`

// liveCardSQL is the condition on a card c that is worth fetching previews for: archived cards
// and boards are skipped, and so are boards that turned previews off.
const liveCardSQL = `EXISTS (SELECT 1 FROM boards b WHERE b.id = c.board_id AND NOT b.archived AND b.link_previews_enabled)
	AND NOT c.archived`

// defaultLinkPreviewsEnabled is the value of the setting until one is stored.
const defaultLinkPreviewsEnabled = true

// linkPreviewsEnabled is the server setting; it defaults to on. It has no Server, so it reads
// the setting with the default of its row in scalarSettings by name.
func linkPreviewsEnabled(ctx context.Context, db querier) (bool, error) {
	return getSetting(ctx, db, settingLinkPreviews, defaultLinkPreviewsEnabled)
}

// cardLinkPreviews returns the previews of the card's addresses, in the order of the addresses.
func cardLinkPreviews(ctx context.Context, db querier, cardID, title string) ([]linkPreview, error) {
	enabled, err := linkPreviewsEnabled(ctx, db)
	if err != nil || !enabled {
		return []linkPreview{}, err
	}
	rows, err := db.Query(ctx,
		`SELECT `+linkPreviewColumns+` FROM cards c, link_previews p WHERE c.id = $1 AND `+linkPreviewMatch+`
		 ORDER BY array_position(c.link_urls, p.url)`, cardID)
	if err != nil {
		return nil, err
	}
	previews, err := pgx.CollectRows(rows, pgx.RowToStructByPos[linkPreview])
	if previews == nil {
		previews = []linkPreview{}
	}
	for i := range previews {
		markTitleLink(title, &previews[i])
	}
	return previews, err
}

// cardDismissedLinks returns the addresses the card has no previews for.
func cardDismissedLinks(ctx context.Context, db querier, cardID string) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT url FROM card_preview_dismissals WHERE card_id = $1 ORDER BY url`, cardID)
	if err != nil {
		return nil, err
	}
	dismissed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if dismissed == nil {
		dismissed = []string{}
	}
	return dismissed, err
}

// cardPendingLinks returns the addresses of the card that wait for their preview: the ones the
// queue and the sweep look for, so the card can show a placeholder until the worker is done.
func cardPendingLinks(ctx context.Context, db querier, cardID string) ([]string, error) {
	enabled, err := linkPreviewsEnabled(ctx, db)
	if err != nil || !enabled {
		return []string{}, err
	}
	rows, err := db.Query(ctx,
		`SELECT u.url FROM cards c CROSS JOIN LATERAL unnest(c.link_urls) WITH ORDINALITY AS u(url, position)
		 LEFT JOIN link_previews p ON p.board_id = c.board_id AND p.url = u.url
		 WHERE c.id = $1 AND (p.url IS NULL OR p.expires_at < now()) AND `+liveCardSQL+`
		 ORDER BY u.position`, cardID)
	if err != nil {
		return nil, err
	}
	pending, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if pending == nil {
		pending = []string{}
	}
	return pending, err
}

// markTitleLink sets IsTitle when the card's title is just the address of the preview.
func markTitleLink(title string, preview *linkPreview) {
	titleLinks := extractLinkURLs(title, "", nil)
	preview.IsTitle = len(titleLinks) == 1 && titleLinks[0] == preview.URL
}

var linkPattern = regexp.MustCompile(`https?://[^\s<>"'\x60\[\]()]+`)

// extractLinkURLs finds the addresses a card gets previews for: its title when that is one
// address, then the addresses in its description. Parentheses end an address, so the closing
// bracket of a Markdown link is not taken along (and addresses that contain parentheses are cut).
// Dismissed addresses are skipped before the limit, so the next address takes their place.
func extractLinkURLs(title, description string, dismissed []string) []string {
	urls := []string{}
	for _, address := range linkCandidates(title, description) {
		if slices.Contains(dismissed, address) {
			continue
		}
		if urls = append(urls, address); len(urls) == maxCardPreviews {
			break
		}
	}
	return urls
}

// linkCandidates are the distinct normalised addresses of the title and description, in order,
// before the dismissals and the limit of previews are applied.
func linkCandidates(title, description string) []string {
	candidates := []string{strings.TrimSpace(title)}
	if strings.ContainsAny(candidates[0], " \t\r\n") {
		candidates = nil
	}
	candidates = append(candidates, linkPattern.FindAllString(description, 50)...)
	addresses := []string{}
	for _, candidate := range candidates {
		address, err := linkpreview.Normalize(strings.TrimRight(candidate, ".,;:!?*_"))
		if err == nil && !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

// refreshCardLinks stores the addresses of the card's title and description that are not
// dismissed and forgets the dismissals of addresses that are gone from the text; call it in the
// transaction that changed the text or the dismissals.
func refreshCardLinks(ctx context.Context, tx pgx.Tx, cardID string) error {
	var title, description string
	var dismissed []string
	err := tx.QueryRow(ctx,
		`SELECT title, description, coalesce((SELECT array_agg(url) FROM card_preview_dismissals WHERE card_id = c.id), '{}')
		 FROM cards c WHERE id = $1`, cardID).Scan(&title, &description, &dismissed)
	if err != nil {
		return err
	}
	// A dismissal of an address the text no longer has would only count towards the limit.
	_, err = tx.Exec(ctx, `DELETE FROM card_preview_dismissals WHERE card_id = $1 AND NOT url = ANY($2)`,
		cardID, linkCandidates(title, description))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE cards SET link_urls = $2 WHERE id = $1`, cardID, extractLinkURLs(title, description, dismissed))
	return err
}

// queueCardPreviews queues the card's addresses that have no fresh preview. Call it after the
// change is committed; it never blocks and a failure only delays the previews to the next sweep.
func (s *Server) queueCardPreviews(ctx context.Context, cardID string) {
	s.queueJobs(ctx,
		`SELECT DISTINCT c.board_id, u.url FROM cards c CROSS JOIN LATERAL unnest(c.link_urls) AS u(url)
		 LEFT JOIN link_previews p ON p.board_id = c.board_id AND p.url = u.url
		 WHERE c.id = $1 AND (p.url IS NULL OR p.expires_at < now()) AND `+liveCardSQL, cardID)
}

// queueBoardPreviews queues the addresses of the board's cards that have no fresh preview, up to
// the sweep's batch; the sweep finds the rest. Call it after the board turned previews on.
func (s *Server) queueBoardPreviews(ctx context.Context, boardID string) {
	s.queueJobs(ctx,
		`SELECT DISTINCT c.board_id, u.url FROM cards c CROSS JOIN LATERAL unnest(c.link_urls) AS u(url)
		 LEFT JOIN link_previews p ON p.board_id = c.board_id AND p.url = u.url
		 WHERE c.board_id = $1 AND (p.url IS NULL OR p.expires_at < now()) AND `+liveCardSQL+` LIMIT `+strconv.Itoa(linkPreviewSweepBatch), boardID)
}

// queueJobs queues the (board, address) pairs the query returns.
func (s *Server) queueJobs(ctx context.Context, query string, args ...any) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		log.Error().Err(err).Msg("find link previews to fetch")
		return
	}
	jobs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[previewJob])
	if err != nil {
		log.Error().Err(err).Msg("find link previews to fetch")
		return
	}
	for _, job := range jobs {
		s.previews.enqueue(job)
	}
}

// requestSweep lets the sweep run soon; it never blocks.
func (j *linkPreviewJobs) requestSweep() {
	select {
	case j.sweepNow <- struct{}{}:
	default:
	}
}

// enqueue adds a job unless it waits already or the queue is full. A job whose fetch is running
// is marked to run again, so that two workers never fetch one address at once (they would
// overwrite each other's files) and the request is not lost either.
func (j *linkPreviewJobs) enqueue(job previewJob) {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch j.states[job] {
	case jobRunning:
		j.states[job] = jobRunningAgain
		return
	case jobWaiting, jobRunningAgain:
		return
	}
	select {
	case j.queue <- job:
		j.states[job] = jobWaiting
	default:
	}
}

// start marks the job taken from the queue as running.
func (j *linkPreviewJobs) start(job previewJob) {
	j.mu.Lock()
	j.states[job] = jobRunning
	j.mu.Unlock()
}

// finish ends the run of the job and queues it again if it was requested meanwhile. The mark is
// read and cleared under one lock, so that a request cannot fall between the two.
func (j *linkPreviewJobs) finish(job previewJob) {
	j.mu.Lock()
	defer j.mu.Unlock()
	wasRequestedAgain := j.states[job] == jobRunningAgain
	delete(j.states, job)
	if !wasRequestedAgain {
		return
	}
	select {
	case j.queue <- job:
		j.states[job] = jobWaiting
	default:
		// The sweep finds it again.
	}
}

// waitForInstanceSlot waits until this instance may fetch another page; false when ctx ended.
func (j *linkPreviewJobs) waitForInstanceSlot(ctx context.Context) bool {
	for !j.instanceLimit.allow("fetch", 1) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return true
}

// collectFileKeys returns the file keys of a DELETE of link_previews that returns the image and
// the icon key of each row, without the empty ones.
func collectFileKeys(rows pgx.Rows) ([]string, error) {
	keys, _, err := collectCounted(rows)
	return keys, err
}

func nonEmpty(values []string) []string {
	kept := values[:0]
	for _, value := range values {
		if value != "" {
			kept = append(kept, value)
		}
	}
	return kept
}

func (s *Server) registerLinkPreviewRoutes() {
	s.routePublicRead("GET /api/cards/{id}/link-preview-image", s.linkPreviewImage)
}

// previewImageTypes names the column of each kind of picture and the type it was encoded as.
var previewImageTypes = map[string]struct{ column, contentType string }{
	"image":   {"image_key", "image/jpeg"},
	"favicon": {"favicon_key", "image/png"},
}

// linkPreviewImage serves a picture of a preview to whoever can read the card, and only for the
// addresses the card has now, fetched for its own board. The files are our own re-encoded
// copies; the headers keep them harmless like attachments.
func (s *Server) linkPreviewImage(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleReader)
	if err != nil {
		return err
	}
	s.pause(r.Context())
	kind, ok := previewImageTypes[r.URL.Query().Get("kind")]
	if !ok {
		return badRequest("kind must be image or favicon")
	}
	enabled, err := linkPreviewsEnabled(r.Context(), s.db)
	if err != nil {
		return err
	}
	if !enabled {
		return errNotFound
	}
	var key *string
	err = s.db.QueryRow(r.Context(),
		`UPDATE link_previews p SET last_used_at = CASE WHEN p.last_used_at < $3 THEN now() ELSE p.last_used_at END
		 FROM cards c WHERE c.id = $1 AND c.board_id = p.board_id AND c.board_id = $4 AND c.link_urls @> ARRAY[p.url]
		   AND `+boardShowsPreviewsSQL+` AND p.url = $2 AND p.expires_at > now()
		 RETURNING p.`+kind.column, cardID, r.URL.Query().Get("url"), time.Now().Add(-previewUseGrace), boardID).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && key == nil) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	file, err := s.store.Open(r.Context(), *key)
	if errors.Is(err, storage.ErrNotFound) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	defer file.Close()

	header := w.Header()
	header.Set("Content-Type", kind.contentType)
	header.Set("Content-Disposition", "inline")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "sandbox")
	header.Set("ETag", `"`+*key+`"`)
	header.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", file.ModTime(), file)
	return nil
}

// hostOf is what the logs say about a link: its address can carry a signed query or a secret
// path, and the host is enough to tell which site misbehaves.
func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
