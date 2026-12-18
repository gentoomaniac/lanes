package api_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// The schedule tests run the real claim statement with a fake clock, a minute at a time, and
// compare the local times of the claims with what the plan measured ("Daily summary mail" in
// docs/design.md).

var summaryUserCount atomic.Int64

type summarySchedule struct {
	t       *testing.T
	pool    *pgxpool.Pool
	claimer *api.SummaryClaimer
}

func newSummarySchedule(t *testing.T) summarySchedule {
	t.Helper()
	pool := dbtest.New(t)
	return summarySchedule{t: t, pool: pool, claimer: api.NewSummaryClaimer(pool)}
}

// addUser makes a user who has the summary on with a confirmed address, due every day at hour.
func (s summarySchedule) addUser(zone string, hour int) string {
	s.t.Helper()
	address := fmt.Sprintf("user%d@example.com", summaryUserCount.Add(1))
	var id string
	err := s.pool.QueryRow(context.Background(),
		`INSERT INTO users (email, name, password_hash, notification_mail_confirmed_email, daily_summary, daily_summary_time_zone, daily_summary_hour)
		 VALUES ($1, 'user', 'x', $1, true, $2, $3) RETURNING id`, address, zone, hour).Scan(&id)
	if err != nil {
		s.t.Fatal(err)
	}
	return id
}

func (s summarySchedule) exec(query string, args ...any) {
	s.t.Helper()
	if _, err := s.pool.Exec(context.Background(), query, args...); err != nil {
		s.t.Fatal(err)
	}
}

type summaryClaimed struct {
	userID string
	at     time.Time
}

// claimAt claims everybody who is due at now, as one tick does.
func (s summarySchedule) claimAt(now time.Time) []summaryClaimed {
	s.t.Helper()
	var claimed []summaryClaimed
	for {
		claim, err := s.claimer.Claim(context.Background(), now)
		if err != nil {
			s.t.Fatalf("claim at %s: %v", now, err)
		}
		if claim == nil {
			return claimed
		}
		claimed = append(claimed, summaryClaimed{userID: claim.UserID, at: now})
	}
}

// scan ticks every minute from from up to, not including, to.
func (s summarySchedule) scan(from, to time.Time) []summaryClaimed {
	s.t.Helper()
	var claimed []summaryClaimed
	for now := from; now.Before(to); now = now.Add(time.Minute) {
		claimed = append(claimed, s.claimAt(now)...)
	}
	return claimed
}

// scanDays ticks over the local days from the first to the last, both included, of zone.
func (s summarySchedule) scanDays(zone string, first, last [3]int) []summaryClaimed {
	s.t.Helper()
	return s.scan(localTime(s.t, zone, first, 0, 0), localTime(s.t, zone, last, 0, 0).AddDate(0, 0, 1))
}

func localTime(t *testing.T, zone string, date [3]int, hour, minute int) time.Time {
	t.Helper()
	location, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(date[0], time.Month(date[1]), date[2], hour, minute, 0, 0, location)
}

// localTimesOf are the claims of the user as local wall clocks ("2027-04-02 01:00").
func localTimesOf(t *testing.T, claims []summaryClaimed, userID, zone string) []string {
	t.Helper()
	location, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	times := []string{}
	for _, claim := range claims {
		if claim.userID == userID {
			times = append(times, claim.at.In(location).Format("2006-01-02 15:04"))
		}
	}
	return times
}

func expectTimes(t *testing.T, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("claims at %v, want %v", got, want)
	}
}

