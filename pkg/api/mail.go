package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/templates"
)

// Keys of the server_settings table for outgoing mail.
const (
	settingSMTPHost        = "smtp_host"
	settingSMTPPort        = "smtp_port"
	settingSMTPUsername    = "smtp_username"
	settingSMTPPassword    = "smtp_password"
	settingSMTPFromAddress = "smtp_from_address"
	settingSMTPFromName    = "smtp_from_name"
	settingSMTPReplyTo     = "smtp_reply_to"
	settingSMTPTLS         = "smtp_tls"
	settingPublicURL       = "public_url"
)

const (
	defaultSMTPPort = 587
	// mailSendTimeout bounds one send that runs outside a request.
	mailSendTimeout = time.Minute
)

// mailSettings are the SMTP and link settings. Password is write-only: it never appears in JSON.
type mailSettings struct {
	Host        string `json:"smtp_host"`
	Port        int    `json:"smtp_port"`
	Username    string `json:"smtp_username"`
	Password    string `json:"-"`
	FromAddress string `json:"smtp_from_address"`
	FromName    string `json:"smtp_from_name"`
	// ReplyTo is the Reply-To address of every mail; empty sets none.
	ReplyTo string `json:"smtp_reply_to"`
	TLS     string `json:"smtp_tls"`
	// PublicURL is where people reach Lanes, without a trailing slash. Links in emails start
	// with it; the Host header of a request is never trusted for that.
	PublicURL string `json:"public_url"`
}

// isEnabled tells whether mail can be sent. The public URL is needed because every mail carries
// a link.
func (m mailSettings) isEnabled() bool {
	return m.Host != "" && m.FromAddress != "" && m.PublicURL != ""
}

func (s *Server) loadMailSettings(ctx context.Context, q querier) (mailSettings, error) {
	var m mailSettings
	var err error
	for _, field := range []struct {
		key      string
		into     *string
		fallback string
	}{
		{settingSMTPHost, &m.Host, s.cfg.SMTPHost},
		{settingSMTPUsername, &m.Username, s.cfg.SMTPUsername},
		{settingSMTPPassword, &m.Password, s.cfg.SMTPPassword},
		{settingSMTPFromAddress, &m.FromAddress, s.cfg.SMTPFromAddress},
		{settingSMTPFromName, &m.FromName, s.cfg.SMTPFromName},
		{settingSMTPReplyTo, &m.ReplyTo, s.cfg.SMTPReplyTo},
		{settingSMTPTLS, &m.TLS, s.cfg.SMTPTLS},
		{settingPublicURL, &m.PublicURL, s.cfg.PublicURL},
	} {
		if *field.into, err = getSetting(ctx, q, field.key, field.fallback); err != nil {
			return mailSettings{}, err
		}
	}
	if m.Port, err = getSetting(ctx, q, settingSMTPPort, s.cfg.SMTPPort); err != nil {
		return mailSettings{}, err
	}
	if m.Port == 0 {
		m.Port = defaultSMTPPort
	}
	if m.TLS == "" {
		m.TLS = mail.TLSStartTLS
	}
	m.PublicURL = strings.TrimRight(m.PublicURL, "/")
	return m, nil
}

// mailer is a usable mail setup: the SMTP connection and the base of the links.
type mailer struct {
	mail.Mailer
	publicURL string
}

// site describes the instance for the mail layout.
func (m *mailer) site() templates.Site { return templates.Site{URL: m.publicURL} }

// link returns the absolute address of a path in the app.
func (m *mailer) link(path string) string { return m.publicURL + path }

// loadMailer returns the mailer for the current settings, or nil while mail is off. It is the
// one entry point for sending mail, so features added later (notification mails) use it too.
func (s *Server) loadMailer(ctx context.Context) (*mailer, error) {
	settings, err := s.loadMailSettings(ctx, s.db)
	if err != nil || !settings.isEnabled() {
		return nil, err
	}
	return &mailer{Mailer: mail.NewSMTP(mail.Config{
		Host: settings.Host, Port: settings.Port, Username: settings.Username, Password: settings.Password,
		FromAddress: settings.FromAddress, FromName: settings.FromName, ReplyTo: settings.ReplyTo, TLS: settings.TLS,
	}), publicURL: settings.PublicURL}, nil
}

var errMailOff = badRequest("email is not set up: an admin has to configure it in the server settings")

// requireMailer is loadMailer for features that cannot work without mail.
func (s *Server) requireMailer(ctx context.Context) (*mailer, error) {
	m, err := s.loadMailer(ctx)
	if err == nil && m == nil {
		return nil, errMailOff
	}
	return m, err
}

