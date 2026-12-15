// Package config holds the server settings; kong fills them from flags or environment variables.
package config

// Registration modes; instance admins can change the mode at runtime, see docs/design.md.
const (
	RegistrationOpen   = "open"
	RegistrationInvite = "invite"
	RegistrationAdmin  = "admin"
)

type Config struct {
	DatabaseURL      string `help:"PostgreSQL connection URL." env:"DATABASE_URL" required:""`
	ListenAddr       string `help:"Address the HTTP server listens on." env:"LISTEN_ADDR" default:":8000"`
	CookieSecure     bool   `help:"Mark the session cookie Secure (needs HTTPS)." env:"COOKIE_SECURE" default:"false" negatable:""`
	AttachmentsDir   string `help:"Directory where uploaded files are stored." env:"ATTACHMENTS_DIR" default:"/var/lib/lanes/files"`
	MaxUploadMB      int    `help:"Largest accepted upload in megabytes." env:"MAX_UPLOAD_MB" default:"25"`
	RegistrationMode string `help:"Registration mode until an instance admin changes it in the server settings: open, invite or admin. The first account can always register." env:"REGISTRATION_MODE" enum:"open,invite,admin," default:""`
	// The SMTP settings and PublicURL are initial values: an instance admin can store others in the
	// server settings, which then win. Mail is off while the host, sender address or public URL is empty.
	SMTPHost        string `help:"SMTP server for outgoing mail." env:"SMTP_HOST"`
	SMTPPort        int    `help:"SMTP server port." env:"SMTP_PORT" default:"587"`
	SMTPUsername    string `help:"SMTP user; empty means no authentication." env:"SMTP_USERNAME"`
	SMTPPassword    string `help:"SMTP password." env:"SMTP_PASSWORD"`
	SMTPFromAddress string `help:"Sender address of outgoing mail." env:"SMTP_FROM_ADDRESS"`
	SMTPFromName    string `help:"Sender name of outgoing mail." env:"SMTP_FROM_NAME" default:"Lanes"`
	SMTPTLS         string `help:"Connection security: none, starttls or tls (TLS from the start, usually port 465)." env:"SMTP_TLS" enum:"none,starttls,tls" default:"starttls"`
	// TrelloAPIKey is an initial value too; the stored setting wins.
	TrelloAPIKey string `help:"Trello API key (a Power-Up key) for importing whole accounts from Trello." env:"TRELLO_API_KEY"`
	PublicURL    string `help:"Address people reach Lanes at, used in links in emails, e.g. https://lanes.example.com." env:"PUBLIC_URL"`
	// TrelloBaseURL replaces Trello's API address in tests (a fake server); it has no flag.
	TrelloBaseURL string `kong:"-"`
	// RegistrationOpen is the old switch: false means mode "admin". REGISTRATION_MODE wins.
	RegistrationOpen bool `help:"Deprecated, use --registration-mode. False means --registration-mode=admin." env:"REGISTRATION_OPEN" default:"true" negatable:""`
}

// InitialRegistrationMode is the mode used while no instance admin has stored one.
func (c Config) InitialRegistrationMode() string {
	switch {
	case c.RegistrationMode != "":
		return c.RegistrationMode
	case !c.RegistrationOpen:
		return RegistrationAdmin
	default:
		return RegistrationOpen
	}
}
