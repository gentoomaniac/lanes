package templates

import (
	"strings"
	"testing"
)

func TestDigestOfOneNotificationIsNamedByIt(t *testing.T) {
	msg, err := NotificationDigest(site, "Bob", []DigestEntry{{Group: "Work", Text: "Anna commented on Plan", URL: site.URL + "/b/1/c/2"}}, 0,
		site.URL+"/", site.URL+"/unsubscribe?token=t")
	if err != nil {
		t.Fatal(err)
	}
	if msg.Subject != "Anna commented on Plan" {
		t.Errorf("subject %q", msg.Subject)
	}
}

func TestDigestGroupsByBoardCountsTheRestAndEscapes(t *testing.T) {
	entries := []DigestEntry{
		{Group: "Work", Text: `Anna wrote <b>"hi"</b> & left`, URL: site.URL + "/b/1/c/1"},
		{Group: "Home", Text: "Ben moved Chores", URL: site.URL + "/b/2/c/2"},
		{Group: "Work", Text: "Anna commented on Plan", URL: site.URL + "/b/1/c/3"},
	}
	msg, err := NotificationDigest(site, "Bob", entries, 7, site.URL+"/", site.URL+"/unsubscribe?token=t")
	if err != nil {
		t.Fatal(err)
	}
	if msg.Subject != "10 new notifications in Lanes" {
		t.Errorf("subject %q", msg.Subject)
	}
	if strings.Contains(msg.HTML, "<b>") || !strings.Contains(msg.HTML, "&lt;b&gt;") {
		t.Errorf("the text of an entry must be escaped in the HTML version")
	}
	// Entries of a board stay together, in the order the boards first appear.
	order := strings.Index(msg.Text, "Work\n----") < strings.Index(msg.Text, "Home\n----") &&
		strings.Index(msg.Text, "commented on Plan") < strings.Index(msg.Text, "Home\n----")
	if !order {
		t.Errorf("the entries are not grouped by board:\n%s", msg.Text)
	}
	for _, want := range []string{"and 7 more", `Anna wrote <b>"hi"</b> & left`, "/b/2/c/2", "Turn off these mails:\n" + site.URL + "/unsubscribe?token=t"} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("the text version lacks %q:\n%s", want, msg.Text)
		}
	}
	for _, want := range []string{"and 7 more", `href="` + site.URL + `/unsubscribe?token=t"`, "Open Lanes"} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("the HTML version lacks %q", want)
		}
	}
}
