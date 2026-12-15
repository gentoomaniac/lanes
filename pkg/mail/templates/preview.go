package templates

import (
	"os"
	"path/filepath"
	"time"

	"github.com/gentoomaniac/lanes/pkg/mail"
)

// WritePreviews writes every mail with sample data as <name>.html and <name>.txt into dir, so a
// change to the layout can be looked at in a browser (`make mail-preview`).
func WritePreviews(dir string, site Site) error {
	expiresAt := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	samples := []struct {
		name  string
		build func() (mail.Message, error)
	}{
		{"password-reset", func() (mail.Message, error) {
			return PasswordReset(site, "Ada Lovelace", site.URL+"/reset-password?token=sample")
		}},
		{"invite", func() (mail.Message, error) {
			return Invite(site, "Grace Hopper", "", site.URL+"/register?invite=sample", expiresAt)
		}},
		{"invite-team", func() (mail.Message, error) {
			return Invite(site, "Grace Hopper", "Platform", site.URL+"/register?invite=sample", expiresAt)
		}},
		{"test", func() (mail.Message, error) { return Test(site) }},
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, sample := range samples {
		msg, err := sample.build()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, sample.name+".html"), []byte(msg.HTML), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, sample.name+".txt"), []byte(msg.Text), 0o644); err != nil {
			return err
		}
	}
	return nil
}
