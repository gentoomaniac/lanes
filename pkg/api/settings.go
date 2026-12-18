package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"

	"github.com/jackc/pgx/v5"
)

// Keys of the server_settings table, see setting_defs.go.
const (
	settingRegistrationMode = "registration_mode"
	settingMaxUploadMB      = "max_upload_mb"
	settingStorageLimitMB   = "storage_limit_mb"
	settingTrelloAPIKey     = "trello_api_key"
	settingLinkPreviews     = "link_previews_enabled"
	settingColorTheme       = "default_color_theme"

	settingLinkPreviewCacheMB    = "link_preview_cache_mb"
	settingLinkPreviewImageMaxKB = "link_preview_image_max_kb"

	settingAutomationActionsPerRule = "automation_actions_per_rule"
	settingAutomationRulesPerList   = "automation_rules_per_list"
)

// serverSettings is what GET/PATCH /api/admin/settings answer. A new setting is a field here and
// in settingsPatch, see setting_defs.go.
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
	// LinkPreviewImageMaxKB is the largest picture or icon of a preview that is stored, in KiB;
	// larger ones are left out of the preview.
	LinkPreviewImageMaxKB int `json:"link_preview_image_max_kb"`
	// AutomationActionsPerRule is the most actions a list automation may have when it is saved;
	// rules saved earlier keep running, see "List automation" in docs/design.md.
	AutomationActionsPerRule int `json:"automation_actions_per_rule"`
	// AutomationRulesPerList is the most rules a list may have when a rule is added.
	AutomationRulesPerList int `json:"automation_rules_per_list"`
	// PushEnabled turns Web Push on or off; it is off while the public URL is not https.
	PushEnabled bool `json:"push_enabled"`
	// PushExtraHosts are host suffixes, comma separated, of push services besides the known ones
	// (Google, Mozilla, Apple, Microsoft); empty for none.
	PushExtraHosts string `json:"push_extra_hosts"`
	// NotificationMailEnabled turns the mail copies of notifications (the digests) on or off for
	// everyone; they are sent only while mail is set up.
	NotificationMailEnabled bool `json:"notification_mail_enabled"`
	// DailySummaryEnabled turns the summary email on or off for everyone; it is sent only while
	// mail is set up.
	DailySummaryEnabled bool `json:"daily_summary_enabled"`
	// VAPIDKeyID names the key of the push subscriptions, empty until the first browser asks for
	// it. It is read only; the key itself never leaves the server.
	VAPIDKeyID string `json:"vapid_key_id"`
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
	// OIDCPostLogoutURL is the address to register at the provider for the sign-out; empty while there is no public URL.
	OIDCPostLogoutURL string `json:"oidc_post_logout_url"`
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
	settings := serverSettings{Version: s.cfg.BuildVersion, Commit: s.cfg.BuildCommit}
	for _, field := range scalarSettings {
		if err := field.load(ctx, s, q, &settings); err != nil {
			return serverSettings{}, err
		}
	}
	mailConfig, err := s.loadMailSettings(ctx, q)
	if err != nil {
		return serverSettings{}, err
	}
	oidcConfig, err := s.loadOIDCSettings(ctx, q)
	if err != nil {
		return serverSettings{}, err
	}
	if keys, keyErr := readVAPIDKeys(ctx, q); keyErr != nil {
		return serverSettings{}, keyErr
	} else if keys != nil {
		settings.VAPIDKeyID = keys.keyID
	}
	google, googleClient, err := s.loadClientProvider(ctx, q, googleProviderID)
	if err != nil {
		return serverSettings{}, err
	}
	github, githubClient, err := s.loadClientProvider(ctx, q, githubProviderID)
	settings.mailSettings = mailConfig
	settings.SMTPPasswordSet = mailConfig.Password != ""
	settings.MailEnabled = mailConfig.isEnabled()
	settings.oidcSettings = oidcConfig
	settings.OIDCClientSecretSet = oidcConfig.ClientSecret != ""
	settings.OIDCRedirectURL = oidcConfig.redirectURL()
	settings.OIDCPostLogoutURL = postLogoutURL(oidcConfig.PublicURL)
	settings.OIDCEnabled = oidcConfig.isEnabled()
	settings.GoogleClientID = googleClient.ClientID
	settings.GoogleClientSecretSet = googleClient.ClientSecret != ""
	settings.GoogleEnvFields = googleClient.EnvFields
	settings.GoogleEnabled = google.isEnabled()
	settings.GitHubClientID = githubClient.ClientID
	settings.GitHubClientSecretSet = githubClient.ClientSecret != ""
	settings.GitHubEnvFields = githubClient.EnvFields
	settings.GitHubEnabled = github.isEnabled()
	return settings, err
}

