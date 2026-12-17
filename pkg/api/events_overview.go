package api

import (
	"context"
	"maps"
	"net/http"
	"slices"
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
	// isDirty says that an event of a known board arrived that the topic shows, isStale that
	// known has to be loaded again: a hint came, or an event that can take a board away.
	isDirty, isStale bool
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
	case e.Type == eventTeamChanged:
		o.isDirty, o.isStale = true, true
	case o.topic.reactsTo(e.Type):
		o.isDirty = true
		o.isStale = o.isStale || changesAccess(e.Type)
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
	o.isSuspended, o.isDirty, o.isStale = true, false, false
	h.unindexKnown(sub)
	o.known = nil
}

// takeOverviewFlags returns the flags of the stream and clears them.
func (h *hub) takeOverviewFlags(sub *subscriber) (isDirty, isStale bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	o := sub.overview
	isDirty, isStale = o.isDirty, o.isStale
	o.isDirty, o.isStale = false, false
	return isDirty, isStale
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

// loadOverviewBoards lists the boards the user sees in the topic's lists: the member boards (the
// home page's own condition, isMemberOfBoard) and, for the boards page, the readable boards the
// user visited, without the row's limit so that a board that leaves the top of the row does not
// flap in and out.
func (s *Server) loadOverviewBoards(ctx context.Context, topic overviewTopic, userID string) (map[string]bool, error) {
	if s.testOverviewQueried != nil {
		s.testOverviewQueried(userID)
	}
	query := `SELECT b.id::text FROM boards b WHERE ` + isMemberOfBoard
	if topic == overviewBoards {
		query += ` UNION SELECT v.board_id::text FROM board_visits v
		           WHERE v.user_id = $1::uuid AND ` + boardRoleAtLeastSQL("v.board_id", "$1::uuid", roleReader)
	}
	rows, err := s.db.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	boards := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		boards[id] = true
	}
	return boards, rows.Err()
}

// overviewFrame is the whole payload of an overview frame: no id, no title, no event type.
// IsSuspended says that the stream does not follow the user's boards (too many), so that the page
// reloads on its own timer.
type overviewFrame struct {
	Topic       overviewTopic `json:"topic"`
	IsSuspended bool          `json:"suspended,omitempty"`
}

// flushOverview runs one tick of an overview stream and reports whether the stream goes on. A
// frame for the events of known boards is written first, before any query; then, if a hint or an
// event that can take a board away came, what the user knows is loaded again, at most once per
// tick, and a changed set makes a frame unless one was just written.
func (s *Server) flushOverview(ctx context.Context, sub *subscriber, writeFrame func(overviewFrame) bool) (bool, error) {
	o := sub.overview
	isDirty, isStale := s.hub.takeOverviewFlags(sub)
	if isDirty && !writeFrame(overviewFrame{Topic: o.topic}) {
		return false, nil
	}
	if !isStale {
		return true, nil
	}
	s.metrics.overviewReloads.WithLabelValues(string(o.topic)).Inc()
	known, err := s.loadOverviewBoards(ctx, o.topic, sub.userID)
	if err != nil {
		return false, err
	}
	if len(known) > s.maxOverviewKnown {
		s.hub.suspendOverview(sub)
		return writeFrame(overviewFrame{Topic: o.topic, IsSuspended: true}), nil
	}
	if s.hub.setOverviewKnown(sub, known) && !isDirty {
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

// resolveHints turns the hints received since the last call into marks on the overview streams of
// the users they are for, with at most one query for all teams and one for all board visitors, and
// none when no overview stream on this server belongs to anybody the hints could name. A hint
// that cannot be resolved marks every overview stream here: they load again, which is slower
// but never wrong. onQuery is called for each query.
func (h *hub) resolveHints(ctx context.Context, pool *pgxpool.Pool, onQuery func()) {
	h.mu.Lock()
	hints := h.hints
	h.hints = nil
	owners := slices.Collect(maps.Keys(h.overviewCount))
	h.mu.Unlock()
	if len(hints) == 0 || len(owners) == 0 {
		return
	}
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

	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		log.Error().Err(err).Msg("resolve overview hints")
		for _, subs := range h.byOwner {
			for sub := range subs {
				if sub.overview != nil {
					sub.overview.mark(event{Type: eventTeamChanged})
				}
			}
		}
		return
	}
	for _, hint := range hints {
		users := slices.Concat(hint.Audience.UserIDs, usersOfTeam[hint.Audience.TeamID], usersOfBoard[hint.Audience.VisitedBoardID])
		for _, user := range users {
			for sub := range h.byOwner[user] {
				if sub.overview != nil {
					sub.overview.mark(hint)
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
