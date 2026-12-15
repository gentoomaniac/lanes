package api

import (
	"context"
	"encoding/json"

	"github.com/rs/zerolog/log"
)

// logActivity records what happened on a board. There is no API to read it yet, and a failure
// to record must not fail the change the user already made, so errors are only logged.
func (s *Server) logActivity(ctx context.Context, boardID string, cardID *string, me *user, kind string, data any) {
	payload, err := json.Marshal(data)
	if err == nil {
		_, err = s.db.Exec(ctx,
			`INSERT INTO activity (board_id, card_id, user_id, kind, data) VALUES ($1, $2, $3, $4, $5)`,
			boardID, cardID, me.ID, kind, payload)
	}
	if err != nil {
		log.Error().Err(err).Str("kind", kind).Str("board", boardID).Msg("record activity")
	}
}
