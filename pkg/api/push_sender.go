package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/webpush"
)

// The sender of Web Push notifications, see "Web Push and mail copies" in docs/design.md. It takes
// every notification event from the hub, loads the notification for its recipient at that moment
// (the access check of the bell) and sends it to each of the recipient's browsers. It is best
// effort: a queue in memory, no table, so a crash loses what was queued.
const (
	pushQueueSize = 1000
	pushSenders   = 4
	// pushMaxRetryAfter caps the Retry-After of a push service, which wins over the usual delays
	// of a retry (pushRetryDelays) when it is longer.
	pushMaxRetryAfter = 5 * time.Minute
	// pushBucketBurst and pushBucketRefill are the rate limit of one subscription: a burst of
	// pushBucketBurst notifications, then one every pushBucketRefill.
	pushBucketBurst  = 10
	pushBucketRefill = 6 * time.Second
	// pushMaxFailures failures in a row delete a subscription.
	pushMaxFailures = 10
	// A title and a line that are longer are cut; the payload must fit one push record.
	pushTitleRunes = 100
	pushBodyRunes  = 140
	pushTTLChat    = time.Hour
	pushTTLOthers  = 12 * time.Hour
	// pushSummaryTag replaces an earlier summary on the device.
	pushSummaryTag     = "summary"
	pushHiddenText     = "You have a new notification"
	pushKeyWarningWait = time.Hour
	// pushSweepAbove is how many buckets a new one sweeps the idle ones at.
	pushSweepAbove = 256
	// pushMaxSummaryIDs is how many held back notifications a summary can count.
	pushMaxSummaryIDs  = 200
	pushSendTimeout    = 30 * time.Second
	pushPayloadVersion = 1
)

var pushRetryDelays = [...]time.Duration{5 * time.Second, 30 * time.Second, 3 * time.Minute}

// PushTestHooks replace the parts of the sender that need the outside world, for tests: the client
// (that reaches a fake push service, which the allowlist and the address guard would refuse), the
// clock and the timers of retries and summaries.
type PushTestHooks struct {
	Client *http.Client
	Now    func() time.Time
	// After runs f after d, like time.AfterFunc.
	After func(d time.Duration, f func())
	// AllowEndpoint replaces the allowlist of push services: the fake one is on a loopback address.
	AllowEndpoint func(endpoint string) bool
}

// pushPayload is what the service worker gets, encrypted. UserID lets it check that the push is
// for the account the browser is logged in as.
type pushPayload struct {
	V          int                `json:"v"`
	UserID     string             `json:"user_id"`
	ID         int64              `json:"id"`
	Reason     notificationReason `json:"reason"`
	OnlyHidden bool               `json:"only_hidden"`
	Unread     int                `json:"unread"`
	Title      string             `json:"title"`
	Body       string             `json:"body"`
	URL        string             `json:"url"`
	// ChannelID is set for a chat notification, which opens the chat instead of a page.
	ChannelID string `json:"channel_id,omitempty"`
	Tag       string `json:"tag"`
}

// pushTarget is a subscription as the sender needs it, loaded for one attempt.
type pushTarget struct {
	id, userID, endpoint string
	generation           int64
	p256dh, auth         []byte
}

// pushSend is one message to one subscription, with how often it was tried. It holds ids only:
// access, preferences, keys and the subscription itself are read again for every attempt, so that
// a message that waited in the queue or for a retry never outlives a revocation.
type pushSend struct {
	userID         string
	subscriptionID string
	notificationID int64
	// summaryIDs are the notifications a summary push tells of, which were held back by the rate
	// limit; each attempt counts those that are still to be told of.
	summaryIDs []int64
	retries    int
}

// pushTask is one unit of work of the queue: a notification event to fan out, or a message to send.
type pushTask struct {
	event notificationEvent
	send  *pushSend
}

