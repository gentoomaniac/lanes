package config_test

import (
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestInitialRegistrationMode(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Config
		want string
	}{
		{"mode wins over the old switch", config.Config{RegistrationMode: "invite", RegistrationOpen: false}, "invite"},
		{"old switch off means admin", config.Config{RegistrationOpen: false}, "admin"},
		{"empty mode and no old switch means open", config.Config{RegistrationOpen: true, RegistrationMode: ""}, "open"},
		{"old switch on means open", config.Config{RegistrationOpen: true}, "open"},
	}
	for _, test := range tests {
		if got := test.cfg.InitialRegistrationMode(); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestSecureCookies(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Config
		want bool
	}{
		{"nothing set", config.Config{}, false},
		{"plain http public url", config.Config{PublicURL: "http://lanes.example.com"}, false},
		{"https public url", config.Config{PublicURL: "https://lanes.example.com"}, true},
		{"https public url with path and slash", config.Config{PublicURL: "https://example.com/lanes/"}, true},
		{"public url without scheme", config.Config{PublicURL: "lanes.example.com"}, false},
		{"explicit switch", config.Config{CookieSecure: true}, true},
		{"explicit switch beats http url", config.Config{CookieSecure: true, PublicURL: "http://lanes.local"}, true},
	}
	for _, test := range tests {
		if got := test.cfg.SecureCookies(); got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}

func TestCheckTLS(t *testing.T) {
	tests := []struct {
		name    string
		cfg     config.Config
		invalid bool
		secure  bool
	}{
		{"off", config.Config{}, false, false},
		{"self-signed", config.Config{TLSSelfSigned: true}, false, true},
		{"certificate pair", config.Config{TLSCert: "c.pem", TLSKey: "k.pem"}, false, true},
		{"certificate without key", config.Config{TLSCert: "c.pem"}, true, true},
		{"key without certificate", config.Config{TLSKey: "k.pem"}, true, false},
		{"both ways", config.Config{TLSSelfSigned: true, TLSCert: "c.pem", TLSKey: "k.pem"}, true, true},
	}
	for _, test := range tests {
		if err := test.cfg.CheckTLS(); (err != nil) != test.invalid {
			t.Errorf("%s: CheckTLS = %v, want invalid %v", test.name, err, test.invalid)
		}
		if got := test.cfg.SecureCookies(); got != test.secure {
			t.Errorf("%s: SecureCookies = %v, want %v", test.name, got, test.secure)
		}
	}
}
