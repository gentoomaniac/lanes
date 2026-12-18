package api_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// summaryJob is the summary fixture with the job that sends: bob has a card that is overdue, the
// summary on at 07:00 UTC, and the clock is 12:00, inside the window of 6 hours.
type summaryJob struct {
	*summaryContent
	runner *api.SummaryRunner
}

func newSummaryJob(t *testing.T) summaryJob {
	t.Helper()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Late card", at(c, -time.Hour))
	return summaryJob{summaryContent: c, runner: api.NewSummaryRunner(c.pool, config.Config{})}
}

func (j summaryJob) runAt(now time.Time) {
	j.t.Helper()
	if err := j.runner.RunAt(j.t.Context(), now); err != nil {
		j.t.Fatal(err)
	}
}

func (j summaryJob) deliveries(outcome string) int {
	return j.count(`SELECT count(*) FROM notification_deliveries WHERE user_id = $1 AND channel = 'summary' AND outcome = $2`, j.bob.id, outcome)
}

// isClaimed says whether a summary of the day is on record for bob.
func (j summaryJob) isClaimed() bool {
	return j.count(`SELECT count(*) FROM users WHERE id = $1 AND daily_summary_last_at IS NOT NULL`, j.bob.id) == 1
}

func (j summaryJob) retryAt() (retryAt *time.Time) {
	j.t.Helper()
	if err := j.pool.QueryRow(context.Background(), `SELECT daily_summary_retry_at FROM users WHERE id = $1`, j.bob.id).Scan(&retryAt); err != nil {
		j.t.Fatal(err)
	}
	return retryAt
}

func TestSummaryJobMailsEachDueUserOnceADay(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	j.runAt(j.now)
	messages := j.smtp.WaitForMessages(t, 1)
	if len(messages) != 1 || messages[0].To != "bob@example.com" || !strings.Contains(messages[0].Text(t), "Late card") {
		t.Fatalf("messages: %+v", messages)
	}
	for _, header := range []string{"List-Unsubscribe: <https://lanes.example.com/api/notification-mail/unsubscribe-summary?token=", "List-Unsubscribe-Post: List-Unsubscribe=One-Click"} {
		if !strings.Contains(messages[0].Data, header) {
			t.Errorf("the mail lacks %q", header)
		}
	}
	if j.deliveries("sent") != 1 || j.count(`SELECT count(*) FROM notification_deliveries WHERE channel = 'mail'`) != 0 {
		t.Error("the delivery is not logged on the summary channel alone")
	}
	j.runAt(j.now.Add(time.Minute))
	j.runAt(j.now.Add(2 * time.Hour))
	if got := len(j.smtp.Messages()); got != 1 {
		t.Fatalf("%d mails for one day", got)
	}
}

func TestSummaryJobSendsNothingWhenThereIsNothingToSay(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	j.exec(`UPDATE cards SET archived = true`)
	j.runAt(j.now)
	if len(j.smtp.Messages()) != 0 || j.deliveries("sent") != 0 || j.count(`SELECT count(*) FROM notification_deliveries`) != 0 {
		t.Error("an empty summary was sent or logged")
	}
	if !j.isClaimed() {
		t.Error("the day was not used up: a card due at 10:00 would make a second summary")
	}
}

func TestSummaryJobClaimsNothingWhileItCannotSend(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	j.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"daily_summary_enabled": false})
	j.runAt(j.now)
	if j.isClaimed() || len(j.smtp.Messages()) != 0 {
		t.Fatal("the summaries ran with the admin switch off")
	}
	j.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"daily_summary_enabled": true})

	// Without a public address no link could be built.
	j.exec(`DELETE FROM server_settings WHERE key = 'public_url'`)
	j.runAt(j.now)
	if j.isClaimed() || len(j.smtp.Messages()) != 0 {
		t.Fatal("the summaries ran without a public URL")
	}
	j.exec(`INSERT INTO server_settings (key, value) VALUES ('public_url', '"https://lanes.example.com"')`)

	// What was missed is caught up once mail is back, inside the window.
	j.runAt(j.now.Add(time.Minute))
	if got := len(j.smtp.WaitForMessages(t, 1)); got != 1 {
		t.Fatalf("%d mails", got)
	}
}

