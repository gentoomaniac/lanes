package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
)

// subscriber is one open event stream (GET /api/me/events).
type subscriber struct {
	// userID is whom the stream belongs to and whom the stream caps count against.
	userID string
	// tokenID is the API token the stream was opened with, empty for a session.
	tokenID string
	// sessionID is sessions.id of the cookie session the stream was opened with, empty for a token.
	sessionID string
	// boardID is the one board whose events the stream carries, empty for none.
	boardID string
	// events carries event, chatEvent and notificationEvent values.
	events chan any
	// readableChannels is the set of chat channels the stream's user could read when the stream
	// last looked, which lets the hub leave the events of other channels (typing) out of the queue.
	readableChannels map[string]bool
	readableMu       sync.Mutex
	// overview is the state of the stream's overview topic, nil for a stream without one. The hub
	// reads and writes it under h.mu.
	overview *overviewState
	// done is closed when the hub drops the stream: it fell behind, its user was revoked or the
	// connection to Postgres was lost. Events still queued must not be sent after that.
	done chan struct{}
}

func (sub *subscriber) isDropped() bool {
	select {
	case <-sub.done:
		return true
	default:
		return false
	}
}

// userEvent is the payload on userNotifyChannel.
type userEvent struct {
	Type    eventType `json:"type"`
	UserID  string    `json:"user_id"`
	TokenID string    `json:"token_id,omitempty"`
	// SessionID is the session that ended (eventSessionEnded); KeepSessionID the one that stays
	// when all others end (eventOtherSessionsEnded).
	SessionID     string `json:"session_id,omitempty"`
	KeepSessionID string `json:"keep_session_id,omitempty"`
}

// subscriberSets groups streams by a key, such as a board id.
type subscriberSets map[string]map[*subscriber]struct{}

func (sets subscriberSets) add(key string, sub *subscriber) {
	if sets[key] == nil {
		sets[key] = make(map[*subscriber]struct{})
	}
	sets[key][sub] = struct{}{}
}

func (sets subscriberSets) remove(key string, sub *subscriber) {
	delete(sets[key], sub)
	if len(sets[key]) == 0 {
		delete(sets, key)
	}
}

var (
	errTooManyStreams       = newError(http.StatusTooManyRequests, "too many open live streams")
	errTooManyTokenStreams  = newError(http.StatusTooManyRequests, "too many open live streams for tokens")
	errServerStreamsAtLimit = newError(http.StatusServiceUnavailable, "too many live streams, try again later")
)

// hub fans the events that arrive from Postgres out to the streams they are for.
type hub struct {
	mu sync.Mutex
	// byOwner holds every stream; it finds a user's streams for chat events and revocation.
	byOwner subscriberSets
	// byBoard holds the streams that follow a board.
	byBoard subscriberSets
	// byKnown holds the overview streams by each board they know, so that a board's event finds
	// them without looking at the others.
	byKnown subscriberSets
	// overviewCount is how many overview streams each user has here; a server without any ignores
	// the hints. hints are the ones received since resolveHints last ran, by what they say (the
	// same hint twice is one); past maxPendingHints they are dropped and areHintsLost says that
	// every overview stream has to be told.
	overviewCount map[string]int
	hints         map[hintKey]event
	areHintsLost  bool
	count         int

	// listening is closed once LISTEN is active for the first time, so that a stream is only
	// reported as open when it can receive events.
	listening     chan struct{}
	listeningOnce sync.Once

	// onNotification, when set before listen starts, gets every notification event the streams
	// get: the senders that deliver outside the app (push) hang here instead of listening again.
	// It must not block.
	onNotification func(notificationEvent)
}

func newHub() *hub {
	return &hub{byOwner: make(subscriberSets), byBoard: make(subscriberSets), byKnown: make(subscriberSets), overviewCount: make(map[string]int), listening: make(chan struct{})}
}

