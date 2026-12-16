package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// putAvatar uploads file as the multipart field "file" of PUT /api/me/avatar.
func (c *client) putAvatar(file []byte, headers ...string) (int, obj) {
	c.t.Helper()
	return c.putAvatarTo("/api/me/avatar", file, headers...)
}

// putAvatarTo uploads file as the multipart field "file" of PUT path.
func (c *client) putAvatarTo(path string, file []byte, headers ...string) (int, obj) {
	c.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="me"`}})
	if err != nil {
		c.t.Fatal(err)
	}
	part.Write(file)
	form.Close()
	req, err := http.NewRequest("PUT", c.url+path, &body)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Requested-With", "lanes")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out obj
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (c *client) putAvatarOK(file []byte) obj {
	c.t.Helper()
	status, out := c.putAvatar(file)
	if status != http.StatusOK {
		c.t.Fatalf("upload avatar: %d %v", status, out)
	}
	return out
}

func solid(width, height int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.NRGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jpegWithEXIF is a JPEG with an APP1 segment (EXIF) right after the start marker.
func jpegWithEXIF(t *testing.T, secret string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, solid(40, 30), nil); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte("Exif\x00\x00"), secret...)
	segment := append([]byte{0xFF, 0xE1, byte((len(exif) + 2) >> 8), byte(len(exif) + 2)}, exif...)
	data := buf.Bytes()
	return append(append(append([]byte{}, data[:2]...), segment...), data[2:]...)
}

// A 1x1 lossless WebP.
const tinyWebP = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="

func TestAvatarUploadAcceptsEveryImageTypeAndStoresA256PNG(t *testing.T) {
	t.Parallel()
	var gifBuf, jpegBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, solid(50, 20), nil); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpegBuf, solid(300, 500), nil); err != nil {
		t.Fatal(err)
	}
	webp, _ := base64.StdEncoding.DecodeString(tinyWebP)
	files := map[string][]byte{
		"png": encodePNG(t, solid(1000, 400)), "jpeg": jpegBuf.Bytes(), "gif": gifBuf.Bytes(), "webp": webp,
	}
	for name, file := range files {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ada := e.register("ada")
			updated := ada.putAvatarOK(file)
			avatarURL, _ := updated["avatar_url"].(string)
			if !strings.HasPrefix(avatarURL, "/api/users/"+ada.id+"/avatar?v=") {
				t.Fatalf("avatar_url = %v", updated["avatar_url"])
			}
			resp, body := ada.fetch(avatarURL)
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
				t.Fatalf("serve: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
			}
			stored, err := png.Decode(bytes.NewReader(body))
			if err != nil || stored.Bounds().Dx() != 256 || stored.Bounds().Dy() != 256 {
				t.Fatalf("stored avatar: %v %v", err, stored.Bounds())
			}
			if got := storedFiles(e); got != 1 {
				t.Errorf("%d files stored, want 1", got)
			}
		})
	}
}

func TestAvatarIsCroppedToTheCentre(t *testing.T) {
	t.Parallel()
	// Left third red, middle third blue, right third green: a centre crop is all blue.
	thirds := [3]color.NRGBA{{R: 255, A: 255}, {B: 255, A: 255}, {G: 255, A: 255}}
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	for y := range 100 {
		for x := range 300 {
			img.Set(x, y, thirds[x/100])
		}
	}
	e := newEnv(t)
	ada := e.register("ada")
	updated := ada.putAvatarOK(encodePNG(t, img))
	_, body := ada.fetch(updated["avatar_url"].(string))
	stored, _ := png.Decode(bytes.NewReader(body))
	for _, point := range []image.Point{{2, 2}, {128, 128}, {253, 253}} {
		if r, g, b, _ := stored.At(point.X, point.Y).RGBA(); r != 0 || g != 0 || b == 0 {
			t.Errorf("pixel %v is not blue: %v %v %v", point, r, g, b)
		}
	}
}

func TestAvatarReencodingDropsEXIF(t *testing.T) {
	t.Parallel()
	const secret = "GPS-52.52N-13.40E"
	e := newEnv(t)
	ada := e.register("ada")
	upload := jpegWithEXIF(t, secret)
	if !bytes.Contains(upload, []byte(secret)) {
		t.Fatal("the test file carries no EXIF")
	}
	updated := ada.putAvatarOK(upload)
	_, body := ada.fetch(updated["avatar_url"].(string))
	if bytes.Contains(body, []byte(secret)) || bytes.Contains(body, []byte("Exif")) {
		t.Error("the stored avatar still carries the EXIF data")
	}
	if _, err := png.Decode(bytes.NewReader(body)); err != nil {
		t.Errorf("stored avatar is not a PNG: %v", err)
	}
}

func TestAvatarUploadRefusesBadFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	for name, tc := range map[string]struct {
		file []byte
		want int
	}{
		"too large":       {append(encodePNG(t, solid(2, 2)), make([]byte, 5<<20)...), http.StatusRequestEntityTooLarge},
		"too many pixels": {encodePNG(t, image.NewGray(image.Rect(0, 0, 4097, 1))), http.StatusBadRequest},
		"not an image":    {[]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), http.StatusBadRequest},
		"truncated":       {encodePNG(t, solid(64, 64))[:80], http.StatusBadRequest},
	} {
		if status, out := ada.putAvatar(tc.file); status != tc.want {
			t.Errorf("%s: status %d (%v), want %d", name, status, out, tc.want)
		}
	}
	if got := storedFiles(e); got != 0 {
		t.Errorf("refused uploads left %d files", got)
	}
	if me := ada.expect(http.StatusOK, "GET", "/api/me", nil); me["avatar_url"] != nil {
		t.Errorf("avatar_url after refused uploads: %v", me["avatar_url"])
	}
}

func TestAvatarAtThePixelLimitIsAccepted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	ada.putAvatarOK(encodePNG(t, image.NewGray(image.Rect(0, 0, 4096, 1))))
}

func TestReplacingAndDeletingAnAvatarRemovesTheOldFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	ada.putAvatarOK(encodePNG(t, solid(10, 10)))
	ada.putAvatarOK(encodePNG(t, solid(12, 12)))
	if got := storedFiles(e); got != 1 {
		t.Fatalf("after replacing: %d files, want 1", got)
	}
	deleted := ada.expect(http.StatusOK, "DELETE", "/api/me/avatar", nil)
	if deleted["avatar_url"] != nil || storedFiles(e) != 0 {
		t.Errorf("after delete: avatar_url %v, %d files", deleted["avatar_url"], storedFiles(e))
	}
	if resp, _ := ada.fetch("/api/users/" + ada.id + "/avatar"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("deleted avatar: %d, want 404", resp.StatusCode)
	}
	ada.expect(http.StatusOK, "DELETE", "/api/me/avatar", nil)
}

func TestAvatarServingHeadersAndVisibility(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	avatarURL := ada.putAvatarOK(encodePNG(t, solid(10, 10)))["avatar_url"].(string)

	resp, _ := bob.fetch(avatarURL)
	wantHeaders := map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'",
		"Cache-Control":           "private, no-cache",
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("another user's avatar: %d", resp.StatusCode)
	}
	for name, want := range wantHeaders {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Error("no ETag")
	}
	if resp, body := bob.fetch(avatarURL, "If-None-Match", etag); resp.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Errorf("revalidation: %d with %d bytes, want 304", resp.StatusCode, len(body))
	}
	if resp, _ := bob.fetch("/api/users/" + bob.id + "/avatar?v=1"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("user without avatar: %d, want 404", resp.StatusCode)
	}

	visitor := e.newClient()
	if resp, _ := visitor.fetch(avatarURL); resp.StatusCode != http.StatusNotFound {
		t.Errorf("visitor without a shared world board: %d, want 404", resp.StatusCode)
	}
	createBoard(ada, obj{"title": "Open", "visibility": "world"})
	if resp, _ := visitor.fetch(avatarURL); resp.StatusCode != http.StatusOK {
		t.Errorf("visitor, member of a world board: %d, want 200", resp.StatusCode)
	}
}

// TestVisitorsSeeTheAvatarsOfEverySourceOfARole: owner, board member, person of the owning team
// and person of a member team have a role on a world board; somebody on a members board does not.
func TestVisitorsSeeTheAvatarsOfEverySourceOfARole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner, member, teamPerson, memberTeamPerson, stranger := e.register("owner"), e.register("member"), e.register("teamer"), e.register("guest"), e.register("stranger")
	people := []*client{owner, member, teamPerson, memberTeamPerson, stranger}
	avatarURLs := map[*client]string{}
	for _, person := range people {
		avatarURLs[person] = person.putAvatarOK(encodePNG(t, solid(10, 10)))["avatar_url"].(string)
	}
	owningTeam := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Owners"}))
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+owningTeam+"/members", obj{"user_id": teamPerson.id, "role": "member"})
	guestTeam := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+guestTeam+"/members", obj{"user_id": memberTeamPerson.id, "role": "member"})

	world := createBoard(owner, obj{"title": "Open", "visibility": "world", "owner_team_id": owningTeam})
	owner.expect(http.StatusCreated, "POST", "/api/boards/"+world+"/members", obj{"user_id": member.id, "role": "viewer"})
	owner.expect(http.StatusCreated, "POST", "/api/boards/"+world+"/teams", obj{"team_id": guestTeam, "role": "viewer"})
	createBoard(stranger, obj{"title": "Closed"})

	visitor := e.newClient()
	for person, want := range map[*client]int{owner: 200, member: 200, teamPerson: 200, memberTeamPerson: 200, stranger: 404} {
		if resp, _ := visitor.fetch(avatarURLs[person]); resp.StatusCode != want {
			t.Errorf("visitor fetching the avatar of %s: %d, want %d", person.id, resp.StatusCode, want)
		}
	}
}

func TestAnonymousAvatarReadsShareThePublicReadLimit(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.AnonymousReadsPerAddressPerMinute = 2
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}), withLimits(lim))
	ada := e.register("ada")
	avatarURL := ada.putAvatarOK(encodePNG(t, solid(10, 10)))["avatar_url"].(string)

	visitor := e.newClient()
	for range 2 {
		if resp, _ := visitor.fetch(avatarURL); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("visitor within the limit: %d", resp.StatusCode)
		}
	}
	if resp, _ := visitor.fetch(avatarURL); resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("visitor over the limit: %d, want 429", resp.StatusCode)
	}
	for range 3 {
		if resp, _ := ada.fetch(avatarURL); resp.StatusCode != http.StatusOK {
			t.Errorf("a logged-in user is not limited: %d", resp.StatusCode)
		}
	}
}

func TestAvatarURLAppearsWhereverUsersDo(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	avatarURL := f.owner.putAvatarOK(encodePNG(t, solid(10, 10)))["avatar_url"]
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/comments", obj{"body": "hello"})
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.cardID+"/members/"+f.owner.id, nil)

	if me := f.owner.expect(http.StatusOK, "GET", "/api/me", nil); me["avatar_url"] != avatarURL {
		t.Errorf("me: %v", me["avatar_url"])
	}
	card := f.bob.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)
	if got := card["members"].([]any)[0].(obj)["avatar_url"]; got != avatarURL {
		t.Errorf("card member: %v", got)
	}
	if got := card["comments"].([]any)[0].(obj)["avatar_url"]; got != avatarURL {
		t.Errorf("comment: %v", got)
	}
	view := f.bob.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	for _, m := range view["members"].([]any) {
		member := m.(obj)
		if (member["avatar_url"] == avatarURL) != (member["user_id"] == f.owner.id) {
			t.Errorf("board member %v: avatar_url %v", member["name"], member["avatar_url"])
		}
	}
	for _, u := range f.owner.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		if (u["avatar_url"] == avatarURL) != (u["id"] == f.owner.id) {
			t.Errorf("admin users, %v: %v", u["name"], u["avatar_url"])
		}
	}
}

func TestAdminRemovesAnAvatar(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, bob := e.register("ada"), e.register("bob")
	bob.putAvatarOK(encodePNG(t, solid(10, 10)))

	bob.expect(http.StatusForbidden, "DELETE", "/api/admin/users/"+bob.id+"/avatar", nil)
	e.newClient().expect(http.StatusUnauthorized, "DELETE", "/api/admin/users/"+bob.id+"/avatar", nil)
	if got := storedFiles(e); got != 1 {
		t.Fatalf("a refused removal changed the files: %d", got)
	}
	removed := admin.expect(http.StatusOK, "DELETE", "/api/admin/users/"+bob.id+"/avatar", nil)
	if removed["avatar_url"] != nil || storedFiles(e) != 0 {
		t.Errorf("after removal: avatar_url %v, %d files", removed["avatar_url"], storedFiles(e))
	}
	admin.expect(http.StatusNotFound, "DELETE", "/api/admin/users/00000000-0000-0000-0000-000000000000/avatar", nil)
}

func TestAvatarVersionChangesWithEveryUpload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	first := ada.putAvatarOK(encodePNG(t, solid(10, 10)))["avatar_url"]
	second := ada.putAvatarOK(encodePNG(t, solid(10, 10)))["avatar_url"]
	if first == second {
		t.Errorf("two uploads share the URL %v", first)
	}
}

func TestAvatarUploadsAreRateLimitedPerUser(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	small := encodePNG(t, solid(4, 4))
	for i := range 10 {
		if status, out := ada.putAvatar(small); status != http.StatusOK {
			t.Fatalf("upload %d: %d %v", i+1, status, out)
		}
	}
	if status, _ := ada.putAvatar(small); status != http.StatusTooManyRequests {
		t.Errorf("11th upload: %d, want 429", status)
	}
	if status, _ := bob.putAvatar(small); status != http.StatusOK {
		t.Errorf("another user's upload: %d, want 200", status)
	}
}

func TestAvatarRefusesPicturesWhoseHeaderAndBodyDisagree(t *testing.T) {
	t.Parallel()
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, solid(50, 20), nil); err != nil {
		t.Fatal(err)
	}
	webp, _ := base64.StdEncoding.DecodeString(tinyWebP)
	// A GIF whose logical screen is small but whose frame is huge: the decoder would allocate
	// the frame from its own header.
	frameBomb := []byte("GIF89a\x0a\x00\x0a\x00\x00\x00\x00" + "\x2c\x00\x00\x00\x00\xff\xea\xff\xea\x00\x02\x00;")
	// An animated WebP: extended header with the animation flag.
	animated := append([]byte("RIFF\x1a\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x02\x00\x00\x00"), make([]byte, 10)...)

	e := newEnv(t)
	ada := e.register("ada")
	for name, file := range map[string][]byte{
		"gif cut off after the header":  gifBuf.Bytes()[:30],
		"webp cut off after the header": webp[:24],
		"gif frame larger than screen":  frameBomb,
		"animated webp":                 animated,
	} {
		if status, out := ada.putAvatar(file); status != http.StatusBadRequest {
			t.Errorf("%s: status %d (%v), want 400", name, status, out)
		}
	}
	_, out := ada.putAvatar(animated)
	if msg, _ := out["error"].(string); !strings.Contains(msg, "animated WebP is not supported") {
		t.Errorf("animated webp message: %q", msg)
	}
	if got := storedFiles(e); got != 0 {
		t.Errorf("refused uploads left %d files", got)
	}
}

// TestAvatarRefusesAJPEGWithManyScans: a small progressive JPEG with thousands of scans decodes
// the picture over and over, like for link previews.
func TestAvatarRefusesAJPEGWithManyScans(t *testing.T) {
	t.Parallel()
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, solid(16, 16), nil); err != nil {
		t.Fatal(err)
	}
	data := encoded.Bytes()
	scan := data[bytes.Index(data, []byte{0xFF, 0xDA}) : len(data)-2]
	bomb := append(append([]byte{}, data[:len(data)-2]...), bytes.Repeat(scan, 40)...)
	bomb = append(bomb, 0xFF, 0xD9)

	ada := newEnv(t).register("ada")
	if status, out := ada.putAvatar(data); status != http.StatusOK {
		t.Fatalf("a normal JPEG: %d %v", status, out)
	}
	status, out := ada.putAvatar(bomb)
	if msg, _ := out["error"].(string); status != http.StatusBadRequest || !strings.Contains(msg, "too complex") {
		t.Errorf("a JPEG with 41 scans: %d %q", status, msg)
	}
}

func TestDisabledAccountsAndRevokedTokensCannotSetAnAvatar(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, bob := e.register("ada"), e.register("bob")
	created := bob.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "t"})
	bearer := "Bearer " + created["token"].(string)
	small := encodePNG(t, solid(4, 4))

	anonymous := e.newClient()
	if status, _ := anonymous.putAvatar(small, "Authorization", bearer); status != http.StatusOK {
		t.Fatalf("a token sets the avatar: %d", status)
	}
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/tokens/"+id(created), nil)
	if status, _ := anonymous.putAvatar(small, "Authorization", bearer); status != http.StatusUnauthorized {
		t.Errorf("revoked token: %d, want 401", status)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})
	if status, _ := bob.putAvatar(small); status != http.StatusUnauthorized {
		t.Errorf("disabled account: %d, want 401", status)
	}
}

func TestBotIconIsSetByItsManagersAndServedLikeAnAvatar(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	ada := e.register("ada")
	bob := e.register("bob")
	carol := e.register("carol")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "admin"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": carol.id, "role": "member"})
	personal, _ := newBot(t, e, ada, "Triage", "")
	shared, _ := newBot(t, e, ada, "Deploy", team)
	icon := encodePNG(t, solid(300, 200))

	// The owner sets it; the bot lists with it and the picture is served at the same URL as a person's.
	status, set := ada.putAvatarTo("/api/bots/"+personal+"/avatar", icon)
	url, _ := set["avatar_url"].(string)
	if status != http.StatusOK || !strings.HasPrefix(url, "/api/users/"+personal+"/avatar?v=") {
		t.Fatalf("set bot icon: %d %v", status, set)
	}
	if resp, _ := bob.fetch(url); resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("serve bot icon: %d", resp.StatusCode)
	}
	if list := ada.expectList(http.StatusOK, "GET", "/api/bots", nil); list[0]["avatar_url"] != url {
		t.Fatalf("list of bots: %v", list)
	}

	// Another person cannot touch it, nor can a plain member of the team, but the team's admin can.
	for _, other := range []*client{bob, carol} {
		if status, _ := other.putAvatarTo("/api/bots/"+personal+"/avatar", icon); status != http.StatusNotFound {
			t.Fatalf("a stranger setting the icon: %d", status)
		}
		other.expectStatus(http.StatusNotFound, "DELETE", "/api/bots/"+personal+"/avatar", nil)
	}
	if status, _ := carol.putAvatarTo("/api/bots/"+shared+"/avatar", icon); status != http.StatusForbidden {
		t.Fatalf("a team member setting the icon: %d", status)
	}
	if status, _ := bob.putAvatarTo("/api/bots/"+shared+"/avatar", icon); status != http.StatusOK {
		t.Fatalf("a team admin setting the icon: %d", status)
	}

	// The upload takes the rules of avatars: only pictures, and no file is left behind.
	if status, _ := ada.putAvatarTo("/api/bots/"+personal+"/avatar", []byte("not a picture")); status != http.StatusBadRequest {
		t.Fatalf("a text file as icon: %d", status)
	}
	removed := ada.expect(http.StatusOK, "DELETE", "/api/bots/"+personal+"/avatar", nil)
	if removed["avatar_url"] != nil {
		t.Fatalf("removed icon: %v", removed)
	}
	if got := storedFiles(e); got != 1 {
		t.Errorf("%d files stored, want the one of the team bot", got)
	}
}
