package templates

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestLogoIsAnInlineImageTheHTMLRefersTo(t *testing.T) {
	msg, err := Test(site)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.InlineImages) != 1 {
		t.Fatalf("want the logo as the one inline image, got %d", len(msg.InlineImages))
	}
	logo := msg.InlineImages[0]
	if logo.MediaType != "image/png" || !bytes.HasPrefix(logo.Data, []byte("\x89PNG")) {
		t.Errorf("the logo is not a PNG: %s", logo.MediaType)
	}
	if want := `<img src="cid:` + logo.ContentID + `" width="40" height="40" alt="Lanes"`; !strings.Contains(msg.HTML, want) {
		t.Errorf("the HTML lacks %s", want)
	}
	if strings.Contains(msg.HTML, "mail-logo.png") {
		t.Errorf("the HTML must not load the logo from the network")
	}
}

func TestEmbeddedLogoIsThePublicOne(t *testing.T) {
	public, err := os.ReadFile("../../../web/public/mail-logo.png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(public, logoPNG) {
		t.Error("pkg/mail/templates/mail-logo.png differs from web/public/mail-logo.png; copy the new one over")
	}
}
