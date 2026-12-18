package templates

import (
	"strings"
	"testing"
	"time"
)

func summaryOf(t *testing.T, change func(data *SummaryData)) (subject, text, html string) {
	t.Helper()
	data := sampleSummary(site, false, true)
	change(&data)
	msg, err := DailySummary(site, data)
	if err != nil {
		t.Fatal(err)
	}
	return msg.Subject, msg.Text, msg.HTML
}

func TestSummarySubjectHasCountsAndNeverATitle(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*SummaryData)
		want   string
	}{
		"both":       {func(*SummaryData) {}, "Your Lanes summary, Fri 18 Dec: 3 overdue, 1 due today"},
		"weekly":     {func(d *SummaryData) { d.IsWeekly = true }, "Your Lanes week, Fri 18 Dec: 3 overdue, 1 due this week"},
		"no overdue": {func(d *SummaryData) { d.Overdue = SummaryCards{} }, "Your Lanes summary, Fri 18 Dec: 1 due today"},
		"no due":     {func(d *SummaryData) { d.Overdue, d.Due = SummaryCards{}, SummaryCards{} }, "Your Lanes summary, Fri 18 Dec"},
	} {
		subject, _, _ := summaryOf(t, c.change)
		if subject != c.want {
			t.Errorf("%s: subject %q, want %q", name, subject, c.want)
		}
		if strings.Contains(subject, "Release plan") {
			t.Errorf("%s: the subject has a title", name)
		}
	}
}

func TestSummaryLeavesOutEmptySectionsAndWordsTheOthers(t *testing.T) {
	t.Parallel()
	_, text, _ := summaryOf(t, func(d *SummaryData) { d.Soon, d.Changed = SummaryCards{}, SummaryCards{} })
	for _, want := range []string{
		"Overdue (3)", "Due today (1)", "12 unread notifications", "Roadmap\nhttps://lanes.example.com/b/1\n",
		"* LT-42 Release plan (Doing, due Wed 16 Dec, 09:00)", "https://lanes.example.com/b/1/c/1",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text lacks %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"Due in the next", "changed"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("the text has %q:\n%s", unwanted, text)
		}
	}
	_, text, _ = summaryOf(t, func(d *SummaryData) { d.IsWeekly, d.AssignedOnly, d.SoonDays = true, false, 1 })
	for _, want := range []string{"Due this week (1)", "Due in the following day (2)", "Cards that changed (1)"} {
		if !strings.Contains(text, want) {
			t.Errorf("the weekly text lacks %q:\n%s", want, text)
		}
	}
}

func TestSummaryCountsWhatIsCutAndLinksToTheRest(t *testing.T) {
	t.Parallel()
	subject, text, _ := summaryOf(t, func(d *SummaryData) {
		d.Overdue.Count, d.Overdue.IsCut = 50, true
		d.Notifications.Count, d.Notifications.MaxCount = 1000, 1000
	})
	if subject != "Your Lanes summary, Fri 18 Dec: 50+ overdue, 1 due today" {
		t.Errorf("subject %q", subject)
	}
	for _, want := range []string{"Overdue (50+)", "and more\n  https://lanes.example.com/cards", "1000+ unread notifications", "See all notifications\n  https://lanes.example.com/settings/notifications"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text lacks %q:\n%s", want, text)
		}
	}
}

func TestSummaryEscapesFlattensAndCutsUntrustedText(t *testing.T) {
	t.Parallel()
	nasty := SummaryCard{
		Ref: "LT-1", Title: "<script>alert(1)</script>\nSecond line\r\nthird\u2028fourth\tfifth", List: "List\nname",
		URL: "https://lanes.example.com/b/1/c/1",
	}
	long := SummaryCard{Title: strings.Repeat("é", 5000), URL: "https://lanes.example.com/b/1/c/2"}
	_, text, html := summaryOf(t, func(d *SummaryData) {
		d.Name = "Ada\nLovelace"
		d.Overdue = SummaryCards{Count: 2, Boards: []SummaryBoard{{Name: "Board\nname <b>", URL: "https://lanes.example.com/b/1", Cards: []SummaryCard{nasty, long}}}}
	})
	if strings.Contains(html, "<script>") || !strings.Contains(html, "&lt;script&gt;") {
		t.Error("the HTML has an unescaped title")
	}
	// The text is wrapped like a letter, so it is compared word by word.
	words := strings.Join(strings.Fields(text), " ")
	for _, want := range []string{"Hello Ada Lovelace,", "Board name <b> https://", "<script>alert(1)</script> Second line third fourth fifth (List name)"} {
		if !strings.Contains(words, want) {
			t.Errorf("the text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, strings.Repeat("é", 121)) || !strings.Contains(text, strings.Repeat("é", 119)+"…") {
		t.Error("a long title is not cut at 120 characters with an ellipsis")
	}
	if strings.Contains(text, "\r") || strings.Contains(text, "\u2028") {
		t.Error("the text has a line break from a title")
	}
}

func TestSummaryFooterHasTheSettingsAndTheUnsubscribeLink(t *testing.T) {
	t.Parallel()
	_, text, html := summaryOf(t, func(*SummaryData) {})
	for _, want := range []string{"Change these mails:\nhttps://lanes.example.com/settings/preferences", "Turn off these mails:\nhttps://lanes.example.com/unsubscribe?token=sample&scope=summary"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text lacks %q:\n%s", want, text)
		}
	}
	for _, want := range []string{`href="https://lanes.example.com/settings/preferences"`, "Open Lanes", "You get this because the summary email is on"} {
		if !strings.Contains(html, want) {
			t.Errorf("the HTML lacks %q", want)
		}
	}
	if strings.Contains(html, `src="http`) {
		t.Error("the mail loads a remote image")
	}
}

func TestSummaryDatesAreInTheUsersZone(t *testing.T) {
	t.Parallel()
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	subject, text, _ := summaryOf(t, func(d *SummaryData) {
		d.Location = tokyo
		d.Now = time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC) // already the 19th there
	})
	if !strings.HasPrefix(subject, "Your Lanes summary, Sat 19 Dec") || !strings.Contains(text, "due Wed 16 Dec, 17:00") {
		t.Errorf("subject %q, text:\n%s", subject, text)
	}
}
