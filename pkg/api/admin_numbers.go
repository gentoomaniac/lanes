package api

import "context"

// windowCounts is a count over the last 24 hours and over the last 7 days.
type windowCounts struct {
	Last24h int64 `json:"last_24h"`
	Last7d  int64 `json:"last_7d"`
}

// deliveryCounts are the deliveries of one channel by outcome.
type deliveryCounts struct {
	Sent    windowCounts `json:"sent"`
	Failed  windowCounts `json:"failed"`
	Dropped windowCounts `json:"dropped"`
}

// adminNumbers are the counts of the Overview over time. They are aggregates: nothing in them
// says who logged in, failed to or was notified.
type adminNumbers struct {
	LoginsSucceeded      windowCounts   `json:"logins_succeeded"`
	LoginsFailed         windowCounts   `json:"logins_failed"`
	NotificationsCreated windowCounts   `json:"notifications_created"`
	Push                 deliveryCounts `json:"push"`
	Mail                 deliveryCounts `json:"mail"`
	Summary              deliveryCounts `json:"summary"`
}

// loadAdminNumbers reads the numbers from durable data: the audit log for logins (a failed
// login there never holds what was typed), notifications, and notification_deliveries. They
// reach back as far as the retention of those tables: 90 days for notifications and
// deliveries, the audit retention setting for logins.
func (s *Server) loadAdminNumbers(ctx context.Context) (adminNumbers, error) {
	var n adminNumbers
	rows, err := s.db.Query(ctx, `
		SELECT kind = 'auth.login', count(*) FILTER (WHERE at > now() - interval '24 hours'), count(*)
		FROM audit_log
		WHERE at > now() - interval '7 days'
		  AND (kind IN ('auth.login', 'auth.login_failed') OR (kind = 'auth.oidc_failed' AND details->>'purpose' = 'login'))
		GROUP BY 1`)
	if err != nil {
		return n, err
	}
	defer rows.Close()
	for rows.Next() {
		var succeeded bool
		var counts windowCounts
		if err := rows.Scan(&succeeded, &counts.Last24h, &counts.Last7d); err != nil {
			return n, err
		}
		if succeeded {
			n.LoginsSucceeded = counts
		} else {
			n.LoginsFailed = counts
		}
	}
	if err := rows.Err(); err != nil {
		return n, err
	}

	err = s.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE created_at > now() - interval '24 hours'), count(*)
		FROM notifications WHERE created_at > now() - interval '7 days'`).
		Scan(&n.NotificationsCreated.Last24h, &n.NotificationsCreated.Last7d)
	if err != nil {
		return n, err
	}

	rows, err = s.db.Query(ctx, `
		SELECT channel, outcome, count(*) FILTER (WHERE created_at > now() - interval '24 hours'), count(*)
		FROM notification_deliveries
		WHERE created_at > now() - interval '7 days'
		GROUP BY channel, outcome`)
	if err != nil {
		return n, err
	}
	defer rows.Close()
	for rows.Next() {
		var channel deliveryChannel
		var outcome deliveryOutcome
		var counts windowCounts
		if err := rows.Scan(&channel, &outcome, &counts.Last24h, &counts.Last7d); err != nil {
			return n, err
		}
		var channelCounts *deliveryCounts
		switch channel {
		case channelPush:
			channelCounts = &n.Push
		case channelMail:
			channelCounts = &n.Mail
		case channelSummary:
			channelCounts = &n.Summary
		default:
			continue
		}
		switch outcome {
		case outcomeSent:
			channelCounts.Sent = counts
		case outcomeFailed:
			channelCounts.Failed = counts
		case outcomeDropped:
			channelCounts.Dropped = counts
		}
	}
	return n, rows.Err()
}
