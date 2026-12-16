package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"
)

// typingEventsPerUserPerSecond is the most typing events one user sends over all channels and
// threads: a person types in one place at a time, and two cover a switch between places.
const typingEventsPerUserPerSecond = 2

type typingRequest struct {
	// ParentID is the message whose thread the person types in; absent for the channel itself.
	ParentID *string `json:"parent_id"`
}

// announceTyping tells the readers of a channel that the caller is typing in it. The state is
// ephemeral: nothing is stored, and readers drop the notice themselves after a few seconds
// without a new one. It needs the right to write, like the message it announces. Requests
// beyond one per TypingInterval for a user and place (the channel, or a thread by its parent_id) are answered like the others and
// dropped, so a client cannot flood the event stream.
func (s *Server) announceTyping(w http.ResponseWriter, r *http.Request, me *user) error {
	channelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, channelID, true); err != nil {
		return err
	}
	var req typingRequest
	// The body is optional: typing in the channel itself sends none.
	if r.ContentLength != 0 {
		if err := readJSON(r, &req); err != nil {
			return err
		}
	}
	var parentID string
	if req.ParentID != nil {
		if parentID, err = parseID(*req.ParentID); err != nil {
			return badRequest("parent_id must be a message id")
		}
	}
	// The budget over all places is taken first, so that a flood over many places does not even
	// allocate their keys. A repeat in one place gives it back: only what goes out counts.
	budget, isWithinBudget, _ := s.typingByUser.reserve(me.ID)
	if !isWithinBudget {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if !s.typingByUserAndPlace.allow(me.ID+":"+channelID+":"+parentID, 1) {
		s.typingByUser.refund(budget)
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if parentID != "" {
		var isThread bool
		err := s.db.QueryRow(r.Context(),
			`SELECT EXISTS (SELECT 1 FROM chat_messages WHERE id = $1 AND channel_id = $2 AND parent_id IS NULL)`,
			parentID, channelID).Scan(&isThread)
		if err != nil {
			return err
		}
		if !isThread {
			return badRequest("parent_id is not a message of this channel")
		}
	}
	// In the channel transaction, which finds again that the caller may still write here: access
	// that ended after the first check announces nothing.
	err = s.inChannelTx(r.Context(), me, channelID, true, func(tx pgx.Tx) error {
		return sendChatEvent(r.Context(), tx, clientID(r), chatEvent{Type: eventTyping, ChannelID: channelID, ParentID: parentID, UserID: me.ID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
