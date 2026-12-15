package api

import (
	"context"
	"encoding/json"
	"net/http"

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

// publishChat never blocks, like publish. Which messages a stream may see is decided by the
// stream itself, per event, against the database; logged-out viewers get no chat events.
func (h *hub) publishChat(e chatEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.UserID != "" {
		for sub := range h.byOwner[e.UserID] {
			h.send(sub, e)
		}
		return
	}
	for _, subs := range h.byOwner {
		for sub := range subs {
			if sub.userID != "" {
				h.send(sub, e)
			}
		}
	}
}

// notifyChat sends the event to every server process through Postgres, like notify.
func (s *Server) notifyChat(r *http.Request, e chatEvent) {
	s.sendChatEvent(r.Context(), clientID(r), e)
}

// sendChatEvent is notifyChat for code that runs outside a request, such as the Trello import.
func (s *Server) sendChatEvent(ctx context.Context, fromClient string, e chatEvent) {
	e.ClientID = fromClient
	payload, err := json.Marshal(e)
	if err == nil {
		_, err = s.db.Exec(ctx, `SELECT pg_notify($1, $2)`, chatNotifyChannel, string(payload))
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
