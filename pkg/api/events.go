package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
)

const (
	notifyChannel     = "board_events"
	chatNotifyChannel = "chat_events"
	// userNotifyChannel carries userEvents: a user whose sessions were ended must lose their
	// open streams too, on every server process.
	userNotifyChannel = "user_events"
	clientIDHeader    = "X-Client-Id"

	// subscriberBuffer is how many events a stream may lag behind before it is dropped; the
	// browser then reconnects and refetches the board.
	subscriberBuffer = 32

	pingInterval = 25 * time.Second
	// frameWriteTimeout ends a stream whose reader stopped reading, so that its handler does
	// not block forever (it also runs the session check and notices revocation).
	frameWriteTimeout = 10 * time.Second

	// Caps on open streams, so that nobody can tie up the server with them. A browser tab
	// holds one stream. Over the cap per user a new stream gets 429, over the cap of the
	// process 503.
	maxStreamsPerUser = 20
	maxStreams        = 5000

	minListenBackoff = time.Second
	maxListenBackoff = 30 * time.Second
)

// event tells the viewers of a board that something changed. It carries ids only: clients
// refetch what they show. It is the payload of pg_notify, which is limited to 8000 bytes.
type event struct {
	BoardID string `json:"board_id"`
	// Type is access.revoked (only to the subscriber who lost access), board.updated, board.deleted, members.changed, list.created|updated|moved|deleted,
	// card.created|updated|moved|deleted or card.detail (labels, members, checklists, comments).
	Type   string `json:"type"`
	CardID string `json:"card_id,omitempty"`
	ListID string `json:"list_id,omitempty"`
	// ClientID is the X-Client-Id of the request that caused the change, so that this tab can
	// ignore its own events.
	ClientID string `json:"client_id,omitempty"`
}

// emitBoardEvent sends the event to every server process (including this one) through Postgres.
// It runs in the transaction of the change, so that Postgres delivers it exactly when the change
// commits: a rolled-back change never notifies and a committed one always does. Workers without
// a request use it too, with an empty clientID. Nothing else may call pg_notify on the pool
// (TestPgNotifyOnlyInTheEmittersAndInTransactions).
func emitBoardEvent(ctx context.Context, tx pgx.Tx, clientID string, e event) error {
	e.ClientID = clientID
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `SELECT pg_notify($1, $2)`, notifyChannel, string(payload))
	return err
}

// notify is emitBoardEvent for a request: the event carries the tab id of the request.
func notify(r *http.Request, tx pgx.Tx, e event) error {
	return emitBoardEvent(r.Context(), tx, clientID(r), e)
}

// clientID is the tab id the frontend sends so that it can skip its own events. Longer values
// are dropped: they are not ours, and they could push the payload over the NOTIFY size limit.
func clientID(r *http.Request) string {
	id := r.Header.Get(clientIDHeader)
	if len(id) > 64 {
		return ""
	}
	return id
}

// notifyTeamBoards sends an event of the given type for every board of the team.
func notifyTeamBoards(r *http.Request, tx pgx.Tx, teamID, eventType string) error {
	_, err := tx.Exec(r.Context(),
		`SELECT pg_notify($2, json_build_object('board_id', b.id, 'type', $3::text, 'client_id', $4::text)::text)
		 FROM boards b WHERE `+boardsOfTeamSQL,
		teamID, notifyChannel, eventType, clientID(r))
	return err
}

// subscriber is one open event stream (GET /api/me/events).
type subscriber struct {
	// userID is whom the stream belongs to and whom the stream caps count against.
	userID string
	// tokenID is the API token the stream was opened with, empty for a session.
	tokenID string
	// boardID is the one board whose events the stream carries, empty for none.
	boardID string
	// events carries event, chatEvent and notificationEvent values.
	events chan any
	// readableChannels is the set of chat channels the stream's user could read when the stream
	// last looked, which lets the hub leave the events of other channels (typing) out of the queue.
	readableChannels map[string]bool
	readableMu       sync.Mutex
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
	// Type is user.revoked (all streams of the user end) or token.revoked (the streams that were
	// opened with TokenID end).
	Type    string `json:"type"`
	UserID  string `json:"user_id"`
	TokenID string `json:"token_id,omitempty"`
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
	errServerStreamsAtLimit = newError(http.StatusServiceUnavailable, "too many live streams, try again later")
)

// hub fans the events that arrive from Postgres out to the streams they are for.
type hub struct {
	mu sync.Mutex
	// byOwner holds every stream; it finds a user's streams for chat events and revocation.
	byOwner subscriberSets
	// byBoard holds the streams that follow a board.
	byBoard subscriberSets
	count   int

	// listening is closed once LISTEN is active for the first time, so that a stream is only
	// reported as open when it can receive events.
	listening     chan struct{}
	listeningOnce sync.Once
}

func newHub() *hub {
	return &hub{byOwner: make(subscriberSets), byBoard: make(subscriberSets), listening: make(chan struct{})}
}