func TestSummaryJobDoesNothingWithoutMail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	bob := e.register("bob")
	e.exec(`UPDATE users SET daily_summary = true, daily_summary_time_zone = 'UTC', notification_mail_confirmed_email = email WHERE id = $1`, bob.id)
	if err := api.NewSummaryRunner(e.pool, config.Config{}).RunAt(t.Context(), time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if e.count(`SELECT count(*) FROM users WHERE daily_summary_last_at IS NOT NULL`) != 0 {
		t.Error("a summary was claimed while mail is off")
	}
}

func TestSummaryJobTriesAgainAfterATransientFailure(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	j.smtp.RefuseRecipients("451 try later")
	j.runAt(j.now)
	if j.isClaimed() || j.deliveries("failed") != 1 || j.deliveries("sent") != 0 {
		t.Fatalf("the claim was not given back: claimed %v, failed %d", j.isClaimed(), j.deliveries("failed"))
	}
	if retry := j.retryAt(); retry == nil || !retry.Equal(j.now.Add(5*time.Minute)) {
		t.Fatalf("retry at %v, want in 5 minutes", retry)
	}
	if j.count(`SELECT notification_mail_refusals FROM users WHERE id = $1`, j.bob.id) != 0 {
		t.Error("a failure that is no refusal was counted against the address")
	}

	j.runAt(j.now.Add(time.Minute))
	if j.deliveries("failed") != 1 {
		t.Fatal("tried again before the wait was over")
	}
	j.smtp.RefuseRecipients("")
	j.runAt(j.now.Add(5 * time.Minute))
	if j.deliveries("sent") != 1 || j.retryAt() != nil {
		t.Fatalf("sent %d, retry at %v", j.deliveries("sent"), j.retryAt())
	}
}

func TestSummaryJobWaitsAnHourAfterARefusalAndDoesNotPauseTheDigests(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	start := j.now.Add(-4 * time.Hour) // the wait of an hour ends inside the window of the hour
	j.exec(`UPDATE users SET mail_notifications = true WHERE id = $1`, j.bob.id)
	j.smtp.RefuseRecipients("550 no such user")
	j.runAt(start)
	if retry := j.retryAt(); retry == nil || !retry.Equal(start.Add(time.Hour)) {
		t.Fatalf("retry at %v, want in an hour", retry)
	}
	if j.isClaimed() || j.count(`SELECT notification_mail_refusals FROM users WHERE id = $1`, j.bob.id) != 1 {
		t.Fatal("the claim was kept or the refusal not counted")
	}
	if j.count(`SELECT count(*) FROM users WHERE id = $1 AND notification_mail_retry_at IS NULL AND mail_notifications AND daily_summary`, j.bob.id) != 1 {
		t.Fatal("one refusal of the summary paused the digests or switched something off")
	}

	j.smtp.RefuseRecipients("")
	j.runAt(start.Add(time.Hour))
	if j.deliveries("sent") != 1 || j.count(`SELECT notification_mail_refusals FROM users WHERE id = $1`, j.bob.id) != 0 {
		t.Fatal("a sent summary did not reset the refusals")
	}
}

