package api

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
)

// An overview stream tells a page that lists boards (the home page, the team boards page) or
// cards (the cards page) to refetch, with a frame that carries nothing but its topic. Which
// boards the user is a member of, and so what the page shows, is decided by the lists' own
// queries; the stream only has to know that something the user knows changed, or that the user
// gained a board. It hears of the events of the boards it knows and of hints addressed to its
// user, never of anything else. See "Live board overview and cards page" in docs/design.md.

// overviewTopic is what an overview stream follows.
type overviewTopic string

const (
	overviewNone   overviewTopic = ""
	overviewBoards overviewTopic = "boards"
	overviewCards  overviewTopic = "cards"
)

const (
	// overviewWindow is the fixed period of the flush of every overview stream: the first flush
	// is one window after the stream opened, the next one window after that.
	overviewWindow = time.Second
	// overviewHintWindow is how often a server resolves the hints it received, all of them at once.
	overviewHintWindow = 200 * time.Millisecond
	// defaultMaxOverviewKnown is how many boards a stream follows at most, which bounds its memory.
	defaultMaxOverviewKnown = 10000
)

func parseOverviewTopic(value string) (overviewTopic, error) {
	switch topic := overviewTopic(value); topic {
	case overviewNone, overviewBoards, overviewCards:
		return topic, nil
	}
	return overviewNone, newError(http.StatusBadRequest, "overview must be boards or cards")
}

// reactsTo tells whether an event of the type can change what the topic's page shows. A card
// that moves on a board the user only reads (a recently viewed instance board) changes nothing
// on the boards page.
func (t overviewTopic) reactsTo(typ eventType) bool {
	switch typ {
	case eventBoardUpdated, eventBoardDeleted, eventMembersChanged:
		return true
	case eventListCreated, eventListUpdated, eventListMoved, eventListDeleted,
		eventCardCreated, eventCardUpdated, eventCardMoved, eventCardDeleted, eventCardLinks, eventCardDetail:
		return t == overviewCards
	}
	return false
}

// changesAccess tells whether an event of the type can take a board away from the user, so that
// what the stream knows has to be loaded again.
func changesAccess(typ eventType) bool {
	return typ == eventBoardUpdated || typ == eventBoardDeleted || typ == eventMembersChanged
}

// overviewState is the part of a stream that the hub writes into, under h.mu.
type overviewState struct {
	topic overviewTopic
	// known is the boards the user sees in the topic's lists, as of the last load. The hub indexes
	// the stream by them (hub.byKnown). The stream's goroutine is its only writer.
	known map[string]bool
	// dirtyBoards are the known boards with an event that the topic shows since the last tick (so
	// at most as many as the cap); isPageDirty says that something that is no board's event
	// changed the page. A board that the next load of known does not have any more is no cause
	// any more: a card event of a board just revoked makes no frame.
	dirtyBoards map[string]struct{}
	isPageDirty bool
	// isStale says that known has to be loaded again: a hint came, or an event that can take a
	// board away.
	isStale bool
	// deferredSince is when a load of known first had to wait for a slot, zero when none waits.
	// Only the stream's goroutine uses it.
	deferredSince time.Time
	// isSuspended is set when the user knows more boards than the cap: nothing is followed then.
	isSuspended bool
}

// mark notes an event for the stream. It only sets flags, so it never runs SQL and never blocks.
// Callers hold h.mu.
func (o *overviewState) mark(e event) {
	switch {
	case o.isSuspended:
	case e.Type == eventOverviewChanged:
		o.isStale = true
	case e.Type == eventOverviewVisited:
		// The row of recent boards is on the boards page only.
		o.isStale = true
		o.isPageDirty = o.isPageDirty || o.topic == overviewBoards
	case e.Type == eventTeamChanged:
		o.isPageDirty, o.isStale = true, true
	case o.topic.reactsTo(e.Type):
		if o.dirtyBoards == nil {
			o.dirtyBoards = make(map[string]struct{})
		}
		o.dirtyBoards[e.BoardID] = struct{}{}
		o.isStale = o.isStale || changesAccess(e.Type)
	}
}

