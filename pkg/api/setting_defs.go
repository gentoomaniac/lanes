package api

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/webpush"
)

// Every key of the server_settings table is defined here, and nowhere else: setSetting refuses a
// key that is not in settingDefs, so a new setting cannot be written without saying whether the
// audit log may keep its value. A setting that is not stored has the default given where it is
// read, so a fresh database needs no seed rows.
//
// Adding a setting: its key constant and a row in settingDefs, the field of serverSettings (the
// response) and of settingsPatch (the request), and for a single value the row of
// scalarSettings, which reads, validates and stores it. The login providers and mail have
// their groups of fields in login_provider_settings.go, mail.go and oidc_settings.go.

// settingVisibility is whether the audit log may keep the value of a setting. It has no zero
// value, so that every definition has to choose.
type settingVisibility int

const (
	// settingPlain values are kept in the audit log, old and new.
	settingPlain settingVisibility = iota + 1
	// settingSecret values are never kept, only that they changed; the API never sends them
	// either, only "<key>_set".
	settingSecret
)

type settingDef struct {
	key        string
	visibility settingVisibility
}

var settingDefs = []settingDef{
	{settingRegistrationMode, settingPlain},
	{settingMaxUploadMB, settingPlain},
	{settingStorageLimitMB, settingPlain},
	{settingTrelloAPIKey, settingPlain}, // part of the address of Trello's authorize page
	{settingLinkPreviews, settingPlain},
	{settingLinkPreviewCacheMB, settingPlain},
	{settingLinkPreviewImageMaxKB, settingPlain},
	{settingColorTheme, settingPlain},
	{settingAuditRetentionDays, settingPlain},
	{settingAutomationActionsPerRule, settingPlain},
	{settingAutomationRulesPerList, settingPlain},

	{settingSMTPHost, settingPlain},
	{settingSMTPPort, settingPlain},
	{settingSMTPUsername, settingPlain},
	{settingSMTPPassword, settingSecret},
	{settingSMTPFromAddress, settingPlain},
	{settingSMTPFromName, settingPlain},
	{settingSMTPReplyTo, settingPlain},
	{settingSMTPTLS, settingPlain},
	{settingPublicURL, settingPlain},
	{settingPushEnabled, settingPlain},
	{settingPushExtraHosts, settingPlain},
	{settingNotificationMail, settingPlain},
	{settingDailySummary, settingPlain},

	{settingOIDCIssuer, settingPlain},
	{settingOIDCClientID, settingPlain},
	{settingOIDCClientSecret, settingSecret},
	{settingOIDCName, settingPlain},
	{settingOIDCScopes, settingPlain},
	{settingOIDCRPLogout, settingPlain},
	{settingOIDCGroupsClaim, settingPlain},
	{settingOIDCGroupsGrantAdmin, settingPlain},

	{clientSettingKey(googleProviderID, "client_id"), settingPlain},
	{clientSettingKey(googleProviderID, "client_secret"), settingSecret},
	{clientSettingKey(githubProviderID, "client_id"), settingPlain},
	{clientSettingKey(githubProviderID, "client_secret"), settingSecret},
}

var settingDefsByKey = func() map[string]settingDef {
	defs := make(map[string]settingDef, len(settingDefs))
	for _, def := range settingDefs {
		defs[def.key] = def
	}
	return defs
}()

// maxTrelloAPIKeyBytes is generous: Trello keys have 32 characters.
const maxTrelloAPIKeyBytes = 128

// Range of the upload limit setting. nginx has to allow the maximum, see deploy/nginx.conf.
const (
	minUploadMB = 1
	maxUploadMB = 1024
)

// settingField is one setting that is a single value of the settings API: how it is read, which
// patched values are valid and how it is stored.
type settingField interface {
	settingKey() string
	load(ctx context.Context, s *Server, q querier, into *serverSettings) error
	// validate refuses a bad patched value and normalises a good one in place.
	validate(patch *settingsPatch) error
	// isSudoChange tells whether the patch changes a setting that needs the password confirmed.
	isSudoChange(patch *settingsPatch) bool
	store(ctx context.Context, s *Server, tx pgx.Tx, patch *settingsPatch, userID string) error
}

