package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// digestFixture is a board whose member bob has mail copies on, with a confirmed address and the
// default delay of 10 minutes, and a card he watches.
type digestFixture struct {
	mailEnv
	boardFixture
	bob    *client
	card   string
	runner *api.MailDigestRunner
}

func newDigestFixture(t *testing.T) digestFixture {
	t.Helper()
	m := newMailEnv(t)
	f := newBoardFixture(m.env)
	bob := m.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "Release plan")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	// What setting the board up made is not part of the tests, and the copies were turned on long
	// enough ago for anything the tests make to be newer.
	m.exec(`UPDATE notifications SET mailed_at = now()`)
	m.exec(`UPDATE users SET mail_notifications = true, notification_mail_confirmed_email = email,
	        notification_mail_since = now() - interval '2 days' WHERE id = $1`, bob.id)
	return digestFixture{
		mailEnv: m, boardFixture: f, bob: bob, card: card,
		runner: api.NewMailDigestRunner(m.pool, config.Config{}),
	}
}

// comment makes a notification for bob, who watches the card, and returns its id.
func (f digestFixture) comment(body string) {
	f.t.Helper()
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/comments", obj{"body": body})
}

// age makes every pending notification of bob that old.
func (f digestFixture) age(d time.Duration) {
	f.t.Helper()
	f.exec(`UPDATE notifications SET created_at = now() - make_interval(secs => $2) WHERE user_id = $1 AND mailed_at IS NULL`, f.bob.id, d.Seconds())
}

// run is one run of the job, with no wait after a failed mail in the way.
func (f digestFixture) run() {
	f.t.Helper()
	f.exec(`UPDATE users SET notification_mail_retry_at = NULL`)
	f.runWithCooldown()
}

