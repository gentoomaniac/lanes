package templates

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gentoomaniac/lanes/pkg/mail"
)

// The summary email, see "Daily summary mail" in docs/design.md. The caller decides what it
// lists (what the user may read, now); this file words it. Everything the caller passes is
// untrusted text: titles are cut and flattened to one line, and the HTML goes through the layout's
// escaping.

const (
	// summaryTitleRunes cuts the title of a card, so that one long title cannot swamp the mail.
	summaryTitleRunes = 120
	summaryNameRunes  = 80
)

// SummaryCard is one card line of the summary.
type SummaryCard struct {
	// ID is the card's, which the mail does not show: the sender checks access by it once more.
	ID    string
	Ref   string
	Title string
	List  string
	// Due is the due date; the layout words it in SummaryData.Location.
	Due *time.Time
	URL string
}

// SummaryBoard is the cards of one board, which head them in the mail.
type SummaryBoard struct {
	Name  string
	URL   string
	Cards []SummaryCard
}

// SummaryCards is one section of cards. Count is how many cards it lists (none leaves the section
// out); IsCut says there are more than the cap, which the sender did not count, so the mail says
// "50+" and "and more".
type SummaryCards struct {
	Count  int
	IsCut  bool
	Boards []SummaryBoard
}

// KeepOnly takes out the cards whose ids are not in the set, and the boards left without a card,
// and counts the section again.
func (cards *SummaryCards) KeepOnly(ids map[string]bool) {
	var boards []SummaryBoard
	cards.Count = 0
	for _, board := range cards.Boards {
		var kept []SummaryCard
		for _, card := range board.Cards {
			if ids[card.ID] {
				kept = append(kept, card)
			}
		}
		if len(kept) > 0 {
			board.Cards = kept
			boards = append(boards, board)
			cards.Count += len(kept)
		}
	}
	cards.Boards = boards
}

// countText is "3", or "50+" for a section that was cut.
func (cards SummaryCards) countText() string {
	if cards.IsCut {
		return fmt.Sprintf("%d+", cards.Count)
	}
	return fmt.Sprint(cards.Count)
}

// SummaryNotification is one line of the unread notifications; Text is made by the caller.
type SummaryNotification struct {
	Text string
	URL  string
}

// SummaryNotifications are the unread notifications. Count is how many there are (at most
// MaxCount, which reads "1000+"), Entries the newest of them.
type SummaryNotifications struct {
	Count    int
	MaxCount int
	Entries  []SummaryNotification
}

// SummaryData is what one summary says.
type SummaryData struct {
	Name string
	// Now is the time of the summary and Location the user's zone, which words every date.
	Now      time.Time
	Location *time.Location
	// IsWeekly makes the summary look a week ahead: "Due this week" instead of "Due today".
	IsWeekly bool
	// SoonDays is the length of the range of Soon; AssignedOnly says the cards are the user's own.
	SoonDays     int
	AssignedOnly bool

	Overdue, Due, Soon, Changed SummaryCards
	Notifications               SummaryNotifications

	// The addresses the mail links to.
	OpenURL, CardsURL, NotificationsURL, SettingsURL, UnsubscribeURL string
}

