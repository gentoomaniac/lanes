package api

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	// The binary carries the time zone database, so that a container without zoneinfo can still
	// word the dates of a summary in the user's zone.
	_ "time/tzdata"
)

// The settings of the summary email, see "Daily summary mail" in docs/design.md: when it goes out,
// what it lists and whether it can be turned on.

// maxDailySummaryBoards bounds the boards a person can pick.
const maxDailySummaryBoards = 100

var errNoSummarySection = badRequest("at least one section of the summary must stay on")

// dailySummaryZoneValidSQL is true while the stored zone is one the database can compute with
// (and while there is none).
const dailySummaryZoneValidSQL = `(daily_summary_time_zone IS NULL OR daily_summary_zone_ok(daily_summary_time_zone)) AS daily_summary_zone_valid`

var errInvalidSummaryZone = badRequest("daily_summary_time_zone must be the name of a time zone, like Europe/Berlin")

var dailySummaryFrequencies = []string{"daily", "weekdays", "weekly"}

// dailySummaryZoneSQL says whether $1 may be stored as the zone of a summary: the database
// accepts it for AT TIME ZONE and it is a region name. Fixed offsets and POSIX specs are refused
// (a spec has no DST rules and would drift), and so are the sign-inverted Etc/GMT+N names, whose
// sign is the opposite of what a person who types one expects. The view lists them all, so it
// is not the rule on its own.
const dailySummaryZoneSQL = `SELECT daily_summary_zone_ok($1) AND length($1) <= 64
	AND EXISTS (SELECT 1 FROM pg_timezone_names WHERE name = $1
	            AND name NOT IN ('Factory', 'posixrules') AND name !~ '^(posix/|right/|Etc/GMT[+-][0-9])')`

// dailySummaryIsAvailable tells whether the server can send summaries: mail is set up and the
// admin has not turned the summary off.
func (s *Server) dailySummaryIsAvailable(ctx context.Context) (bool, error) {
	return s.mailFeatureIsAvailable(ctx, settingDailySummary)
}

// requireSummaryZone fails with a 400 unless the user will have a zone the database knows once the
// patch is applied: the one in the patch (checked already), else the stored one.
func requireSummaryZone(ctx context.Context, tx pgx.Tx, userID string, patched *string) error {
	var isZone bool
	err := tx.QueryRow(ctx,
		`SELECT coalesce($2::text, daily_summary_time_zone) IS NOT NULL AND daily_summary_zone_ok(coalesce($2::text, daily_summary_time_zone))
		 FROM users WHERE id = $1`, userID, patched).Scan(&isZone)
	if err != nil {
		return err
	}
	if !isZone {
		return badRequest("daily_summary_time_zone is needed to turn the summary on")
	}
	return nil
}

