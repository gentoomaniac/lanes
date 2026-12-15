package api_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentBoardPhotosLeaveOneConsistentPhoto(t *testing.T) {
	f := newAttachmentFixture(t)
	photoPath := "/api/boards/" + f.boardID + "/background-image"
	picture := pngBytes(t)

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.owner.upload(photoPath, "bg.png", picture)
		}()
	}
	wg.Wait()

	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	photoID := strings.TrimPrefix(view["board"].(obj)["background"].(string), "image:")
	if resp, _ := f.owner.fetch("/api/attachments/" + photoID); resp.StatusCode != http.StatusOK {
		t.Errorf("the background photo is gone: %d", resp.StatusCode)
	}
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored, want 1", got)
	}
}

// upload sends file as the multipart field "file". The part claims to be a PNG whatever it is.
func (c *client) upload(path, filename string, file []byte) (int, obj) {
	c.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="` + filename + `"`},
		"Content-Type":        {"image/png"},
	})
	if err != nil {
		c.t.Fatal(err)
	}
	part.Write(file)
	form.Close()

	req, err := http.NewRequest("POST", c.url+path, &body)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Requested-With", "lanes")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out obj
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// uploadOK uploads and returns the attachment.
func (c *client) uploadOK(path, filename string, file []byte) obj {
	c.t.Helper()
	status, out := c.upload(path, filename, file)
	if status != http.StatusCreated {
		c.t.Fatalf("upload %s: status %d (%v)", path, status, out)
	}
	return out
}

// fetch does a GET with extra headers and returns the response and its body.
func (c *client) fetch(path string, headers ...string) (*http.Response, []byte) {
	c.t.Helper()
	req, err := http.NewRequest("GET", c.url+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, body
}

// storedFiles counts the files the server keeps, ignoring uploads in progress.
func storedFiles(e *env) int {
	count := 0
	filepath.WalkDir(e.filesDir, func(path string, entry fs.DirEntry, err error) error {
		relative, _ := filepath.Rel(e.filesDir, path)
		if err == nil && !entry.IsDir() && !strings.HasPrefix(relative, "tmp"+string(os.PathSeparator)) {
			count++
		}
		return nil
	})
	return count
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// attachmentFixture is a board with one card; Ada owns it, Bob is a member, Cleo an observer.
type attachmentFixture struct {
	boardFixture
	e              *env
	bob, cleo, eve *client
	cardID         string
}

func newAttachmentFixture(t *testing.T) attachmentFixture {
	e := newEnv(t)
	f := attachmentFixture{boardFixture: newBoardFixture(e), e: e}
	f.bob, f.cleo, f.eve = e.register("bob"), e.register("cleo"), e.register("eve")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"email": "bob@example.com", "role": "editor"})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"email": "cleo@example.com", "role": "viewer"})
	f.cardID = f.addCard(f.todo, "Card")
	return f
}

func TestAttachmentPermissions(t *testing.T) {
	f := newAttachmentFixture(t)
	uploadPath := "/api/cards/" + f.cardID + "/attachments"
	picture := pngBytes(t)

	if status, _ := f.eve.upload(uploadPath, "a.png", picture); status != http.StatusNotFound {
		t.Errorf("non-member upload: %d, want 404", status)
	}
	if status, _ := f.cleo.upload(uploadPath, "a.png", picture); status != http.StatusForbidden {
		t.Errorf("observer upload: %d, want 403", status)
	}
	if status, _ := f.e.newClient().upload(uploadPath, "a.png", picture); status != http.StatusUnauthorized {
		t.Errorf("logged-out upload: %d, want 401", status)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Fatalf("refused uploads left %d files", got)
	}

	uploaded := f.bob.uploadOK(uploadPath, "a.png", picture)
	filePath := "/api/attachments/" + id(uploaded)

	for name, tc := range map[string]struct {
		who  *client
		want int
	}{"owner": {f.owner, 200}, "member": {f.bob, 200}, "observer": {f.cleo, 200}, "non-member": {f.eve, 404}, "logged out": {f.e.newClient(), 401}} {
		if resp, _ := tc.who.fetch(filePath); resp.StatusCode != tc.want {
			t.Errorf("%s download: %d, want %d", name, resp.StatusCode, tc.want)
		}
	}

	f.cleo.expect(http.StatusForbidden, "DELETE", filePath, nil)
	f.eve.expect(http.StatusNotFound, "DELETE", filePath, nil)
	// All editors are equal: Bob deletes the owner's file.
	other := f.owner.uploadOK(uploadPath, "b.png", picture)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+id(other), nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", filePath, nil)
	f.bob.uploadOK(uploadPath, "c.png", picture)
}

func TestPublicBoardAttachmentsAreReadableLoggedOut(t *testing.T) {
	f := newAttachmentFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"visibility": "world"})
	uploaded := f.owner.uploadOK("/api/cards/"+f.cardID+"/attachments", "a.png", pngBytes(t))

	visitor := f.e.newClient()
	if resp, _ := visitor.fetch("/api/attachments/" + id(uploaded)); resp.StatusCode != http.StatusOK {
		t.Errorf("logged-out download from a public board: %d", resp.StatusCode)
	}
	if status, _ := visitor.upload("/api/cards/"+f.cardID+"/attachments", "a.png", pngBytes(t)); status != http.StatusUnauthorized {
		t.Errorf("logged-out upload: %d", status)
	}
}

func TestDownloadHeadersAndCaching(t *testing.T) {
	f := newAttachmentFixture(t)
	picture := pngBytes(t)
	uploaded := f.owner.uploadOK("/api/cards/"+f.cardID+"/attachments", "pic.png", picture)
	path := "/api/attachments/" + id(uploaded)

	resp, body := f.owner.fetch(path)
	if !bytes.Equal(body, picture) {
		t.Error("downloaded bytes differ from the upload")
	}
	for header, want := range map[string]string{
		"Content-Type":            "image/png",
		"Content-Disposition":     `inline; filename=pic.png`,
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "sandbox",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s: %q, want %q", header, got, want)
		}
	}

	resp, _ = f.owner.fetch(path, "If-None-Match", resp.Header.Get("ETag"))
	if resp.StatusCode != http.StatusNotModified {
		t.Errorf("conditional request: %d, want 304", resp.StatusCode)
	}
	resp, body = f.owner.fetch(path, "Range", "bytes=0-3")
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, picture[:4]) {
		t.Errorf("range request: %d, %q", resp.StatusCode, body)
	}
}

func TestContentTypeIsSniffedAndOnlyRasterImagesAreInline(t *testing.T) {
	f := newAttachmentFixture(t)
	uploadPath := "/api/cards/" + f.cardID + "/attachments"
	files := map[string][]byte{
		"page.png":    []byte("<!DOCTYPE html><html><script>alert(1)</script></html>"),
		"drawing.png": []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"bare.png":    []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
		"notes.txt":   []byte("just text"),
	}
	for filename, content := range files {
		uploaded := f.owner.uploadOK(uploadPath, filename, content)
		resp, _ := f.owner.fetch("/api/attachments/" + id(uploaded))
		if disposition := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(disposition, "attachment") {
			t.Errorf("%s: Content-Disposition %q, want attachment", filename, disposition)
		}
		if strings.Contains(uploaded["content_type"].(string), "png") {
			t.Errorf("%s: client's content type was trusted: %v", filename, uploaded["content_type"])
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Content-Security-Policy") != "sandbox" {
			t.Errorf("%s: missing security headers", filename)
		}
	}
}

func TestUploadSizeLimit(t *testing.T) {
	f := newAttachmentFixture(t) // limit: 1 MB
	uploadPath := "/api/cards/" + f.cardID + "/attachments"
	const limit = 1 << 20

	f.owner.uploadOK(uploadPath, "exact.bin", make([]byte, limit))
	if status, _ := f.owner.upload(uploadPath, "big.bin", make([]byte, limit+1)); status != http.StatusRequestEntityTooLarge {
		t.Errorf("file over the limit: %d, want 413", status)
	}
	if status, _ := f.owner.upload(uploadPath, "huge.bin", make([]byte, 3*limit)); status != http.StatusRequestEntityTooLarge {
		t.Errorf("file far over the limit: %d, want 413", status)
	}
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored, want only the one that fit", got)
	}
}

func TestCardCover(t *testing.T) {
	f := newAttachmentFixture(t)
	uploadPath := "/api/cards/" + f.cardID + "/attachments"
	cardPath := "/api/cards/" + f.cardID
	picture := f.owner.uploadOK(uploadPath, "pic.png", pngBytes(t))
	text := f.owner.uploadOK(uploadPath, "notes.txt", []byte("text"))
	otherCard := f.addCard(f.todo, "Other")
	foreign := f.owner.uploadOK("/api/cards/"+otherCard+"/attachments", "pic.png", pngBytes(t))

	f.owner.expect(http.StatusBadRequest, "PATCH", cardPath, obj{"cover_attachment_id": id(text)})
	f.owner.expect(http.StatusBadRequest, "PATCH", cardPath, obj{"cover_attachment_id": id(foreign)})
	f.owner.expect(http.StatusBadRequest, "PATCH", cardPath, obj{"cover_attachment_id": "not-an-id"})
	f.cleo.expect(http.StatusForbidden, "PATCH", cardPath, obj{"cover_attachment_id": id(picture)})

	card := f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"cover_attachment_id": id(picture)})
	if card["cover_attachment_id"] != id(picture) || card["attachment_count"] != float64(2) {
		t.Fatalf("card after setting the cover: %v", card)
	}
	if len(card["attachments"].([]any)) != 2 {
		t.Errorf("card detail lists %d attachments, want 2", len(card["attachments"].([]any)))
	}
	for _, summary := range f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["cards"].([]any) {
		if summary.(obj)["id"] == f.cardID && summary.(obj)["cover_attachment_id"] != id(picture) {
			t.Errorf("board view lacks the cover: %v", summary)
		}
	}

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+id(picture), nil)
	if card := f.owner.expect(http.StatusOK, "GET", cardPath, nil); card["cover_attachment_id"] != nil {
		t.Errorf("cover survived deleting its image: %v", card["cover_attachment_id"])
	}
	card = f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"cover_attachment_id": nil})
	if card["cover_attachment_id"] != nil {
		t.Errorf("cover not cleared: %v", card)
	}
}

func TestDeletingThingsDeletesTheirFiles(t *testing.T) {
	f := newAttachmentFixture(t)
	picture := pngBytes(t)
	upload := func(cardID string) string {
		return id(f.owner.uploadOK("/api/cards/"+cardID+"/attachments", "pic.png", picture))
	}

	single := upload(f.cardID)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+single, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("deleting an attachment left %d files", got)
	}

	// A card, its list and its board go one level at a time.
	upload(f.cardID)
	f.owner.expect(http.StatusConflict, "DELETE", "/api/cards/"+f.cardID, nil)
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("refused card deletion left %d files, want 1", got)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+f.cardID, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("deleting a card left %d files", got)
	}

	listCard := f.addCard(f.done, "In a list")
	upload(listCard)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/lists/"+f.done, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("deleting a list left %d files", got)
	}

	upload(f.addCard(f.todo, "On the board"))
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID, nil)
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("deleting a board left %d files", got)
	}
}

func TestBoardBackgroundPhoto(t *testing.T) {
	f := newAttachmentFixture(t)
	photoPath := "/api/boards/" + f.boardID + "/background-image"
	picture := pngBytes(t)

	if status, _ := f.cleo.upload(photoPath, "bg.png", picture); status != http.StatusForbidden {
		t.Errorf("viewer uploads a board photo: %d, want 403", status)
	}
	if status, _ := f.owner.upload(photoPath, "bg.txt", []byte("not an image")); status != http.StatusBadRequest {
		t.Errorf("non-image board photo: %d, want 400", status)
	}
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/boards/"+f.boardID, obj{"background": "image:" + f.cardID})

	status, first := f.owner.upload(photoPath, "one.png", picture)
	if status != http.StatusCreated || !strings.HasPrefix(first["background"].(string), "image:") {
		t.Fatalf("board photo: %d %v", status, first)
	}
	firstID := strings.TrimPrefix(first["background"].(string), "image:")
	// Everybody who sees the board sees its photo.
	if resp, _ := f.cleo.fetch("/api/attachments/" + firstID); resp.StatusCode != http.StatusOK {
		t.Errorf("observer fetches the board photo: %d", resp.StatusCode)
	}

	_, second := f.owner.upload(photoPath, "two.png", picture)
	if second["background"] == first["background"] || storedFiles(f.e) != 1 {
		t.Errorf("replacing the photo kept %d files", storedFiles(f.e))
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"background": "color:#0079bf"})
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("switching to a colour kept %d files", got)
	}

	f.owner.upload(photoPath, "three.png", picture)
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	photoID := strings.TrimPrefix(view["board"].(obj)["background"].(string), "image:")
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+photoID, nil)
	view = f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if view["board"].(obj)["background"] != "color:#0079bf" {
		t.Errorf("background after deleting the photo: %v", view["board"].(obj)["background"])
	}
}
