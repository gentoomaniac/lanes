package templates

import (
	"strings"
	"testing"
	"time"
)

var site = Site{URL: "https://lanes.example.com"}

func TestPasswordResetHasTheLinkInBothVersions(t *testing.T) {
	link := "https://lanes.example.com/reset-password?token=abc_123"
	msg, err := PasswordReset(site, "Ada", link)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg.Text, "\n"+link+"\n") {
		t.Errorf("the text version needs the link on a line of its own:\n%s", msg.Text)
	}
	for _, want := range []string{`href="` + link + `"`, `name="color-scheme"`, "Choose a new password"} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("the HTML version lacks %q", want)
		}
	}
}

func TestPasswordResetMailWarnsThatLoginsAreUnlinked(t *testing.T) {
	msg, err := PasswordReset(site, "Ada", "https://lanes.example.com/reset-password?token=abc_123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg.HTML, "unlinks Google, GitHub") {
		t.Errorf("the mail does not say that the logins are unlinked:\n%s", msg.HTML)
	}
}

func TestSignedOutEverywhereMentionsUnlinkedLoginsOnlyWhenTheyWere(t *testing.T) {
	for _, unlinked := range []bool{false, true} {
		msg, err := SignedOutEverywhere(site, "Ada", unlinked, "https://lanes.example.com/login")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(msg.Text, "unlinked"); got != unlinked {
			t.Errorf("unlinked %v: the text says unlinked %v:\n%s", unlinked, got, msg.Text)
		}
	}
}

func TestUserTextIsEscapedInHTMLAndKeptInText(t *testing.T) {
	name := `<script>alert("x")</script> & Co`
	msg, err := Invite(site, name, "R&D", "https://lanes.example.com/register?invite=t", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg.HTML, "<script>") || !strings.Contains(msg.HTML, "&lt;script&gt;") {
		t.Errorf("the name must be escaped in the HTML version")
	}
	words := strings.Join(strings.Fields(msg.Text), " ") // the text is wrapped
	if !strings.Contains(words, name) || !strings.Contains(words, "the team R&D on Lanes") {
		t.Errorf("the text version keeps the words as they are:\n%s", msg.Text)
	}
}

func TestUnsafeLinkSchemesAreNotLinked(t *testing.T) {
	msg, err := PasswordReset(site, "Ada", "javascript:alert(1)")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg.HTML, `href="javascript:`) {
		t.Error("html/template must filter a javascript: link")
	}
}

func TestTextVersionWrapsParagraphsButNotLinks(t *testing.T) {
	long := strings.Repeat("word ", 30)
	link := "https://lanes.example.com/register?invite=" + strings.Repeat("x", 100)
	text := renderText(site, Content{Heading: "Hello", Intro: []string{long}, Button: &Button{Label: "Go", URL: link}, Reason: "Because."})
	for _, line := range strings.Split(text, "\n") {
		if len(line) > textWidth && line != link {
			t.Errorf("line too long: %q", line)
		}
	}
	if !strings.Contains(text, "\n"+link+"\n") {
		t.Error("the link must stay on one line")
	}
}

func TestEveryMailRenders(t *testing.T) {
	if err := WritePreviews(t.TempDir(), site); err != nil {
		t.Fatal(err)
	}
}