type pushBucket struct {
	tokens  float64
	updated time.Time
	// dropped are the notifications the bucket refused since the last summary, as many as a summary tells of.
	dropped []int64
	// userID is whose subscription it is, for the summary.
	userID string
	// hasSummary is set while a summary waits for the bucket to refill.
	hasSummary bool
}

type pushDeliverer struct {
	s      *Server
	tasks  chan pushTask
	client *http.Client
	// allowEndpoint replaces the allowlist in tests.
	allowEndpoint func(endpoint string) bool
	now           func() time.Time
	after         func(d time.Duration, f func())

	mu               sync.Mutex
	buckets          map[string]*pushBucket // by subscription id
	signer           *webpush.Signer
	signerIdentity   string
	lastKeyWarningAt time.Time
}

func newPushDeliverer(s *Server, hooks *PushTestHooks) *pushDeliverer {
	d := &pushDeliverer{
		s: s, tasks: make(chan pushTask, pushQueueSize), buckets: map[string]*pushBucket{},
		client: webpush.NewClient(), now: time.Now,
		after: func(delay time.Duration, f func()) { time.AfterFunc(delay, f) },
	}
	if hooks != nil {
		d.client, d.allowEndpoint = hooks.Client, hooks.AllowEndpoint
		if hooks.Now != nil {
			d.now = hooks.Now
		}
		if hooks.After != nil {
			d.after = hooks.After
		}
	}
	return d
}

// start hangs the sender on the hub and runs its workers until ctx ends.
func (d *pushDeliverer) start(ctx context.Context) {
	d.s.hub.onNotification = d.enqueueEvent
	for range pushSenders {
		d.s.workers.start("push sender", func() { d.work(ctx) })
	}
}

func (d *pushDeliverer) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case task := <-d.tasks:
			if task.send != nil {
				d.send(ctx, task.send)
			} else {
				d.fanOut(ctx, task.event)
			}
		}
	}
}

// enqueue never blocks; a full queue drops the task and counts it.
func (d *pushDeliverer) enqueue(task pushTask) {
	select {
	case d.tasks <- task:
	default:
		d.s.metrics.deliveries.WithLabelValues(string(channelPush), string(outcomeDropped)).Inc()
		log.Warn().Msg("the push queue is full, a notification was not sent")
	}
}

func (d *pushDeliverer) enqueueEvent(e notificationEvent) {
	d.enqueue(pushTask{event: e})
}

// pushSessionIsLive is the condition on a push_subscriptions row aliased s: a subscription made
// from a session works only while that session is unexpired, though the expired row stays up to a
// day (the sweep). Subscriptions from before sessions were recorded have none and are exempt.
const pushSessionIsLive = `(s.session_id IS NULL OR EXISTS (SELECT 1 FROM sessions WHERE sessions.id = s.session_id AND sessions.expires_at > now()))`

const pushUserSQL = `SELECT %s FROM users u WHERE u.id = $1 AND NOT u.deactivated AND NOT u.is_bot`

// fanOut queues a message for each browser of the recipient of a notification.
func (d *pushDeliverer) fanOut(ctx context.Context, e notificationEvent) {
	err := d.tryFanOut(ctx, e)
	if err != nil && ctx.Err() == nil {
		log.Error().Err(err).Msg("prepare push notifications")
	}
}

func (d *pushDeliverer) tryFanOut(ctx context.Context, e notificationEvent) error {
	rows, err := d.s.db.Query(ctx,
		`SELECT s.id FROM push_subscriptions s JOIN users u ON u.id = s.user_id
		 WHERE u.id = $1 AND NOT u.deactivated AND NOT u.is_bot AND `+pushSessionIsLive+` ORDER BY s.created_at, s.id`, e.UserID)
	if err != nil {
		return err
	}
	subscriptionIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	// Most users have no subscription: this was the whole cost for them.
	if err != nil || len(subscriptionIDs) == 0 {
		return err
	}
	// Whether the notification is wanted at all is asked once, so that unwanted ones take no token
	// of the rate limit; every attempt asks again.
	message, err := d.compose(ctx, e.UserID, e.NotificationID, nil)
	if err != nil || message == nil {
		return err
	}
	for _, subscriptionID := range subscriptionIDs {
		if d.takeToken(subscriptionID, e.UserID, e.NotificationID) {
			d.enqueue(pushTask{send: &pushSend{userID: e.UserID, subscriptionID: subscriptionID, notificationID: e.NotificationID}})
		} else {
			d.s.recordDelivery(ctx, e.UserID, channelPush, outcomeDropped)
		}
	}
	return nil
}