func TestSummaryIsClaimedOncePerLocalDayAtTheChosenHour(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		zone        string
		hour        int
		first, last [3]int
		want        []string
	}{
		{
			"Lord Howe, fall back by 30 minutes, hour 1", "Australia/Lord_Howe", 1,
			[3]int{2027, 4, 2},
			[3]int{2027, 4, 5},
			[]string{"2027-04-02 01:00", "2027-04-03 01:00", "2027-04-04 01:00", "2027-04-05 01:00"},
		},
		{
			"Lord Howe, fall back by 30 minutes, hour 2", "Australia/Lord_Howe", 2,
			[3]int{2027, 4, 2},
			[3]int{2027, 4, 5},
			[]string{"2027-04-02 02:00", "2027-04-03 02:00", "2027-04-04 02:00", "2027-04-05 02:00"},
		},
		{
			"Lord Howe, spring forward by 30 minutes", "Australia/Lord_Howe", 2,
			[3]int{2027, 10, 3},
			[3]int{2027, 10, 3},
			[]string{"2027-10-03 02:30"},
		},
		{
			"Apia skips a day", "Pacific/Apia", 7,
			[3]int{2011, 12, 28},
			[3]int{2011, 12, 31},
			[]string{"2011-12-28 07:00", "2011-12-29 07:00", "2011-12-31 07:00"},
		},
		{
			"Santiago, midnight does not exist on the 6th", "America/Santiago", 0,
			[3]int{2026, 9, 4},
			[3]int{2026, 9, 8},
			[]string{"2026-09-04 00:00", "2026-09-05 00:00", "2026-09-06 01:00", "2026-09-07 00:00", "2026-09-08 00:00"},
		},
		{
			"Santiago, hour 1 around the same change", "America/Santiago", 1,
			[3]int{2026, 9, 4},
			[3]int{2026, 9, 8},
			[]string{"2026-09-04 01:00", "2026-09-05 01:00", "2026-09-06 01:00", "2026-09-07 01:00", "2026-09-08 01:00"},
		},
		{
			"Santiago, hour 0 when the fall back is at midnight", "America/Santiago", 0,
			[3]int{2027, 4, 2},
			[3]int{2027, 4, 6},
			[]string{"2027-04-02 00:00", "2027-04-03 00:00", "2027-04-04 00:00", "2027-04-05 00:00", "2027-04-06 00:00"},
		},
		{
			"Santiago, hour 23 when the fall back is at midnight", "America/Santiago", 23,
			[3]int{2027, 4, 2},
			[3]int{2027, 4, 6},
			[]string{"2027-04-02 23:00", "2027-04-03 23:00", "2027-04-04 23:00", "2027-04-05 23:00", "2027-04-06 23:00"},
		},
		{
			"Kathmandu, 45 minutes off the hour", "Asia/Kathmandu", 7,
			[3]int{2027, 6, 1},
			[3]int{2027, 6, 3},
			[]string{"2027-06-01 07:00", "2027-06-02 07:00", "2027-06-03 07:00"},
		},
		{
			"New York, the hour that spring forward skips", "America/New_York", 2,
			[3]int{2027, 3, 13},
			[3]int{2027, 3, 15},
			[]string{"2027-03-13 02:00", "2027-03-14 03:00", "2027-03-15 02:00"},
		},
		{
			"New York, the hour that fall back repeats", "America/New_York", 1,
			[3]int{2027, 11, 6},
			[3]int{2027, 11, 8},
			[]string{"2027-11-06 01:00", "2027-11-07 01:00", "2027-11-08 01:00"},
		},
		{
			"Berlin, spring forward", "Europe/Berlin", 2,
			[3]int{2027, 3, 27},
			[3]int{2027, 3, 29},
			[]string{"2027-03-27 02:00", "2027-03-28 03:00", "2027-03-29 02:00"},
		},
		{
			"Berlin, fall back", "Europe/Berlin", 2,
			[3]int{2027, 10, 30},
			[3]int{2027, 11, 1},
			[]string{"2027-10-30 02:00", "2027-10-31 02:00", "2027-11-01 02:00"},
		},
		{
			"a zone at +14", "Pacific/Kiritimati", 7,
			[3]int{2027, 6, 1},
			[3]int{2027, 6, 3},
			[]string{"2027-06-01 07:00", "2027-06-02 07:00", "2027-06-03 07:00"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newSummarySchedule(t)
			user := s.addUser(c.zone, c.hour)
			expectTimes(t, localTimesOf(t, s.scanDays(c.zone, c.first, c.last), user, c.zone), c.want...)
		})
	}
}

func TestSummaryAtSevenInKathmanduIsAQuarterPastOneUTC(t *testing.T) {
	t.Parallel()
	s := newSummarySchedule(t)
	user := s.addUser("Asia/Kathmandu", 7)
	claims := s.scanDays("Asia/Kathmandu", [3]int{2027, 6, 1}, [3]int{2027, 6, 2})
	expectTimes(t, localTimesOf(t, claims, user, "UTC"), "2027-06-01 01:15", "2027-06-02 01:15")
}

func TestSummaryTickInTheSameMinuteClaimsOnce(t *testing.T) {
	t.Parallel()
	s := newSummarySchedule(t)
	s.addUser("UTC", 7)
	now := time.Date(2027, 6, 1, 7, 0, 0, 0, time.UTC)
	if got := len(s.claimAt(now)); got != 1 {
		t.Fatalf("first tick claimed %d", got)
	}
	if got := len(s.claimAt(now)); got != 0 {
		t.Fatalf("second tick claimed %d", got)
	}
}