// validateDailySummary checks the summary fields of a notification settings patch. Like the mail
// copies, the summary can be turned off with a token, but everything else about it is the login
// session's: a receiver for the account's cards must not be planted with a stolen token.
func (s *Server) validateDailySummary(ctx context.Context, auth authResult, p patchNotificationSettingsRequest) error {
	hasOtherField := p.DailySummaryHour != nil || p.DailySummaryFrequency != nil || p.DailySummaryWeekday != nil ||
		p.DailySummaryTimeZone != nil || p.DailySummaryBoards != nil || p.DailySummaryAllBoards != nil ||
		p.DailySummaryAssignedOnly != nil || p.DailySummaryOverdue != nil || p.DailySummaryDue != nil ||
		p.DailySummarySoon != nil || p.DailySummarySoonDays != nil || p.DailySummaryChanged != nil || p.DailySummaryNotifications != nil
	isTurningOn := p.DailySummary != nil && *p.DailySummary
	if auth.usesToken() && (hasOtherField || isTurningOn) {
		return errTokenNotAllowed
	}
	if p.DailySummaryHour != nil && (*p.DailySummaryHour < 0 || *p.DailySummaryHour > 23) {
		return badRequest("daily_summary_hour must be from 0 to 23")
	}
	if p.DailySummaryWeekday != nil && (*p.DailySummaryWeekday < 1 || *p.DailySummaryWeekday > 7) {
		return badRequest("daily_summary_weekday must be from 1 (Monday) to 7 (Sunday)")
	}
	if p.DailySummarySoonDays != nil && (*p.DailySummarySoonDays < 1 || *p.DailySummarySoonDays > 14) {
		return badRequest("daily_summary_soon_days must be from 1 to 14")
	}
	if p.DailySummaryFrequency != nil && !slices.Contains(dailySummaryFrequencies, *p.DailySummaryFrequency) {
		return badRequest("daily_summary_frequency must be daily, weekdays or weekly")
	}
	if p.DailySummaryTimeZone != nil {
		var isZone bool
		// A NUL byte is no text to Postgres: the query would fail instead of saying no.
		if strings.ContainsRune(*p.DailySummaryTimeZone, 0) {
			return errInvalidSummaryZone
		}
		if err := s.db.QueryRow(ctx, dailySummaryZoneSQL, *p.DailySummaryTimeZone).Scan(&isZone); err != nil {
			return err
		}
		if !isZone {
			return errInvalidSummaryZone
		}
	}
	if isTurningOn {
		isAvailable, err := s.dailySummaryIsAvailable(ctx)
		if err != nil {
			return err
		}
		if !isAvailable {
			return badRequest("the summary email is not available")
		}
	}
	return nil
}

// dailySummaryBoardIDs are the boards the user picked and is still a member of. A board they lost
// access to stays stored (a team sync may give it back) but is not shown.
func (s *Server) dailySummaryBoardIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.db.Query(ctx,
		`SELECT b.id FROM daily_summary_boards d JOIN boards b ON b.id = d.board_id
		 WHERE d.user_id = $1 AND `+isMemberOfBoard+` ORDER BY b.id`, userID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if ids == nil {
		ids = []string{} // the JSON says [], not null
	}
	return ids, err
}

// saveDailySummaryContent finishes a patch inside its transaction: the user row is updated and
// locked, settings is what it holds now. It refuses a summary without a section and replaces
// the picked boards when the patch has them.
func (s *Server) saveDailySummaryContent(ctx context.Context, tx pgx.Tx, userID string, p patchNotificationSettingsRequest, settings notificationSettings) error {
	if !settings.DailySummaryOverdue && !settings.DailySummaryDue && !settings.DailySummarySoon &&
		!settings.DailySummaryChanged && !settings.DailySummaryNotifications {
		return errNoSummarySection
	}
	if p.DailySummaryBoards == nil {
		return nil
	}
	ids, err := distinctBoardIDs(*p.DailySummaryBoards)
	if err != nil {
		return err
	}
	// A board the user cannot see is not told apart from one that does not exist.
	var memberOf int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM boards b WHERE b.id = ANY($2::uuid[]) AND `+isMemberOfOneBoard, userID, ids).Scan(&memberOf)
	if err != nil {
		return err
	}
	if memberOf != len(ids) {
		return badRequest("daily_summary_boards must be boards you are a member of")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM daily_summary_boards WHERE user_id = $1`, userID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO daily_summary_boards (user_id, board_id) SELECT $1, unnest($2::uuid[])`, userID, ids)
	return err
}

// distinctBoardIDs checks that every id is a UUID and the list has at most maxDailySummaryBoards
// different ones, and returns them in the form the database prints.
func distinctBoardIDs(ids []string) ([]string, error) {
	seen := make(map[string]bool, len(ids))
	distinct := make([]string, 0, len(ids))
	for _, raw := range ids {
		var id pgtype.UUID
		if err := id.Scan(raw); err != nil {
			return nil, badRequest("daily_summary_boards must be a list of board ids")
		}
		if text := id.String(); !seen[text] {
			seen[text] = true
			distinct = append(distinct, text)
		}
	}
	if len(distinct) > maxDailySummaryBoards {
		return nil, badRequest("daily_summary_boards takes at most 100 boards")
	}
	return distinct, nil
}
