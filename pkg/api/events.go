package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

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

	minListenBackoff = time.Second
	maxListenBackoff = 30 * time.Second
)

// event tells the viewers of a board that something changed. It carries ids only: clients
// refetch what they show. It is the payload of pg_notify, which is limited to 8000 bytes.
type event struct {
	BoardID string `json:"board_id"`
	// Type is board.updated, board.deleted, members.changed, list.created|updated|moved|deleted,
	// card.created|updated|moved|deleted or card.detail (labels, members, checklists, comments).
	Type   string `json:"type"`
	CardID string `json:"card_id,omitempty"`
	ListID string `json:"list_id,omitempty"`
	// ClientID is the X-Client-Id of the request that caused the change, so that this tab can
	// ignore its own events.
	ClientID string `json:"client_id,omitempty"`
}

// notify sends the event to every server process (including this one) through Postgres.
// Call it after the change is committed. A failure is only logged: the change is done and
// clients catch up when they reconnect.
func (s *Server) notify(r *http.Request, e event) {
	e.ClientID = clientID(r)
	payload, err := json.Marshal(e)
	if err == nil {
		_, err = s.db.Exec(r.Context(), `SELECT pg_notify($1, $2)`, notifyChannel, string(payload))
	}
	if err != nil {
		log.Error().Err(err).Str("type", e.Type).Str("board", e.BoardID).Msg("send board event")
	}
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
func (s *Server) notifyTeamBoards(r *http.Request, teamID, eventType string) {
	_, err := s.db.Exec(r.Context(),
		`SELECT pg_notify($1, json_build_object('board_id', id, 'type', $3::text, 'client_id', $4::text)::text)
		 FROM boards WHERE team_id = $2`,
		notifyChannel, teamID, eventType, clientID(r))
	if err != nil {
		log.Error().Err(err).Str("type", eventType).Str("team", teamID).Msg("send team board events")
	}
}

// subscriber is one open board event stream. Its channel is closed when it falls behind or the
// connection to Postgres is lost.
type subscriber struct {
	// userID is empty for logged-out viewers of public boards.
	userID string
	events chan event
}

// userEvent is the payload on userNotifyChannel.
type userEvent struct {
	// Type is user.revoked.
	Type   string `json:"type"`
	UserID string `json:"user_id"`
}

// hub fans the events that arrive from Postgres out to the streams of the boards they are for.
type hub struct {
	mu       sync.Mutex
	subs     map[string]map[*subscriber]struct{} // by board id
	chatSubs map[*chatSubscriber]struct{}

	// listening is closed once LISTEN is active for the first time, so that a stream is only
	// reported as open when it can receive events.
	listening     chan struct{}
	listeningOnce sync.Once
}

func newHub() *hub {
	return &hub{
		subs:     make(map[string]map[*subscriber]struct{}),
		chatSubs: make(map[*chatSubscriber]struct{}), listening: make(chan struct{}),
	}
}

func (h *hub) subscribe(boardID, userID string) *subscriber {
	sub := &subscriber{userID: userID, events: make(chan event, subscriberBuffer)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[boardID] == nil {
		h.subs[boardID] = make(map[*subscriber]struct{})
	}
	h.subs[boardID][sub] = struct{}{}
	return sub
}

func (h *hub) unsubscribe(boardID string, sub *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.remove(boardID, sub)
}

// remove closes the subscriber's channel if it is still registered. Callers hold h.mu.
func (h *hub) remove(boardID string, sub *subscriber) {
	if _, ok := h.subs[boardID][sub]; !ok {
		return
	}
	delete(h.subs[boardID], sub)
	if len(h.subs[boardID]) == 0 {
		delete(h.subs, boardID)
	}
	close(sub.events)
}

// publish never blocks: a subscriber whose buffer is full is dropped instead of slowing the
// others down.
func (h *hub) publish(e event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs[e.BoardID] {
		select {
		case sub.events <- e:
		default:
			h.remove(e.BoardID, sub)
		}
	}
}

// revokeUser ends every board and chat stream of the user.
func (h *hub) revokeUser(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.chatSubs {
		if sub.userID == userID {
			h.removeChat(sub)
		}
	}
	for boardID, subs := range h.subs {
		for sub := range subs {
			if sub.userID == userID {
				h.remove(boardID, sub)
			}
		}
	}
}

// dropAll ends every stream, so that clients reconnect and refetch what they may have missed.
func (h *hub) dropAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.chatSubs {
		h.removeChat(sub)
	}
	for boardID, subs := range h.subs {
		for sub := range subs {
			h.remove(boardID, sub)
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
	for _, channel := range []string{notifyChannel, chatNotifyChannel, userNotifyChannel} {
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
			h.revokeUser(e.UserID)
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
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	out := http.NewResponseController(w)
	write = func(frame string) bool {
		if _, err := w.Write([]byte(frame)); err != nil {
			return false
		}
		return out.Flush() == nil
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
	s.routeOpen("GET /api/boards/{id}/events", s.streamEvents)
}

// streamEvents is a Server-Sent Events stream of the board's events. Access is checked again
// before each event, so that someone removed from the board stops receiving at once.
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleObserver); err != nil {
		return err
	}
	userID := ""
	if me != nil {
		userID = me.ID
	}

	sub := s.hub.subscribe(boardID, userID)
	defer s.hub.unsubscribe(boardID, sub)

	write := s.startStream(w, r)
	if write == nil {
		return nil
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
			if me != nil && !s.hasValidSession(r) {
				return nil
			}
			if !write(": ping\n\n") {
				return nil
			}
		case e, open := <-sub.events:
			if !open {
				return nil
			}
			if e.Type != "board.deleted" {
				role, err := boardRoleOf(r.Context(), s.db, userID, boardID)
				if err != nil || role == roleNone {
					return nil
				}
			}
			payload, err := json.Marshal(e)
			if err != nil || !write("data: "+string(payload)+"\n\n") {
				return nil
			}
			if e.Type == "board.deleted" {
				return nil
			}
		}
	}
}