func TestThreeRefusalsOfBothJobsSwitchBothOff(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	digests := api.NewMailDigestRunner(j.pool, config.Config{})
	j.exec(`UPDATE users SET mail_notifications = true, notification_mail_since = now() - interval '2 days' WHERE id = $1`, j.bob.id)
	j.watchedCardWithNews()
	j.smtp.RefuseRecipients("550 no such user")

	j.runAt(j.now)
	j.exec(`UPDATE users SET daily_summary_retry_at = NULL, daily_summary_last_at = NULL, daily_summary_last_date = NULL WHERE id = $1`, j.bob.id)
	j.runAt(j.now)
	if j.count(`SELECT notification_mail_refusals FROM users WHERE id = $1`, j.bob.id) != 2 {
		t.Fatalf("two refusals of the summary were not counted: %d, %d mails, %d failed", j.count(`SELECT notification_mail_refusals FROM users WHERE id = $1`, j.bob.id), len(j.smtp.Messages()), j.deliveries("failed"))
	}
	// The first of them was a day ago, and the digest is refused too.
	j.exec(`UPDATE users SET notification_mail_first_refusal_at = now() - interval '25 hours' WHERE id = $1`, j.bob.id)
	if err := digests.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if j.count(`SELECT count(*) FROM users WHERE id = $1 AND NOT mail_notifications AND NOT daily_summary AND notification_mail_refused_at IS NOT NULL`, j.bob.id) != 1 {
		t.Fatal("the third refusal did not switch both off")
	}
	settings := j.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if settings["mail_refused"] != true || settings["daily_summary"] != false {
		t.Fatalf("settings: %v", settings)
	}
	if j.count(`SELECT count(*) FROM notification_deliveries WHERE outcome = 'dropped'`) != 1 {
		t.Error("giving up is not logged")
	}

	// And a summary that is refused as the third switches the digests off too.
	j.exec(`UPDATE users SET daily_summary = true, mail_notifications = true, notification_mail_refused_at = NULL, notification_mail_refusals = 2,
	        notification_mail_first_refusal_at = now() - interval '25 hours', daily_summary_retry_at = NULL, daily_summary_last_at = NULL,
	        daily_summary_last_date = NULL WHERE id = $1`, j.bob.id)
	j.runAt(j.now.Add(24 * time.Hour))
	if j.count(`SELECT count(*) FROM users WHERE id = $1 AND NOT mail_notifications AND NOT daily_summary`, j.bob.id) != 1 {
		t.Fatal("the third refusal of the summary left the copies on")
	}
}

// watchedCardWithNews makes a notification for bob that the digests would mail.
func (j summaryJob) watchedCardWithNews() {
	j.t.Helper()
	card := j.addCard(j.todo, "Watched card", time.Time{})
	j.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	j.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	j.exec(`UPDATE notifications SET created_at = now() - interval '11 minutes' WHERE mailed_at IS NULL AND read_at IS NULL`)
}

func TestSummaryJobGivesTheClaimBackWhenTheJobsStop(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	ctx, stop := context.WithCancel(t.Context())
	j.smtp.OnRecipient(func() {
		stop()
		time.Sleep(300 * time.Millisecond) // the client closes the connection before the server answers
	})
	if err := j.runner.RunAt(ctx, j.now); err != nil {
		t.Fatal(err)
	}
	if j.isClaimed() || len(j.smtp.Messages()) != 0 || j.retryAt() == nil {
		t.Fatalf("the claim of the mail in flight was not released: claimed %v", j.isClaimed())
	}
}

func TestSummaryIsNotMailedToAnAddressThatChangedMeanwhile(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	j.exec(`UPDATE users SET notification_mail_confirmed_email = 'old@example.com' WHERE id = $1`, j.bob.id)
	j.runAt(j.now)
	if len(j.smtp.Messages()) != 0 || j.isClaimed() {
		t.Fatal("a summary was sent to an address that is not confirmed")
	}
}

func TestSummaryConfirmationStoresTheChoicesAndServesBothFeatures(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	board := createBoard(bob, obj{"title": "Mine"})

	answer := bob.expect(http.StatusConflict, "PATCH", mailSettingsPath, obj{
		"daily_summary": true, "daily_summary_time_zone": "Europe/Berlin", "daily_summary_hour": 9,
		"daily_summary_all_boards": false, "daily_summary_boards": []string{board}, "daily_summary_soon_days": 3,
	})
	if answer["confirmation_sent"] != true {
		t.Fatalf("answer: %v", answer)
	}
	stored := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if stored["daily_summary"] != false || stored["daily_summary_hour"] != float64(9) || stored["daily_summary_time_zone"] != "Europe/Berlin" ||
		stored["daily_summary_all_boards"] != false || stored["daily_summary_soon_days"] != float64(3) || len(boardsOf(stored)) != 1 {
		t.Fatalf("the choices were not stored with the switch off: %v", stored)
	}
	mail := m.smtp.WaitForMessages(t, 1)[0]
	text := mail.Text(t)
	if mail.To != "bob@example.com" || !strings.Contains(text, "for=summary") || !strings.Contains(text, "a summary of your Lanes cards") ||
		!strings.Contains(mail.Data, "Confirm your address for your Lanes summary") {
		t.Fatalf("the confirmation mail: %s", text)
	}

	// The link confirms the address; the page then turns the summary on, and the copies stay off.
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/notification-mail/confirm", obj{"token": m.confirmationTokenIn(1)})
	on := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary": true})
	if on["daily_summary"] != true || on["mail_notifications"] != false || on["daily_summary_hour"] != float64(9) {
		t.Fatalf("turned on: %v", on)
	}
	// One confirmed address serves both.
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	if got := len(m.smtp.Messages()); got != 1 {
		t.Errorf("%d mails: the second feature asked for another confirmation", got)
	}
}

