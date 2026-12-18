// Package templates builds the branded emails (docs/brand.md, "Mails"): one layout, rendered as
// a table-based HTML version with inline CSS and as a readable plain text version. The mails
// themselves (password reset, invite, test) are in mails.go; they only fill in a Content.
package templates

import (
	"bytes"
	_ "embed"
	"html/template"
	"strings"
	"unicode/utf8"
)

// Site is the Lanes instance that sends the mail.
type Site struct {
	// URL is the public address of the instance, without a trailing slash. It is only linked:
	// the logo travels inside the mail, so the mail works for an instance nobody can reach.
	URL string
}

// logoContentID names the logo part of a mail; the HTML refers to it as "cid:" plus this ID.
const logoContentID = "lanes-logo@mail.lanes"

//go:embed mail-logo.png
var logoPNG []byte

// Button is the one primary action of a mail. Its link is also written out in both versions, for
// clients that block buttons and for people who like to see where a link goes.
type Button struct {
	Label string
	URL   string
}

// Section is a titled list of lines, each one optionally a link; the title may be empty. A
// subtitle, optionally a link, sits between the title and the lines (a mail that groups its
// lines under headings).
type Section struct {
	Title       string
	Subtitle    string
	SubtitleURL string
	Items       []Item
}

// Item is one line of a Section. Without a URL it is plain text.
type Item struct {
	Text string
	URL  string
}

// Content is everything one mail says. Every field is plain text; the layout escapes it.
type Content struct {
	// Preheader is the preview line some clients show after the subject.
	Preheader string
	Heading   string
	// Intro comes before the button, Outro (the small print) after it.
	Intro []string
	// Sections come after the intro and before the button.
	Sections []Section
	Button   *Button
	Outro    []string
	// Reason tells why the recipient got the mail; it goes in the footer.
	Reason string
	// SettingsURL, when set, adds a line to the footer that leads to the settings of the mail.
	SettingsURL string
	// UnsubscribeURL, when set, adds a line to the footer that leads to turning the mails off.
	UnsubscribeURL string
}

//go:embed layout.html.tmpl
var layoutSource string

var layout = template.Must(template.New("layout").Parse(layoutSource))

// layoutData is what layout.html.tmpl sees.
type layoutData struct {
	Content
	Site    Site
	LogoSrc template.URL // html/template would drop the cid: scheme from a plain string
}

// render returns the HTML and the plain text version of a mail.
func render(site Site, content Content) (htmlBody, textBody string, err error) {
	var page bytes.Buffer
	if err := layout.Execute(&page, layoutData{Content: content, Site: site, LogoSrc: template.URL("cid:" + logoContentID)}); err != nil {
		return "", "", err
	}
	return page.String(), renderText(site, content), nil
}

const textWidth = 72

// renderText writes the plain version: the same words as the HTML, wrapped like a letter. Links
// are on lines of their own so that mail clients make them clickable and nothing breaks them.
func renderText(site Site, content Content) string {
	var out strings.Builder
	out.WriteString(content.Heading + "\n" + strings.Repeat("=", utf8.RuneCountInString(content.Heading)) + "\n\n")
	for _, paragraph := range content.Intro {
		out.WriteString(wrap(paragraph, textWidth) + "\n\n")
	}
	for _, section := range content.Sections {
		if section.Title != "" {
			out.WriteString(section.Title + "\n" + strings.Repeat("-", utf8.RuneCountInString(section.Title)) + "\n")
		}
		if section.Subtitle != "" {
			out.WriteString(section.Subtitle + "\n")
			if section.SubtitleURL != "" {
				out.WriteString(section.SubtitleURL + "\n")
			}
		}
		for _, item := range section.Items {
			out.WriteString("* " + strings.ReplaceAll(wrap(item.Text, textWidth-2), "\n", "\n  ") + "\n")
			if item.URL != "" {
				out.WriteString("  " + item.URL + "\n")
			}
		}
		out.WriteString("\n")
	}
	if content.Button != nil {
		out.WriteString(content.Button.Label + ":\n" + content.Button.URL + "\n\n")
	}
	for _, paragraph := range content.Outro {
		out.WriteString(wrap(paragraph, textWidth) + "\n\n")
	}
	out.WriteString("--\nLanes: " + site.URL + "\n" + wrap(content.Reason, textWidth) + "\n")
	if content.SettingsURL != "" {
		out.WriteString("Change these mails:\n" + content.SettingsURL + "\n")
	}
	if content.UnsubscribeURL != "" {
		out.WriteString("Turn off these mails:\n" + content.UnsubscribeURL + "\n")
	}
	return out.String()
}

// wrap breaks text at word boundaries; a word longer than the width stays whole.
func wrap(text string, width int) string {
	var out strings.Builder
	lineLength := 0
	for _, word := range strings.Fields(text) {
		wordLength := utf8.RuneCountInString(word)
		switch {
		case lineLength == 0:
		case lineLength+1+wordLength > width:
			out.WriteByte('\n')
			lineLength = 0
		default:
			out.WriteByte(' ')
			lineLength++
		}
		out.WriteString(word)
		lineLength += wordLength
	}
	return out.String()
}