// mailPatch holds the mail fields of PATCH /api/admin/settings; nil fields stay as they are.
type mailPatch struct {
	Host        *string `json:"smtp_host"`
	Port        *int    `json:"smtp_port"`
	Username    *string `json:"smtp_username"`
	Password    *string `json:"smtp_password"`
	FromAddress *string `json:"smtp_from_address"`
	FromName    *string `json:"smtp_from_name"`
	ReplyTo     *string `json:"smtp_reply_to"`
	TLS         *string `json:"smtp_tls"`
	PublicURL   *string `json:"public_url"`
}

// patchedMailField is one mail setting of a PATCH; value is the pointer of the field, nil when
// the field is absent.
type patchedMailField struct {
	key   string
	value any
	isSet bool
}

// fields lists the mail settings in the order they are stored in.
func (p mailPatch) fields() []patchedMailField {
	return []patchedMailField{
		{settingSMTPHost, p.Host, p.Host != nil},
		{settingSMTPPort, p.Port, p.Port != nil},
		{settingSMTPUsername, p.Username, p.Username != nil},
		{settingSMTPPassword, p.Password, p.Password != nil},
		{settingSMTPFromAddress, p.FromAddress, p.FromAddress != nil},
		{settingSMTPFromName, p.FromName, p.FromName != nil},
		{settingSMTPReplyTo, p.ReplyTo, p.ReplyTo != nil},
		{settingSMTPTLS, p.TLS, p.TLS != nil},
		{settingPublicURL, p.PublicURL, p.PublicURL != nil},
	}
}

// isChanging tells whether the patch touches any mail setting.
func (p mailPatch) isChanging() bool {
	return slices.ContainsFunc(p.fields(), func(field patchedMailField) bool { return field.isSet })
}

// validate checks the fields and normalizes them in place (trimmed, no trailing slash).
func (p *mailPatch) validate() error {
	for _, text := range []*string{p.Host, p.Username, p.FromAddress, p.FromName, p.ReplyTo, p.PublicURL} {
		if text != nil {
			*text = strings.TrimSpace(*text)
			if strings.ContainsAny(*text, "\r\n") {
				return badRequest("mail settings must not contain line breaks")
			}
		}
	}
	if p.Host != nil && strings.ContainsAny(*p.Host, " /@") {
		return badRequest("smtp_host must be a host name or address")
	}
	if p.Port != nil && (*p.Port < 1 || *p.Port > 65535) {
		return badRequest("smtp_port must be between 1 and 65535")
	}
	if p.FromAddress != nil && *p.FromAddress != "" {
		if _, err := mail.ValidateAddress(*p.FromAddress); err != nil {
			return badRequest("smtp_from_address is not a valid email address")
		}
	}
	if p.ReplyTo != nil && *p.ReplyTo != "" {
		if _, err := mail.ValidateAddress(*p.ReplyTo); err != nil {
			return badRequest("smtp_reply_to is not a valid email address")
		}
	}
	if t := p.TLS; t != nil && *t != mail.TLSNone && *t != mail.TLSStartTLS && *t != mail.TLSImplicit {
		return badRequest("smtp_tls must be none, starttls or tls")
	}
	if p.PublicURL != nil && *p.PublicURL != "" {
		parsed, err := url.Parse(*p.PublicURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return badRequest("public_url must be an http or https address such as https://lanes.example.com")
		}
		*p.PublicURL = strings.TrimRight(*p.PublicURL, "/")
	}
	return nil
}

// store writes the fields that are set.
func (p mailPatch) store(ctx context.Context, tx pgx.Tx, userID string) error {
	for _, field := range p.fields() {
		if !field.isSet {
			continue
		}
		if err := setSetting(ctx, tx, field.key, field.value, userID); err != nil {
			return err
		}
	}
	return nil
}

// sendTestMail mails the calling admin, so a new SMTP setup can be tried. The admin gets the
// error of the SMTP server: it is their own configuration.
func (s *Server) sendTestMail(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	// me.IsAdmin was read before the body; check again that the caller is still an active admin.
	if err := s.inTx(r.Context(), func(tx pgx.Tx) error { return s.requireActiveAdminTx(r, tx, me) }); err != nil {
		return err
	}
	m, err := s.requireMailer(r.Context())
	if err != nil {
		return err
	}
	if !s.mailLimit.allow(me.ID, 1) {
		return errTooManyMails
	}
	msg, err := templates.Test(m.site())
	if err != nil {
		return err
	}
	msg.To = me.Email
	if err := m.Send(r.Context(), msg); err != nil {
		log.Warn().Err(err).Msg("test mail failed")
		return newError(http.StatusBadGateway, fmt.Sprintf("could not send the mail: %v", err))
	}
	writeJSON(w, http.StatusOK, map[string]string{"sent_to": me.Email})
	return nil
}
