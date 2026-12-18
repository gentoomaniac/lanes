package api

import (
	"context"

	"github.com/rs/zerolog/log"
)

// deliveryChannel is a way a notification reaches a person outside the open app.
type deliveryChannel string

const (
	channelPush deliveryChannel = "push"
	channelMail deliveryChannel = "mail"
	// channelSummary is the summary email, kept apart from the digests so that it does not use up
	// their cap a day.
	channelSummary deliveryChannel = "summary"
)

// deliveryOutcome is what became of one delivery. The strings are the values of the table and
// the label of the counter.
type deliveryOutcome string

const (
	outcomeSent    deliveryOutcome = "sent"
	outcomeFailed  deliveryOutcome = "failed"
	outcomeDropped deliveryOutcome = "dropped" // by the rate limit or a full queue, never tried
)

// recordDelivery counts a delivery and writes its row in notification_deliveries. The log is for
// the admin numbers, so a failure to write it is logged and nothing else.
func (s *Server) recordDelivery(ctx context.Context, userID string, channel deliveryChannel, outcome deliveryOutcome) {
	s.metrics.deliveries.WithLabelValues(string(channel), string(outcome)).Inc()
	_, err := s.db.Exec(ctx,
		`INSERT INTO notification_deliveries (user_id, channel, outcome) VALUES ($1, $2, $3)`, userID, channel, outcome)
	if err != nil {
		log.Error().Err(err).Str("channel", string(channel)).Msg("record notification delivery")
	}
}
