package api

import (
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/webpush"
)

const (
	// maxPushSubscriptionsPerUser caps the devices of one account.
	maxPushSubscriptionsPerUser = 10
	// maxPushBodyBytes is far more than a subscription is (about 400 bytes).
	maxPushBodyBytes = 4 << 10
)

var (
	errPushOff            = newError(http.StatusConflict, "push notifications are off")
	errPushDeviceLimit    = &apiError{status: http.StatusConflict, message: "this account has 10 devices with push notifications: remove one first", code: "push_device_limit"}
	errPushEndpointTaken  = &apiError{status: http.StatusConflict, message: "this browser's push subscription belongs to another account", code: "push_endpoint_taken"}
	errPushDeviceRemoved  = &apiError{status: http.StatusGone, message: "this device was turned off from another device", code: "push_device_removed"}
	errPushEndpointFormat = badRequest("endpoint, keys.p256dh and keys.auth must be the subscription of a push service")
)

// pushSubscription is a device of the list in the settings. Neither endpoint nor keys leave the server.
type pushSubscription struct {
	ID            string     `json:"id"`
	Label         string     `json:"label"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	// HasSession is false for a subscription from before sessions were recorded, which only the
	// owner or "sign out all other devices" removes.
	HasSession bool `json:"has_session"`
}

type putPushSubscriptionRequest struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	// OldEndpoint is the endpoint a changed subscription replaces (pushsubscriptionchange); it
	// is only checked against the removed devices.
	OldEndpoint string `json:"old_endpoint"`
	// Move lets the subscription of a browser that another account used move to this one; only
	// the button "Turn on push notifications in this browser" sends it.
	Move bool `json:"move"`
}

type putPushSubscriptionResponse struct {
	ID string `json:"id"`
}

func (s *Server) registerPushSubscriptionRoutes() {
	s.routeAuthed("GET /api/me/push-subscriptions", s.listPushSubscriptions)
	s.handle("PUT /api/me/push-subscriptions", false, s.wrap(s.putPushSubscription, true, fixedLimit(maxPushBodyBytes), s.bodyReadTimeout))
	s.routeAuthed("DELETE /api/me/push-subscriptions/{id}", s.deletePushSubscription)
}

func (s *Server) listPushSubscriptions(w http.ResponseWriter, r *http.Request, me *user) error {
	rows, err := s.db.Query(r.Context(),
		`SELECT id, label, created_at, last_success_at, session_id IS NOT NULL FROM push_subscriptions WHERE user_id = $1 ORDER BY created_at, id`, me.ID)
	if err != nil {
		return err
	}
	subscriptions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pushSubscription])
	if subscriptions == nil {
		subscriptions = []pushSubscription{}
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, subscriptions)
	return nil
}

// pushExtraHosts are the host suffixes the admin added to the known push services.
func (s *Server) pushExtraHosts(ctx context.Context, q querier) ([]string, error) {
	list, err := readSetting[string](ctx, s, q, settingPushExtraHosts)
	if err != nil {
		return nil, err
	}
	return webpush.ParseExtraHosts(list)
}

// decodePushKey reads a key as the browser's toJSON gives it: base64url, with or without padding.
func decodePushKey(encoded string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(encoded, "="))
}

// putPushSubscription saves the subscription of the calling browser, or confirms it: the call is
// idempotent, the page makes it on every load. See "Web Push and mail copies" in docs/design.md for
// the rules (endpoint of another account, tombstones, the race with ending access).
func (s *Server) putPushSubscription(w http.ResponseWriter, r *http.Request, me *user) error {
	var body putPushSubscriptionRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	enabled, err := s.pushEnabled(r.Context(), s.db)
	if err != nil {
		return err
	}
	if !enabled {
		return errPushOff
	}
	extraHosts, err := s.pushExtraHosts(r.Context(), s.db)
	if err != nil {
		return err
	}
	p256dh, errP256dh := decodePushKey(body.Keys.P256dh)
	auth, errAuth := decodePushKey(body.Keys.Auth)
	if _, errPoint := ecdh.P256().NewPublicKey(p256dh); errP256dh != nil || errAuth != nil || errPoint != nil ||
		len(auth) != 16 || len(body.OldEndpoint) > webpush.MaxEndpointLength {
		return errPushEndpointFormat
	}
	if err := webpush.CheckEndpoint(body.Endpoint, extraHosts); err != nil {
		return badRequest(err.Error())
	}
	secret, ok := sessionSecretOf(r)
	if !ok {
		return errUnauthorized
	}

	var id string
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		var err error
		id, err = savePushSubscription(r.Context(), tx, me.ID, secret, pushDevice{
			endpoint: body.Endpoint, oldEndpoint: body.OldEndpoint, p256dh: p256dh, auth: auth,
			label: deviceLabel(r.UserAgent()), canMove: body.Move,
		})
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, putPushSubscriptionResponse{ID: id})
	return nil
}

// pushDevice is a checked subscription, ready to be stored.
type pushDevice struct {
	endpoint, oldEndpoint string
	p256dh, auth          []byte
	label                 string
	// sessionID is the session that made the subscription; it ends with it.
	sessionID string
	// canMove lets the endpoint of another account move to this one.
	canMove bool
}

// savePushSubscription stores the device for the user whose session the cookie value is, and
// returns its id. The session is checked first and stays locked until the commit: the code that
// ends access deletes the sessions first and the subscriptions after, see dropPushSubscriptions.
func savePushSubscription(ctx context.Context, tx pgx.Tx, userID, cookieValue string, device pushDevice) (string, error) {
	sessionID, err := lockLiveSession(ctx, tx, userID, cookieValue)
	if err != nil {
		return "", err
	}
	device.sessionID = sessionID
	if err := lockPushSubscriptions(ctx, tx, userID); err != nil {
		return "", err
	}
	var isRemoved bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM push_endpoint_tombstones WHERE user_id = $1 AND endpoint_hash = ANY($2))`,
		userID, endpointHashes(device.endpoint, device.oldEndpoint)).Scan(&isRemoved); err != nil {
		return "", err
	}
	if isRemoved {
		return "", errPushDeviceRemoved
	}
	if device.oldEndpoint != "" && device.oldEndpoint != device.endpoint {
		return renewPushSubscription(ctx, tx, userID, device)
	}
	return upsertPushSubscription(ctx, tx, userID, device)
}