// subscribe registers a stream for the user (opened with the token or the session, whichever there is), the board (empty
// for none) and the overview topic (overviewNone for none), unless that is over one of the caps.
func (h *hub) subscribe(userID, tokenID, sessionID, boardID string, topic overviewTopic) (*subscriber, error) {
	sub := &subscriber{
		userID: userID, tokenID: tokenID, sessionID: sessionID, boardID: boardID,
		events: make(chan any, subscriberBuffer), done: make(chan struct{}),
	}
	if topic != overviewNone {
		sub.overview = &overviewState{topic: topic}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.count >= maxStreams:
		return nil, errServerStreamsAtLimit
	case len(h.byOwner[userID]) >= maxStreamsPerUser:
		return nil, errTooManyStreams
	case tokenID != "" && h.tokenStreamsOf(userID) >= maxTokenStreamsPerUser:
		return nil, errTooManyTokenStreams
	}
	h.count++
	h.byOwner.add(userID, sub)
	if sub.overview != nil {
		h.overviewCount[userID]++
	}
	if boardID != "" {
		h.byBoard.add(boardID, sub)
	}
	return sub, nil
}

// tokenStreamsOf counts the streams of the user that were opened with a token. Callers hold h.mu.
func (h *hub) tokenStreamsOf(userID string) int {
	n := 0
	for sub := range h.byOwner[userID] {
		if sub.tokenID != "" {
			n++
		}
	}
	return n
}

// openStreams is the number of open streams, for the metrics.
func (h *hub) openStreams() float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return float64(h.count)
}

func (h *hub) unsubscribe(sub *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.remove(sub)
}

// remove drops the subscriber if it is still registered. Callers hold h.mu.
func (h *hub) remove(sub *subscriber) {
	if _, ok := h.byOwner[sub.userID][sub]; !ok {
		return
	}
	h.count--
	h.byOwner.remove(sub.userID, sub)
	if sub.boardID != "" {
		h.byBoard.remove(sub.boardID, sub)
	}
	h.unindexKnown(sub)
	if sub.overview != nil {
		if h.overviewCount[sub.userID]--; h.overviewCount[sub.userID] == 0 {
			delete(h.overviewCount, sub.userID)
		}
	}
	close(sub.done)
}

// setReadableChannels tells the hub which channels the stream's user can read.
func (s *subscriber) setReadableChannels(channels map[string]bool) {
	s.readableMu.Lock()
	defer s.readableMu.Unlock()
	s.readableChannels = maps.Clone(channels)
}

func (s *subscriber) canRead(channelID string) bool {
	s.readableMu.Lock()
	defer s.readableMu.Unlock()
	return s.readableChannels[channelID]
}

// sendTyping queues a typing event for a stream of a reader of the channel. It is only a hint,
// so it never costs a stream its connection: it is dropped when the queue is half full, which
// leaves the rest of the buffer to the events that matter. Callers hold h.mu.
func (h *hub) sendTyping(sub *subscriber, e chatEvent) {
	if !sub.canRead(e.ChannelID) || len(sub.events) >= subscriberBuffer/2 {
		return
	}
	select {
	case sub.events <- e:
	default:
	}
}

// send never blocks: a subscriber whose buffer is full is dropped instead of slowing the others
// down. Callers hold h.mu.
func (h *hub) send(sub *subscriber, e any) {
	select {
	case sub.events <- e:
	default:
		h.remove(sub)
	}
}

func (h *hub) publish(e event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.Audience != nil {
		// A hint: kept for resolveHints, unless no stream here could be one of its audience.
		if len(h.overviewCount) > 0 {
			h.addHint(e)
		}
		return
	}
	for sub := range h.byBoard[e.BoardID] {
		h.send(sub, e)
	}
	// The overview streams that know the board; the others never hear of it.
	for sub := range h.byKnown[e.BoardID] {
		sub.overview.mark(e)
	}
}

