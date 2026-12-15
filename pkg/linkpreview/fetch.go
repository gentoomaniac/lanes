// Package linkpreview fetches the title, description, picture and icon of a web page for the
// link previews on cards. The address comes from a user, so every connection goes through the
// guard in dial.go: only public addresses on ports 80 and 443. See docs/design.md.
package linkpreview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
)

const (
	// requestTimeout bounds each request, headers and body.
	requestTimeout = 5 * time.Second
	maxRedirects   = 3
	// maxPageBytes is how much of a page is read: the head is at the start.
	maxPageBytes = 1 << 20
	// maxPreviewBytes is what one preview may download in all: the page and its images.
	maxPreviewBytes = 8 << 20
	maxURLBytes     = 2000

	// userAgent is all a site learns about us: no cookies, no referrer, no user data.
	userAgent = "Lanes link preview"
)

// Preview is what a page looks like in a card. Image and Favicon are nil when the page has none
// or they could not be used.
type Preview struct {
	Title, Description, SiteName string
	Image, Favicon               *Image
}

// Fetcher downloads previews through a client that can only reach the public internet.
type Fetcher struct {
	client *http.Client
}

// Option changes how a Fetcher connects.
type Option func(*guardedDialer)

// AllowForTests lets the fetcher connect to the "ip:port" addresses the function accepts, so
// that tests can serve pages from local servers. Production code never passes it, and no setting
// or environment variable does; see the build tag e2e in pkg/api for the browser test.
func AllowForTests(isAllowed func(hostPort string) bool) Option {
	return func(d *guardedDialer) { d.exempt = isAllowed }
}

func New(options ...Option) *Fetcher {
	dialer := newGuardedDialer()
	for _, option := range options {
		option(dialer)
	}
	return &Fetcher{client: &http.Client{
		Transport: dialer.transport(),
		Timeout:   requestTimeout,
		// No Jar: no cookies are kept or sent.
		CheckRedirect: checkRedirect,
	}}
}

// checkRedirect allows three redirects, none from https to http, and keeps the address of the
// page that linked here (Go copies the Referer along) away from the next host. The dialer checks
// where the redirect leads.
func checkRedirect(req *http.Request, via []*http.Request) error {
	req.Header.Del("Referer")
	if len(via) > maxRedirects {
		return errors.New("too many redirects")
	}
	if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return errors.New("refusing a redirect from https to http")
	}
	return nil
}

// Normalize returns the canonical form of an http(s) address, used as the cache key, or an error
// for anything that is not one. Addresses with a user name or password are refused.
func Normalize(raw string) (string, error) {
	if len(raw) > maxURLBytes {
		return "", errors.New("the address is too long")
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return "", errors.New("not an http or https address")
	}
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String(), nil
}

// Fetch downloads the page at the address (as Normalize returns it) and its picture and icon.
// A page without a title and picture is an error; a picture or icon that cannot be used is just
// left out.
func (f *Fetcher) Fetch(ctx context.Context, pageURL string) (Preview, error) {
	response, err := f.get(ctx, pageURL, "text/html,application/xhtml+xml")
	if err != nil {
		return Preview{}, err
	}
	defer response.Body.Close()
	mediaType, _, _ := strings.Cut(response.Header.Get("Content-Type"), ";")
	if mediaType = strings.ToLower(strings.TrimSpace(mediaType)); mediaType != "text/html" && mediaType != "application/xhtml+xml" {
		return Preview{}, fmt.Errorf("the address is not a web page (%q)", mediaType)
	}
	page := &countingReader{reader: io.LimitReader(response.Body, maxPageBytes)}
	body, err := charset.NewReader(page, response.Header.Get("Content-Type"))
	if err != nil {
		return Preview{}, err
	}
	meta := parseHead(body)
	budget := maxPreviewBytes - page.count
	pageAddress := response.Request.URL

	preview := Preview{Title: meta.Title, Description: meta.Description, SiteName: meta.SiteName}
	if preview.SiteName == "" {
		preview.SiteName = strings.TrimPrefix(pageAddress.Hostname(), "www.")
	}
	if meta.Image != "" {
		preview.Image = f.image(ctx, pageAddress, []string{meta.Image}, &budget, maxPhotoWidth, maxPhotoWidth*4, false)
	}
	preview.Favicon = f.image(ctx, pageAddress, append(meta.Favicons, "/favicon.ico"), &budget, maxIconSide, maxIconSide, true)
	if preview.Title == "" && preview.Image == nil {
		return Preview{}, errors.New("the page has no title and no picture")
	}
	return preview, nil
}

// image tries the references in order (at most three) and returns the first picture that
// downloads and decodes.
func (f *Fetcher) image(ctx context.Context, base *url.URL, references []string, budget *int64, maxWidth, maxHeight int, asPNG bool) *Image {
	for _, reference := range references[:min(len(references), 3)] {
		address, ok := resolveReference(base, reference)
		if !ok {
			continue
		}
		data, err := f.download(ctx, address, budget)
		if err != nil {
			continue
		}
		if image, err := reencode(ctx, data, maxWidth, maxHeight, asPNG); err == nil {
			return &image
		}
	}
	return nil
}

// download reads an image of at most maxImageBytes and charges what it read to the budget of the
// preview; with nothing left in the budget nothing is downloaded.
func (f *Fetcher) download(ctx context.Context, address string, budget *int64) ([]byte, error) {
	maxBytes := min(maxImageBytes, *budget)
	if maxBytes <= 0 {
		return nil, errors.New("the download budget of the preview is used up")
	}
	response, err := f.get(ctx, address, "image/*")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	*budget -= int64(len(data))
	if err == nil && int64(len(data)) > maxBytes {
		err = fmt.Errorf("more than %d bytes", maxBytes)
	}
	return data, err
}

func (f *Fetcher) get(ctx context.Context, address, accept string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", accept)
	response, err := f.client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("the server answered %s", response.Status)
	}
	return response, nil
}

// countingReader counts the bytes read through it.
type countingReader struct {
	reader io.Reader
	count  int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.count += int64(n)
	return n, err
}