func TestSummaryCatchUpLastsSixHoursButNeverPastMidnight(t *testing.T) {
	t.Parallel()
	utc := func(day, hour, minute int) time.Time { return time.Date(2027, 6, day, hour, minute, 0, 0, time.UTC) }

	t.Run("a server that is back at 23:30 sends hours 22 and 23", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		s.addUser("UTC", 22)
		s.addUser("UTC", 23)
		s.scan(utc(1, 0, 0), utc(1, 21, 0))
		if got := len(s.claimAt(utc(1, 23, 30))); got != 2 {
			t.Fatalf("claimed %d at 23:30, want 2", got)
		}
	})
	t.Run("a server that is back at 00:30 sends neither", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		s.addUser("UTC", 22)
		s.addUser("UTC", 23)
		s.scan(utc(1, 0, 0), utc(1, 21, 0))
		if got := len(s.claimAt(utc(2, 0, 30))); got != 0 {
			t.Fatalf("claimed %d at 00:30, want 0", got)
		}
	})
	t.Run("hour 7 is caught up until 13:00", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		s.addUser("UTC", 7)
		if got := len(s.claimAt(utc(1, 12, 59))); got != 1 {
			t.Fatalf("claimed %d at 12:59, want 1", got)
		}
	})
	t.Run("hour 7 is not caught up at 13:00", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		s.addUser("UTC", 7)
		if got := len(s.claimAt(utc(1, 13, 0))); got != 0 {
			t.Fatalf("claimed %d at 13:00, want 0", got)
		}
	})
	t.Run("a server down from 06:00 to 14:00 sends nothing that day", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("UTC", 7)
		claims := s.scan(utc(1, 0, 0), utc(1, 6, 0))
		claims = append(claims, s.scan(utc(1, 14, 0), utc(3, 0, 0))...)
		expectTimes(t, localTimesOf(t, claims, user, "UTC"), "2027-06-02 07:00")
	})
}

func TestSummaryTurnedOnInsideTheWindowGoesOutAtTheNextTick(t *testing.T) {
	t.Parallel()
	s := newSummarySchedule(t)
	user := s.addUser("UTC", 7)
	claims := s.scan(time.Date(2027, 6, 1, 8, 30, 0, 0, time.UTC), time.Date(2027, 6, 1, 8, 32, 0, 0, time.UTC))
	expectTimes(t, localTimesOf(t, claims, user, "UTC"), "2027-06-01 08:30")
}