// compose builds the message from what is true now about the recipient, whatever their browser:
// the user is active and no bot, the push switch is on, and the notification (or, for a summary,
// at least one of those it tells of) is still readable by the user, unread and wanted by their
// current switches. It returns nil when nothing is to be sent any more.
func (d *pushDeliverer) compose(ctx context.Context, userID string, notificationID int64, summaryIDs []int64) (*webpush.Message, error) {
	var columns []string
	for _, column := range notificationSettingColumns {
		columns = append(columns, "u."+column)
	}
	var settings notificationSettings
	err := d.s.db.QueryRow(ctx, fmt.Sprintf(pushUserSQL, strings.Join(columns, ", ")), userID).Scan(settings.fields()...)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !settings.BrowserNotifications) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	enabled, err := d.s.pushEnabled(ctx, d.s.db)
	if err != nil || !enabled {
		return nil, err
	}

	var message webpush.Message
	if summaryIDs != nil {
		count, err := d.countToTellOf(ctx, userID, summaryIDs, settings)
		if err != nil || count == 0 {
			return nil, err
		}
		message, err = summaryMessage(userID, count)
		return &message, err
	}
	frame, err := d.s.newNotificationFrame(ctx, userID, notificationID)
	if err != nil || frame == nil || frame.Notification.IsRead {
		return nil, err
	}
	entry := frame.Notification
	if !isWantedOutsideTheTab(settings, kindOfNotification(entry), entry.Kind == activityChatMentioned) {
		return nil, nil
	}
	message, err = pushMessage(entry, frame.Unread, userID, settings)
	return &message, err
}

// countToTellOf is how many of the notifications are still unread, readable and wanted.
func (d *pushDeliverer) countToTellOf(ctx context.Context, userID string, notificationIDs []int64, settings notificationSettings) (int, error) {
	rows, err := d.s.db.Query(ctx,
		`SELECT `+notificationReasonSQL+`, a.kind FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND n.id = ANY($2) AND n.read_at IS NULL AND `+canReadSQL("n.user_id"), userID, notificationIDs)
	if err != nil {
		return 0, err
	}
	type told struct {
		reason notificationReason
		kind   activityKind
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (told, error) {
		var t told
		return t, row.Scan(&t.reason, &t.kind)
	})
	count := 0
	for _, t := range found {
		if isWantedOutsideTheTab(settings, kindOfNotification(notification{Reason: t.reason}), t.kind == activityChatMentioned) {
			count++
		}
	}
	return count, err
}

