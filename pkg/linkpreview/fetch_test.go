package linkpreview

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// testFetcher reaches httptest servers on 127.0.0.1 and nothing else that is private.
func testFetcher() *Fetcher {
	return New(AllowForTests(func(hostPort string) bool { return strings.HasPrefix(hostPort, "127.0.0.1:") }))
}

func pngBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		picture.Set(x, 0, color.NRGBA{R: 200, A: 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// pngWithHeaderSize is a PNG whose header claims a size that its pixels do not have: the checks
// on the header must refuse it before any pixel memory is allocated.
func pngWithHeaderSize(t *testing.T, width, height uint32) []byte {
	t.Helper()
	data := pngBytes(t, 1, 1)
	// 8 bytes signature, 4 length, 4 "IHDR", then width and height, then the CRC of the chunk.
	binary.BigEndian.PutUint32(data[16:], width)
	binary.BigEndian.PutUint32(data[20:], height)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func serve(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func page(head string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><html><head>%s</head><body><h1>Body</h1></body></html>", head)
	}
}

func TestFetchReadsOpenGraphAndResolvesRelativeImages(t *testing.T) {
	var sawCookieOrReferrer atomic.Bool
	var userAgent atomic.Value
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		userAgent.Store(r.Header.Get("User-Agent"))
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			sawCookieOrReferrer.Store(true)
		}
		switch r.URL.Path {
		case "/dir/photo.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBytes(t, 1200, 300))
		case "/icon.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBytes(t, 128, 128))
		case "/dir/page":
			http.SetCookie(w, &http.Cookie{Name: "tracker", Value: "1"})
			page(`<title>Plain title</title>
				<meta property="og:title" content="  Mandarin   Duck ">
				<meta property="og:description" content="A &amp; B">
				<meta property="og:site_name" content="Shop">
				<meta property="og:image" content="photo.png">
				<link rel="shortcut icon" href="/icon.png">`)(w, r)
		}
	})
	preview, err := testFetcher().Fetch(context.Background(), server.URL+"/dir/page")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Title != "Mandarin Duck" || preview.Description != "A & B" || preview.SiteName != "Shop" {
		t.Errorf("text: %+v", preview)
	}
	if preview.Image == nil || preview.Image.ContentType != "image/jpeg" {
		t.Fatalf("image: %+v", preview.Image)
	}
	if preview.Favicon == nil || preview.Favicon.ContentType != "image/png" {
		t.Fatalf("favicon: %+v", preview.Favicon)
	}
	if got := userAgent.Load(); got != "Lanes link preview" {
		t.Errorf("user agent %v", got)
	}
	if sawCookieOrReferrer.Load() {
		t.Error("a request carried a cookie or a referrer")
	}
}

func TestFetchFallsBackToTwitterAndPlainTags(t *testing.T) {
	twitter := serve(t, page(`<meta name="twitter:title" content="Tweet title"><meta name="twitter:description" content="Tweet text">
		<meta name="twitter:image" content="/missing.png">`))
	preview, err := testFetcher().Fetch(context.Background(), twitter.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Title != "Tweet title" || preview.Description != "Tweet text" || preview.Image != nil {
		t.Errorf("twitter: %+v", preview)
	}
	if !strings.HasPrefix(preview.SiteName, "127.0.0.1") {
		t.Errorf("site name falls back to the host, got %q", preview.SiteName)
	}

	plain := serve(t, page(`<title>Just a title</title><meta name="description" content="Plain description">`))
	preview, err = testFetcher().Fetch(context.Background(), plain.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Title != "Just a title" || preview.Description != "Plain description" {
		t.Errorf("plain: %+v", preview)
	}

	empty := serve(t, page(`<meta charset="utf-8">`))
	if _, err := testFetcher().Fetch(context.Background(), empty.URL+"/"); err == nil {
		t.Error("a page without title and picture is no preview")
	}
}

func TestFetchStopsReadingAtTheHeadAndTheSizeLimit(t *testing.T) {
	// A title in the body, or beyond the first megabyte, is not read.
	body := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html><head></head><body><title>Body title</title></body></html>")
	})
	if _, err := testFetcher().Fetch(context.Background(), body.URL+"/"); err == nil {
		t.Error("the body must not be parsed")
	}
	long := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html><head><!--"+strings.Repeat("x", maxPageBytes)+"--><title>Too late</title></head></html>")
	})
	if _, err := testFetcher().Fetch(context.Background(), long.URL+"/"); err == nil {
		t.Error("a title after the first megabyte must not be read")
	}
}

