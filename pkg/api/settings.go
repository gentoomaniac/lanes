package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/config"
)

// Keys of the server_settings table. A setting that is not stored has the default given where
// it is read, so a fresh database needs no seed rows.
const (
	settingRegistrationMode = "registration_mode"
	settingMaxUploadMB      = "max_upload_mb"
	settingStorageLimitMB   = "storage_limit_mb"
	settingTrelloAPIKey     = "trello_api_key"
	settingLinkPreviews     = "link_previews_enabled"
	settingColorTheme       = "default_color_theme"

	settingLinkPreviewCacheMB = "link_preview_cache_mb"
)

// maxTrelloAPIKeyBytes is generous: Trello keys have 32 characters.
const maxTrelloAPIKeyBytes = 128

// Range of the upload limit setting. nginx has to allow the maximum, see deploy/nginx.conf.
const (
	minUploadMB = 1
	maxUploadMB = 1024
)

// serverSettings is what GET/PATCH /api/admin/settings exchange. New settings (OIDC, SMTP, ...)
// become more fields here, each with its key and default in loadSettings and patchSettings.
type serverSettings struct {
	RegistrationMode string `json:"registration_mode"`
	MaxUploadMB      int    `json:"max_upload_mb"`
	// StorageLimitMB is what each user may keep uploaded, in MiB, unless their own limit says
	// otherwise; 0 is unlimited.
	StorageLimitMB int `json:"storage_limit_mb"`
	// TrelloAPIKey lets people import their Trello account. It is not a secret (it is part of
	// the address of Trello's authorize page), so it is sent back as it is.
	TrelloAPIKey string `json:"trello_api_key"`
	// LinkPreviewsEnabled turns the fetching and showing of link previews on cards on or off.
	LinkPreviewsEnabled bool `json:"link_previews_enabled"`
	// LinkPreviewCacheMB is the size the cache of preview pictures may reach before the least
	// recently used entries are deleted.
	LinkPreviewCacheMB int `json:"link_preview_cache_mb"`
	// DefaultColorTheme is the colour theme of everybody who picked none; empty is Lanes.
	DefaultColorTheme string `json:"default_color_theme"`
	// AuditRetentionDays is how long the audit log keeps its rows; 0 keeps them for ever.
	AuditRetentionDays int `json:"audit_retention_days"`
	// Version and Commit identify the running build and are read only; PATCH ignores them. Only
	// instance admins see them, so that the exact version stays hidden from anyone probing for
	// known bugs.
	Version string `json:"version"`
	Commit  string `json:"commit"`
	mailSettings
	// SMTPPasswordSet tells whether a password is stored; the password itself is never sent.
	SMTPPasswordSet bool `json:"smtp_password_set"`
	oidcSettings
	// OIDCClientSecretSet tells whether a client secret is stored or given by the environment;
	// the secret itself is never sent.
	OIDCClientSecretSet bool `json:"oidc_client_secret_set"`
	// OIDCRedirectURL is the address to register at the provider; empty while there is no public URL.
	OIDCRedirectURL string `json:"oidc_redirect_url"`
	// OIDCEnabled is true while the login button is shown.
	OIDCEnabled bool `json:"oidc_enabled"`
	// The client secrets of Google and GitHub are never sent either; their client ids, the fields the
	// environment fixes and whether the button is shown are.
	GoogleClientID        string   `json:"google_client_id"`
	GoogleClientSecretSet bool     `json:"google_client_secret_set"`
	GoogleEnvFields       []string `json:"google_env_fields"`
	GoogleEnabled         bool     `json:"google_enabled"`
	GitHubClientID        string   `json:"github_client_id"`
	GitHubClientSecretSet bool     `json:"github_client_secret_set"`
	GitHubEnvFields       []string `json:"github_env_fields"`
	GitHubEnabled         bool     `json:"github_enabled"`
	// MailEnabled is false until the SMTP host, sender address and public URL are set.
	MailEnabled bool `json:"mail_enabled"`
}

func (s *Server) registerAdminRoutes() {
	s.routeAuthed("GET /api/admin/settings", s.getSettings)
	s.routeAuthed("PATCH /api/admin/settings", s.patchSettings)
	s.routeAuthed("POST /api/admin/settings/test-mail", s.sendTestMail)
}