// trelloAPIKey is the key the Trello import uses: the stored setting, or TRELLO_API_KEY.
func (s *Server) trelloAPIKey(ctx context.Context, q querier) (string, error) {
	return readSetting[string](ctx, s, q, settingTrelloAPIKey)
}

func (s *Server) registrationMode(ctx context.Context, q querier) (string, error) {
	return readSetting[string](ctx, s, q, settingRegistrationMode)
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

// settingsPatch is the body of PATCH /api/admin/settings; nil fields stay as they are.
type settingsPatch struct {
	// Code is a current code of the admin's own second step, asked while they have two-step on for
	// the sign-in and mail settings (see requireFreshFactorTx).
	Code                  string  `json:"code"`
	RegistrationMode      *string `json:"registration_mode"`
	MaxUploadMB           *int    `json:"max_upload_mb"`
	StorageLimitMB        *int    `json:"storage_limit_mb"`
	TrelloAPIKey          *string `json:"trello_api_key"`
	LinkPreviewsEnabled   *bool   `json:"link_previews_enabled"`
	LinkPreviewCacheMB    *int    `json:"link_preview_cache_mb"`
	LinkPreviewImageMaxKB *int    `json:"link_preview_image_max_kb"`
	DefaultColorTheme     *string `json:"default_color_theme"`
	AuditRetentionDays    *int    `json:"audit_retention_days"`
	PushEnabled           *bool   `json:"push_enabled"`
	PushExtraHosts        *string `json:"push_extra_hosts"`

	NotificationMailEnabled *bool `json:"notification_mail_enabled"`
	DailySummaryEnabled     *bool `json:"daily_summary_enabled"`

	AutomationActionsPerRule *int `json:"automation_actions_per_rule"`
	AutomationRulesPerList   *int `json:"automation_rules_per_list"`
	mailPatch
	oidcPatch
	googlePatch
	githubPatch
}

func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var body settingsPatch
	if err := readJSON(r, &body); err != nil {
		return err
	}
	for _, field := range scalarSettings {
		if err := field.validate(&body); err != nil {
			return err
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

	// Emptying the claim, turning the admin switch off, and a change of the issuer or of whether
	// the provider works take the right from the admins that a sync made or end their sessions as
	// admin sessions. The admins are locked first (users come before the provider lock, see "Lock
	// plans of the two writers" in docs/design.md), which also makes what an admin does in
	// another request wait for the change, and are found again under the lock.
	isLocalAdminOnlyChange := oidc.isChanging() || areClientsChanging || body.mailPatch.isChanging()
	isChangingGroupAdmins := oidc.isChanging() || body.mailPatch.PublicURL != nil
	var flaggedAdminIDs []string
	plan := func() (txPlan, error) {
		flaggedAdminIDs = nil
		if !isChangingGroupAdmins {
			return txPlan{}, nil
		}
		locks, ids, err := flaggedAdminLocks(r.Context(), s.db)
		flaggedAdminIDs = ids
		return txPlan{Users: locks}, err
	}

	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		return err
	}
	guess, err := s.startCodeGuess(r, me.ID, "admin", body.Code != "")
	if err != nil {
		return err
	}
	var updated serverSettings
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		// The sign-in settings, and the mail settings that decide where the reset mails of a
		// local admin go, are what a group-given admin could use to keep control without the
		// group, so only a local admin changes them. Nor may they shorten the audit log.
		if isLocalAdminOnlyChange {
			if err := s.requireLocalAdminTx(r, tx, me, "change the sign-in or mail settings"); err != nil {
				return err
			}
		} else if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}

		// Mail settings and the public URL decide where reset mails go, the registration mode who
		// may join: a stolen admin cookie must not change them without the password.
		// The OIDC provider decides who gets in, so it needs the password as well, and so does
		// the retention of the audit log, which a thief would shorten to erase their traces.
		isSudoChange := body.mailPatch.isChanging() || oidc.isChanging() || areClientsChanging
		for _, field := range scalarSettings {
			isSudoChange = isSudoChange || field.isSudoChange(&body)
		}
		if isSudoChange {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
		}
		// A provider or a mail address that the attacker controls would sign in as a passwordless
		// local admin through the verified-email link.
		if isLocalAdminOnlyChange {
			if _, err := s.requireFreshFactorTx(r, tx, me, body.Code, aead); err != nil {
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
		if isChangingGroupAdmins {
			if err := requireSameIDs(r.Context(), tx, flaggedAdminIDs, flaggedAdminsQuery); err != nil {
				return err
			}
		}
		// The right of the admin is decided again under the lock: a change that committed while
		// this request waited for it may have ended it.
		if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		if isPublicURLChanging {
			// The redirect address of every provider changed: no pending login fits any more.
			if _, err := tx.Exec(r.Context(), `DELETE FROM oidc_logins`); err != nil {
				return err
			}
		}
		if body.AuditRetentionDays != nil {
			// Compared with the value that stands while the lock of its writers is held (after the
			// provider locks, like every setting lock), so that no concurrent change makes a
			// shortening look like a raise.
			if err := lockSetting(r.Context(), tx, settingAuditRetentionDays); err != nil {
				return err
			}
			days, err := readSetting[int](r.Context(), s, tx, settingAuditRetentionDays)
			if err != nil {
				return err
			}
			// 0 keeps everything, the longest there is.
			if *body.AuditRetentionDays != 0 && (days == 0 || *body.AuditRetentionDays < days) {
				if err := s.requireLocalAdminTx(r, tx, me, "shorten the retention of the audit log"); err != nil {
					return err
				}
			}
		}
		for _, field := range scalarSettings {
			if err := field.store(r.Context(), s, tx, &body, me.ID); err != nil {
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
		if body.RPLogout != nil {
			after, err := s.loadOIDCSettings(r.Context(), tx)
			if err != nil {
				return err
			}
			if err := recordRPLogoutEpoch(r.Context(), tx, after.RPLogout); err != nil {
				return err
			}
			if err := eraseStaleIDTokens(r.Context(), tx); err != nil {
				return err
			}
		}
		if current.GroupsClaim != "" && body.GroupsClaim != nil && *body.GroupsClaim == "" {
			if err := endGroupGrants(r.Context(), tx); err != nil {
				return err
			}
			if err := endGroupAdmins(r.Context(), tx, revokedClaimEmptied, nil); err != nil {
				return err
			}
		}
		if body.GroupsClaim != nil && *body.GroupsClaim != current.GroupsClaim {
			// Another claim may name other groups: the admin sessions made under the old one end.
			if err := startAdminGeneration(r.Context(), tx); err != nil {
				return err
			}
		}
		if current.GroupsGrantAdmin && body.GroupsGrantAdmin != nil && !*body.GroupsGrantAdmin {
			if err := endGroupAdmins(r.Context(), tx, revokedSwitchOff, nil); err != nil {
				return err
			}
			if err := endAdminTarget(r.Context(), tx); err != nil {
				return err
			}
		}
		if isChangingGroupAdmins {
			after, err := s.loadOIDCSettings(r.Context(), tx)
			if err != nil {
				return err
			}
			if err := recordAdminConfig(r.Context(), tx, after); err != nil {
				return err
			}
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
	if err := guess.finish(err); err != nil {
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

// lockSetting takes the lock of the writers of a setting until the end of the transaction. A row
// lock cannot serialise the first writes of a key that has no row yet, a lock on the key does: the
// second writer then reads what the first one stored as its old value.
func lockSetting(ctx context.Context, tx pgx.Tx, key string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('server_setting:' || $1, 0))`, key)
	return err
}

// setSetting stores a setting and records the change, with the old and the new value, in the
// audit log. A setting that was never stored has no old value (null), the default applies then.
// Storing the value it already has records nothing.
func setSetting(ctx context.Context, tx pgx.Tx, key string, value any, userID string) error {
	def, isDefined := settingDefsByKey[key]
	if !isDefined {
		return fmt.Errorf("setting %q has no definition in settingDefs", key)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := lockSetting(ctx, tx, key); err != nil {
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
	if def.visibility == settingSecret {
		details = auditSecretChanged()
	}
	return recordAudit(ctx, tx, auditEntry{Kind: auditSettingChanged, TargetType: auditTargetSetting, TargetID: key, Details: details})
}