func TestSummaryCannotBeTurnedOnWithoutAZoneOrWhileUnavailable(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary": true})
	if len(m.smtp.Messages()) != 0 {
		t.Error("a refused switch mailed a confirmation")
	}
	m.exec(`UPDATE users SET daily_summary_time_zone = 'Mars/Olympus' WHERE id = $1`, bob.id)
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary": true})

	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["daily_summary_available"] != true {
		t.Fatalf("available: %v", got["daily_summary_available"])
	}
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"daily_summary_enabled": false})
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["daily_summary_available"] != false {
		t.Fatalf("available with the admin switch off: %v", got["daily_summary_available"])
	}
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary": true, "daily_summary_time_zone": "UTC"})
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary": false})

	e := newEnv(t)
	cleo := e.register("cleo")
	cleo.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary": true, "daily_summary_time_zone": "UTC"})
}

func TestSummaryConfirmationsShareTheBudgetOfTheCopies(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	for range 2 {
		bob.expectStatus(http.StatusConflict, "PATCH", mailSettingsPath, obj{"daily_summary": true, "daily_summary_time_zone": "UTC"})
	}
	askForCopies(bob)
	bob.expectStatus(http.StatusTooManyRequests, "PATCH", mailSettingsPath, obj{"daily_summary": true, "daily_summary_time_zone": "UTC"})
	if got := len(m.smtp.WaitForMessages(t, 3)); got != 3 {
		t.Errorf("%d confirmation mails", got)
	}
}

func TestTurningTheSummaryOnForgetsTheRefusalsAndTheWait(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	m.exec(`UPDATE users SET notification_mail_confirmed_email = email, notification_mail_refused_at = now(), notification_mail_refusals = 2,
	        daily_summary_retry_at = now() + interval '1 hour', daily_summary_last_date = '2026-12-18' WHERE id = $1`, bob.id)
	on := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary": true, "daily_summary_time_zone": "UTC"})
	if on["mail_refused"] != false {
		t.Errorf("the refusal message stays: %v", on)
	}
	if m.count(`SELECT count(*) FROM users WHERE id = $1 AND daily_summary_retry_at IS NULL AND notification_mail_refusals = 0
	            AND daily_summary_last_date = '2026-12-18'`, bob.id) != 1 {
		t.Error("the wait and the refusals were not reset, or the last summary was forgotten")
	}
}

func TestSummaryJobServesAtMostItsLimitPerRun(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	for i := range 4 {
		user := j.register("extra" + strconv.Itoa(i))
		j.exec(`UPDATE users SET daily_summary = true, daily_summary_time_zone = 'UTC', notification_mail_confirmed_email = email WHERE id = $1`, user.id)
	}
	j.runner.LimitTo(2)
	for _, served := range []int{2, 4, 5} {
		j.runAt(j.now)
		if got := j.count(`SELECT count(*) FROM users WHERE daily_summary_last_at IS NOT NULL`); got != served {
			t.Fatalf("%d users served, want %d", got, served)
		}
	}
}

func TestSummaryJobDoesNotMailWhoTurnedItOffWithAToken(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	token := createToken(t, j.bob, "script", nil)
	if status, got := j.withToken(token, "PATCH", mailSettingsPath, obj{"daily_summary": false}); status != http.StatusOK || got["daily_summary"] != false {
		t.Fatalf("turning it off with a token: %d %v", status, got)
	}
	j.runAt(j.now)
	if len(j.smtp.Messages()) != 0 || j.isClaimed() {
		t.Fatal("a summary was sent after it was turned off")
	}
}