func TestSummaryFrequencies(t *testing.T) {
	t.Parallel()
	t.Run("weekdays skip the weekend of the user's zone, not of UTC", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("Pacific/Auckland", 7)
		s.exec(`UPDATE users SET daily_summary_frequency = 'weekdays' WHERE id = $1`, user)
		claims := s.scanDays("Pacific/Auckland", [3]int{2027, 1, 1}, [3]int{2027, 1, 10})
		expectTimes(t, localTimesOf(t, claims, user, "Pacific/Auckland"),
			"2027-01-01 07:00", "2027-01-04 07:00", "2027-01-05 07:00", "2027-01-06 07:00", "2027-01-07 07:00", "2027-01-08 07:00")
		// The Monday summary goes out while it is still Sunday in UTC.
		for _, claim := range claims {
			if claim.at.UTC().Weekday() == time.Sunday {
				return
			}
		}
		t.Error("no claim was made on a UTC Sunday: the test does not cover the zone offset")
	})
	t.Run("weekly goes out on the chosen weekday only", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("Europe/Berlin", 7)
		s.exec(`UPDATE users SET daily_summary_frequency = 'weekly' WHERE id = $1`, user)
		claims := s.scanDays("Europe/Berlin", [3]int{2027, 6, 1}, [3]int{2027, 6, 21})
		expectTimes(t, localTimesOf(t, claims, user, "Europe/Berlin"), "2027-06-06 07:00", "2027-06-13 07:00", "2027-06-20 07:00")
	})
	t.Run("weekly on the spring forward Sunday goes out at 03:00", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("America/New_York", 2)
		s.exec(`UPDATE users SET daily_summary_frequency = 'weekly' WHERE id = $1`, user)
		claims := s.scanDays("America/New_York", [3]int{2027, 3, 7}, [3]int{2027, 3, 20})
		expectTimes(t, localTimesOf(t, claims, user, "America/New_York"), "2027-03-07 02:00", "2027-03-14 03:00")
	})
	t.Run("weekly on the fall back Sunday goes out once", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("America/New_York", 1)
		s.exec(`UPDATE users SET daily_summary_frequency = 'weekly' WHERE id = $1`, user)
		claims := s.scanDays("America/New_York", [3]int{2027, 10, 31}, [3]int{2027, 11, 13})
		expectTimes(t, localTimesOf(t, claims, user, "America/New_York"), "2027-10-31 01:00", "2027-11-07 01:00")
	})
	t.Run("a changed weekday can give two in one week", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("UTC", 7)
		s.exec(`UPDATE users SET daily_summary_frequency = 'weekly' WHERE id = $1`, user)
		claims := s.scanDays("UTC", [3]int{2027, 6, 6}, [3]int{2027, 6, 6}) // Sunday
		s.exec(`UPDATE users SET daily_summary_weekday = 3 WHERE id = $1`, user)
		claims = append(claims, s.scanDays("UTC", [3]int{2027, 6, 7}, [3]int{2027, 6, 12})...)
		expectTimes(t, localTimesOf(t, claims, user, "UTC"), "2027-06-06 07:00", "2027-06-09 07:00")
	})
	t.Run("a switch from daily to weekly on a Tuesday waits for the weekday", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("Europe/Berlin", 7)
		claims := s.scanDays("Europe/Berlin", [3]int{2027, 6, 1}, [3]int{2027, 6, 1}) // Tuesday
		s.exec(`UPDATE users SET daily_summary_frequency = 'weekly' WHERE id = $1`, user)
		claims = append(claims, s.scanDays("Europe/Berlin", [3]int{2027, 6, 2}, [3]int{2027, 6, 7})...)
		expectTimes(t, localTimesOf(t, claims, user, "Europe/Berlin"), "2027-06-01 07:00", "2027-06-06 07:00")
	})
	t.Run("a weekly summary lost to an outage is not replayed on Monday", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("UTC", 7)
		s.exec(`UPDATE users SET daily_summary_frequency = 'weekly' WHERE id = $1`, user)
		claims := s.scan(time.Date(2027, 6, 5, 0, 0, 0, 0, time.UTC), time.Date(2027, 6, 6, 6, 0, 0, 0, time.UTC))
		claims = append(claims, s.scan(time.Date(2027, 6, 7, 8, 0, 0, 0, time.UTC), time.Date(2027, 6, 8, 0, 0, 0, 0, time.UTC))...)
		expectTimes(t, localTimesOf(t, claims, user, "UTC"))
	})
}

func TestSummaryMinimumGapOfTwelveHours(t *testing.T) {
	t.Parallel()
	t.Run("a zone moved east cannot send twice within 12 hours", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("America/Los_Angeles", 7)
		claims := s.scanDays("America/Los_Angeles", [3]int{2027, 6, 1}, [3]int{2027, 6, 1})
		expectTimes(t, localTimesOf(t, claims, user, "America/Los_Angeles"), "2027-06-01 07:00")
		// In Auckland it is already the 2nd, and 07:00 comes 5 hours after the claim.
		s.exec(`UPDATE users SET daily_summary_time_zone = 'Pacific/Auckland' WHERE id = $1`, user)
		claims = s.scan(claims[0].at.Add(time.Minute), claims[0].at.Add(40*time.Hour))
		expectTimes(t, localTimesOf(t, claims, user, "Pacific/Auckland"), "2027-06-03 07:00")
	})
	t.Run("an hour moved from 23 to 0 loses that day's summary", func(t *testing.T) {
		t.Parallel()
		s := newSummarySchedule(t)
		user := s.addUser("UTC", 23)
		claims := s.scanDays("UTC", [3]int{2027, 6, 1}, [3]int{2027, 6, 1})
		s.exec(`UPDATE users SET daily_summary_hour = 0 WHERE id = $1`, user)
		claims = append(claims, s.scanDays("UTC", [3]int{2027, 6, 2}, [3]int{2027, 6, 3})...)
		expectTimes(t, localTimesOf(t, claims, user, "UTC"), "2027-06-01 23:00", "2027-06-03 00:00")
	})
}

