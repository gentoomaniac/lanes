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
	occurredAt := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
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
		{"email-confirmation-copies", func() (mail.Message, error) {
			return EmailConfirmation(site, "Ada Lovelace", site.URL+"/settings/preferences?confirm-mail=sample&for=mail-copies", ConfirmForCopies)
		}},
		{"email-confirmation-summary", func() (mail.Message, error) {
			return EmailConfirmation(site, "Ada Lovelace", site.URL+"/settings/preferences?confirm-mail=sample&for=summary", ConfirmForSummary)
		}},
		{"email-confirmation-two-factor", func() (mail.Message, error) {
			return EmailConfirmation(site, "Ada Lovelace", site.URL+"/settings/security?confirm-mail=sample&for=two-factor", ConfirmForTwoFactor)
		}},
		{"two-factor-turned-on", func() (mail.Message, error) {
			return TwoFactor(site, "Ada Lovelace", TwoFactorNotice{Event: TwoFactorTurnedOn, When: occurredAt}, site.URL+"/settings/security")
		}},
		{"two-factor-turned-off", func() (mail.Message, error) {
			return TwoFactor(site, "Ada Lovelace", TwoFactorNotice{Event: TwoFactorTurnedOff, When: occurredAt}, site.URL+"/settings/security")
		}},
		{"two-factor-new-recovery-codes", func() (mail.Message, error) {
			return TwoFactor(site, "Ada Lovelace", TwoFactorNotice{Event: TwoFactorNewRecoveryCodes, When: occurredAt}, site.URL+"/settings/security")
		}},
		{"two-factor-recovery-code-used", func() (mail.Message, error) {
			notice := TwoFactorNotice{Event: TwoFactorRecoveryCodeUsed, When: occurredAt, Device: "Firefox on Linux", Address: "203.0.113.7", RecoveryCodesLeft: 2}
			return TwoFactor(site, "Ada Lovelace", notice, site.URL+"/settings/security")
		}},
		{"two-factor-reset-by-admin", func() (mail.Message, error) {
			return TwoFactor(site, "Ada Lovelace", TwoFactorNotice{Event: TwoFactorResetByAdmin, When: occurredAt}, site.URL+"/settings/security")
		}},
		{"two-factor-second-step-failed", func() (mail.Message, error) {
			notice := TwoFactorNotice{Event: TwoFactorSecondStepFailed, When: occurredAt, Device: "Firefox on Linux", Address: "203.0.113.7"}
			return TwoFactor(site, "Ada Lovelace", notice, site.URL+"/settings/security")
		}},
		{"daily-summary", func() (mail.Message, error) { return DailySummary(site, sampleSummary(site, false, true)) }},
		{"weekly-summary", func() (mail.Message, error) { return DailySummary(site, sampleSummary(site, true, true)) }},
		{"daily-summary-sparse", func() (mail.Message, error) { return DailySummary(site, sampleSummary(site, false, false)) }},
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

// sampleSummary is a summary with sample data; without isFull only two sections have cards.
func sampleSummary(site Site, isWeekly, isFull bool) SummaryData {
	location, _ := time.LoadLocation("Europe/Berlin")
	due := func(day, hour int) *time.Time {
		at := time.Date(2026, 12, day, hour, 0, 0, 0, location)
		return &at
	}
	roadmap := func(cards ...SummaryCard) SummaryBoard {
		return SummaryBoard{Name: "Roadmap", URL: site.URL + "/b/1", Cards: cards}
	}
	data := SummaryData{
		Name: "Ada Lovelace", Now: time.Date(2026, 12, 18, 7, 0, 0, 0, location), Location: location,
		IsWeekly: isWeekly, SoonDays: 7, AssignedOnly: true,
		Overdue: SummaryCards{Count: 3, Boards: []SummaryBoard{
			roadmap(SummaryCard{Ref: "LT-42", Title: "Release plan", List: "Doing", Due: due(16, 9), URL: site.URL + "/b/1/c/1"}),
			{Name: "Home", URL: site.URL + "/b/2", Cards: []SummaryCard{
				{Ref: "LT-7", Title: "Pay rent", List: "To do", Due: due(15, 12), URL: site.URL + "/b/2/c/3"},
				{Ref: "LT-9", Title: "Call the plumber", List: "To do", Due: due(17, 8), URL: site.URL + "/b/2/c/4"},
			}},
		}},
		Due: SummaryCards{Count: 1, Boards: []SummaryBoard{
			roadmap(SummaryCard{Ref: "LT-43", Title: "Ship it", List: "Doing", Due: due(18, 17), URL: site.URL + "/b/1/c/2"}),
		}},
		OpenURL: site.URL + "/", CardsURL: site.URL + "/cards", NotificationsURL: site.URL + "/settings/notifications",
		SettingsURL: site.URL + "/settings/preferences", UnsubscribeURL: site.URL + "/unsubscribe?token=sample&scope=summary",
	}
	if isFull {
		data.Soon = SummaryCards{Count: 2, Boards: []SummaryBoard{
			roadmap(SummaryCard{Ref: "LT-44", Title: "Write the docs", List: "To do", Due: due(21, 12), URL: site.URL + "/b/1/c/5"},
				SummaryCard{Ref: "LT-45", Title: "Tag the release", List: "To do", Due: due(23, 12), URL: site.URL + "/b/1/c/6"}),
		}}
		data.Changed = SummaryCards{Count: 1, Boards: []SummaryBoard{
			roadmap(SummaryCard{Ref: "LT-46", Title: "Review the design", List: "Review", URL: site.URL + "/b/1/c/7"}),
		}}
		data.Notifications = SummaryNotifications{Count: 12, MaxCount: 1000, Entries: []SummaryNotification{
			{Text: "Grace Hopper commented on LT-42 Release plan", URL: site.URL + "/b/1/c/1"},
			{Text: "Grace Hopper added you to LT-43 Ship it", URL: site.URL + "/b/1/c/2"},
		}}
	}
	return data
}
