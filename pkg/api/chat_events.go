package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"
)

// chatEvent tells chat clients that a message or their list of channels changed. Like event
// it carries ids only and is the payload of pg_notify.
type chatEvent struct {
	// Type is message.created|updated|deleted or channels.changed.
	Type      string `json:"type"`
	ChannelID string `json:"channel_id,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	// ParentID is set for replies, so that clients know which thread changed.
	ParentID string `json:"parent_id,omitempty"`
	// UserID limits a channels.changed event to the one user whose access changed; without it
	// every chat stream gets the event.
	UserID   string `json:"user_id,omitempty"`
	ClientID string `json:"client_id,omitempty"`
}

// chatSubscriber is one open chat stream of a user.
type chatSubscriber struct {
	userID string
	events chan chatEvent
}

func (h *hub) subscribeChat(userID string) *chatSubscriber {
	sub := &chatSubscriber{userID: userID, events: make(chan chatEvent, subscriberBuffer)}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.chatSubs[sub] = struct{}{}
	return sub
}

func (h *hub) unsubscribeChat(sub *chatSubscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removeChat(sub)
}

// removeChat closes the subscriber's channel if it is still registered. Callers hold h.mu.
func (h *hub) removeChat(sub *chatSubscriber) {
	if _, ok := h.chatSubs[sub]; !ok {
		return
	}
	delete(h.chatSubs, sub)
	close(sub.events)
}

// publishChat never blocks, like publish. Which streams may see the event is decided by the
// stream itself, per event, against the database.
func (h *hub) publishChat(e chatEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.chatSubs {
		if e.UserID != "" && e.UserID != sub.userID {
			continue
		}
		select {
		case sub.events <- e:
		default:
			h.removeChat(sub)
		}
	}
}

// notifyChat sends the event to every server process through Postgres, like notify.
func (s *Server) notifyChat(r *http.Request, e chatEvent) {
	e.ClientID = clientID(r)
	payload, err := json.Marshal(e)
	if err == nil {
		_, err = s.db.Exec(r.Context(), `SELECT pg_notify($1, $2)`, chatNotifyChannel, string(payload))
	}
	if err != nil {
		log.Error().Err(err).Str("type", e.Type).Str("channel", e.ChannelID).Msg("send chat event")
	}
}

// notifyChannelsChanged tells the chat streams that who can read which channel changed:
// those of one user, or of everybody when userID is empty.
func (s *Server) notifyChannelsChanged(r *http.Request, userID string) {
	s.notifyChat(r, chatEvent{Type: "channels.changed", UserID: userID})
}

// streamChatEvents is a Server-Sent Events stream of the chat events the user may see. It
// remembers the channels the user can read, loaded on connect and after every channels.changed,
// and checks access again before it forwards a message event.
func (s *Server) streamChatEvents(w http.ResponseWriter, r *http.Request, me *user) error {
	// Subscribing first means a membership change during the load below is not missed.
	sub := s.hub.subscribeChat(me.ID)
	defer s.hub.unsubscribeChat(sub)

	readable, err := s.readableChannelIDs(r, me.ID)
	if err != nil {
		return err
	}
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
			if !s.hasValidSession(r) || !write(": ping\n\n") {
				return nil
			}
		case e, open := <-sub.events:
			if !open {
				return nil
			}
			if e.Type == "channels.changed" {
				if readable, err = s.readableChannelIDs(r, me.ID); err != nil {
					return nil
				}
			} else if !readable[e.ChannelID] {
				continue
			} else if access, err := s.channelAccessOf(r.Context(), me.ID, e.ChannelID); err != nil || !access.read {
				delete(readable, e.ChannelID)
				continue
			}
			payload, err := json.Marshal(e)
			if err != nil || !write("data: "+string(payload)+"\n\n") {
				return nil
			}
		}
	}
}

func (s *Server) readableChannelIDs(r *http.Request, userID string) (map[string]bool, error) {
	channels, err := s.channelsOf(r.Context(), userID, "")
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(channels))
	for _, c := range channels {
		ids[c.ID] = true
	}
	return ids, nil
}