// loadTarget reads the subscription of one attempt and what it is sent with: it must still be
// the user's, and its endpoint still allowed. It returns nil when there is nothing to send to.
func (d *pushDeliverer) loadTarget(ctx context.Context, send *pushSend) (*pushTarget, *webpush.Signer, error) {
	var target pushTarget
	err := d.s.db.QueryRow(ctx, `SELECT s.id, s.user_id, s.endpoint, s.p256dh, s.auth, s.generation FROM push_subscriptions s WHERE s.id = $1 AND s.user_id = $2 AND `+pushSessionIsLive,
		send.subscriptionID, send.userID).Scan(&target.id, &target.userID, &target.endpoint, &target.p256dh, &target.auth, &target.generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	extraHosts, err := d.s.pushExtraHosts(ctx, d.s.db)
	if err != nil {
		return nil, nil, err
	}
	if !d.isAllowed(target.endpoint, extraHosts) {
		// The admin removed the host since the subscription was made: it can never be sent to.
		d.deleteSubscription(ctx, target)
		d.s.recordDelivery(ctx, send.userID, channelPush, outcomeFailed)
		return nil, nil, nil
	}
	keys, err := d.s.vapidKeys(ctx)
	if err != nil {
		return nil, nil, err
	}
	subject, err := d.s.pushSubject(ctx)
	if err != nil {
		return nil, nil, err
	}
	return &target, d.signerFor(keys, subject), nil
}

func (d *pushDeliverer) isAllowed(endpoint string, extraHosts []string) bool {
	if d.allowEndpoint != nil {
		return d.allowEndpoint(endpoint)
	}
	return webpush.CheckEndpoint(endpoint, extraHosts) == nil
}

func summaryMessage(userID string, count int) (webpush.Message, error) {
	body := fmt.Sprintf("%d more notifications", count)
	if count == 1 {
		body = "1 more notification"
	}
	raw, err := json.Marshal(pushPayload{V: pushPayloadVersion, UserID: userID, Reason: "summary", Title: "Lanes", Body: body, URL: "/", Tag: pushSummaryTag})
	return webpush.Message{Payload: raw, TTL: pushTTLOthers, Urgency: webpush.UrgencyLow}, err
}

// pushMessage builds the payload once for all browsers of the user. Without push_show_text no
// text of the notification leaves the server.
func pushMessage(entry notification, unread int, userID string, settings notificationSettings) (webpush.Message, error) {
	payload := pushPayload{
		V: pushPayloadVersion, UserID: userID, ID: entry.ID, Reason: entry.Reason, OnlyHidden: settings.BrowserOnlyHidden,
		Unread: unread, Tag: fmt.Sprintf("notification-%d", entry.ID),
	}
	if settings.PushShowText {
		text := textOfNotification(entry)
		payload.Title, payload.Body = clipText(text.Title, pushTitleRunes), clipText(text.Body, pushBodyRunes)
		payload.URL, payload.ChannelID = orDefault(text.Path, "/"), text.ChannelID
	} else {
		payload.Title, payload.Body, payload.URL = "Lanes", pushHiddenText, "/"
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return webpush.Message{}, err
	}
	message := webpush.Message{Payload: raw, TTL: pushTTLOthers, Urgency: webpush.UrgencyLow}
	if entry.Reason == reasonChat {
		message.TTL = pushTTLChat
	}
	switch entry.Reason {
	case reasonMention, reasonAdded:
		message.Urgency = webpush.UrgencyHigh
	case reasonDue:
		message.Urgency = webpush.UrgencyNormal
	}
	return message, nil
}

// pushSubject is the contact the push services get in the VAPID token: the sender address of
// the instance if it can be written to (Apple refuses mailto: addresses at localhost), else the
// public URL, which is https while push is on.
func (s *Server) pushSubject(ctx context.Context) (string, error) {
	fromAddress, err := getSetting(ctx, s.db, settingSMTPFromAddress, s.cfg.SMTPFromAddress)
	if err != nil {
		return "", err
	}
	if address, err := mail.ValidateAddress(fromAddress); err == nil {
		domain := address[strings.LastIndex(address, "@")+1:]
		if strings.Contains(domain, ".") && domain != "localhost" && !strings.HasSuffix(domain, ".localhost") {
			return "mailto:" + address, nil
		}
	}
	publicURL, err := getSetting(ctx, s.db, settingPublicURL, s.cfg.PublicURL)
	return strings.TrimRight(publicURL, "/"), err
}

// signerFor reuses the signer, and with it the tokens it made, while key and contact are the same.
func (d *pushDeliverer) signerFor(keys *vapidKeys, subject string) *webpush.Signer {
	d.mu.Lock()
	defer d.mu.Unlock()
	identity := keys.keyID + "|" + subject
	if d.signer == nil || d.signerIdentity != identity {
		d.signer, d.signerIdentity = webpush.NewSigner(keys.private, subject), identity
	}
	return d.signer
}

// takeToken takes one notification from the bucket of the subscription. When the bucket is empty
// the notification is dropped, and a summary is scheduled for when the bucket has refilled.
func (d *pushDeliverer) takeToken(subscriptionID, userID string, notificationID int64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	bucket := d.buckets[subscriptionID]
	// A bucket of another owner (the subscription moved to another account) is replaced, not
	// taken over: the new owner starts with a full one, and the timer of the old one finds it gone.
	if bucket == nil || bucket.userID != userID {
		d.sweepBuckets(now)
		bucket = &pushBucket{tokens: pushBucketBurst, updated: now, userID: userID}
		d.buckets[subscriptionID] = bucket
	}
	bucket.tokens = min(pushBucketBurst, bucket.tokens+float64(now.Sub(bucket.updated))/float64(pushBucketRefill))
	bucket.updated = now
	if bucket.tokens >= 1 {
		bucket.tokens--
		return true
	}
	if len(bucket.dropped) < pushMaxSummaryIDs {
		bucket.dropped = append(bucket.dropped, notificationID)
	}
	if !bucket.hasSummary {
		bucket.hasSummary = true
		wait := time.Duration((1 - bucket.tokens) * float64(pushBucketRefill))
		d.after(wait, func() { d.sendSummary(subscriptionID, bucket) })
	}
	return false
}

// sweepBuckets forgets the buckets that have been idle long enough to be full again (a new one
// starts full), so that the map follows the browsers in use, not every subscription ever seen:
// a deleted subscription, however it went, leaves nothing behind. The caller holds d.mu.
func (d *pushDeliverer) sweepBuckets(now time.Time) {
	if len(d.buckets) < pushSweepAbove {
		return
	}
	for subscriptionID, bucket := range d.buckets {
		if !bucket.hasSummary && now.Sub(bucket.updated) >= pushBucketBurst*pushBucketRefill {
			delete(d.buckets, subscriptionID)
		}
	}
}

// sendSummary tells the browser how many notifications the rate limit held back. The timer that
// calls it was made for one bucket, and does nothing once another has taken its place.
func (d *pushDeliverer) sendSummary(subscriptionID string, expected *pushBucket) {
	d.mu.Lock()
	bucket := d.buckets[subscriptionID]
	if bucket == nil || bucket != expected || !bucket.hasSummary {
		d.mu.Unlock()
		return
	}
	summary := &pushSend{userID: bucket.userID, subscriptionID: subscriptionID, summaryIDs: bucket.dropped}
	bucket.hasSummary, bucket.dropped = false, nil
	bucket.tokens = max(0, bucket.tokens-1)
	d.mu.Unlock()
	d.enqueue(pushTask{send: summary})
}

// send makes one attempt and handles the answer of the push service.
func (d *pushDeliverer) send(ctx context.Context, send *pushSend) {
	ctx, cancel := context.WithTimeout(ctx, pushSendTimeout)
	defer cancel()
	target, signer, err := d.loadTarget(ctx, send)
	var message *webpush.Message
	if err == nil && target != nil {
		message, err = d.compose(ctx, send.userID, send.notificationID, send.summaryIDs)
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Error().Err(err).Msg("prepare a push notification")
		}
		return
	}
	if target == nil || message == nil {
		return
	}
	sender := webpush.Sender{Client: d.client, Signer: signer}
	result := sender.Send(ctx, webpush.Subscription{Endpoint: target.endpoint, P256dh: target.p256dh, Auth: target.auth}, *message)

	switch result.Outcome {
	case webpush.Delivered:
		d.markDelivered(ctx, send, *target)
	case webpush.Gone:
		d.deleteSubscription(ctx, *target)
		d.s.recordDelivery(ctx, send.userID, channelPush, outcomeFailed)
	case webpush.Retry:
		if send.retries < len(pushRetryDelays) {
			retry := *send
			retry.retries++
			d.after(retryDelay(send.retries, result.RetryAfter), func() { d.enqueue(pushTask{send: &retry}) })
			return
		}
		d.markFailed(ctx, send, *target, result)
	default:
		d.markFailed(ctx, send, *target, result)
	}
}