func (f digestFixture) runWithCooldown() {
	f.t.Helper()
	if err := f.runner.Run(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
}

func (f digestFixture) pending() int {
	return f.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND mailed_at IS NULL`, f.bob.id)
}

func (f digestFixture) deliveries(outcome string) int {
	return f.count(`SELECT count(*) FROM notification_deliveries WHERE user_id = $1 AND channel = 'mail' AND outcome = $2`, f.bob.id, outcome)
}

func TestDigestWaitsForTheDelayAndTakesEveryPendingNotification(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("first")
	f.age(11 * time.Minute)
	f.comment("second, still young")

	f.run()
	messages := f.smtp.WaitForMessages(t, 1)
	if len(messages) != 1 || messages[0].To != "bob@example.com" || f.pending() != 0 {
		t.Fatalf("%d messages, %d pending", len(messages), f.pending())
	}
	text := messages[0].Text(t)
	for _, want := range []string{"owner commented on WO-1 Release plan", "Work", "/b/" + f.boardID + "/c/" + f.card} {
		if !strings.Contains(text, want) {
			t.Errorf("the mail lacks %q:\n%s", want, text)
		}
	}
	if !strings.Contains(messages[0].Data, "Subject: 2 new notifications in Lanes") {
		t.Errorf("subject:\n%s", messages[0].Data)
	}
	if f.deliveries("sent") != 1 {
		t.Errorf("%d sent rows in the delivery log", f.deliveries("sent"))
	}

	// The next digest is a delay away, even though a notification is old enough.
	f.comment("third")
	f.age(11 * time.Minute)
	f.run()
	if got := len(f.smtp.Messages()); got != 1 {
		t.Fatalf("a second digest left before the delay since the first was over: %d mails", got)
	}
	f.exec(`UPDATE users SET notification_mail_last_at = now() - interval '11 minutes' WHERE id = $1`, f.bob.id)
	f.run()
	messages = f.smtp.WaitForMessages(t, 2)
	if !strings.Contains(messages[1].Data, "Subject: owner commented on WO-1 Release plan") {
		t.Errorf("a digest of one notification is named by it:\n%s", messages[1].Data)
	}
}

func TestDigestIsNotDueWhileEverythingPendingIsYoung(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("just now")
	f.age(9 * time.Minute)
	f.run()
	if len(f.smtp.Messages()) != 0 || f.pending() != 1 {
		t.Fatalf("a notification below the delay was mailed: %d mails, %d pending", len(f.smtp.Messages()), f.pending())
	}
	f.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_digest_minutes": 5})
	f.run()
	f.smtp.WaitForMessages(t, 1)
}

func TestDigestSendsNothingForWhatTheUserReadMeanwhile(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("seen in the bell")
	f.age(11 * time.Minute)
	f.bob.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
	f.run()
	if len(f.smtp.Messages()) != 0 {
		t.Fatal("a notification that was read was mailed")
	}
}

func TestDigestSkipsTheBacklogOfBeforeTheCopiesWereOnAndOfOverAWeek(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("before")
	f.exec(`UPDATE users SET notification_mail_since = now() WHERE id = $1`, f.bob.id)
	f.age(time.Hour)
	f.run()
	if len(f.smtp.Messages()) != 0 {
		t.Fatal("a notification from before the copies were turned on was mailed")
	}

	f.exec(`UPDATE users SET notification_mail_since = now() - interval '30 days' WHERE id = $1`, f.bob.id)
	f.age(8 * 24 * time.Hour)
	f.run()
	if len(f.smtp.Messages()) != 0 {
		t.Fatal("a notification over 7 days old was mailed")
	}
}

func TestTurningCopiesOffAndOnAgainDropsWhatHappenedMeanwhile(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": false})
	f.comment("while off")
	f.age(time.Hour)
	f.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	f.run()
	if len(f.smtp.Messages()) != 0 {
		t.Fatal("what happened while the copies were off was mailed")
	}
}

func TestDigestFollowsTheKindSwitchesAndNeverMailsChat(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_card_updates": false})
	f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_chat_messages": true})
	channel := f.owner.channelNamed("Work")

	f.comment("a card update, off")
	f.owner.say(channel, "just talking")
	f.age(11 * time.Minute)
	f.run()
	if len(f.smtp.Messages()) != 0 {
		t.Fatal("a card update with its switch off, or a chat message, was mailed")
	}

	f.owner.say(channel, "ping @user:"+f.bob.id)
	f.age(11 * time.Minute)
	f.run()
	text := f.smtp.WaitForMessages(t, 1)[0].Text(t)
	if !strings.Contains(text, "mentioned you in the chat of Work") || strings.Contains(text, "just talking") {
		t.Errorf("only the mention is mailed:\n%s", text)
	}
}

func TestDigestMarksWhatTheUserCannotReadAsHandledForGood(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("secret plans")
	f.age(11 * time.Minute)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.bob.id, nil)

	f.run()
	if len(f.smtp.Messages()) != 0 || f.pending() != 0 {
		t.Fatalf("%d mails, %d pending: a notification of a board the user left is handled without a mail", len(f.smtp.Messages()), f.pending())
	}
	f.addBoardMember(f.bob, "editor")
	f.run()
	if len(f.smtp.Messages()) != 0 {
		t.Fatal("a notification that failed the access check was mailed when the access came back")
	}
}

func TestDigestNeverMailsWhatBecameUnreadableDuringAFailedSend(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	other := createBoard(f.owner, obj{"title": "Other"})
	otherList := createList(f.owner, other, "Todo")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+other+"/members", obj{"user_id": f.bob.id, "role": "editor"})
	otherCard := createCard(f.owner, otherList, "Other card")
	f.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+otherCard+"/watch", nil)
	f.exec(`UPDATE notifications SET mailed_at = now()`)
	f.comment("on Work")
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+otherCard+"/comments", obj{"body": "on Other"})
	f.age(11 * time.Minute)

	f.smtp.RefuseRecipients("451 try later")
	f.run()
	if len(f.smtp.Messages()) != 0 || f.pending() != 2 || f.deliveries("failed") != 1 {
		t.Fatalf("%d mails, %d pending, %d failed", len(f.smtp.Messages()), f.pending(), f.deliveries("failed"))
	}

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.bob.id, nil)
	f.smtp.RefuseRecipients("")
	f.run()
	text := f.smtp.WaitForMessages(t, 1)[0].Text(t)
	if !strings.Contains(text, "Other card") || strings.Contains(text, "Release plan") {
		t.Errorf("the retry must be built from what the user can read now:\n%s", text)
	}
}

func TestDigestCapsTheMailsOfADay(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.exec(`INSERT INTO notification_deliveries (user_id, channel, outcome) SELECT $1, 'mail', 'sent' FROM generate_series(1, 24)`, f.bob.id)
	f.comment("over the cap")
	f.age(11 * time.Minute)
	f.run()
	if len(f.smtp.Messages()) != 0 || f.pending() != 1 {
		t.Fatalf("%d mails, %d pending: at the cap the notification waits", len(f.smtp.Messages()), f.pending())
	}
	f.exec(`UPDATE notification_deliveries SET created_at = now() - interval '25 hours' WHERE id = (SELECT min(id) FROM notification_deliveries)`)
	f.run()
	f.smtp.WaitForMessages(t, 1)
}

func TestUsersWhoCannotBeMailedDoNotUseUpTheBatch(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("pending")
	f.age(11 * time.Minute)
	// Bob comes after every user with no digest yet, and a run takes 200 users.
	f.exec(`UPDATE users SET notification_mail_last_at = now() - interval '1 day' WHERE id = $1`, f.bob.id)
	f.exec(`INSERT INTO users (email, name, password_hash, mail_notifications, notification_mail_confirmed_email, notification_mail_since)
	        SELECT 'other' || i || '@example.com', CASE WHEN i % 2 = 0 THEN 'capped' ELSE 'waiting' END, 'x', true, 'other' || i || '@example.com', now() - interval '2 days'
	        FROM generate_series(1, 402) i`)
	f.exec(`UPDATE users SET email = notification_mail_confirmed_email WHERE name IN ('capped', 'waiting')`)
	f.exec(`INSERT INTO notifications (user_id, activity_id, created_at)
	        SELECT id, (SELECT min(id) FROM activity), now() - interval '1 hour' FROM users WHERE name IN ('capped', 'waiting')`)
	f.exec(`INSERT INTO notification_deliveries (user_id, channel, outcome)
	        SELECT u.id, 'mail', 'sent' FROM users u, generate_series(1, 24) WHERE u.name = 'capped'`)
	f.exec(`UPDATE users SET notification_mail_retry_at = now() + interval '1 hour' WHERE name = 'waiting'`)

	f.runWithCooldown()
	messages := f.smtp.WaitForMessages(t, 1)
	if len(messages) != 1 || messages[0].To != "bob@example.com" {
		t.Fatalf("%d mails, the first to %q: users at the cap or waiting after a failure kept the others out of the batch", len(messages), messages[0].To)
	}
}

func TestTurningTheDigestsOffStopsTheBatchThatIsRunning(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	cleo := f.register("cleo")
	f.addBoardMember(cleo, "editor")
	cleo.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/watch", nil)
	f.exec(`UPDATE notifications SET mailed_at = now()`)
	f.exec(`UPDATE users SET mail_notifications = true, notification_mail_confirmed_email = email,
	        notification_mail_since = now() - interval '2 days' WHERE id = $1`, cleo.id)
	f.comment("for both")
	f.exec(`UPDATE notifications SET created_at = now() - interval '11 minutes' WHERE mailed_at IS NULL`)

	f.smtp.OnRecipient(func() {
		f.exec(`INSERT INTO server_settings (key, value) VALUES ('notification_mail_enabled', 'false')
		        ON CONFLICT (key) DO UPDATE SET value = excluded.value`)
	})
	f.run()
	if got := len(f.smtp.Messages()); got != 1 {
		t.Fatalf("%d mails: the digests were turned off while the first was on its way", got)
	}
	if got := f.count(`SELECT count(*) FROM notifications WHERE mailed_at IS NULL`); got != 1 {
		t.Errorf("%d notifications are pending, want the one of the user who was not mailed", got)
	}
}

func TestDigestRevalidatesTheAccountTheSwitchesAndTheAddress(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"copies turned off":       `UPDATE users SET mail_notifications = false WHERE id = $1`,
		"deactivated":             `UPDATE users SET deactivated = true WHERE id = $1`,
		"the address changed":     `UPDATE users SET email = 'bob@elsewhere.example' WHERE id = $1`,
		"the address unconfirmed": `UPDATE users SET notification_mail_confirmed_email = NULL WHERE id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDigestFixture(t)
			f.comment("pending")
			f.age(11 * time.Minute)
			f.exec(change, f.bob.id)
			f.run()
			if len(f.smtp.Messages()) != 0 {
				t.Fatal("a mail was sent")
			}
		})
	}
}