func TestSummaryJobSkipsWhoseSummaryTakesTooLong(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	lock, err := j.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Exec(context.Background(), `LOCK TABLE cards IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	j.runner.LimitBuildTo(0, 200*time.Millisecond)
	j.runAt(j.now)
	if err := lock.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(j.smtp.Messages()) != 0 || !j.isClaimed() || j.retryAt() != nil {
		t.Fatalf("a slow summary was mailed, given back to be retried or left unclaimed: claimed %v", j.isClaimed())
	}
	j.runAt(j.now.Add(time.Minute))
	if len(j.smtp.Messages()) != 0 {
		t.Fatal("a summary skipped for the day was built again")
	}
	if got := j.runner.JobRuns("too slow"); got != 1 {
		t.Errorf("%v summaries counted as too slow, want 1", got)
	}
}

func TestSummaryJobBuildsAgainInTheNextRunWhenTheBoardsAreChangedWhileItBuilds(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	home := createBoard(j.bob, obj{"title": "Home"})
	homeCard := createCard(j.bob, createList(j.bob, home, "To do"), "On the home board")
	j.settle(at(j.summaryContent, -30*24*time.Hour))
	j.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, homeCard, at(j.summaryContent, -time.Hour))
	j.exec(`INSERT INTO card_members (card_id, user_id) VALUES ($1, $2)`, homeCard, j.bob.id)

	isFirst := true
	j.runner.OnBuilt(func() {
		if isFirst {
			isFirst = false
			j.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_all_boards": false, "daily_summary_boards": []string{home}})
		}
	})
	j.runAt(j.now)
	if len(j.smtp.Messages()) != 0 || j.isClaimed() || j.deliveries("failed") != 0 {
		t.Fatalf("the stale build was mailed or its claim kept: claimed %v", j.isClaimed())
	}
	if retry := j.retryAt(); retry == nil || !retry.Equal(j.now.Add(time.Minute)) {
		t.Fatalf("retry at %v, want in a minute", retry)
	}
	j.runAt(j.now.Add(time.Minute))
	messages := j.smtp.WaitForMessages(t, 1)
	if len(messages) != 1 {
		t.Fatalf("%d mails", len(messages))
	}
	text := messages[0].Text(t)
	expectIn(t, text, "On the home board")
	expectNotIn(t, text, "Late card")
}

func TestSummaryJobDoesNotLetSomeoneWhoKeepsChangingSettingsHoldUpTheOthers(t *testing.T) {
	t.Parallel()
	j := newSummaryJob(t)
	cleo := j.register("cleo")
	j.addBoardMember(cleo, "editor")
	j.exec(`UPDATE users SET daily_summary = true, daily_summary_time_zone = 'UTC', notification_mail_confirmed_email = email WHERE id = $1`, cleo.id)
	j.exec(`INSERT INTO card_members (card_id, user_id) SELECT id, $1 FROM cards`, cleo.id)

	// Every build of anybody finds bob's settings changed, so his never goes through.
	builds, isChurning := 0, true
	j.runner.OnBuilt(func() {
		builds++
		if isChurning {
			j.exec(`UPDATE users SET daily_summary_soon_days = 1 + daily_summary_soon_days % 14 WHERE id = $1`, j.bob.id)
		}
	})
	j.runAt(j.now)
	messages := j.smtp.WaitForMessages(t, 1)
	if len(messages) != 1 || messages[0].To != "cleo@example.com" {
		t.Fatalf("%d mails, the first to %q: the second recipient was not served", len(messages), messages[0].To)
	}
	if builds != 2 {
		t.Fatalf("%d builds in a run of two recipients: the one who keeps changing was built again at once", builds)
	}
	if j.isClaimed() {
		t.Fatal("the claim of the stale build was kept")
	}

	// In a later run he is tried again, and his summary goes out once his settings hold still.
	isChurning = false
	j.runAt(j.now.Add(time.Minute))
	if got := len(j.smtp.WaitForMessages(t, 2)); got != 2 {
		t.Fatalf("%d mails after the later run", got)
	}
}
