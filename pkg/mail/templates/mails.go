package templates

import (
	"fmt"
	"slices"
	"time"

	"github.com/gentoomaniac/lanes/pkg/mail"
)

// The mails the server sends. Each returns a message without the recipient; the caller sets To.
// The voice is the app's (docs/brand.md): short, plain, friendly, no exclamation marks.

// message renders content into a ready message.
func message(site Site, subject string, content Content) (mail.Message, error) {
	htmlBody, textBody, err := render(site, content)
	if err != nil {
		return mail.Message{}, err
	}
	logo := mail.InlineImage{ContentID: logoContentID, MediaType: "image/png", Data: logoPNG}
	return mail.Message{Subject: subject, Text: textBody, HTML: htmlBody, InlineImages: []mail.InlineImage{logo}}, nil
}

// PasswordReset mails the link that sets a new password.
func PasswordReset(site Site, name, link string) (mail.Message, error) {
	return message(site, "Reset your Lanes password", Content{
		Preheader: "Choose a new password within one hour.",
		Heading:   "Reset your password",
		Intro: []string{
			"Hello " + name + ",",
			"Someone asked to reset the password of your Lanes account. Use this button within one hour to choose a new one.",
			"Choosing a new password signs you out everywhere, ends your API tokens, those of your bots and the invite links you made, and unlinks Google, GitHub and other single sign-on logins from your account. Link them again in your profile afterwards.",
		},
		Button: &Button{Label: "Choose a new password", URL: link},
		Outro:  []string{"If this was not you, ignore this mail. Your password stays as it is."},
		Reason: "You got this mail because a password reset was requested for your account.",
	})
}

// SignedOutEverywhere tells the user that all their sessions, tokens and invites were ended.
func SignedOutEverywhere(site Site, name string, unlinkedProviders bool, loginLink string) (mail.Message, error) {
	ended := "All your sessions were ended, and your API tokens, those of your bots and the invite links you made stopped working."
	if unlinkedProviders {
		ended += " Google, GitHub and other single sign-on logins were unlinked from your account."
	}
	return message(site, "You were signed out of Lanes everywhere", Content{
		Preheader: "All your sessions were ended.",
		Heading:   "Signed out everywhere",
		Intro: []string{
			"Hello " + name + ",",
			ended,
			"You are signed out on every device and need to log in again.",
		},
		Button: &Button{Label: "Log in", URL: loginLink},
		Outro:  []string{"If this was not you, someone may have your password: use \"Forgot password\" on the login page to choose a new one."},
		Reason: "You got this mail because someone signed out of your Lanes account everywhere.",
	})
}

// Invite mails an invite link. teamName is empty for an invite to the instance itself.
func Invite(site Site, inviterName, teamName, link string, expiresAt time.Time) (mail.Message, error) {
	where := "Lanes"
	if teamName != "" {
		where = "the team " + teamName + " on Lanes"
	}
	return message(site, inviterName+" invited you to Lanes", Content{
		Preheader: inviterName + " invited you to join " + where + ".",
		Heading:   "You are invited",
		Intro: []string{
			inviterName + " invited you to join " + where + ".",
			"Create your account to get started.",
		},
		Button: &Button{Label: "Create your account", URL: link},
		Outro:  []string{fmt.Sprintf("The link works until %s.", expiresAt.UTC().Format("2006-01-02 15:04 MST"))},
		Reason: "You got this mail because " + inviterName + " entered your address on Lanes. If you do not know them, ignore it.",
	})
}

// Test is the mail an admin sends to check the SMTP settings.
func Test(site Site) (mail.Message, error) {
	return message(site, "Lanes test mail", Content{
		Preheader: "Email is set up correctly.",
		Heading:   "Email works",
		Intro:     []string{"This is a test mail from your Lanes server. Email is set up correctly."},
		Reason:    "You got this mail because an admin asked Lanes to send a test mail to their own address.",
	})
}