// subscribe registers a stream for the user (opened with the token, if any) and the board (empty
// for none), unless that is over one of the caps.
func (h *hub) subscribe(userID, tokenID, boardID string) (*subscriber, error) {
	sub := &subscriber{
		userID: userID, tokenID: tokenID, boardID: boardID,
		events: make(chan any, subscriberBuffer), done: make(chan struct{}),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.count >= maxStreams:
		return nil, errServerStreamsAtLimit
	case len(h.byOwner[userID]) >= maxStreamsPerUser:
		return nil, errTooManyStreams
	}
	h.count++
	h.byOwner.add(userID, sub)
	if boardID != "" {
		h.byBoard.add(boardID, sub)
	}
	return sub, nil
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
	for sub := range h.byBoard[e.BoardID] {
		h.send(sub, e)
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
			if e.Type == "token.revoked" {
				h.revokeToken(e.UserID, e.TokenID)
			} else {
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

// startStream sends the headers of an event stream and waits until LISTEN is active, so that
// no event can be missed once the client sees the stream as open. It returns nil when the
// client or the server went away meanwhile; write sends one frame and reports whether the
// client is still there.
func (s *Server) startStream(w http.ResponseWriter, r *http.Request) (write func(frame string) bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	out := http.NewResponseController(w)
	write = func(frame string) bool {
		if out.SetWriteDeadline(time.Now().Add(frameWriteTimeout)) != nil {
			return false
		}
		if _, err := w.Write([]byte(frame)); err != nil || out.Flush() != nil {
			return false
		}
		// Between frames the connection may idle for as long as it likes.
		return out.SetWriteDeadline(time.Time{}) == nil
	}
	select {
	case <-s.hub.listening:
	case <-r.Context().Done():
		return nil
	case <-s.ctx.Done():
		return nil
	}
	if !write(": connected\n\n") {
		return nil
	}
	return write
}

func (s *Server) registerEventRoutes() {
	s.routeAuthed("GET /api/me/events", s.streamEvents)
}

// streamEvents is the one Server-Sent Events stream of a browser tab: the chat events and the
// new notifications of a logged-in user and, with ?board=<id>, the events of that board.
// Logged-out visitors of world boards get no stream (they reload to see changes). Access is
// checked again before each event, so that someone who loses access stops receiving at once.
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID := r.URL.Query().Get("board")
	if boardID != "" {
		var err error
		if boardID, err = parseID(boardID); err != nil {
			return err
		}
		if _, err := s.requireBoardRole(r.Context(), me, boardID, roleReader); err != nil {
			return err
		}
	}
	userID := me.ID

	// Subscribing first means a membership change during the load below is not missed.
	sub, err := s.hub.subscribe(userID, tokenIDOf(r), boardID)
	if err != nil {
		return err
	}
	defer s.hub.unsubscribe(sub)

	readableChannels, err := s.readableChannelIDs(r, me.ID)
	if err != nil {
		return err
	}
	sub.setReadableChannels(readableChannels)
	write := s.startStream(w, r)
	if write == nil {
		return nil
	}
	// A dropped stream sends nothing more, not even the events still queued for it.
	writeFrame := func(frame string) bool {
		return !sub.isDropped() && write(frame)
	}
	// The SSE event name tells the client which kind of payload follows.
	writeEvent := func(name string, e any) bool {
		payload, err := json.Marshal(e)
		return err == nil && writeFrame("event: "+name+"\ndata: "+string(payload)+"\n\n")
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-s.ctx.Done():
			return nil
		case <-ping.C:
			if !s.stillAuthenticated(r) {
				return nil
			}
			if !writeFrame(": ping\n\n") {
				return nil
			}
		case <-sub.done:
			return nil
		case e := <-sub.events:
			switch e := e.(type) {
			case event:
				// Also for board.deleted: once the board is gone this ends the stream without
				// sending it, so it never reaches someone who had lost access before. The
				// subscriber only hears that access ended, so the app can drop its saved copy.
				//
				// The read below runs after the event was delivered, so after its commit. An
				// event that is sent therefore committed before the access was revoked (the
				// revocation commits after this read saw access): it is older than the loss,
				// which is allowed. Every event committed later finds the access gone.
				role, err := boardRoleOf(r.Context(), s.db, userID, boardID)
				if err != nil {
					return nil
				}
				if role == roleNone {
					writeEvent("access", event{BoardID: boardID, Type: "access.revoked"})
					return nil
				}
				if !writeEvent("board", e) || e.Type == "board.deleted" {
					return nil
				}
			case notificationEvent:
				frame, err := s.newNotificationFrame(r.Context(), me.ID, e.NotificationID)
				if err != nil {
					log.Error().Err(err).Msg("load new notification")
					continue
				}
				// Nil when the user cannot read what it is about any more.
				if frame != nil && !writeEvent("notification", frame) {
					return nil
				}
			case chatEvent:
				if e.Type == "channels.changed" {
					var err error
					if readableChannels, err = s.readableChannelIDs(r, me.ID); err != nil {
						return nil
					}
					sub.setReadableChannels(readableChannels)
				} else if !readableChannels[e.ChannelID] {
					continue
				} else if access, err := s.channelAccessOf(r.Context(), me.ID, e.ChannelID); err != nil || !access.read {
					delete(readableChannels, e.ChannelID)
					sub.setReadableChannels(readableChannels)
					continue
				}
				if !writeEvent("chat", e) {
					return nil
				}
			}
		}
	}
}
