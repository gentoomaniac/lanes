package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

const (
	settingPushEnabled    = "push_enabled"
	settingPushExtraHosts = "push_extra_hosts"
)

// Values of PUSH_ENABLED: empty leaves the default, which follows the public URL.
const (
	pushEnvOn  = "true"
	pushEnvOff = "false"
)

var errPushNeedsHTTPS = badRequest("push_enabled needs a public_url that starts with https://")

func isHTTPS(publicURL string) bool { return strings.HasPrefix(publicURL, "https://") }

// pushEnabled tells whether Web Push is on. Browsers refuse a service worker on plain HTTP (except
// on localhost), so push is also off whenever the public URL is not https.
func (s *Server) pushEnabled(ctx context.Context, q querier) (bool, error) {
	publicURL, err := getSetting(ctx, q, settingPublicURL, s.cfg.PublicURL)
	if err != nil {
		return false, err
	}
	initial := isHTTPS(publicURL)
	switch s.cfg.PushEnabled {
	case pushEnvOn:
		initial = true
	case pushEnvOff:
		initial = false
	}
	enabled, err := getSetting(ctx, q, settingPushEnabled, initial)
	return enabled && isHTTPS(publicURL), err
}

// pushEnabledSetting is the push switch of the settings API. It is not a scalarSetting because its
// default and its validity depend on the public URL, which the same request may change.
type pushEnabledSetting struct{}

func (pushEnabledSetting) settingKey() string { return settingPushEnabled }

func (pushEnabledSetting) load(ctx context.Context, s *Server, q querier, into *serverSettings) error {
	var err error
	into.PushEnabled, err = s.pushEnabled(ctx, q)
	return err
}

func (pushEnabledSetting) validate(*settingsPatch) error { return nil }

func (pushEnabledSetting) isSudoChange(*settingsPatch) bool { return false }

func (pushEnabledSetting) store(ctx context.Context, s *Server, tx pgx.Tx, patch *settingsPatch, userID string) error {
	if patch.PushEnabled == nil {
		return nil
	}
	if *patch.PushEnabled {
		// The request may set the public URL too, and is stored after this one.
		publicURL := s.cfg.PublicURL
		var err error
		if patch.PublicURL != nil {
			publicURL = *patch.PublicURL
		} else if publicURL, err = getSetting(ctx, tx, settingPublicURL, publicURL); err != nil {
			return err
		}
		if !isHTTPS(publicURL) {
			return errPushNeedsHTTPS
		}
	}
	return setSetting(ctx, tx, settingPushEnabled, *patch.PushEnabled, userID)
}

// pushConfig is what the page needs to subscribe: whether push is on and the key to subscribe
// with. key_id tells a browser that its subscription belongs to an older key.
type pushConfig struct {
	Enabled        bool   `json:"enabled"`
	VAPIDPublicKey string `json:"vapid_public_key"`
	KeyID          string `json:"key_id"`
}

func (s *Server) registerPushRoutes() {
	s.routeAuthed("GET /api/me/push/config", s.getPushConfig)
	s.registerPushSubscriptionRoutes()
	s.routeAuthed("POST /api/admin/push/reset-keys", s.resetPushKeys)
}

func (s *Server) getPushConfig(w http.ResponseWriter, r *http.Request, _ *user) error {
	enabled, err := s.pushEnabled(r.Context(), s.db)
	if err != nil || !enabled {
		writeJSON(w, http.StatusOK, pushConfig{})
		return err
	}
	keys, err := s.vapidKeys(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, pushConfig{Enabled: true, VAPIDPublicKey: keys.publicKey, KeyID: keys.keyID})
	return nil
}
