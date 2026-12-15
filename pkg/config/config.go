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
