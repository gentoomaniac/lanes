package templates

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gentoomaniac/lanes/pkg/mail"
)

// logoFile is the logo next to the preview pages.
const logoFile = "mail-logo.png"

// WritePreviews writes every mail with sample data as <name>.html and <name>.txt into dir, so a
// change to the layout can be looked at in a browser (`make mail-preview`). A browser cannot
// resolve the cid: link of the logo, so the pages load the PNG written next to them instead.
func WritePreviews(dir string, site Site) error {
	expiresAt := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	samples := []struct {
		name  string
		build func() (mail.Message, error)
	}{
		{"password-reset", func() (mail.Message, error) {
			return PasswordReset(site, "Ada Lovelace", site.URL+"/reset-password?token=sample")
		}},
		{"signed-out-everywhere", func() (mail.Message, error) {
			return SignedOutEverywhere(site, "Ada Lovelace", true, site.URL+"/login")
		}},
		{"invite", func() (mail.Message, error) {
			return Invite(site, "Grace Hopper", "", site.URL+"/register?invite=sample", expiresAt)
		}},
		{"invite-team", func() (mail.Message, error) {
			return Invite(site, "Grace Hopper", "Platform", site.URL+"/register?invite=sample", expiresAt)
		}},
		{"notification-digest", func() (mail.Message, error) {
			entries := []DigestEntry{
				{Group: "Roadmap", Text: "Grace Hopper commented on LT-42 Release plan", URL: site.URL + "/b/1/c/1"},
				{Group: "Roadmap", Text: "Grace Hopper added you to LT-43 Ship it", URL: site.URL + "/b/1/c/2"},
				{Group: "Home", Text: "LT-7 Pay rent is due soon", URL: site.URL + "/b/2/c/3"},
			}
			return NotificationDigest(site, "Ada Lovelace", entries, 4, site.URL+"/", site.URL+"/unsubscribe?token=sample")
		}},
		{"notification-mail-confirmation", func() (mail.Message, error) {
			return NotificationMailConfirmation(site, "Ada Lovelace", site.URL+"/settings/preferences?confirm-mail=sample")
		}},
		{"test", func() (mail.Message, error) { return Test(site) }},
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, logoFile), logoPNG, 0o644); err != nil {
		return err
	}
	for _, sample := range samples {
		msg, err := sample.build()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, sample.name+".html"), []byte(strings.ReplaceAll(msg.HTML, "cid:"+logoContentID, logoFile)), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, sample.name+".txt"), []byte(msg.Text), 0o644); err != nil {
			return err
		}
	}
	return nil
}