func TestDigestSendsNothingToBots(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	bot := id(f.bob.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"}))
	f.exec(`UPDATE users SET mail_notifications = true, notification_mail_since = now() - interval '2 days',
	        notification_mail_confirmed_email = email WHERE id = $1`, bot)
	f.exec(`INSERT INTO notifications (user_id, activity_id, created_at) SELECT $1, min(id), now() - interval '1 hour' FROM activity`, bot)
	f.run()
	if len(f.smtp.Messages()) != 0 {
		t.Fatal("a bot got a mail")
	}
}

func TestOnlyAPermanentRefusalOfTheRecipientCountsAndThreeSwitchTheCopiesOff(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("never delivered")
	f.age(11 * time.Minute)

	f.smtp.RefuseRecipients("451 try later")
	for range 5 {
		f.run()
	}
	settings := f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if settings["mail_notifications"] != true || f.pending() != 1 || f.deliveries("failed") != 5 || f.deliveries("dropped") != 0 {
		t.Fatalf("a transient failure counted: %v, %d pending", settings, f.pending())
	}

	// A full mailbox answers with a 5xx as well: three refusals within a day do not give up.
	f.smtp.RefuseRecipients("550 no such user")
	for range 3 {
		f.run()
	}
	if settings := f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); settings["mail_notifications"] != true || f.pending() != 1 {
		t.Fatalf("three refusals in a few minutes switched the copies off: %v", settings)
	}
	f.exec(`UPDATE users SET notification_mail_first_refusal_at = now() - interval '25 hours' WHERE id = $1`, f.bob.id)
	f.run()
	settings = f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if settings["mail_notifications"] != false || settings["mail_refused"] != true || f.pending() != 0 || f.deliveries("dropped") != 1 {
		t.Fatalf("after three refusals: %v, %d pending, %d dropped", settings, f.pending(), f.deliveries("dropped"))
	}

	// Turning them on again forgets it.
	f.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	if settings := f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); settings["mail_refused"] != false {
		t.Errorf("still refused: %v", settings)
	}
	// ...and so does the clock of the refusals: three quick ones are not a day's worth.
	f.exec(`UPDATE users SET notification_mail_first_refusal_at = now() - interval '25 hours', notification_mail_refusals = 2 WHERE id = $1`, f.bob.id)
	f.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": false})
	f.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	f.comment("tried again")
	f.age(11 * time.Minute)
	for range 3 {
		f.run()
	}
	if settings := f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); settings["mail_notifications"] != true {
		t.Fatalf("an old first refusal let three new ones switch the copies off: %v", settings)
	}
}

