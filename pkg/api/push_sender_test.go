package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/webpush/pushtest"
)

// pushClock is the clock and the timers of the push sender in a test: retries and summaries wait
// until the test moves time on.
type pushClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []pushTimer
}

type pushTimer struct {
	due time.Time
	run func()
}

func newPushClock() *pushClock {
	return &pushClock{now: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
}

func (c *pushClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *pushClock) After(d time.Duration, run func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timers = append(c.timers, pushTimer{due: c.now.Add(d), run: run})
}

// Advance moves time on and runs the timers that are due, in order.
func (c *pushClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []pushTimer
	kept := c.timers[:0]
	for _, timer := range c.timers {
		if timer.due.After(c.now) {
			kept = append(kept, timer)
		} else {
			due = append(due, timer)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	sort.SliceStable(due, func(i, j int) bool { return due[i].due.Before(due[j].due) })
	for _, timer := range due {
		timer.run()
	}
}

// Pending is the number of timers that wait.
func (c *pushClock) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// pushFixture is a board whose member bob has one browser with push turned on, and a fake push
// service that browser's subscription points at.
type pushFixture struct {
	boardFixture
	*env
	bob      *client
	server   *pushtest.Server
	receiver *pushtest.Receiver
	clock    *pushClock
	card     string
}

func newPushFixture(t *testing.T) pushFixture {
	t.Helper()
	server := pushtest.New(t)
	clock := newPushClock()
	e := newPushEnvWith(t, withOptions(func(o *api.Options) {
		o.PushForTests = &api.PushTestHooks{
			Client: server.TrustedClient(), Now: clock.Now, After: clock.After,
			AllowEndpoint: func(endpoint string) bool { return strings.HasPrefix(endpoint, server.URL+"/") },
		}
	}))
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "Release plan")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_notifications": true})
	fixture := pushFixture{boardFixture: f, env: e, bob: bob, server: server, clock: clock, card: card}
	fixture.receiver = fixture.addBrowser(bob.id)
	return fixture
}

// addBrowser makes a subscription of the user that points at the fake push service. The route
// refuses such an address, so the row is written directly.
func (f pushFixture) addBrowser(userID string) *pushtest.Receiver {
	f.t.Helper()
	receiver := f.server.Subscribe()
	_, err := f.pool.Exec(f.t.Context(),
		`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, label) VALUES ($1, $2, $3, $4, 'Test')`,
		userID, receiver.Subscription.Endpoint, receiver.Subscription.P256dh, receiver.Subscription.Auth)
	if err != nil {
		f.t.Fatal(err)
	}
	return receiver
}

// comment makes a notification for bob, who watches the card.
func (f pushFixture) comment(body string) {
	f.t.Helper()
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/comments", obj{"body": body})
}

// waitForMessages waits until the push service has accepted n requests and returns them.
func (f pushFixture) waitForMessages(n int) []pushtest.Message {
	f.t.Helper()
	var messages []pushtest.Message
	waitForState(f.t, fmt.Sprintf("%d push messages", n), func() (bool, any) {
		messages = f.server.Messages()
		return len(messages) >= n, len(messages)
	})
	if problems := f.server.Problems(); len(problems) > 0 {
		f.t.Fatalf("the push service refused requests: %v", problems)
	}
	return messages
}

func (f pushFixture) expectNoMessage(why string) {
	f.t.Helper()
	settle(f.t, why)
	if messages := f.server.Messages(); len(messages) != 0 {
		f.t.Fatalf("%s: %d messages arrived, first %s", why, len(messages), messages[0].Payload)
	}
}

func payloadOf(t *testing.T, message pushtest.Message) obj {
	t.Helper()
	var payload obj
	if err := json.Unmarshal(message.Payload, &payload); err != nil {
		t.Fatalf("payload %q: %v", message.Payload, err)
	}
	return payload
}

func (f pushFixture) subscriptionRow() (failures int, hasSucceeded, exists bool) {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(),
		`SELECT failures, last_success_at IS NOT NULL FROM push_subscriptions WHERE user_id = $1`, f.bob.id)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		exists = true
		if err := rows.Scan(&failures, &hasSucceeded); err != nil {
			f.t.Fatal(err)
		}
	}
	return failures, hasSucceeded, exists
}