// retryDelay is the wait before retry number retries+1: the usual delay, or what the push service
// asked for if that is longer, up to a limit.
func retryDelay(retries int, retryAfter time.Duration) time.Duration {
	return max(pushRetryDelays[retries], min(retryAfter, pushMaxRetryAfter))
}

// Everything that follows an answer names the row as the attempt saw it: id, owner, endpoint and
// generation. A device that was renewed, moved to another account or given new keys meanwhile is
// another row for this purpose, and an answer about the earlier one changes nothing of it.
const pushRowAsAttempted = `id = $1 AND user_id = $2 AND endpoint = $3 AND generation = $4`

func (t pushTarget) rowArgs() []any { return []any{t.id, t.userID, t.endpoint, t.generation} }

func (d *pushDeliverer) markDelivered(ctx context.Context, send *pushSend, target pushTarget) {
	if _, err := d.s.db.Exec(ctx, `UPDATE push_subscriptions SET last_success_at = now(), failures = 0 WHERE `+pushRowAsAttempted, target.rowArgs()...); err != nil {
		log.Error().Err(err).Msg("record a delivered push")
	}
	d.s.recordDelivery(ctx, send.userID, channelPush, outcomeSent)
}

// markFailed counts the failure on the subscription, which is deleted after pushMaxFailures in a
// row. Logs name the subscription and the host of the push service, never the endpoint.
func (d *pushDeliverer) markFailed(ctx context.Context, send *pushSend, target pushTarget, result webpush.Result) {
	if _, err := d.s.db.Exec(ctx, `UPDATE push_subscriptions SET failures = failures + 1 WHERE `+pushRowAsAttempted, target.rowArgs()...); err != nil {
		log.Error().Err(err).Msg("count a failed push")
	}
	d.removeIfFailed(ctx, target, pushMaxFailures)
	d.s.recordDelivery(ctx, send.userID, channelPush, outcomeFailed)

	event := log.Warn().Str("subscription", send.subscriptionID).Str("host", hostOf(target.endpoint)).Int("status", result.Status)
	if urlError := (*url.Error)(nil); errors.As(result.Err, &urlError) {
		event = event.AnErr("cause", urlError.Err) // the error of the dial, without the address that was asked for
	}
	event.Msg("push notification failed")
	if result.Status == http.StatusUnauthorized || result.Status == http.StatusForbidden {
		d.warnAboutTheKey()
	}
}