// renewPushSubscription answers a changed subscription (pushsubscriptionchange): the row of the old
// endpoint gets the new endpoint and keys in place, so that the device keeps its identity and a
// removal that races the renewal (it takes the same lock) removes the device, not just its old
// address. Without a row of this user for the old endpoint (it was removed, or the sender found it
// dead) the device is gone: 410.
func renewPushSubscription(ctx context.Context, tx pgx.Tx, userID string, device pushDevice) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2 FOR UPDATE`, userID, device.oldEndpoint).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errPushDeviceRemoved
	}
	if err != nil {
		return "", err
	}
	// The page may have saved the new endpoint first (its repair PUT): that row is a duplicate of
	// this device, and goes, so that the device keeps the identity a removal knows it by. The
	// endpoint of another account is not taken over.
	var duplicateID, duplicateOwner string
	err = tx.QueryRow(ctx, `SELECT id, user_id FROM push_subscriptions WHERE endpoint = $1 AND id <> $2 FOR UPDATE`, device.endpoint, id).Scan(&duplicateID, &duplicateOwner)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err == nil && duplicateOwner != userID {
		return "", errPushEndpointTaken
	}
	if err == nil {
		// The id the repair PUT answered with stays good for a removal.
		if err := mergePushSubscription(ctx, tx, userID, duplicateID, id); err != nil {
			return "", err
		}
	}
	_, err = tx.Exec(ctx,
		`UPDATE push_subscriptions SET endpoint = $2, p256dh = $3, auth = $4, label = $5, session_id = NULLIF($6, '')::uuid, failures = 0, generation = generation + 1 WHERE id = $1`,
		id, device.endpoint, device.p256dh, device.auth, device.label, device.sessionID)
	if isUniqueViolation(err) {
		// Another account saved the endpoint since it was looked up; the caller's transaction ends
		// with this error, so nothing of the renewal stays.
		return "", errPushEndpointTaken
	}
	return id, err
}

// mergePushSubscription deletes the duplicate row of a device and makes its id, and the ids that
// pointed at it, aliases of the original row.
func mergePushSubscription(ctx context.Context, tx pgx.Tx, userID, duplicateID, originalID string) error {
	if _, err := tx.Exec(ctx, `UPDATE push_subscription_aliases SET subscription_id = $2 WHERE subscription_id = $1`, duplicateID, originalID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1 AND user_id = $2`, duplicateID, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO push_subscription_aliases (alias_id, subscription_id, user_id) VALUES ($1, $2, $3)`, duplicateID, originalID, userID)
	return err
}

// upsertPushSubscription saves the device by its endpoint. The row of another account moves only
// when the person asked for it by name. The session that saves it last owns it, so a device that
// subscribes again from a new session follows that session, and a row from before sessions were
// recorded gets one.
func upsertPushSubscription(ctx context.Context, tx pgx.Tx, userID string, device pushDevice) (string, error) {
	var id string
	err := tx.QueryRow(ctx,
		`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, label, session_id)
		 VALUES ($1, $2, $3, $4, $5, NULLIF($7, '')::uuid)
		 ON CONFLICT (endpoint) DO UPDATE SET user_id = $1, p256dh = $3, auth = $4, label = $5, session_id = NULLIF($7, '')::uuid, failures = 0,
		   generation = push_subscriptions.generation + CASE
		     WHEN push_subscriptions.user_id <> $1 OR push_subscriptions.p256dh <> $3 OR push_subscriptions.auth <> $4 THEN 1 ELSE 0 END,
		   created_at = CASE WHEN push_subscriptions.user_id = $1 THEN push_subscriptions.created_at ELSE now() END,
		   last_success_at = CASE WHEN push_subscriptions.user_id = $1 THEN push_subscriptions.last_success_at END
		 WHERE push_subscriptions.user_id = $1 OR $6
		 RETURNING id`,
		userID, device.endpoint, device.p256dh, device.auth, device.label, device.canMove, device.sessionID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errPushEndpointTaken
	}
	if err != nil {
		return "", err
	}
	var devices int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE user_id = $1`, userID).Scan(&devices); err != nil {
		return "", err
	}
	if devices > maxPushSubscriptionsPerUser {
		return "", errPushDeviceLimit
	}
	return id, nil
}