// DailySummary mails what needs the person's attention. It has no headers: the caller adds those
// of the unsubscribe link.
func DailySummary(site Site, data SummaryData) (mail.Message, error) {
	dueTitle, soonTitle := "Due today", fmt.Sprintf("Due in the next %s", days(data.SoonDays))
	subjectDue, subjectLead, heading := "due today", "Your Lanes summary", "Your summary"
	if data.IsWeekly {
		dueTitle, soonTitle = "Due this week", fmt.Sprintf("Due in the following %s", days(data.SoonDays))
		subjectDue, subjectLead, heading = "due this week", "Your Lanes week", "Your week"
	}
	changedTitle := "Cards that changed"
	if data.AssignedOnly {
		changedTitle = "Assigned cards that changed"
	}

	var sections []Section
	for _, list := range []struct {
		title string
		cards SummaryCards
	}{{"Overdue", data.Overdue}, {dueTitle, data.Due}, {soonTitle, data.Soon}, {changedTitle, data.Changed}} {
		sections = append(sections, cardSections(list.title, list.cards, data)...)
	}
	if n := data.Notifications; n.Count > 0 {
		sections = append(sections, notificationSection(n, data.NotificationsURL))
	}

	subject := fmt.Sprintf("%s, %s", subjectLead, data.Now.In(data.Location).Format("Mon 2 Jan"))
	var counts []string
	if data.Overdue.Count > 0 {
		counts = append(counts, data.Overdue.countText()+" overdue")
	}
	if data.Due.Count > 0 {
		counts = append(counts, data.Due.countText()+" "+subjectDue)
	}
	if len(counts) > 0 {
		subject += ": " + strings.Join(counts, ", ")
	}

	return message(site, subject, Content{
		Preheader:      "What needs your attention in Lanes.",
		Heading:        heading,
		Intro:          []string{"Hello " + oneLine(data.Name, summaryNameRunes) + ",", "This is what needs your attention:"},
		Sections:       sections,
		Button:         &Button{Label: "Open Lanes", URL: data.OpenURL},
		Reason:         "You get this because the summary email is on in your notification settings.",
		SettingsURL:    data.SettingsURL,
		UnsubscribeURL: data.UnsubscribeURL,
	})
}

func days(n int) string {
	if n == 1 {
		return "day"
	}
	return fmt.Sprintf("%d days", n)
}

// cardSections is one section of cards, a Section for each board, the first one with the title.
func cardSections(title string, cards SummaryCards, data SummaryData) []Section {
	if cards.Count == 0 {
		return nil
	}
	title = fmt.Sprintf("%s (%s)", title, cards.countText())
	var sections []Section
	for _, board := range cards.Boards {
		section := Section{Title: title, Subtitle: oneLine(board.Name, summaryTitleRunes), SubtitleURL: board.URL}
		title = ""
		for _, card := range board.Cards {
			section.Items = append(section.Items, Item{Text: cardLine(card, data.Location), URL: card.URL})
		}
		sections = append(sections, section)
	}
	if cards.IsCut {
		sections = append(sections, Section{Items: []Item{{Text: "and more", URL: data.CardsURL}}})
	}
	return sections
}

// cardLine is "LT-12 Release plan (To do, due Fri 18 Dec, 14:00)": the title, where the card is and
// when it is due, nothing else of the card.
func cardLine(card SummaryCard, location *time.Location) string {
	line := strings.Join(nonEmpty(oneLine(card.Ref, summaryNameRunes), oneLine(card.Title, summaryTitleRunes)), " ")
	var details []string
	if card.List != "" {
		details = append(details, oneLine(card.List, summaryNameRunes))
	}
	if card.Due != nil {
		details = append(details, "due "+card.Due.In(location).Format("Mon 2 Jan, 15:04"))
	}
	if len(details) > 0 {
		line += " (" + strings.Join(details, ", ") + ")"
	}
	return line
}

func notificationSection(n SummaryNotifications, notificationsURL string) Section {
	count := fmt.Sprint(n.Count)
	if n.Count >= n.MaxCount {
		count = fmt.Sprintf("%d+", n.MaxCount)
	}
	title := count + " unread notifications"
	if n.Count == 1 {
		title = "1 unread notification"
	}
	section := Section{Title: title}
	for _, entry := range n.Entries {
		section.Items = append(section.Items, Item{Text: oneLine(entry.Text, 2*summaryTitleRunes), URL: entry.URL})
	}
	if len(n.Entries) < n.Count {
		section.Items = append(section.Items, Item{Text: "See all notifications", URL: notificationsURL})
	}
	return section
}

func nonEmpty(parts ...string) []string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return kept
}

// oneLine makes untrusted text safe for the plain text version, where a line break would start
// a new line of the mail: control characters and line separators become spaces, runs of spaces
// one, and what is longer than limit runes is cut with an ellipsis.
func oneLine(text string, limit int) string {
	flat := strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == ' ' || r == ' '
	}), " ")
	if utf8.RuneCountInString(flat) <= limit {
		return flat
	}
	return string([]rune(flat)[:limit-1]) + "…"
}