// requireInstanceAdmin fails with 403 unless me administers the whole instance.
func requireInstanceAdmin(me *user) error {
	if !me.IsAdmin {
		return errForbidden
	}
	return nil
}

func (s *Server) loadSettings(ctx context.Context, q querier) (serverSettings, error) {
	mode, err := s.registrationMode(ctx, q)
	if err != nil {
		return serverSettings{}, err
	}
	maxUploadMB, err := getSetting(ctx, q, settingMaxUploadMB, s.cfg.MaxUploadMB)
	if err != nil {
		return serverSettings{}, err
	}
	storageLimit, err := getSetting(ctx, q, settingStorageLimitMB, 0)
	if err != nil {
		return serverSettings{}, err
	}
	trelloAPIKey, err := s.trelloAPIKey(ctx, q)
	if err != nil {
		return serverSettings{}, err
	}
	linkPreviews, err := getSetting(ctx, q, settingLinkPreviews, true)
	if err != nil {
		return serverSettings{}, err
	}
	cacheMB, err := getSetting(ctx, q, settingLinkPreviewCacheMB, defaultLinkPreviewCacheMB)
	if err != nil {
		return serverSettings{}, err
	}
	defaultColorTheme, err := s.defaultColorTheme(ctx, q)
	if err != nil {
		return serverSettings{}, err
	}
	auditRetentionDays, err := getSetting(ctx, q, settingAuditRetentionDays, defaultAuditRetentionDays)
	if err != nil {
		return serverSettings{}, err
	}
	mailConfig, err := s.loadMailSettings(ctx, q)
	if err != nil {
		return serverSettings{}, err
	}
	oidcConfig, err := s.loadOIDCSettings(ctx, q)
	if err != nil {
		return serverSettings{}, err
	}
	google, googleClient, err := s.loadClientProvider(ctx, q, googleProviderID)
	if err != nil {
		return serverSettings{}, err
	}
	github, githubClient, err := s.loadClientProvider(ctx, q, githubProviderID)
	return serverSettings{
		Version:             s.cfg.BuildVersion,
		Commit:              s.cfg.BuildCommit,
		DefaultColorTheme:   defaultColorTheme,
		AuditRetentionDays:  auditRetentionDays,
		LinkPreviewsEnabled: linkPreviews,
		LinkPreviewCacheMB:  cacheMB,
		TrelloAPIKey:        trelloAPIKey,
		RegistrationMode:    mode,
		MaxUploadMB:         maxUploadMB,
		StorageLimitMB:      storageLimit,
		mailSettings:        mailConfig,
		SMTPPasswordSet:     mailConfig.Password != "",
		MailEnabled:         mailConfig.isEnabled(),
		oidcSettings:        oidcConfig,
		OIDCClientSecretSet: oidcConfig.ClientSecret != "",
		OIDCRedirectURL:     oidcConfig.redirectURL(),
		OIDCEnabled:         oidcConfig.isEnabled(),

		GoogleClientID:        googleClient.ClientID,
		GoogleClientSecretSet: googleClient.ClientSecret != "",
		GoogleEnvFields:       googleClient.EnvFields,
		GoogleEnabled:         google.isEnabled(),
		GitHubClientID:        githubClient.ClientID,
		GitHubClientSecretSet: githubClient.ClientSecret != "",
		GitHubEnvFields:       githubClient.EnvFields,
		GitHubEnabled:         github.isEnabled(),
	}, err
}

// trelloAPIKey is the key the Trello import uses: the stored setting, or TRELLO_API_KEY.
func (s *Server) trelloAPIKey(ctx context.Context, q querier) (string, error) {
	return getSetting(ctx, q, settingTrelloAPIKey, s.cfg.TrelloAPIKey)
}

func (s *Server) registrationMode(ctx context.Context, q querier) (string, error) {
	return getSetting(ctx, q, settingRegistrationMode, s.cfg.InitialRegistrationMode())
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	settings, err := s.loadSettings(r.Context(), s.db)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, settings)
	return nil
}