func TestSummaryUsersWhoAreNotDueAreNeverClaimed(t *testing.T) {
	t.Parallel()
	s := newSummarySchedule(t)
	for _, change := range []string{
		`daily_summary = false`,
		`deactivated = true`,
		`notification_mail_confirmed_email = NULL`,
		`notification_mail_confirmed_email = 'other@example.com'`,
		`daily_summary_retry_at = '2027-06-01 12:00+00'`,
		`daily_summary_time_zone = NULL`,
	} {
		s.exec(`UPDATE users SET `+change+` WHERE id = $1`, s.addUser("UTC", 7))
	}
	s.exec(`INSERT INTO users (email, name, password_hash, is_bot, bot_owner_user_id, notification_mail_confirmed_email, daily_summary, daily_summary_time_zone)
	        SELECT 'bot@example.com', 'bot', 'x', true, id, 'bot@example.com', true, 'UTC' FROM users LIMIT 1`)
	if got := s.scan(time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC)); len(got) != 0 {
		t.Fatalf("claimed %d users who are not due", len(got))
	}
	// The wait of a failed mail ends, and the user is due again while the window is open.
	retried := s.claimAt(time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC))
	if len(retried) != 1 {
		t.Fatalf("claimed %d at the end of the wait, want 1", len(retried))
	}
}

func TestSummaryWithAZoneThePlatformDoesNotKnowPausesOnlyThatUser(t *testing.T) {
	t.Parallel()
	s := newSummarySchedule(t)
	broken := s.addUser("UTC", 7)
	s.exec(`UPDATE users SET daily_summary_time_zone = 'Mars/Olympus' WHERE id = $1`, broken)
	fine := s.addUser("UTC", 7)
	claims := s.scanDays("UTC", [3]int{2027, 6, 1}, [3]int{2027, 6, 1})
	expectTimes(t, localTimesOf(t, claims, fine, "UTC"), "2027-06-01 07:00")
	expectTimes(t, localTimesOf(t, claims, broken, "UTC"))
}

func TestSummaryClaimsGoToOneServerEach(t *testing.T) {
	t.Parallel()
	s := newSummarySchedule(t)
	const users = 40
	want := make([]string, 0, users)
	for range users {
		want = append(want, s.addUser("UTC", 7))
	}
	now := time.Date(2027, 6, 1, 7, 0, 0, 0, time.UTC)

	var mu sync.Mutex
	var claimed []string
	var wg sync.WaitGroup
	for range 4 {
		claimer := api.NewSummaryClaimer(s.pool) // each is a server of its own on the one database
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				claim, err := claimer.Claim(context.Background(), now)
				if err != nil {
					t.Error(err)
					return
				}
				if claim == nil {
					return
				}
				mu.Lock()
				claimed = append(claimed, claim.UserID)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	slices.Sort(claimed)
	slices.Sort(want)
	if !slices.Equal(claimed, want) {
		t.Fatalf("%d claims for %d users (some twice or not at all)", len(claimed), users)
	}
}

func TestSummaryReleaseGivesTheClaimBackOnlyWhileItIsTheirs(t *testing.T) {
	t.Parallel()
	s := newSummarySchedule(t)
	user := s.addUser("UTC", 7)
	now := time.Date(2027, 6, 1, 7, 0, 0, 0, time.UTC)
	claim, err := s.claimer.Claim(context.Background(), now)
	if err != nil || claim == nil {
		t.Fatalf("claim: %v %v", claim, err)
	}
	if claim.PrevAt != nil {
		t.Errorf("the first claim replaced %v", claim.PrevAt)
	}
	retryAt := now.Add(5 * time.Minute)
	if err := s.claimer.Release(context.Background(), claim, retryAt); err != nil {
		t.Fatal(err)
	}
	if got := s.claimAt(now.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("claimed during the wait: %v", got)
	}
	if got := s.claimAt(retryAt); len(got) != 1 {
		t.Fatalf("claimed %d once the wait is over, want 1", len(got))
	}

	// A claim that something else replaced since stays as it is.
	claim, err = s.claimer.Claim(context.Background(), now.Add(24*time.Hour))
	if err != nil || claim == nil {
		t.Fatalf("claim of the next day: %v %v", claim, err)
	}
	s.exec(`UPDATE users SET daily_summary_last_at = $2 WHERE id = $1`, user, now.Add(25*time.Hour))
	if err := s.claimer.Release(context.Background(), claim, now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var retries int
	if err := s.pool.QueryRow(context.Background(), `SELECT count(*) FROM users WHERE id = $1 AND daily_summary_retry_at > $2`, user, now.Add(24*time.Hour)).Scan(&retries); err != nil {
		t.Fatal(err)
	}
	if retries != 0 {
		t.Error("a release of a claim that was replaced changed the user")
	}
}