// scalarSetting defines a setting of type T that has a field in the response and one in the
// request.
type scalarSetting[T any] struct {
	key      string
	fallback func(s *Server) T
	// check refuses a patched value, or normalises it in place; nil accepts every value.
	check func(value *T) error
	// requiresSudo is set for the settings a stolen admin cookie must not change: they decide who
	// may join or erase the traces of a thief.
	requiresSudo bool
	shown        func(*serverSettings) *T
	patched      func(*settingsPatch) **T
}

func (d scalarSetting[T]) settingKey() string { return d.key }

func (d scalarSetting[T]) load(ctx context.Context, s *Server, q querier, into *serverSettings) error {
	value, err := readSetting[T](ctx, s, q, d.key)
	*d.shown(into) = value
	return err
}

func (d scalarSetting[T]) validate(patch *settingsPatch) error {
	if value := *d.patched(patch); value != nil && d.check != nil {
		return d.check(value)
	}
	return nil
}

func (d scalarSetting[T]) isSudoChange(patch *settingsPatch) bool {
	return d.requiresSudo && *d.patched(patch) != nil
}

func (d scalarSetting[T]) store(ctx context.Context, _ *Server, tx pgx.Tx, patch *settingsPatch, userID string) error {
	if value := *d.patched(patch); value != nil {
		return setSetting(ctx, tx, d.key, *value, userID)
	}
	return nil
}

// readSetting reads a single-valued setting with the default of its row in scalarSettings, so
// that the settings page and the code that uses the setting cannot disagree about it. T is the
// type of the setting; asking for a key that has no such row is a programming error.
func readSetting[T any](ctx context.Context, s *Server, q querier, key string) (T, error) {
	for _, field := range scalarSettings {
		if def, ok := field.(scalarSetting[T]); ok && def.key == key {
			return getSetting(ctx, q, key, def.fallback(s))
		}
	}
	panic("no scalar setting " + key + " of this type")
}

// intBetween refuses a number outside lowest and highest, for the setting named by key.
func intBetween(key string, lowest, highest int) func(*int) error {
	return func(value *int) error {
		if *value < lowest || *value > highest {
			return badRequest(fmt.Sprintf("%s must be between %d and %d", key, lowest, highest))
		}
		return nil
	}
}