// markAllOverviews tells every overview stream here to load what it knows again, which is what a
// hint that could not be resolved falls back to. A stream writes a frame only if its own set of
// boards changed, so what happened to other people's boards still makes no frame for anybody.
func (h *hub) markAllOverviews() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.byOwner {
		for sub := range subs {
			if o := sub.overview; o != nil && !o.isSuspended {
				o.isStale = true
			}
		}
	}
}

// markOverviewStale asks for another load at the next tick, for a stream that had to wait its turn.
func (h *hub) markOverviewStale(sub *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !sub.overview.isSuspended {
		sub.overview.isStale = true
	}
}

// setOverviewKnown replaces the boards the stream knows and moves it in the index. It reports
// whether the set changed.
func (h *hub) setOverviewKnown(sub *subscriber, known map[string]bool) (isChanged bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if sub.isDropped() { // remove has run: indexing now would leave the stream in byKnown for good
		return false
	}
	o := sub.overview
	for id := range o.known {
		if !known[id] {
			h.byKnown.remove(id, sub)
		}
	}
	for id := range known {
		if !o.known[id] {
			h.byKnown.add(id, sub)
		}
	}
	isChanged = !maps.Equal(o.known, known)
	o.known = known
	for id := range o.dirtyBoards {
		if !known[id] {
			delete(o.dirtyBoards, id)
		}
	}
	return isChanged
}

// suspendOverview stops following: the stream is taken out of the index and ignores events.
func (h *hub) suspendOverview(sub *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if sub.isDropped() {
		return
	}
	o := sub.overview
	o.isSuspended, o.isPageDirty, o.isStale = true, false, false
	clear(o.dirtyBoards)
	h.unindexKnown(sub)
	o.known = nil
}

// takeOverviewFlags returns the flags of the stream and clears them. While the stream is stale,
// what it knows is not trustworthy: the board it had an event of may be one it just lost. So then
// the events of boards are not a reason for a frame yet, and stay (hasBoardCauses) until the next
// load prunes the ones that are gone; only a change that is no board's event (isPageDirty) is.
func (h *hub) takeOverviewFlags(sub *subscriber) (isDirty, isStale bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	o := sub.overview
	isStale = o.isStale
	isDirty = o.isPageDirty || (!isStale && len(o.dirtyBoards) > 0)
	o.isPageDirty, o.isStale = false, false
	if !isStale {
		clear(o.dirtyBoards)
	}
	return isDirty, isStale
}

// takeBoardCauses says whether known boards still have events that no frame has covered, and
// forgets them: it is called after a load, which dropped the ones of boards that are gone.
func (h *hub) takeBoardCauses(sub *subscriber) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	o := sub.overview
	hasCauses := len(o.dirtyBoards) > 0
	clear(o.dirtyBoards)
	return hasCauses
}

// unindexKnown takes the stream out of the index of the boards it knows. Callers hold h.mu.
func (h *hub) unindexKnown(sub *subscriber) {
	if sub.overview == nil {
		return
	}
	for id := range sub.overview.known {
		h.byKnown.remove(id, sub)
	}
}

const (
	// overviewLoadTimeout bounds one load of what a stream knows.
	overviewLoadTimeout = 5 * time.Second
	// overviewDeferralLimit is how long a stream may wait for a slot to load again, and
	// overviewAdmissionLimit how long a stream that opens may wait for its first one.
	overviewDeferralLimit  = 10 * time.Second
	overviewAdmissionLimit = 10 * time.Second
	// maxConcurrentOverviewLoads is how many such loads run at once on a server.
	maxConcurrentOverviewLoads = 4
)

