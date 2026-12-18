// Package config holds the server settings; kong fills them from flags or environment variables.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

// Registration modes; instance admins can change the mode at runtime, see docs/design.md.
const (
	RegistrationOpen   = "open"
	RegistrationInvite = "invite"
	RegistrationAdmin  = "admin"
)

type Config struct {
	// The build, set by main from its linker flags; not a flag.
	BuildVersion string `kong:"-"`
	BuildCommit  string `kong:"-"`

	DatabaseURL      string `help:"PostgreSQL connection URL." env:"DATABASE_URL"`
	ListenAddr       string `help:"Address the HTTP server listens on." env:"LISTEN_ADDR" default:":8000"`
	CookieSecure     bool   `help:"Always mark the session cookie Secure. It is Secure anyway when --public-url is https or Lanes serves TLS." env:"COOKIE_SECURE" default:"false" negatable:""`
	TLSSelfSigned    bool   `help:"Serve HTTPS with a self-signed certificate for the --public-url host, localhost and 127.0.0.1, kept in a tls folder in --attachments-dir. Browsers warn about it once; for a certificate they trust, use --tls-cert and --tls-key or a reverse proxy." env:"TLS_SELF_SIGNED" default:"false" negatable:""`
	TLSCert          string `help:"Serve HTTPS with this certificate chain (PEM file). Read at start; restart to renew. Needs --tls-key." env:"TLS_CERT"`
	TLSKey           string `help:"Private key (PEM file) of --tls-cert." env:"TLS_KEY"`
	AttachmentsDir   string `help:"Directory where uploaded files are stored." env:"ATTACHMENTS_DIR" default:"/var/lib/lanes/files"`
	MinFreeDiskMB    int    `help:"Free disk space in megabytes that uploads must leave on the filesystem of the attachments directory; 0 turns the check off." env:"MIN_FREE_DISK_MB" default:"512"`
	MaxUploadMB      int    `help:"Largest accepted upload in megabytes." env:"MAX_UPLOAD_MB" default:"25"`
	RegistrationMode string `help:"Registration mode until an instance admin changes it in the server settings: open, invite or admin. The first account can always register." env:"REGISTRATION_MODE" enum:"open,invite,admin," default:""`
	// The SMTP settings and PublicURL are initial values: an instance admin can store others in the
	// server settings, which then win. Mail is off while the host, sender address or public URL is empty.
	SMTPHost        string         `help:"SMTP server for outgoing mail." env:"SMTP_HOST"`
	SMTPPort        int            `help:"SMTP server port." env:"SMTP_PORT" default:"587"`
	SMTPUsername    string         `help:"SMTP user; empty means no authentication." env:"SMTP_USERNAME"`
	SMTPPassword    string         `help:"SMTP password." env:"SMTP_PASSWORD"`
	SMTPFromAddress string         `help:"Sender address of outgoing mail." env:"SMTP_FROM_ADDRESS"`
	SMTPFromName    string         `help:"Sender name of outgoing mail." env:"SMTP_FROM_NAME" default:"Lanes"`
	SMTPReplyTo     string         `help:"Reply-To address of outgoing mail; empty sets none." env:"SMTP_REPLY_TO"`
	SMTPTLS         string         `help:"Connection security: none, starttls or tls (TLS from the start, usually port 465)." env:"SMTP_TLS" enum:"none,starttls,tls" default:"starttls"`
	TrustedProxies  TrustedProxies `help:"Addresses or CIDR ranges of the reverse proxies in front of Lanes, comma separated. Their X-Forwarded-For header is believed; nothing is trusted by default." env:"TRUSTED_PROXIES"`
	// TrelloAPIKey is an initial value too; the stored setting wins.
	TrelloAPIKey string `help:"Trello API key (a Power-Up key) for importing whole accounts from Trello." env:"TRELLO_API_KEY"`
	PublicURL    string `help:"Address people reach Lanes at, e.g. https://lanes.example.com. Used in links in emails; an https address also makes the session cookie Secure." env:"PUBLIC_URL"`
	// PushEnabled is an initial value: the stored setting wins. Empty means on when PublicURL is https.
	PushEnabled    string `help:"Web Push notifications on or off until an instance admin stores a choice in the server settings; empty means on when the public URL is https. Push is always off without an https public URL." env:"PUSH_ENABLED" enum:"true,false," default:""`
	PushExtraHosts string `help:"Host suffixes of push services besides Google, Mozilla, Apple and Microsoft, comma separated (for a self-hosted push server). An initial value: the stored setting wins." env:"PUSH_EXTRA_HOSTS"`
	// NotificationMailEnabled is an initial value: the stored setting wins. Empty means on.
	NotificationMailEnabled string `help:"Mail copies of notifications (the digests) on or off until an instance admin stores a choice in the server settings; empty means on. They are sent only while mail is set up." env:"NOTIFICATION_MAIL_ENABLED" enum:"true,false," default:""`
	// DailySummaryEnabled is an initial value: the stored setting wins. Empty means on.
	DailySummaryEnabled string `help:"The summary email on or off until an instance admin stores a choice in the server settings; empty means on. It is sent only while mail is set up." env:"DAILY_SUMMARY_ENABLED" enum:"true,false," default:""`
	MetricsToken        string `help:"Bearer token that opens GET /metrics (Prometheus). Empty: the endpoint answers 404." env:"METRICS_TOKEN"`
	// The OIDC settings win over the ones stored in the server settings, field by field: a value
	// from the environment cannot be changed on the admin page.
	OIDCIssuer       string `help:"Issuer address of the OIDC provider (its /.well-known/openid-configuration is read). Single sign-on needs the public URL too." env:"OIDC_ISSUER"`
	OIDCClientID     string `help:"Client id Lanes has at the OIDC provider." env:"OIDC_CLIENT_ID"`
	OIDCClientSecret string `help:"Client secret Lanes has at the OIDC provider." env:"OIDC_CLIENT_SECRET"`
	OIDCName         string `help:"Name of the OIDC provider on the login button (Sign in with <name>)." env:"OIDC_NAME"`
	OIDCScopes       string `help:"Scopes asked of the OIDC provider, separated by spaces; empty means openid email profile." env:"OIDC_SCOPES"`
	OIDCRPLogout     string `help:"Sign out at the OIDC provider as well when somebody logs out (true or false); empty leaves it to the server settings, where it is off until switched on." env:"OIDC_RP_LOGOUT" enum:"true,false," default:""`
	// Google and GitHub sign-in have fixed endpoints, so only the client is configured; the same
	// rule holds: the environment wins over the stored value, field by field.
	GoogleClientID     string `help:"Client id Lanes has at Google (Sign in with Google). Needs the public URL too." env:"GOOGLE_CLIENT_ID"`
	GoogleClientSecret string `help:"Client secret Lanes has at Google." env:"GOOGLE_CLIENT_SECRET"`
	GitHubClientID     string `help:"Client id of the GitHub OAuth app (Sign in with GitHub). Needs the public URL too." env:"GITHUB_CLIENT_ID"`
	GitHubClientSecret string `help:"Client secret of the GitHub OAuth app." env:"GITHUB_CLIENT_SECRET"`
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

// SecureCookies reports whether the session cookie is marked Secure: when asked for, when people
// reach Lanes at an https address (a reverse proxy terminates TLS), or when Lanes serves TLS itself.
func (c Config) SecureCookies() bool {
	if c.CookieSecure || c.ServesTLS() {
		return true
	}
	u, err := url.Parse(c.PublicURL)
	return err == nil && u.Scheme == "https"
}

// ServesTLS reports whether Lanes answers HTTPS itself.
func (c Config) ServesTLS() bool { return c.TLSSelfSigned || c.TLSCert != "" }

// CheckTLS rejects a certificate setup that cannot work: both ways at once, or half a pair.
func (c Config) CheckTLS() error {
	switch {
	case c.TLSSelfSigned && c.TLSCert != "":
		return errors.New("--tls-self-signed and --tls-cert are alternatives, use one")
	case (c.TLSCert == "") != (c.TLSKey == ""):
		return errors.New("--tls-cert and --tls-key go together")
	}
	return nil
}

// TrustedProxies are proxy addresses and CIDR ranges, stored unmapped: an IPv4-mapped IPv6 address
// (::ffff:10.0.0.1) is the same proxy as 10.0.0.1.
type TrustedProxies []netip.Prefix

// UnmarshalText reads a comma separated list such as "10.0.0.1, 172.18.0.0/16, fd00::/8"; kong
// calls it for the flag and the environment variable. Spaces and empty entries are skipped, so
// that a list assembled from variables (a,${B}) works when B is empty.
func (p *TrustedProxies) UnmarshalText(text []byte) error {
	var proxies TrustedProxies
	for _, entry := range strings.Split(string(text), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, addrErr := netip.ParseAddr(entry)
			if addrErr != nil {
				return fmt.Errorf("trusted proxy %q is neither an IP address nor a CIDR range", entry)
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return fmt.Errorf("trusted proxy %q: an IPv4-mapped range needs at least 96 bits", entry)
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		proxies = append(proxies, prefix.Masked())
	}
	*p = proxies
	return nil
}
