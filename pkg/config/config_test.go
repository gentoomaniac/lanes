package config_test

import (
	"testing"

	"github.com/gentoomaniac/trello/pkg/config"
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