// overviewLoadSQL is the statement that loads what a stream knows, for the user $1 and the limit
// $2 (the cap and one more). Its candidates come from the indexed paths only: boards of the user
// (not the inbox), their explicit memberships, the member teams of boards, the boards of the
// user's teams and, for the boards page, the boards the user visited. Each path is cut at the
// limit as it is read, before anything is deduplicated, so that no sort or hash ever sees more
// than the limit of rows of a path. board_access_level, which stays the authority, is applied to
// the candidates only and not to every board of the instance.
//
// It answers the ids that pass, and one more row with a NULL id when some path hit its limit: its
// rows may not be all of the user's boards, so the set cannot be shown to be complete and the
// caller treats the user as over the cap.
func overviewLoadSQL(topic overviewTopic) string {
	paths := []string{
		`SELECT id, false AS is_visit FROM owned`,
		`SELECT id, false FROM member`,
		`SELECT id, false FROM via_team`,
		`SELECT id, false FROM team_owned`,
	}
	ctes := `owned AS (SELECT id FROM boards WHERE owner_user_id = $1::uuid AND kind = 'board' LIMIT $2),
	  member AS (SELECT board_id AS id FROM board_members WHERE user_id = $1::uuid LIMIT $2),
	  via_team AS (SELECT bt.board_id AS id FROM team_members tm JOIN board_member_teams bt ON bt.team_id = tm.team_id
	               WHERE tm.user_id = $1::uuid LIMIT $2),
	  team_owned AS (SELECT b.id FROM team_members tm JOIN boards b ON b.owner_team_id = tm.team_id
	                 WHERE tm.user_id = $1::uuid LIMIT $2)`
	isFull := `(SELECT count(*) FROM owned) >= $2 OR (SELECT count(*) FROM member) >= $2
	    OR (SELECT count(*) FROM via_team) >= $2 OR (SELECT count(*) FROM team_owned) >= $2`
	if topic == overviewBoards {
		ctes += `,
	  visited AS (SELECT board_id AS id FROM board_visits WHERE user_id = $1::uuid LIMIT $2)`
		paths = append(paths, `SELECT id, true FROM visited`)
		isFull += ` OR (SELECT count(*) FROM visited) >= $2`
	}
	return `WITH ` + ctes + `
	  SELECT id::text FROM (
	    SELECT DISTINCT c.id FROM (` + strings.Join(paths, ` UNION ALL `) + `) AS c
	    WHERE board_access_level(c.id, $1::uuid) >= CASE WHEN c.is_visit THEN ` + strconv.Itoa(int(roleReader)) + ` ELSE ` + strconv.Itoa(int(roleViewer)) + ` END
	    LIMIT $2) AS passing
	  UNION ALL SELECT NULL WHERE ` + isFull
}