func TestFetchRefusesWhatIsNotAWebPage(t *testing.T) {
	for name, contentType := range map[string]string{"pdf": "application/pdf", "image": "image/png", "json": "application/json"} {
		server := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Write([]byte("<title>t</title>"))
		})
		if _, err := testFetcher().Fetch(context.Background(), server.URL+"/"); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	missing := serve(t, http.NotFound)
	if _, err := testFetcher().Fetch(context.Background(), missing.URL+"/"); err == nil {
		t.Error("a 404 is no preview")
	}
}

func TestFetchFollowsAtMostThreeRedirects(t *testing.T) {
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var hop int
		if _, err := fmt.Sscanf(r.URL.Path, "/hop/%d", &hop); err == nil && hop > 0 {
			http.Redirect(w, r, fmt.Sprintf("/hop/%d", hop-1), http.StatusFound)
			return
		}
		page(`<title>Arrived</title>`)(w, r)
	})
	if preview, err := testFetcher().Fetch(context.Background(), server.URL+"/hop/3"); err != nil || preview.Title != "Arrived" {
		t.Errorf("three redirects: %+v, %v", preview, err)
	}
	if _, err := testFetcher().Fetch(context.Background(), server.URL+"/hop/4"); err == nil {
		t.Error("four redirects must fail")
	}
}

func TestRedirectsToSpecialAddressesAreRefused(t *testing.T) {
	var reached atomic.Bool
	for _, target := range []string{
		"http://10.0.0.1/", "http://192.168.1.1/", "http://172.16.0.1/", "http://169.254.169.254/latest/meta-data",
		"http://100.64.0.1/", "http://[::1]/", "http://[fd00::1]/", "http://[fe80::1]/", "http://[::ffff:10.0.0.1]/",
		"http://[::ffff:7f00:1]/", "http://0.0.0.0/", "http://224.0.0.1/", "http://127.0.0.2/",
	} {
		server := serve(t, func(w http.ResponseWriter, r *http.Request) {
			reached.Store(true)
			http.Redirect(w, r, target, http.StatusFound)
		})
		_, err := testFetcher().Fetch(context.Background(), server.URL+"/")
		if err == nil || !reached.Load() {
			t.Errorf("%s: redirect was followed (err %v)", target, err)
		}
		reached.Store(false)
	}
}

func TestImageRedirectsAndPortsAreGuardedToo(t *testing.T) {
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/photo" {
			http.Redirect(w, r, "http://10.0.0.1/photo.png", http.StatusFound)
			return
		}
		page(`<title>T</title><meta property="og:image" content="/photo">`)(w, r)
	})
	preview, err := testFetcher().Fetch(context.Background(), server.URL+"/")
	if err != nil || preview.Image != nil {
		t.Errorf("an image behind a redirect to a private address: %+v, %v", preview.Image, err)
	}
}

