package api

import (
	"context"
	"slices"
	"strings"

	// The binary carries the time zone database, so that a container without zoneinfo can still
	// word the dates of a summary in the user's zone.
	_ "time/tzdata"
)

// The settings of the summary email, see "Daily summary mail" in docs/design.md: when it goes out
// and whether it can be turned on. What it lists and how it is sent come with the later parts.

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

// dailySummaryIsAvailable tells whether the server can send summaries. Nothing sends them yet.
func (s *Server) dailySummaryIsAvailable(context.Context) (bool, error) {
	return false, nil
}

// validateDailySummary checks the summary fields of a notification settings patch. Like the mail
// copies, the summary can be turned off with a token, but everything else about it is the login
// session's: a receiver for the account's cards must not be planted with a stolen token.
func (s *Server) validateDailySummary(ctx context.Context, auth authResult, p patchNotificationSettingsRequest) error {
	isOnlyTurningOff := p.DailySummary != nil && !*p.DailySummary &&
		p.DailySummaryHour == nil && p.DailySummaryFrequency == nil && p.DailySummaryWeekday == nil && p.DailySummaryTimeZone == nil
	hasField := p.DailySummary != nil || p.DailySummaryHour != nil || p.DailySummaryFrequency != nil ||
		p.DailySummaryWeekday != nil || p.DailySummaryTimeZone != nil
	if auth.usesToken() && hasField && !isOnlyTurningOff {
		return errTokenNotAllowed
	}
	if p.DailySummaryHour != nil && (*p.DailySummaryHour < 0 || *p.DailySummaryHour > 23) {
		return badRequest("daily_summary_hour must be from 0 to 23")
	}
	if p.DailySummaryWeekday != nil && (*p.DailySummaryWeekday < 1 || *p.DailySummaryWeekday > 7) {
		return badRequest("daily_summary_weekday must be from 1 (Monday) to 7 (Sunday)")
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
	if p.DailySummary != nil && *p.DailySummary {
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