// lockPushSubscriptions serialises what changes the devices of one account: the cap counts rows,
// which two requests could both pass, and a removal writes a tombstone that a PUT racing it
// must see (or the removed device would be saved again).
func lockPushSubscriptions(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('push_subscriptions:' || $1, 0))`, userID)
	return err
}

// lockLiveSession fails with errUnauthorized unless the cookie value is a live session of the
// user, and locks the session row FOR SHARE, which makes the deletion of the session (a logout, or
// ending all access) wait for the end of the transaction. It returns the session's id.
func lockLiveSession(ctx context.Context, tx pgx.Tx, userID, cookieValue string) (sessionID string, err error) {
	err = tx.QueryRow(ctx,
		`SELECT id FROM sessions WHERE `+secretMatches("$1")+` AND user_id = $2 AND expires_at > now() FOR SHARE`,
		hashToken(cookieValue), userID).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errUnauthorized
	}
	return sessionID, err
}

// endpointHashes are the tombstone keys of the endpoints given; an empty one is left out.
func endpointHashes(endpoints ...string) [][]byte {
	var hashes [][]byte
	for _, endpoint := range endpoints {
		if endpoint != "" {
			sum := sha256.Sum256([]byte(endpoint))
			hashes = append(hashes, sum[:])
		}
	}
	return hashes
}

// deletePushSubscription removes a device of the caller. A removal from another device leaves a
// tombstone, so that the removed browser's next PUT is refused instead of bringing the device
// back; ?self=1 says the browser removes itself (logout, push turned off) and leaves none.
func (s *Server) deletePushSubscription(w http.ResponseWriter, r *http.Request, me *user) error {
	subscriptionID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	isSelf := r.URL.Query().Get("self") == "1"
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		return removePushSubscription(r.Context(), tx, me.ID, subscriptionID, isSelf)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// removePushSubscription deletes a device of the user, and unless the browser removes itself
// leaves the tombstone.
func removePushSubscription(ctx context.Context, tx pgx.Tx, userID, subscriptionID string, isSelf bool) error {
	if err := lockPushSubscriptions(ctx, tx, userID); err != nil {
		return err
	}
	// The id may be one a repair PUT answered with before a renewal merged that row into another.
	err := tx.QueryRow(ctx, `SELECT subscription_id FROM push_subscription_aliases WHERE alias_id = $1 AND user_id = $2`, subscriptionID, userID).Scan(&subscriptionID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var endpoint string
	err = tx.QueryRow(ctx, `DELETE FROM push_subscriptions WHERE id = $1 AND user_id = $2 RETURNING endpoint`,
		subscriptionID, userID).Scan(&endpoint)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil || isSelf {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO push_endpoint_tombstones (user_id, endpoint_hash) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		userID, endpointHashes(endpoint)[0])
	return err
}

// dropPushSubscriptions deletes the user's push subscriptions, no tombstone: whoever ends a
// user's access calls it in the same transaction, after the sessions are deleted (see
// putPushSubscription for why that order matters). A receiver in a browser must not outlive the
// sessions that could have planted it.
func dropPushSubscriptions(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id = $1`, userID)
	return err
}

// deviceLabel names a device for the lists of push subscriptions and sessions from the
// User-Agent: browser and system, no versions. The raw header is a fingerprint and is never kept.
func deviceLabel(userAgent string) string {
	browser := "Browser"
	for _, candidate := range []struct{ marker, name string }{
		{"Edg/", "Edge"},
		{"EdgA/", "Edge"},
		{"OPR/", "Opera"},
		{"FxiOS", "Firefox"},
		{"Firefox/", "Firefox"},
		{"CriOS", "Chrome"},
		{"Chrome/", "Chrome"},
		{"Safari/", "Safari"},
	} {
		if strings.Contains(userAgent, candidate.marker) {
			browser = candidate.name
			break
		}
	}
	for _, candidate := range []struct{ marker, name string }{
		{"iPhone", "iPhone"},
		{"iPad", "iPad"},
		{"Android", "Android"},
		{"Windows", "Windows"},
		{"Mac OS X", "macOS"},
		{"CrOS", "ChromeOS"},
		{"Linux", "Linux"},
	} {
		if strings.Contains(userAgent, candidate.marker) {
			return browser + " on " + candidate.name
		}
	}
	if browser == "Browser" {
		return "Unknown browser"
	}
	return browser
}