func TestTheGuardWithoutTestOptions(t *testing.T) {
	dialer := newGuardedDialer()
	dialer.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		answers := map[string][]netip.Addr{
			"private.example":  {netip.MustParseAddr("10.1.2.3")},
			"mixed.example":    {netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("192.168.0.1")},
			"mapped.example":   {netip.MustParseAddr("::ffff:127.0.0.1")},
			"metadata.example": {netip.MustParseAddr("169.254.169.254")},
		}
		return answers[host], nil
	}
	for _, address := range []string{
		"private.example:80", "mixed.example:443", "mapped.example:80", "metadata.example:80", // names resolving to special addresses
		"127.0.0.1:80", "[::1]:443", "10.0.0.1:443", "[fd00::1]:80", "100.64.0.1:80", // address literals
		"8.8.8.8:8080", "8.8.8.8:22", "8.8.8.8:0", "unknown.example:8443", // ports
	} {
		conn, err := dialer.dialContext(context.Background(), "tcp", address)
		if err == nil {
			conn.Close()
			t.Errorf("%s: connected", address)
		}
	}

	// The same through the client: the loopback server must be out of reach.
	server := serve(t, func(w http.ResponseWriter, r *http.Request) { t.Error("the server was reached") })
	if _, err := New().Fetch(context.Background(), server.URL+"/"); err == nil {
		t.Error("loopback must be refused without the test option")
	}
}

func TestImageLimits(t *testing.T) {
	big := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(bytes.Repeat([]byte{0}, maxImageBytes+10))
	})
	budget := int64(maxPreviewBytes)
	if _, err := testFetcher().download(context.Background(), big.URL+"/", &budget); err == nil {
		t.Error("an image above 5 MB must be refused")
	}
	if budget >= maxPreviewBytes {
		t.Error("the bytes of the refused download are not charged to the budget")
	}
	empty := int64(0)
	if _, err := testFetcher().download(context.Background(), big.URL+"/", &empty); err == nil {
		t.Error("nothing may be downloaded without budget")
	}

	if _, err := reencodeNow(pngWithHeaderSize(t, maxImageSide+1, 1), 600, 600, false); err == nil {
		t.Error("a very wide image must be refused before decoding")
	}
	if _, err := reencodeNow(pngWithHeaderSize(t, 3000, 3000), 600, 600, false); err == nil {
		t.Error("an image above the pixel limit must be refused before decoding")
	}
	if _, err := reencodeNow([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), 600, 600, false); err == nil {
		t.Error("SVG is not an accepted image type")
	}
	scaled, err := reencodeNow(pngBytes(t, 1200, 300), 600, 2400, false)
	if err != nil {
		t.Fatal(err)
	}
	if config, _, err := image.DecodeConfig(bytes.NewReader(scaled.Data)); err != nil || config.Width != 600 || config.Height != 150 {
		t.Errorf("scaled image: %+v, %v", config, err)
	}
	small, err := reencodeNow(pngBytes(t, 20, 10), 600, 2400, true)
	if err != nil {
		t.Fatal(err)
	}
	if config, _, _ := image.DecodeConfig(bytes.NewReader(small.Data)); config.Width != 20 {
		t.Errorf("a small image must not grow: %+v", config)
	}
}

func TestNormalize(t *testing.T) {
	good := map[string]string{
		"https://Example.COM":             "https://example.com/",
		" http://example.com/a?b=1#frag ": "http://example.com/a?b=1",
		"https://example.com:8443/x":      "https://example.com:8443/x",
		"https://example.com/a%20b":       "https://example.com/a%20b",
	}
	for raw, want := range good {
		if got, err := Normalize(raw); err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"", "ftp://example.com/", "javascript:alert(1)", "file:///etc/passwd", "//example.com/",
		"https://user:pass@example.com/", "https://", "example.com", "https://example.com/" + strings.Repeat("a", maxURLBytes),
	} {
		if got, err := Normalize(raw); err == nil {
			t.Errorf("Normalize(%q) = %q, want an error", raw, got)
		}
	}
}