// loadOverviewBoards lists the boards the user sees in the topic's lists: the member boards (the
// home page's own condition, isMemberOfBoard) and, for the boards page, the readable boards the
// user visited, without the row's limit so that a board that leaves the top of the row does not
// flap in and out.
//
// It reads at most one more than the cap from each path and says whether the user is over the cap,
// so that a user with millions of boards costs neither the query nor the map more than the cap
// does. A path that hit its limit counts as over the cap even if, once the rows that two paths
// share are counted once, the set would fit: nobody is known to be near the cap, and it keeps the
// work bounded by the limit without a sort of the whole membership. The load has a deadline.
func (s *Server) loadOverviewBoards(ctx context.Context, topic overviewTopic, userID string) (boards map[string]bool, isOverCap bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, overviewLoadTimeout)
	defer cancel()
	rows, err := s.db.Query(ctx, overviewLoadSQL(topic), userID, s.maxOverviewKnown+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	boards = make(map[string]bool)
	for rows.Next() {
		var id *string
		if err := rows.Scan(&id); err != nil {
			return nil, false, err
		}
		if id == nil {
			isOverCap = true
		} else {
			boards[*id] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if s.testOverviewQueried != nil {
		s.testOverviewQueried(userID)
	}
	return boards, isOverCap || len(boards) > s.maxOverviewKnown, nil
}

// errOverviewBusy is what a stream gets that waited too long for its first load.
var errOverviewBusy = newError(http.StatusServiceUnavailable, "too many streams are loading, try again later")

// waitForOverviewLoad takes one of the server's slots for a load, waiting for it (a stream that
// opens has nothing to show before) until the request ends, the hub drops the stream, the server
// stops or overviewAdmissionLimit is over. It returns nil, nil for a stream that is gone. The
// returned function gives the slot back.
//
// The limit is real time, like the other limits of the stream: a test with a fake clock (Options.Now)
// would still wait it out, so it is not tested on its own. The wait ends through the same select
// as the cases that are (a dropped stream, a stopped server).
func (s *Server) waitForOverviewLoad(ctx context.Context, sub *subscriber) (release func(), err error) {
	timer := time.NewTimer(overviewAdmissionLimit)
	defer timer.Stop()
	select {
	case s.overviewLoads <- struct{}{}:
		if ctx.Err() != nil || sub.isDropped() || s.ctx.Err() != nil { // gone while it got the slot
			<-s.overviewLoads
			return nil, nil
		}
		return func() { <-s.overviewLoads }, nil
	case <-ctx.Done():
		return nil, nil
	case <-sub.done:
		return nil, nil
	case <-s.ctx.Done():
		return nil, nil
	case <-timer.C:
		return nil, errOverviewBusy
	}
}

// tryOverviewLoad takes a slot if one is free; a stream that finds none loads at its next tick.
func (s *Server) tryOverviewLoad() (release func(), ok bool) {
	select {
	case s.overviewLoads <- struct{}{}:
		return func() { <-s.overviewLoads }, true
	default:
		return nil, false
	}
}

// overviewFrame is the whole payload of an overview frame: no id, no title, no event type.
// IsSuspended says that the stream does not follow the user's boards (too many), so that the page
// reloads on its own timer.
type overviewFrame struct {
	Topic       overviewTopic `json:"topic"`
	IsSuspended bool          `json:"suspended,omitempty"`
}

// flushOverview runs one tick of an overview stream and reports whether the stream goes on. A
// frame for the events of known boards (or for a change that is no board's) is written first,
// before any query; then, if a hint or an event that can take a board away came, what the user
// knows is loaded again, at most once per tick: the events of boards that wait for that load get
// their frame after it, if the board is still known, and a changed set makes a frame too unless
// one was just written. A load that finds no slot waits for the next tick, for at most
// overviewDeferralLimit; then the stream ends and the client resyncs.
func (s *Server) flushOverview(ctx context.Context, sub *subscriber, writeFrame func(overviewFrame) bool) (bool, error) {
	o := sub.overview
	isDirty, isStale := s.hub.takeOverviewFlags(sub)
	if isDirty && !writeFrame(overviewFrame{Topic: o.topic}) {
		return false, nil
	}
	if !isStale {
		return true, nil
	}
	release, ok := s.tryOverviewLoad()
	if !ok {
		s.hub.markOverviewStale(sub)
		if o.deferredSince.IsZero() {
			o.deferredSince = s.now()
		}
		return s.now().Sub(o.deferredSince) < overviewDeferralLimit, nil
	}
	o.deferredSince = time.Time{}
	s.metrics.overviewReloads.WithLabelValues(string(o.topic)).Inc()
	known, isOverCap, err := s.loadOverviewBoards(ctx, o.topic, sub.userID)
	release()
	if err != nil {
		return false, err
	}
	if isOverCap {
		s.hub.suspendOverview(sub)
		return writeFrame(overviewFrame{Topic: o.topic, IsSuspended: true}), nil
	}
	isChanged := s.hub.setOverviewKnown(sub, known)
	if hasCauses := s.hub.takeBoardCauses(sub); (isChanged || hasCauses) && !isDirty {
		return writeFrame(overviewFrame{Topic: o.topic}), nil
	}
	return true, nil
}

// overviewTicks returns the channel that fires the flushes of an overview stream and the
// function that stops it. A stream without a topic gets a channel that never fires.
func (s *Server) overviewTicks(topic overviewTopic) (<-chan time.Time, func()) {
	switch {
	case topic == overviewNone:
		return nil, func() {}
	case s.testOverviewTicks != nil:
		return s.testOverviewTicks(), func() {}
	}
	ticker := time.NewTicker(overviewWindow)
	return ticker.C, ticker.Stop
}

const (
	// maxPendingHints is how many different hints a server keeps between two resolves.
	maxPendingHints = 1000
	// overviewResolveTimeout bounds the queries of one resolve.
	overviewResolveTimeout = 5 * time.Second
)

// hintKey is what a hint says, so that the same hint twice is one.
type hintKey struct {
	typ                  eventType
	users, team, visited string
}

// addHint keeps the hint for the next resolveHints, without the users who have no overview stream
// here (nothing is to be marked for them, and they must not fill the cap). Callers hold h.mu.
func (h *hub) addHint(e event) {
	if h.areHintsLost {
		return
	}
	who := *e.Audience
	who.UserIDs = slices.DeleteFunc(slices.Clone(who.UserIDs), func(user string) bool { return h.overviewCount[user] == 0 })
	if len(who.UserIDs) == 0 && who.TeamID == "" && who.VisitedBoardID == "" {
		return
	}
	e.Audience = &who
	key := hintKey{e.Type, strings.Join(who.UserIDs, ","), who.TeamID, who.VisitedBoardID}
	if _, ok := h.hints[key]; ok {
		return
	}
	if len(h.hints) >= maxPendingHints {
		h.hints, h.areHintsLost = nil, true
		return
	}
	if h.hints == nil {
		h.hints = make(map[hintKey]event)
	}
	h.hints[key] = e
}

// resolveHints turns the hints received since the last call into marks on the overview streams of
// the users they are for, with at most one query for all teams and one for all board visitors, and
// none when no overview stream on this server belongs to anybody the hints could name. The queries
// run without the hub's lock and under a deadline; the marks are applied under one lock. A hint
// that cannot be resolved (too many, a failed or late query) marks every overview stream here.
// onQuery is called for each query.
func (h *hub) resolveHints(ctx context.Context, pool *pgxpool.Pool, onQuery func()) {
	h.mu.Lock()
	hints, areLost := h.hints, h.areHintsLost
	h.hints, h.areHintsLost = nil, false
	owners := slices.Collect(maps.Keys(h.overviewCount))
	h.mu.Unlock()
	if (len(hints) == 0 && !areLost) || len(owners) == 0 {
		return
	}
	if areLost {
		h.markAllOverviews()
		return
	}
	ctx, cancel := context.WithTimeout(ctx, overviewResolveTimeout)
	defer cancel()
	var teams, boards []string
	for _, hint := range hints {
		if hint.Audience.TeamID != "" {
			teams = append(teams, hint.Audience.TeamID)
		}
		if hint.Audience.VisitedBoardID != "" {
			boards = append(boards, hint.Audience.VisitedBoardID)
		}
	}
	usersOfTeam, err := h.ownersOf(ctx, pool, onQuery, teams, owners,
		`SELECT team_id::text, user_id::text FROM team_members WHERE team_id = ANY($1::uuid[]) AND user_id = ANY($2::uuid[])`)
	var usersOfBoard map[string][]string
	if err == nil {
		usersOfBoard, err = h.ownersOf(ctx, pool, onQuery, boards, owners,
			`SELECT board_id::text, user_id::text FROM board_visits WHERE board_id = ANY($1::uuid[]) AND user_id = ANY($2::uuid[])`)
	}
	if err != nil {
		log.Error().Err(err).Msg("resolve overview hints")
		h.markAllOverviews()
		return
	}
	type marked struct {
		hint  event
		users []string
	}
	resolved := make([]marked, 0, len(hints))
	for _, hint := range hints {
		who := hint.Audience
		resolved = append(resolved, marked{hint, slices.Concat(who.UserIDs, usersOfTeam[who.TeamID], usersOfBoard[who.VisitedBoardID])})
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range resolved {
		for _, user := range r.users {
			for sub := range h.byOwner[user] {
				if sub.overview != nil {
					sub.overview.mark(r.hint)
				}
			}
		}
	}
}

// ownersOf asks which of the owners belong to each of the ids (teams or boards) by the query,
// which answers rows of (id, user), or nothing when there are no ids.
func (h *hub) ownersOf(ctx context.Context, pool *pgxpool.Pool, onQuery func(), ids, owners []string, query string) (map[string][]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if onQuery != nil {
		onQuery()
	}
	rows, err := pool.Query(ctx, query, ids, owners)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := make(map[string][]string)
	for rows.Next() {
		var id, user string
		if err := rows.Scan(&id, &user); err != nil {
			return nil, err
		}
		users[id] = append(users[id], user)
	}
	return users, rows.Err()
}

// resolveOverviewHints runs resolveHints every overviewHintWindow until the server stops.
func (s *Server) resolveOverviewHints(ctx context.Context) {
	ticks := s.testOverviewHintTicks
	if ticks == nil {
		ticker := time.NewTicker(overviewHintWindow)
		defer ticker.Stop()
		ticks = func() <-chan time.Time { return ticker.C }
	}
	tick := ticks()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			s.hub.resolveHints(ctx, s.db, s.testOverviewResolved)
		}
	}
}