// scalarSettings are in the order they are stored in, which is the order of their audit entries.
var scalarSettings = []settingField{
	scalarSetting[string]{
		key:          settingRegistrationMode,
		requiresSudo: true,
		fallback:     func(s *Server) string { return s.cfg.InitialRegistrationMode() },
		check: func(mode *string) error {
			if !slices.Contains([]string{config.RegistrationOpen, config.RegistrationInvite, config.RegistrationAdmin}, *mode) {
				return badRequest("registration_mode must be open, invite or admin")
			}
			return nil
		},
		shown:   func(r *serverSettings) *string { return &r.RegistrationMode },
		patched: func(p *settingsPatch) **string { return &p.RegistrationMode },
	},
	scalarSetting[int]{
		key:      settingMaxUploadMB,
		fallback: func(s *Server) int { return s.cfg.MaxUploadMB },
		check:    intBetween(settingMaxUploadMB, minUploadMB, maxUploadMB),
		shown:    func(r *serverSettings) *int { return &r.MaxUploadMB },
		patched:  func(p *settingsPatch) **int { return &p.MaxUploadMB },
	},
	scalarSetting[int]{
		key:      settingStorageLimitMB,
		fallback: func(*Server) int { return defaultStorageLimitMB },
		check:    intBetween(settingStorageLimitMB, 0, maxStorageLimitMB),
		shown:    func(r *serverSettings) *int { return &r.StorageLimitMB },
		patched:  func(p *settingsPatch) **int { return &p.StorageLimitMB },
	},
	scalarSetting[string]{
		key:      settingTrelloAPIKey,
		fallback: func(s *Server) string { return s.cfg.TrelloAPIKey },
		check: func(key *string) error {
			*key = strings.TrimSpace(*key)
			if len(*key) > maxTrelloAPIKeyBytes || strings.ContainsAny(*key, "\r\n\"") {
				return badRequest("the Trello API key is not valid")
			}
			return nil
		},
		shown:   func(r *serverSettings) *string { return &r.TrelloAPIKey },
		patched: func(p *settingsPatch) **string { return &p.TrelloAPIKey },
	},
	scalarSetting[bool]{
		key:      settingLinkPreviews,
		fallback: func(*Server) bool { return defaultLinkPreviewsEnabled },
		shown:    func(r *serverSettings) *bool { return &r.LinkPreviewsEnabled },
		patched:  func(p *settingsPatch) **bool { return &p.LinkPreviewsEnabled },
	},
	scalarSetting[string]{
		key:      settingColorTheme,
		fallback: func(*Server) string { return "" },
		check: func(theme *string) error {
			normalized, err := normalizeColorTheme(*theme)
			*theme = normalized
			return err
		},
		shown:   func(r *serverSettings) *string { return &r.DefaultColorTheme },
		patched: func(p *settingsPatch) **string { return &p.DefaultColorTheme },
	},
	scalarSetting[int]{
		key:          settingAuditRetentionDays,
		requiresSudo: true,
		fallback:     func(*Server) int { return defaultAuditRetentionDays },
		check:        intBetween(settingAuditRetentionDays, 0, maxAuditRetentionDays),
		shown:        func(r *serverSettings) *int { return &r.AuditRetentionDays },
		patched:      func(p *settingsPatch) **int { return &p.AuditRetentionDays },
	},
	scalarSetting[int]{
		key:      settingLinkPreviewCacheMB,
		fallback: func(*Server) int { return defaultLinkPreviewCacheMB },
		check:    intBetween(settingLinkPreviewCacheMB, minLinkPreviewCacheMB, maxLinkPreviewCacheMB),
		shown:    func(r *serverSettings) *int { return &r.LinkPreviewCacheMB },
		patched:  func(p *settingsPatch) **int { return &p.LinkPreviewCacheMB },
	},
	scalarSetting[int]{
		key:      settingAutomationActionsPerRule,
		fallback: func(*Server) int { return defaultAutomationActionsPerRule },
		check:    intBetween(settingAutomationActionsPerRule, 1, maxAutomationActionsPerRule),
		shown:    func(r *serverSettings) *int { return &r.AutomationActionsPerRule },
		patched:  func(p *settingsPatch) **int { return &p.AutomationActionsPerRule },
	},
	scalarSetting[int]{
		key:      settingAutomationRulesPerList,
		fallback: func(*Server) int { return defaultAutomationRulesPerList },
		check:    intBetween(settingAutomationRulesPerList, 1, maxAutomationRulesPerList),
		shown:    func(r *serverSettings) *int { return &r.AutomationRulesPerList },
		patched:  func(p *settingsPatch) **int { return &p.AutomationRulesPerList },
	},
	scalarSetting[int]{
		key:      settingLinkPreviewImageMaxKB,
		fallback: func(*Server) int { return defaultLinkPreviewImageMaxKB },
		check:    intBetween(settingLinkPreviewImageMaxKB, minLinkPreviewImageMaxKB, defaultLinkPreviewImageMaxKB),
		shown:    func(r *serverSettings) *int { return &r.LinkPreviewImageMaxKB },
		patched:  func(p *settingsPatch) **int { return &p.LinkPreviewImageMaxKB },
	},
	scalarSetting[string]{
		key:          settingPushExtraHosts,
		requiresSudo: true, // a host added here is sent a signed token and every notification address on it
		fallback:     func(s *Server) string { return s.cfg.PushExtraHosts },
		check: func(list *string) error {
			hosts, err := webpush.ParseExtraHosts(*list)
			if err != nil {
				return badRequest("push_extra_hosts: " + err.Error())
			}
			*list = strings.Join(hosts, ",")
			return nil
		},
		shown:   func(r *serverSettings) *string { return &r.PushExtraHosts },
		patched: func(p *settingsPatch) **string { return &p.PushExtraHosts },
	},
	pushEnabledSetting{},
	scalarSetting[bool]{
		key:      settingNotificationMail,
		fallback: func(s *Server) bool { return s.cfg.NotificationMailEnabled != "false" },
		shown:    func(r *serverSettings) *bool { return &r.NotificationMailEnabled },
		patched:  func(p *settingsPatch) **bool { return &p.NotificationMailEnabled },
	},
	scalarSetting[bool]{
		key:      settingDailySummary,
		fallback: func(s *Server) bool { return s.cfg.DailySummaryEnabled != "false" },
		shown:    func(r *serverSettings) *bool { return &r.DailySummaryEnabled },
		patched:  func(p *settingsPatch) **bool { return &p.DailySummaryEnabled },
	},
}