func TestJPEGScanBombsAndOddSamplingAreRefused(t *testing.T) {
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	data := encoded.Bytes()
	if _, err := reencodeNow(data, 600, 600, false); err != nil {
		t.Fatalf("a normal JPEG: %v", err)
	}

	// The same file with the scan repeated: a small file that would decode the picture many times.
	scanStart := bytes.Index(data, []byte{0xFF, 0xDA})
	scan := data[scanStart : len(data)-2]
	bomb := append(append([]byte{}, data[:len(data)-2]...), bytes.Repeat(scan, 40)...)
	bomb = append(bomb, 0xFF, 0xD9)
	if _, err := reencodeNow(bomb, 600, 600, false); err == nil || !strings.Contains(err.Error(), "scans") {
		t.Errorf("a JPEG with 41 scans: %v", err)
	}

	// Sampling factors of 16x16 in the frame header.
	frameStart := bytes.Index(data, []byte{0xFF, 0xC0})
	odd := append([]byte{}, data...)
	odd[frameStart+2+2+6+1] = 0xFF
	if _, err := reencodeNow(odd, 600, 600, false); err == nil {
		t.Error("a JPEG with unusual sampling factors must be refused")
	}
}

func TestDecodesGiveUpAtTheDeadlineAndAreLimitedInParallel(t *testing.T) {
	picture := pngBytes(t, 20, 10)
	if _, err := reencode(context.Background(), picture, 600, 600, true); err != nil {
		t.Fatal(err)
	}
	// With every slot taken by stuck decodes, a new one waits for its deadline and gives up.
	for range maxDecodes {
		decodeSlots <- struct{}{}
	}
	defer func() {
		for range maxDecodes {
			<-decodeSlots
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := reencode(ctx, picture, 600, 600, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("decode without a free slot: %v", err)
	}
}

func TestCompressionIsNotRequested(t *testing.T) {
	var acceptEncoding atomic.Value
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		acceptEncoding.Store(r.Header.Get("Accept-Encoding"))
		page(`<title>Plain</title>`)(w, r)
	})
	if _, err := testFetcher().Fetch(context.Background(), server.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if got := acceptEncoding.Load(); got != "" {
		t.Errorf("Accept-Encoding %q: compressed bodies would not be counted by their size on the wire", got)
	}
}

func TestRedirectRules(t *testing.T) {
	request := func(address string) *http.Request {
		req, _ := http.NewRequest("GET", address, nil)
		req.Header.Set("Referer", "https://origin.example/")
		return req
	}
	next := request("https://elsewhere.example/")
	if err := checkRedirect(next, []*http.Request{request("https://a.example/")}); err != nil || next.Header.Get("Referer") != "" {
		t.Errorf("https to https: %v, referer %q", err, next.Header.Get("Referer"))
	}
	if err := checkRedirect(request("http://a.example/"), []*http.Request{request("https://a.example/")}); err == nil {
		t.Error("a downgrade to http must be refused")
	}
	if err := checkRedirect(request("https://a.example/"), []*http.Request{request("http://a.example/")}); err != nil {
		t.Errorf("an upgrade to https: %v", err)
	}
}

func TestDialExemptionIsExactAndDoesNotRelaxOtherAddresses(t *testing.T) {
	server := serve(t, page(`<title>Allowed</title>`))
	exact := strings.TrimPrefix(server.URL, "http://")
	fetcher := New(AllowForTests(func(hostPort string) bool { return hostPort == exact }))
	if _, err := fetcher.Fetch(context.Background(), server.URL+"/"); err != nil {
		t.Fatalf("the exempt address: %v", err)
	}
	// Same host, another port: not exempt, so the port rule refuses it.
	other := serve(t, page(`<title>Nope</title>`))
	if _, err := fetcher.Fetch(context.Background(), other.URL+"/"); err == nil {
		t.Error("only the exact address is exempt")
	}
}

func TestDialStopsAtTheDeadline(t *testing.T) {
	dialer := newGuardedDialer()
	dialer.lookup = func(ctx context.Context, _ string) ([]netip.Addr, error) {
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := dialer.dialContext(ctx, "tcp", "example.com:80"); err == nil {
		t.Error("a finished context must stop the dial")
	}
}
