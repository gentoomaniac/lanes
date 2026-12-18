package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"
)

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
// new notifications of a logged-in user and, with ?board=<id>, the events of that board and,
// with ?overview=boards|cards, the frames that tell an overview page to refetch.
// Logged-out visitors of world boards get no stream (they reload to see changes). Access is
// checked again before each event, so that someone who loses access stops receiving at once.
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID := r.URL.Query().Get("board")
	if boardID != "" {
		var err error
		if boardID, err = parseID(boardID); err != nil {
			return err
		}
		if _, err := s.requireBoardOrInboxRole(r.Context(), me, boardID, roleReader); err != nil {
			return err
		}
	}
	topic, err := parseOverviewTopic(r.URL.Query().Get("overview"))
	if err != nil {
		return err
	}
	userID := me.ID

	if s.afterStreamAuthenticated != nil {
		s.afterStreamAuthenticated()
	}
	// Subscribing first means a membership change during the loads below is not missed.
	sub, err := s.hub.subscribe(userID, tokenIDOf(r), authOf(r.Context()).sessionID, boardID, topic)
	if err != nil {
		return err
	}
	defer s.hub.unsubscribe(sub)
	// A session or token that ended between the authentication and the subscription found no
	// stream to close, so the credential is checked again now that revocations reach this one.
	// Unlike the ping's check below, this one fails closed: no stream opens on a database error.
	if err := s.requireAuthenticated(r); err != nil {
		return err
	}
	isOverviewSuspended := false
	if topic != overviewNone {
		release, err := s.waitForOverviewLoad(r.Context(), sub)
		if release == nil {
			return err // the stream is gone, or the server is too busy
		}
		known, isOverCap, err := s.loadOverviewBoards(r.Context(), topic, userID)
		release()
		if err != nil {
			return err
		}
		if isOverviewSuspended = isOverCap; isOverviewSuspended {
			s.hub.suspendOverview(sub)
		} else {
			s.hub.setOverviewKnown(sub, known)
		}
	}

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

	if isOverviewSuspended && !writeEvent("overview", overviewFrame{Topic: topic, IsSuspended: true}) {
		return nil
	}
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	flushes, stopFlushes := s.overviewTicks(topic)
	defer stopFlushes()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-s.ctx.Done():
			return nil
		case <-ping.C:
			// Lenient on purpose: a database error does not end a stream that is open.
			if !s.stillAuthenticated(r) {
				return nil
			}
			if !writeFrame(": ping\n\n") {
				return nil
			}
		case <-sub.done:
			return nil
		case <-flushes:
			isGoingOn, err := s.flushOverview(r.Context(), sub, func(frame overviewFrame) bool {
				if !writeEvent("overview", frame) {
					return false
				}
				s.metrics.overviewFrames.WithLabelValues(string(topic)).Inc()
				return true
			})
			if err != nil && r.Context().Err() == nil { // not a client that went away
				log.Error().Err(err).Msg("flush overview stream")
			}
			if !isGoingOn {
				return nil
			}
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
				role, err := boardOrInboxRoleOf(r.Context(), s.db, userID, boardID)
				if err != nil {
					return nil
				}
				if role == roleNone {
					writeEvent("access", event{BoardID: boardID, Type: eventAccessRevoked})
					return nil
				}
				if !writeEvent("board", e) || e.Type == eventBoardDeleted {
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
				if e.Type == eventChannelsChanged {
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