// warnAboutTheKey says, at most once an hour, that a push service refused our VAPID key: after a
// restore from a backup of another instance, say.
func (d *pushDeliverer) warnAboutTheKey() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.now().Sub(d.lastKeyWarningAt) < pushKeyWarningWait {
		return
	}
	d.lastKeyWarningAt = d.now()
	log.Warn().Msg("a push service refused the VAPID key; the subscriptions may belong to another key (see Reset push keys)")
}

// deleteSubscription deletes the row as the attempt saw it.
func (d *pushDeliverer) deleteSubscription(ctx context.Context, target pushTarget) {
	d.removeIfFailed(ctx, target, 0)
}

// removeIfFailed deletes the row as the attempt saw it if it has at least minFailures failures, in
// one statement with the check. Only a deleted row takes its rate limit state with it.
func (d *pushDeliverer) removeIfFailed(ctx context.Context, target pushTarget, minFailures int) {
	deleted, err := d.s.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE `+pushRowAsAttempted+` AND failures >= $5`, append(target.rowArgs(), minFailures)...)
	if err != nil {
		log.Error().Err(err).Msg("delete a push subscription")
	}
	if deleted.RowsAffected() == 0 {
		return
	}
	d.mu.Lock()
	delete(d.buckets, target.id)
	d.mu.Unlock()
}
