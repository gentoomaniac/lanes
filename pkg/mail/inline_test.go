package mail_test

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	netmail "net/mail"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/mailtest"
)

func TestInlineImageIsSentInMultipartRelated(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	picture := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0, 1, 2, 3, 250}, 100) // longer than a line
	msg := mail.Message{
		To: "bob@example.com", Subject: "Hi", Text: "plain text", HTML: `<img src="cid:logo@lanes">`,
		InlineImages: []mail.InlineImage{{ContentID: "logo@lanes", MediaType: "image/png", Data: picture}},
	}
	if err := send(server.Config(), msg); err != nil {
		t.Fatal(err)
	}
	parsed, err := netmail.ReadMessage(strings.NewReader(server.Messages()[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	mediaType, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("Content-Type %q: %v", mediaType, err)
	}
	alternatives := multipart.NewReader(parsed.Body, params["boundary"])
	text, err := alternatives.NextPart()
	if err != nil || !strings.HasPrefix(text.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("the text comes first: %v %v", text, err)
	}
	relatedPart, err := alternatives.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	mediaType, params, err = mime.ParseMediaType(relatedPart.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/related" || params["type"] != "text/html" {
		t.Fatalf("second alternative %q: %v", mediaType, err)
	}
	related := multipart.NewReader(relatedPart, params["boundary"])
	htmlPart, err := related.NextPart()
	if err != nil || !strings.HasPrefix(htmlPart.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("the HTML comes first: %v %v", htmlPart, err)
	}
	html, _ := io.ReadAll(htmlPart)
	imagePart, err := related.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	contentID := imagePart.Header.Get("Content-Id")
	if !strings.Contains(string(html), "cid:"+strings.Trim(contentID, "<>")) {
		t.Errorf("HTML %q does not refer to Content-ID %q", html, contentID)
	}
	if imagePart.Header.Get("Content-Type") != "image/png" || imagePart.Header.Get("Content-Disposition") != "inline" {
		t.Errorf("image headers: %v", imagePart.Header)
	}
	// The test server turns CRLF into LF. Go's multipart reader leaves base64 alone: decode it as a mail client would.
	encoded, _ := io.ReadAll(imagePart)
	for _, line := range strings.Split(strings.TrimSuffix(string(encoded), "\n"), "\n") {
		if len(line) > 76 {
			t.Errorf("base64 line of %d characters", len(line))
		}
	}
	decoded, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(bytes.ReplaceAll(encoded, []byte("\n"), nil))))
	if err != nil || !bytes.Equal(decoded, picture) {
		t.Errorf("the image does not round-trip: %v", err)
	}
	if _, err := related.NextPart(); err != io.EOF {
		t.Errorf("expected the end of multipart/related, got %v", err)
	}
}