func (f pushFixture) deliveryRows(outcome string) int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM notification_deliveries WHERE user_id = $1 AND channel = 'push' AND outcome = $2`, f.bob.id, outcome)
}

// notifyAgain sends the event of the user's latest notification once more, as if it had just been made.
func (f pushFixture) notifyAgain(userID string) {
	f.t.Helper()
	_, err := f.pool.Exec(f.t.Context(),
		`SELECT pg_notify('notification_events', json_build_object('user_id', $1::text, 'notification_id',
		   (SELECT max(id) FROM notifications WHERE user_id = $1::uuid))::text)`, userID)
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestPushDeliversTheNotificationEncryptedToTheSubscribedBrowser(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)

	f.comment("hello")

	messages := f.waitForMessages(1)
	payload := payloadOf(t, messages[0])
	notificationID := f.count(`SELECT max(id) FROM notifications WHERE user_id = $1`, f.bob.id)
	if payload["v"] != float64(1) || payload["user_id"] != f.bob.id || payload["id"] != float64(notificationID) ||
		payload["reason"] != "watching" || payload["only_hidden"] != true || payload["unread"] != float64(f.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, f.bob.id)) ||
		payload["title"] != "owner" || payload["body"] != "commented on WO-1 Release plan (Work)" ||
		payload["url"] != "/b/"+f.boardID+"/c/"+f.card || payload["tag"] != fmt.Sprint("notification-", notificationID) {
		t.Fatalf("payload: %v", payload)
	}
	if _, isSet := payload["channel_id"]; isSet {
		t.Errorf("a card notification has a channel: %v", payload)
	}
	if got := messages[0].Header.Get("TTL"); got != "43200" {
		t.Errorf("TTL = %q, want 12 hours", got)
	}
	if got := messages[0].Header.Get("Urgency"); got != "low" {
		t.Errorf("Urgency = %q, want low for a card update", got)
	}
	waitForState(t, "the delivery to be logged", func() (bool, any) { return f.deliveryRows("sent") == 1, f.deliveryRows("sent") })
	if failures, hasSucceeded, _ := f.subscriptionRow(); failures != 0 || !hasSucceeded {
		t.Errorf("failures %d, succeeded %v", failures, hasSucceeded)
	}
}

func TestPushFollowsTheSwitchesOfTheDesktopNotifications(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_notifications": false})
	f.comment("master switch off")
	f.expectNoMessage("the master switch is off")

	f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_notifications": true, "browser_card_updates": false})
	f.comment("a card update, off")
	f.expectNoMessage("card updates are off")

	// A mention is its own kind.
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/comments", obj{"body": "look @user:" + f.bob.id})
	payload := payloadOf(t, f.waitForMessages(1)[0])
	if payload["reason"] != "mention" {
		t.Fatalf("payload: %v", payload)
	}
	if got := f.server.Messages()[0].Header.Get("Urgency"); got != "high" {
		t.Errorf("Urgency = %q, want high for a mention", got)
	}
}

func TestPushCarriesTheChannelOfAChatMentionAndExpiresInAnHour(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	channel := f.owner.channelNamed("Work")

	f.owner.say(channel, "ping @user:"+f.bob.id)

	messages := f.waitForMessages(1)
	payload := payloadOf(t, messages[0])
	if payload["channel_id"] != channel || payload["url"] != "/" || payload["reason"] != "mention" ||
		payload["body"] != "mentioned you in the chat of Work “ping @bob”" {
		t.Fatalf("payload: %v", payload)
	}
	if got := messages[0].Header.Get("TTL"); got != "43200" {
		t.Errorf("TTL = %q: a mention is not chat", got)
	}
	f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_chat_messages": true})
	f.owner.say(channel, "just talking")
	messages = f.waitForMessages(2)
	var chat *pushtest.Message
	for _, message := range messages {
		if payloadOf(t, message)["reason"] == "chat" {
			chat = &message
		}
	}
	if chat == nil || chat.Header.Get("TTL") != "3600" || chat.Header.Get("Urgency") != "low" {
		t.Fatalf("the chat message: %+v", chat)
	}
}

func TestPushShowsNoTextWhenTheUserHidesIt(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"push_show_text": false})

	f.comment("secret plan")

	payload := payloadOf(t, f.waitForMessages(1)[0])
	if payload["title"] != "Lanes" || payload["body"] != "You have a new notification" || payload["url"] != "/" ||
		payload["user_id"] != f.bob.id || payload["reason"] != "watching" {
		t.Fatalf("payload: %v", payload)
	}
	raw := string(f.server.Messages()[0].Payload)
	for _, leaked := range []string{"Release plan", "Work", "owner", f.card, f.boardID} {
		if strings.Contains(raw, leaked) {
			t.Errorf("%q is in the payload: %s", leaked, raw)
		}
	}
}

func TestPushGoesNeitherToTheActorNorToWhoLostAccessNorToTheDeactivated(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_notifications": true})
	f.addBrowser(f.owner.id)
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/watch", nil)

	f.comment("by the owner") // bob gets it, the actor does not
	f.waitForMessages(1)
	settle(f.t, "a push to the actor")
	if n := len(f.server.Messages()); n != 1 {
		t.Fatalf("%d messages, want the one to bob", n)
	}

	// The event of the same notification again, after bob lost access: the access is checked at send time.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.bob.id, nil)
	f.notifyAgain(f.bob.id)
	settle(f.t, "a push to a user who lost access")
	if n := len(f.server.Messages()); n != 1 {
		t.Fatalf("%d messages after the access was lost", n)
	}

	f.addBoardMember(f.bob, "editor")
	if _, err := f.pool.Exec(t.Context(), `UPDATE users SET deactivated = true WHERE id = $1`, f.bob.id); err != nil {
		t.Fatal(err)
	}
	f.notifyAgain(f.bob.id)
	settle(f.t, "a push to a deactivated user")
	if n := len(f.server.Messages()); n != 1 {
		t.Fatalf("%d messages for a deactivated user", n)
	}
}

func TestPushGoesToNoBot(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	botID := id(f.owner.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"}))
	f.addBrowser(botID)
	if _, err := f.pool.Exec(t.Context(), `UPDATE users SET browser_notifications = true WHERE id = $1`, botID); err != nil {
		t.Fatal(err)
	}
	f.addBoardMember(&client{id: botID, t: t}, "editor")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/members/"+botID, nil)
	if f.count(`SELECT count(*) FROM notifications WHERE user_id = $1`, botID) == 0 {
		t.Fatal("setup: the bot has no notification")
	}

	f.expectNoMessage("a push to a bot")
}

func TestPushDeletesASubscriptionThePushServiceDoesNotKnow(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		f := newPushFixture(t)
		f.server.Script(pushtest.Reply{Status: status})

		f.comment("hello")

		f.waitForMessages(1)
		waitForState(t, "the subscription to be deleted", func() (bool, any) {
			_, _, exists := f.subscriptionRow()
			return !exists, status
		})
		waitForState(t, "the failure to be logged", func() (bool, any) { return f.deliveryRows("failed") == 1, f.deliveryRows("failed") })
		if f.count(`SELECT count(*) FROM push_endpoint_tombstones`) != 0 {
			t.Errorf("status %d: a dead subscription left a tombstone", status)
		}
	}
}

func TestPushRetriesATooManyRequestsAnswerAfterTheTimeItAsksFor(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.server.Script(pushtest.Reply{Status: http.StatusTooManyRequests, RetryAfter: 20 * time.Second})

	f.comment("hello")

	f.waitForMessages(1)
	waitForState(t, "the retry to be scheduled", func() (bool, any) { return f.clock.Pending() == 1, f.clock.Pending() })
	f.clock.Advance(10 * time.Second) // more than the usual 5 seconds, less than the 20 that were asked for
	settle(t, "a retry before Retry-After")
	if n := len(f.server.Messages()); n != 1 {
		t.Fatalf("%d requests before the Retry-After passed", n)
	}
	f.clock.Advance(10 * time.Second)
	f.waitForMessages(2)
	waitForState(t, "the delivery to be logged", func() (bool, any) { return f.deliveryRows("sent") == 1, f.deliveryRows("sent") })
	if f.deliveryRows("failed") != 0 {
		t.Error("a retried delivery was logged as failed")
	}
}

func TestPushGivesUpAfterThreeRetriesOfAServerErrorAndCountsTheFailure(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.server.Script(pushtest.Reply{Status: 500}, pushtest.Reply{Status: 502}, pushtest.Reply{Status: 503}, pushtest.Reply{Status: 500}, pushtest.Reply{Status: 500})

	f.comment("hello")

	f.waitForMessages(1)
	for i, wait := range []time.Duration{5 * time.Second, 30 * time.Second, 3 * time.Minute} {
		waitForState(t, "the retry to be scheduled", func() (bool, any) { return f.clock.Pending() == 1, f.clock.Pending() })
		f.clock.Advance(wait - time.Second)
		settle(t, "a retry too early")
		if n := len(f.server.Messages()); n != i+1 {
			t.Fatalf("%d requests %v into the wait of %v", n, wait-time.Second, wait)
		}
		f.clock.Advance(time.Second)
		f.waitForMessages(i + 2)
	}
	waitForState(t, "the failure to be logged", func() (bool, any) { return f.deliveryRows("failed") == 1, f.deliveryRows("failed") })
	if f.clock.Pending() != 0 || len(f.server.Messages()) != 4 {
		t.Errorf("%d timers, %d requests: a fourth retry was scheduled", f.clock.Pending(), len(f.server.Messages()))
	}
	if failures, _, exists := f.subscriptionRow(); !exists || failures != 1 {
		t.Errorf("failures %d, exists %v", failures, exists)
	}
}

func TestPushDeletesASubscriptionAfterTenFailuresInARow(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	if _, err := f.pool.Exec(t.Context(), `UPDATE push_subscriptions SET failures = 9`); err != nil {
		t.Fatal(err)
	}
	f.server.Script(pushtest.Reply{Status: http.StatusBadRequest})

	f.comment("hello")

	waitForState(t, "the subscription to be deleted", func() (bool, any) {
		_, _, exists := f.subscriptionRow()
		return !exists, nil
	})
}

func TestPushDoesNotFollowARedirect(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.server.Script(pushtest.Reply{Status: http.StatusFound, Location: "https://127.0.0.1:1/elsewhere"})

	f.comment("hello")

	f.waitForMessages(1)
	waitForState(t, "the failure to be logged", func() (bool, any) { return f.deliveryRows("failed") == 1, f.deliveryRows("failed") })
	settle(t, "a request after the redirect")
	if n := len(f.server.Messages()); n != 1 {
		t.Fatalf("%d requests", n)
	}
	if f.clock.Pending() != 0 {
		t.Error("a redirect was scheduled for a retry")
	}
}

func TestPushLimitsABrowserToABurstAndThenSumsUpWhatWasHeldBack(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	for i := range 12 {
		f.comment(fmt.Sprint("comment ", i))
	}

	f.waitForMessages(10)
	waitForState(t, "two notifications to be dropped", func() (bool, any) { return f.deliveryRows("dropped") == 2, f.deliveryRows("dropped") })
	waitForState(t, "the summary to be scheduled", func() (bool, any) { return f.clock.Pending() == 1, f.clock.Pending() })
	settle(t, "an eleventh push")
	if n := len(f.server.Messages()); n != 10 {
		t.Fatalf("%d messages, want the burst of 10", n)
	}

	f.clock.Advance(6 * time.Second)

	messages := f.waitForMessages(11)
	var summaries []obj
	for _, message := range messages {
		if payload := payloadOf(t, message); payload["tag"] == "summary" {
			summaries = append(summaries, payload)
		}
	}
	if len(summaries) != 1 || summaries[0]["body"] != "2 more notifications" || summaries[0]["user_id"] != f.bob.id {
		t.Fatalf("summaries: %v", summaries)
	}
}

// queuedRetry makes a push whose first attempt fails, so that a retry waits for the clock, and
// returns once it does: the state of a message that was queued before something changed.
func (f pushFixture) queuedRetry() {
	f.t.Helper()
	f.server.Script(pushtest.Reply{Status: http.StatusServiceUnavailable})
	f.comment("hello")
	f.waitForMessages(1)
	waitForState(f.t, "the retry to be scheduled", func() (bool, any) { return f.clock.Pending() == 1, f.clock.Pending() })
}

// TestAQueuedPushDoesNotOutliveARevocation: access, the account, the device and the sessions are
// checked again before every attempt, retries included.
func TestAQueuedPushDoesNotOutliveARevocation(t *testing.T) {
	t.Parallel()
	revocations := []struct {
		name   string
		revoke func(f pushFixture)
	}{
		{"access to the board lost", func(f pushFixture) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.bob.id, nil)
		}},
		{"account deactivated", func(f pushFixture) {
			if _, err := f.pool.Exec(f.t.Context(), `UPDATE users SET deactivated = true WHERE id = $1`, f.bob.id); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"device removed from another device", func(f pushFixture) {
			var id string
			if err := f.pool.QueryRow(f.t.Context(), `SELECT id FROM push_subscriptions WHERE user_id = $1`, f.bob.id).Scan(&id); err != nil {
				f.t.Fatal(err)
			}
			f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/push-subscriptions/"+id, nil)
		}},
		{"password changed", func(f pushFixture) {
			f.bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "a-new-password", "current_password": f.bob.password})
		}},
		{"session expired", func(f pushFixture) {
			for _, statement := range []string{
				`UPDATE push_subscriptions SET session_id = (SELECT id FROM sessions WHERE user_id = $1) WHERE user_id = $1`,
				`UPDATE sessions SET expires_at = now() - interval '1 minute' WHERE user_id = $1`,
			} {
				if _, err := f.pool.Exec(f.t.Context(), statement, f.bob.id); err != nil {
					f.t.Fatal(err)
				}
			}
		}},
		{"signed out everywhere", func(f pushFixture) {
			f.bob.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{})
		}},
		{"notification read", func(f pushFixture) {
			f.bob.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
		}},
		{"notifications turned off", func(f pushFixture) {
			f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_notifications": false})
		}},
		{"the kind turned off", func(f pushFixture) {
			f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_card_updates": false})
		}},
		{"push turned off by the admin", func(f pushFixture) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"push_enabled": false})
		}},
	}
	for _, revocation := range revocations {
		t.Run(revocation.name, func(t *testing.T) {
			t.Parallel()
			f := newPushFixture(t)
			f.queuedRetry()

			revocation.revoke(f)
			f.clock.Advance(5 * time.Second)

			settle(t, "a retry after the revocation")
			if n := len(f.server.Messages()); n != 1 {
				t.Fatalf("%d requests, the retry was sent after %s", n, revocation.name)
			}
		})
	}
}

func TestARetryUsesThePreferencesOfTheMomentItIsSent(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.queuedRetry()

	f.bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"push_show_text": false})
	f.clock.Advance(5 * time.Second)

	messages := f.waitForMessages(2)
	first, retry := payloadOf(t, messages[0]), payloadOf(t, messages[1])
	if first["body"] == "You have a new notification" || retry["body"] != "You have a new notification" || retry["title"] != "Lanes" {
		t.Fatalf("first %v, retry %v", first, retry)
	}
}

func TestOneBadSubscriptionDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	// Older than the good one, so that it comes first: its host is not one the sender may use.
	if _, err := f.pool.Exec(t.Context(),
		`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, label, created_at)
		 SELECT user_id, 'https://not-allowed.example.com/x', p256dh, auth, 'Bad', created_at - interval '1 hour' FROM push_subscriptions WHERE user_id = $1`, f.bob.id); err != nil {
		t.Fatal(err)
	}

	f.comment("hello")

	f.waitForMessages(1)
	// The subscription is deleted before its failed delivery is recorded, so wait for both.
	waitForState(t, "the bad subscription to be deleted and its failure recorded", func() (bool, any) {
		left := f.count(`SELECT count(*) FROM push_subscriptions WHERE user_id = $1`, f.bob.id)
		failed := f.deliveryRows("failed")
		return left == 1 && failed == 1, [2]int{left, failed}
	})
}

func TestASummaryTellsOnlyOfWhatIsStillToBeTold(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	for i := range 13 {
		f.comment(fmt.Sprint("comment ", i))
	}
	f.waitForMessages(10)
	waitForState(t, "three notifications to be dropped", func() (bool, any) { return f.deliveryRows("dropped") == 3, f.deliveryRows("dropped") })
	waitForState(t, "the summary to be scheduled", func() (bool, any) { return f.clock.Pending() == 1, f.clock.Pending() })

	// Two of the three held back are read before the summary goes out.
	if _, err := f.pool.Exec(t.Context(),
		`UPDATE notifications SET read_at = now() WHERE id IN (SELECT id FROM notifications WHERE user_id = $1 ORDER BY id DESC LIMIT 2)`, f.bob.id); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(6 * time.Second)

	var summary obj
	waitForState(t, "the summary", func() (bool, any) {
		for _, message := range f.server.Messages() {
			if payload := payloadOf(t, message); payload["tag"] == "summary" {
				summary = payload
			}
		}
		return summary != nil, len(f.server.Messages())
	})
	if summary["body"] != "1 more notification" {
		t.Errorf("summary: %v", summary)
	}
}

func TestNoSummaryIsSentForWhatWasAllRead(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	for i := range 12 {
		f.comment(fmt.Sprint("comment ", i))
	}
	f.waitForMessages(10)
	waitForState(t, "the summary to be scheduled", func() (bool, any) { return f.clock.Pending() == 1, f.clock.Pending() })
	f.bob.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)

	f.clock.Advance(6 * time.Second)

	settle(t, "a summary of what was read")
	if n := len(f.server.Messages()); n != 10 {
		t.Fatalf("%d messages, want the 10 of the burst", n)
	}
}

func TestAMovedSubscriptionStartsWithABucketOfItsOwnAndTheOldSummaryTimerDoesNothing(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	for i := range 12 {
		f.comment(fmt.Sprint("comment ", i))
	}
	f.waitForMessages(10)
	waitForState(t, "the two held back to be dropped", func() (bool, any) { return f.deliveryRows("dropped") == 2, f.deliveryRows("dropped") })
	waitForState(t, "the summary of the first owner to be scheduled", func() (bool, any) { return f.clock.Pending() == 1, f.clock.Pending() })

	// Time passes, but not as far as the timer of the first owner: the timers of the two owners
	// are due at different times, so that each can be seen firing alone.
	f.clock.Advance(3 * time.Second)

	// The browser is taken over by another account (what an explicit move does). The notifications
	// of her own setup (added to the board) are read before her push is on: an event of them that
	// the sender gets late finds them read and sends nothing, which no wait could promise.
	carol := f.env.register("carol")
	f.addBoardMember(carol, "editor")
	carol.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/watch", nil)
	carol.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
	carol.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_notifications": true})
	if _, err := f.pool.Exec(t.Context(), `UPDATE push_subscriptions SET user_id = $1, generation = generation + 1`, carol.id); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		f.comment(fmt.Sprint("for carol ", i))
	}
	f.waitForMessages(20)
	waitForState(t, "two of carol's notifications to be dropped", func() (bool, any) {
		n := f.count(`SELECT count(*) FROM notification_deliveries WHERE user_id = $1 AND outcome = 'dropped'`, carol.id)
		return n == 2, n
	})
	waitForState(t, "the summary of the new owner to be scheduled", func() (bool, any) { return f.clock.Pending() == 2, f.clock.Pending() })

	// The timer of the first owner fires alone: it must not take the summary of the new owner.
	f.clock.Advance(3 * time.Second)
	settle(t, "a summary sent by the timer of the first owner")
	if n := len(f.server.Messages()); n != 20 || f.clock.Pending() != 1 {
		t.Fatalf("%d messages and %d timers after the first owner's timer, want 20 and the new owner's timer still waiting", n, f.clock.Pending())
	}

	f.clock.Advance(3 * time.Second)

	messages := f.waitForMessages(21)
	settle(t, "a second summary, for the first owner")
	var summaries []obj
	for _, message := range f.server.Messages() {
		if payload := payloadOf(t, message); payload["tag"] == "summary" {
			summaries = append(summaries, payload)
		}
	}
	if len(f.server.Messages()) != len(messages) || len(summaries) != 1 || summaries[0]["user_id"] != carol.id {
		t.Fatalf("%d messages, summaries %v: want one summary, for the new owner", len(f.server.Messages()), summaries)
	}
}