func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var body struct {
		RegistrationMode  *string `json:"registration_mode"`
		MaxUploadMB       *int    `json:"max_upload_mb"`
		StorageLimitMB    *int    `json:"storage_limit_mb"`
		TrelloAPIKey      *string `json:"trello_api_key"`
		LinkPreviews      *bool   `json:"link_previews_enabled"`
		LinkPreviewCache  *int    `json:"link_preview_cache_mb"`
		DefaultColorTheme *string `json:"default_color_theme"`
		AuditRetention    *int    `json:"audit_retention_days"`
		mailPatch
		oidcPatch
		googlePatch
		githubPatch
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if m := body.RegistrationMode; m != nil && *m != config.RegistrationOpen && *m != config.RegistrationInvite && *m != config.RegistrationAdmin {
		return badRequest("registration_mode must be open, invite or admin")
	}
	if mb := body.MaxUploadMB; mb != nil && (*mb < minUploadMB || *mb > maxUploadMB) {
		return badRequest(fmt.Sprintf("max_upload_mb must be between %d and %d", minUploadMB, maxUploadMB))
	}
	if mb := body.StorageLimitMB; mb != nil && (*mb < 0 || *mb > maxStorageLimitMB) {
		return badRequest(fmt.Sprintf("storage_limit_mb must be between 0 and %d", maxStorageLimitMB))
	}
	if mb := body.LinkPreviewCache; mb != nil && (*mb < minLinkPreviewCacheMB || *mb > maxLinkPreviewCacheMB) {
		return badRequest(fmt.Sprintf("link_preview_cache_mb must be between %d and %d", minLinkPreviewCacheMB, maxLinkPreviewCacheMB))
	}
	if days := body.AuditRetention; days != nil && (*days < 0 || *days > maxAuditRetentionDays) {
		return badRequest(fmt.Sprintf("audit_retention_days must be between 0 and %d", maxAuditRetentionDays))
	}
	if body.DefaultColorTheme != nil {
		colorTheme, err := normalizeColorTheme(*body.DefaultColorTheme)
		if err != nil {
			return err
		}
		body.DefaultColorTheme = &colorTheme
	}
	if key := body.TrelloAPIKey; key != nil {
		*key = strings.TrimSpace(*key)
		if len(*key) > maxTrelloAPIKeyBytes || strings.ContainsAny(*key, "\r\n\"") {
			return badRequest("the Trello API key is not valid")
		}
	}
	if err := body.mailPatch.validate(); err != nil {
		return err
	}
	if err := body.oidcPatch.validate(); err != nil {
		return err
	}
	oidc := body.oidcPatch.provider()
	clientPatches := []providerPatch{
		clientPatch(body.googlePatch).provider(googleProviderID),
		clientPatch(body.githubPatch).provider(githubProviderID),
	}
	areClientsChanging := false
	for _, patch := range clientPatches {
		if err := patch.trim(); err != nil {
			return err
		}
		areClientsChanging = areClientsChanging || patch.isChanging()
	}

	var updated serverSettings
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		// Mail settings and the public URL decide where reset mails go, the registration mode who
		// may join: a stolen admin cookie must not change them without the password.
		// The OIDC provider decides who gets in, so it needs the password as well, and so does
		// the retention of the audit log, which a thief would shorten to erase their traces.
		if body.RegistrationMode != nil || body.AuditRetention != nil || body.mailPatch.isChanging() || oidc.isChanging() || areClientsChanging {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
		}
		// Provider locks come before the lock of any setting, so that two changes never wait for
		// each other's locks in opposite orders.
		providerPatches := append([]providerPatch{oidc}, clientPatches...)
		isPublicURLChanging := body.mailPatch.PublicURL != nil
		if err := lockProviderChanges(r.Context(), tx, providerPatches, isPublicURLChanging); err != nil {
			return err
		}
		if isPublicURLChanging {
			// The redirect address of every provider changed: no pending login fits any more.
			if _, err := tx.Exec(r.Context(), `DELETE FROM oidc_logins`); err != nil {
				return err
			}
		}
		if body.RegistrationMode != nil {
			if err := setSetting(r.Context(), tx, settingRegistrationMode, *body.RegistrationMode, me.ID); err != nil {
				return err
			}
		}
		if body.MaxUploadMB != nil {
			if err := setSetting(r.Context(), tx, settingMaxUploadMB, *body.MaxUploadMB, me.ID); err != nil {
				return err
			}
		}
		if body.StorageLimitMB != nil {
			if err := setSetting(r.Context(), tx, settingStorageLimitMB, *body.StorageLimitMB, me.ID); err != nil {
				return err
			}
		}
		if body.TrelloAPIKey != nil {
			if err := setSetting(r.Context(), tx, settingTrelloAPIKey, *body.TrelloAPIKey, me.ID); err != nil {
				return err
			}
		}
		if body.LinkPreviews != nil {
			if err := setSetting(r.Context(), tx, settingLinkPreviews, *body.LinkPreviews, me.ID); err != nil {
				return err
			}
		}
		if body.DefaultColorTheme != nil {
			if err := setSetting(r.Context(), tx, settingColorTheme, *body.DefaultColorTheme, me.ID); err != nil {
				return err
			}
		}
		if body.AuditRetention != nil {
			if err := setSetting(r.Context(), tx, settingAuditRetentionDays, *body.AuditRetention, me.ID); err != nil {
				return err
			}
		}
		if body.LinkPreviewCache != nil {
			if err := setSetting(r.Context(), tx, settingLinkPreviewCacheMB, *body.LinkPreviewCache, me.ID); err != nil {
				return err
			}
		}
		if err := body.mailPatch.store(r.Context(), tx, me.ID); err != nil {
			return err
		}
		current, err := s.loadOIDCSettings(r.Context(), tx)
		if err != nil {
			return err
		}
		if err := oidc.refuseEnvFields(current.EnvFields); err != nil {
			return err
		}
		if err := storeProviderSettings(r.Context(), tx, me.ID, oidc); err != nil {
			return err
		}
		for _, patch := range clientPatches {
			_, current, err := s.loadClientProvider(r.Context(), tx, patch.providerID)
			if err != nil {
				return err
			}
			if err := patch.refuseEnvFields(current.EnvFields); err != nil {
				return err
			}
			if err := storeProviderSettings(r.Context(), tx, me.ID, patch); err != nil {
				return err
			}
		}
		updated, err = s.loadSettings(r.Context(), tx)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// getSetting reads one setting, or returns fallback when it was never stored.
func getSetting[T any](ctx context.Context, q querier, key string, fallback T) (T, error) {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM server_settings WHERE key = $1`, key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	value := fallback
	err = json.Unmarshal(raw, &value)
	return value, err
}

// secretSettings are the settings whose value the audit log never keeps, only that it changed.
var secretSettings = map[string]bool{settingSMTPPassword: true, settingOIDCClientSecret: true, clientSettingKey(googleProviderID, "client_secret"): true, clientSettingKey(githubProviderID, "client_secret"): true}

// setSetting stores a setting and records the change, with the old and the new value, in the
// audit log. A setting that was never stored has no old value (null), the default applies then.
// Storing the value it already has records nothing.
func setSetting(ctx context.Context, tx pgx.Tx, key string, value any, userID string) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	// A row lock cannot serialise the first writes of a key that has no row yet, a lock on the
	// key does: the second writer then reads what the first one stored as its old value.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('server_setting:' || $1, 0))`, key); err != nil {
		return err
	}
	var oldRaw []byte
	err = tx.QueryRow(ctx, `SELECT value FROM server_settings WHERE key = $1`, key).Scan(&oldRaw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if _, err = tx.Exec(ctx,
		`INSERT INTO server_settings (key, value, updated_by) VALUES ($1, $2, $3)
		 ON CONFLICT (key) DO UPDATE SET value = $2, updated_at = now(), updated_by = $3`,
		key, raw, userID); err != nil {
		return err
	}
	var oldValue, newValue any
	if oldRaw != nil {
		if err := json.Unmarshal(oldRaw, &oldValue); err != nil {
			return err
		}
	}
	if err := json.Unmarshal(raw, &newValue); err != nil {
		return err
	}
	if oldRaw != nil && reflect.DeepEqual(oldValue, newValue) {
		return nil
	}
	details := auditChange(oldValue, newValue)
	if secretSettings[key] {
		details = auditSecretChanged()
	}
	return recordAudit(ctx, tx, auditEntry{Kind: auditSettingChanged, TargetType: auditTargetSetting, TargetID: key, Details: details})
}