// revokeUser ends every stream of the user.
func (h *hub) revokeUser(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.byOwner[userID] {
		h.remove(sub)
	}
}

// revokeToken ends the streams of the user that were opened with the token.
func (h *hub) revokeToken(userID, tokenID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.byOwner[userID] {
		if sub.tokenID == tokenID {
			h.remove(sub)
		}
	}
}

// revokeSession ends the streams of the user that were opened with the session.
func (h *hub) revokeSession(userID, sessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.byOwner[userID] {
		if sub.sessionID == sessionID {
			h.remove(sub)
		}
	}
}

// revokeOtherSessions ends the streams of the user's sessions but the one that stays. A stream
// opened with a token has no session and stays too.
func (h *hub) revokeOtherSessions(userID, keepSessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.byOwner[userID] {
		if sub.sessionID != "" && sub.sessionID != keepSessionID {
			h.remove(sub)
		}
	}
}

// dropAll ends every stream, so that clients reconnect and refetch what they may have missed.
func (h *hub) dropAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.byOwner {
		for sub := range subs {
			h.remove(sub)
		}
	}
}

// listen feeds the hub from Postgres until ctx is done. It holds one connection for LISTEN and
// reconnects with backoff when that connection breaks.
func (h *hub) listen(ctx context.Context, pool *pgxpool.Pool) {
	backoff := minListenBackoff
	for ctx.Err() == nil {
		connected, err := h.listenOnce(ctx, pool)
		if connected {
			backoff = minListenBackoff
		}
		h.dropAll()
		if ctx.Err() != nil {
			return
		}
		log.Error().Err(err).Dur("retry_in", backoff).Msg("listen for board events")
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxListenBackoff)
	}
}

// listenOnce returns when the connection breaks; connected tells whether LISTEN had started.
func (h *hub) listenOnce(ctx context.Context, pool *pgxpool.Pool) (connected bool, err error) {
	poolConn, err := pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	// The connection stays in LISTEN mode, so it must not go back into the pool.
	conn := poolConn.Hijack()
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		conn.Close(closeCtx) //nolint:errcheck // the connection is gone either way
	}()
	for _, channel := range []string{notifyChannel, chatNotifyChannel, userNotifyChannel, notificationChannel} {
		if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
			return false, err
		}
	}
	// Streams opened while LISTEN was down were told they are connected but got nothing;
	// end them so their clients reconnect and refetch.
	h.dropAll()
	h.listeningOnce.Do(func() { close(h.listening) })
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, err
		}
		if n.Channel == userNotifyChannel {
			var e userEvent
			if err := json.Unmarshal([]byte(n.Payload), &e); err != nil {
				log.Error().Err(err).Msg("decode user event")
				continue
			}
			switch e.Type {
			case eventTokenRevoked:
				h.revokeToken(e.UserID, e.TokenID)
			case eventSessionEnded:
				h.revokeSession(e.UserID, e.SessionID)
			case eventOtherSessionsEnded:
				h.revokeOtherSessions(e.UserID, e.KeepSessionID)
			default:
				h.revokeUser(e.UserID)
			}
			continue
		}
		if n.Channel == notificationChannel {
			var e notificationEvent
			if err := json.Unmarshal([]byte(n.Payload), &e); err != nil {
				log.Error().Err(err).Msg("decode notification event")
				continue
			}
			h.publishNotification(e)
			if h.onNotification != nil {
				h.onNotification(e)
			}
			continue
		}
		if n.Channel == chatNotifyChannel {
			var e chatEvent
			if err := json.Unmarshal([]byte(n.Payload), &e); err != nil {
				log.Error().Err(err).Msg("decode chat event")
				continue
			}
			h.publishChat(e)
			continue
		}
		var e event
		if err := json.Unmarshal([]byte(n.Payload), &e); err != nil {
			log.Error().Err(err).Msg("decode board event")
			continue
		}
		h.publish(e)
	}
}