// ConfirmationPurpose is what a confirmed address is asked for, which the confirmation mail says.
type ConfirmationPurpose int

const (
	// ConfirmForCopies is the digests of notifications.
	ConfirmForCopies ConfirmationPurpose = iota
	// ConfirmForSummary is the summary email.
	ConfirmForSummary
	// ConfirmForTwoFactor is turning on two-step verification.
	ConfirmForTwoFactor
)

// confirmationWording is the part of the confirmation mail that depends on its purpose; the
// layout, the button, the 24 hours and the outro are the same for all.
type confirmationWording struct {
	subject, preheader, request, reason string
}

var confirmationWordings = map[ConfirmationPurpose]confirmationWording{
	ConfirmForCopies: {
		subject:   "Confirm your address for Lanes notifications",
		preheader: "Confirm this address to get your notifications by mail.",
		request:   "You asked for a copy of your Lanes notifications by mail.",
		reason:    "You got this mail because someone turned on mail copies of notifications for the Lanes account with this address.",
	},
	ConfirmForSummary: {
		subject:   "Confirm your address for your Lanes summary",
		preheader: "Confirm this address to get your summary by mail.",
		request:   "You asked for a summary of your Lanes cards by mail.",
		reason:    "You got this mail because someone turned on the summary email for the Lanes account with this address.",
	},
	ConfirmForTwoFactor: {
		subject:   "Confirm your address to turn on two-step verification",
		preheader: "Confirm this address to turn on two-step verification.",
		request:   "You asked to turn on two-step verification for your Lanes account.",
		reason:    "You got this mail because someone is turning on two-step verification for the Lanes account with this address.",
	},
}

// EmailConfirmation mails the link that confirms the address of the account for a purpose.
func EmailConfirmation(site Site, name, link string, purpose ConfirmationPurpose) (mail.Message, error) {
	wording := confirmationWordings[purpose]
	return message(site, wording.subject, Content{
		Preheader: wording.preheader,
		Heading:   "Confirm your address",
		Intro: []string{
			"Hello " + name + ",",
			wording.request + " Use this button within 24 hours to confirm that this address is yours.",
		},
		Button: &Button{Label: "Confirm address", URL: link},
		Outro:  []string{"If this was not you, ignore this mail. Nothing is sent to this address until the link is used."},
		Reason: wording.reason,
	})
}

// DigestEntry is one notification of a digest: a sentence, where it leads, and the board or team
// it belongs to, which groups the entries.
type DigestEntry struct {
	Group string
	Text  string
	URL   string
}

// NotificationDigest mails the notifications a person has not read yet. more counts those left
// out of entries. openURL leads into the app, unsubscribeURL to the page that turns the copies off.
func NotificationDigest(site Site, name string, entries []DigestEntry, more int, openURL, unsubscribeURL string) (mail.Message, error) {
	subject := fmt.Sprintf("%d new notifications in Lanes", len(entries)+more)
	if len(entries) == 1 && more == 0 {
		subject = entries[0].Text
	}
	var sections []Section
	for _, entry := range entries {
		item := Item{Text: entry.Text, URL: entry.URL}
		i := slices.IndexFunc(sections, func(section Section) bool { return section.Title == entry.Group })
		if i < 0 {
			sections = append(sections, Section{Title: entry.Group})
			i = len(sections) - 1
		}
		sections[i].Items = append(sections[i].Items, item)
	}
	if more > 0 {
		sections = append(sections, Section{Items: []Item{{Text: fmt.Sprintf("and %d more", more)}}})
	}
	msg, err := message(site, subject, Content{
		Preheader:      "What happened while you were away.",
		Heading:        "Your notifications",
		Intro:          []string{"Hello " + name + ",", "This is what you have not read yet:"},
		Sections:       sections,
		Button:         &Button{Label: "Open Lanes", URL: openURL},
		Reason:         "You get this because mail copies are on in your notification settings.",
		UnsubscribeURL: unsubscribeURL,
	})
	return msg, err
}