func TestASuccessfulMailEndsTheCountOfRefusals(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("one")
	f.age(11 * time.Minute)
	f.smtp.RefuseRecipients("550 no such user")
	f.run()
	f.run()
	f.smtp.RefuseRecipients("")
	f.run()
	f.smtp.WaitForMessages(t, 1)
	if f.count(`SELECT count(*) FROM users WHERE id = $1 AND notification_mail_refusals = 0 AND notification_mail_first_refusal_at IS NULL`, f.bob.id) != 1 {
		t.Fatal("a delivery did not end the count of refusals")
	}

	f.comment("two")
	f.age(11 * time.Minute)
	f.exec(`UPDATE users SET notification_mail_last_at = now() - interval '11 minutes' WHERE id = $1`, f.bob.id)
	f.smtp.RefuseRecipients("550 no such user")
	f.run()
	f.exec(`UPDATE users SET notification_mail_first_refusal_at = now() - interval '25 hours' WHERE id = $1`, f.bob.id)
	f.run()
	if settings := f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); settings["mail_notifications"] != true {
		t.Fatalf("the refusals before a delivery still counted: %v", settings)
	}
}

func TestAUserWhoseMailFailedIsLeftAloneForAWhile(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("pending")
	f.age(11 * time.Minute)

	f.smtp.RefuseRecipients("451 try later")
	f.run()
	f.smtp.RefuseRecipients("")
	f.runWithCooldown()
	if len(f.smtp.Messages()) != 0 || f.deliveries("failed") != 1 {
		t.Fatalf("the second run tried again at once: %d mails", len(f.smtp.Messages()))
	}
}

func TestDigestsNeedMailAndTheSwitchOfTheAdmin(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("pending")
	f.age(11 * time.Minute)
	if got := f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["mail_available"] != true {
		t.Fatalf("mail copies are not available: %v", got)
	}

	f.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"notification_mail_enabled": false})
	f.run()
	if got := f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); len(f.smtp.Messages()) != 0 || got["mail_available"] != false {
		t.Fatalf("the admin turned the digests off: %d mails, %v", len(f.smtp.Messages()), got)
	}

	f.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"notification_mail_enabled": true})
	f.run()
	f.smtp.WaitForMessages(t, 1)
}

func TestDigestHasTheHeadersOfAListMail(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("pending")
	f.age(11 * time.Minute)
	f.run()
	data := f.smtp.WaitForMessages(t, 1)[0].Data
	for _, want := range []string{
		"List-Unsubscribe: <https://lanes.example.com/api/notification-mail/unsubscribe?token=",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\n",
		"Auto-Submitted: auto-generated\n", "Precedence: bulk\n", "From: \"Lanes\" <lanes@example.com>\n",
	} {
		if !strings.Contains(data, want) {
			t.Errorf("the mail lacks %q:\n%s", want, data)
		}
	}
	if strings.Contains(data, "Reply-To") {
		t.Error("a Reply-To without smtp_reply_to")
	}
}

func TestDigestSettingsAreTheServersDefaultsUntilStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1, NotificationMailEnabled: "false"}))
	admin := e.register("ada")
	if got := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil); got["notification_mail_enabled"] != false {
		t.Fatalf("NOTIFICATION_MAIL_ENABLED=false is ignored: %v", got["notification_mail_enabled"])
	}
	if got := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"notification_mail_enabled": true}); got["notification_mail_enabled"] != true {
		t.Fatalf("a stored choice must win: %v", got)
	}
}
