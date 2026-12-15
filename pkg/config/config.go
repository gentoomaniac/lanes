// Package config holds the server settings; kong fills them from flags or environment variables.
package config

type Config struct {
	DatabaseURL      string `help:"PostgreSQL connection URL." env:"DATABASE_URL" required:""`
	ListenAddr       string `help:"Address the HTTP server listens on." env:"LISTEN_ADDR" default:":8000"`
	CookieSecure     bool   `help:"Mark the session cookie Secure (needs HTTPS)." env:"COOKIE_SECURE" default:"false" negatable:""`
	RegistrationOpen bool   `help:"Let anyone register an account; the first account is always allowed." env:"REGISTRATION_OPEN" default:"true" negatable:""`
}
