// Package trello is a small client for the parts of the Trello REST API that the account import
// uses (docs/design.md, "Account import from Trello"). It talks to one host only and returns the
// board data in the shape of the JSON export, so that the importer in pkg/trelloimport reads
// both.
package trello

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gentoomaniac/lanes/pkg/trelloimport"
)

// APIBase is where Trello's API lives. Tests point a client at a fake server instead.
const APIBase = "https://api.trello.com"

const (
	// requestTimeout bounds a whole request including the body, which for a download can be big.
	requestTimeout = 10 * time.Minute
	// headerTimeout bounds the wait for the answer to start.
	headerTimeout = 30 * time.Second

	// maxRetries is how often a request that Trello answered with 429 is repeated.
	maxRetries = 3
	// defaultRetryWait is used when a 429 comes without a usable Retry-After header.
	defaultRetryWait = 5 * time.Second
	// maxRetryWait caps what Retry-After can make us wait, so one answer cannot stall a job.
	maxRetryWait = 30 * time.Second

	maxProfileBytes = 1 << 20
	maxMembersBytes = 8 << 20
	maxBoardsBytes  = 8 << 20
	// maxBoards bounds the board list.
	maxBoards = 2000
)

var (
	// ErrUnauthorized means Trello refused the key or token (wrong, revoked or expired).
	ErrUnauthorized = errors.New("trello refused the API key or token")
	// ErrTooLarge means a file is bigger than the limit that was given.
	ErrTooLarge = errors.New("file too large")
	// ErrHostNotAllowed means a photo address is not on a host the client may fetch from.
	ErrHostNotAllowed = errors.New("photo host is not allowed")
	// ErrNotFound means Trello does not know the object, or the token cannot see it.
	ErrNotFound = errors.New("trello does not have it")
)

// RefusedError is ErrUnauthorized with Trello's own reason ("invalid key", "invalid token",
// "unauthorized permission requested", ...), which tells people what to fix. The reason is
// Trello's short text answer; it never contains the key or token.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string {
	if e.Reason == "" {
		return ErrUnauthorized.Error()
	}
	return ErrUnauthorized.Error() + ": " + e.Reason
}

func (e *RefusedError) Unwrap() error { return ErrUnauthorized }

// refusalReason reads the start of a 401 answer as a short, printable reason.
func refusalReason(body io.Reader) string {
	text, _ := io.ReadAll(io.LimitReader(body, 200))
	reason := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.TrimSpace(string(text)))
	if len(reason) > 100 || strings.ContainsAny(reason, "<{") { // not Trello's plain text answer
		return ""
	}
	return reason
}

// trelloID is the form of Trello's object ids; ids end up in request paths, so they are checked.
var trelloID = regexp.MustCompile(`^[0-9a-f]{24}$`)

// Client calls Trello with one person's key and token. The credentials travel in the
// Authorization header, never in URLs, so they cannot end up in logs or error messages.
type Client struct {
	base       *url.URL
	authHeader string
	http       *http.Client
	// isStrict is true for Trello's real API: https on port 443 to the hosts in trelloHosts only,
	// and no connection to special addresses. Tests talk to a fake server on localhost, which
	// is not strict and only reaches that server.
	isStrict bool
}

// trelloHosts are the only hosts the credentialed requests go to or follow redirects to. api.trello.com
// answers the API calls and the attachment downloads, trello.com serves the web addresses the
// API sometimes redirects to, and Trello keeps older uploaded files on its S3 bucket. The list
// is a best effort from Trello's documentation (it cannot be checked offline): a download that
// ends up elsewhere fails and the file stays a link.
var trelloHosts = map[string]bool{
	"api.trello.com":                      true,
	"trello.com":                          true,
	"trello-attachments.s3.amazonaws.com": true,
}

// photoHosts serve the public board background photos: Trello's own bucket and Unsplash, whose
// photos can be picked as backgrounds. They are fetched without credentials and only through
// DownloadPhoto, never with the API calls.
var photoHosts = map[string]bool{
	"trello-backgrounds.s3.amazonaws.com": true,
	"images.unsplash.com":                 true,
}

// New returns a client for the API at base (APIBase, or a fake server in tests).
func New(base, apiKey, token string) (*Client, error) {
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Host == "" {
		return nil, fmt.Errorf("trello base address %q is not valid", base)
	}
	client := &Client{
		base:       baseURL,
		authHeader: fmt.Sprintf(`OAuth oauth_consumer_key=%q, oauth_token=%q`, apiKey, token),
		isStrict:   base == APIBase,
	}
	transport := safeTransport()
	if !client.isStrict {
		transport = http.DefaultTransport.(*http.Transport).Clone()
		transport.ResponseHeaderTimeout = headerTimeout
	}
	client.http = &http.Client{
		Transport: transport,
		Timeout:   requestTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if !client.isAllowedHost(req.URL, redirectHosts(via[0].URL)) {
				return fmt.Errorf("refusing to follow a redirect to %s", req.URL.Host)
			}
			return nil
		},
	}
	return client, nil
}

// redirectHosts are the hosts a request may be redirected to: a photo request stays on the photo
// hosts, so it never reaches the API, and everything else (which carries credentials) stays on
// trelloHosts.
func redirectHosts(first *url.URL) map[string]bool {
	if photoHosts[strings.ToLower(first.Hostname())] {
		return photoHosts
	}
	return trelloHosts
}

// isAllowedHost says whether the address is on one of the hosts, over https on port 443 (a client
// that is not strict only allows its fake server).
func (c *Client) isAllowedHost(address *url.URL, hosts map[string]bool) bool {
	if !c.isStrict {
		return address.Scheme == c.base.Scheme && address.Host == c.base.Host
	}
	port := address.Port()
	return address.Scheme == "https" && (port == "" || port == "443") && hosts[strings.ToLower(address.Hostname())]
}

// get sends an authorized GET and returns the open response for a 200; other statuses become
// errors. A 429 is repeated after the wait Trello asks for.
func (c *Client) get(ctx context.Context, path string, query url.Values) (*http.Response, error) {
	address := c.base.JoinPath(path)
	address.RawQuery = query.Encode()
	for attempt := 0; ; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Authorization", c.authHeader)
		response, err := c.http.Do(request)
		if err != nil {
			return nil, withoutAddress(err)
		}
		if response.StatusCode == http.StatusOK {
			return response, nil
		}
		var reason string
		if response.StatusCode == http.StatusUnauthorized {
			reason = refusalReason(response.Body)
		}
		response.Body.Close()
		switch {
		case response.StatusCode == http.StatusTooManyRequests && attempt < maxRetries:
			select {
			case <-time.After(retryWait(response.Header.Get("Retry-After"))):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case response.StatusCode == http.StatusUnauthorized:
			return nil, &RefusedError{Reason: reason}
		case response.StatusCode == http.StatusNotFound:
			return nil, ErrNotFound
		default:
			return nil, fmt.Errorf("trello answered %s", response.Status)
		}
	}
}

// withoutAddress drops the request address from a transport error: addresses of files do not
// belong in logs.
func withoutAddress(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("trello request failed: %w", urlErr.Err)
	}
	return err
}

func retryWait(header string) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || seconds < 0 {
		return defaultRetryWait
	}
	return min(time.Duration(seconds)*time.Second, maxRetryWait)
}

// getJSON fetches the path and decodes the answer, which may have at most limit bytes.
func (c *Client) getJSON(ctx context.Context, path string, query url.Values, limit int64, into any) error {
	response, err := c.get(ctx, path, query)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("trello answer is larger than %d bytes", limit)
	}
	return json.Unmarshal(data, into)
}

// Board is a board of the connected person, as listed for the selection.
type Board struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Closed       bool       `json:"closed"`
	LastActivity *time.Time `json:"dateLastActivity"`
	// Workspace is nil for boards outside workspaces.
	Workspace *Workspace `json:"organization"`
}

// Workspace is what Trello calls an organization.
type Workspace struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// Boards lists the boards the person is a member of, closed ones included.
func (c *Client) Boards(ctx context.Context) ([]Board, error) {
	var boards []Board
	err := c.getJSON(ctx, "/1/members/me/boards", url.Values{
		"filter":              {"all"},
		"fields":              {"id,name,closed,dateLastActivity"},
		"organization":        {"true"},
		"organization_fields": {"id,displayName"},
	}, maxBoardsBytes, &boards)
	if err == nil && len(boards) > maxBoards {
		err = fmt.Errorf("trello returned more than %d boards", maxBoards)
	}
	return boards, err
}

// BoardMembers lists the members of a board, for the mapping to Lanes users.
func (c *Client) BoardMembers(ctx context.Context, boardID string) ([]trelloimport.Member, error) {
	if !trelloID.MatchString(boardID) {
		return nil, ErrNotFound
	}
	var members []trelloimport.Member
	err := c.getJSON(ctx, "/1/boards/"+boardID+"/members", url.Values{"fields": {"id,fullName,username"}}, maxMembersBytes, &members)
	return members, err
}

// Me returns the person the token belongs to; it doubles as a check that key and token work.
func (c *Client) Me(ctx context.Context) (trelloimport.Member, error) {
	var me trelloimport.Member
	err := c.getJSON(ctx, "/1/members/me", url.Values{"fields": {"id,fullName,username"}}, maxProfileBytes, &me)
	return me, err
}

// Export fetches a board with everything the importer reads and returns it as if it had been
// uploaded as a JSON export, including its size budgets.
func (c *Client) Export(ctx context.Context, boardID string) (*trelloimport.Export, error) {
	if !trelloID.MatchString(boardID) {
		return nil, ErrNotFound
	}
	response, err := c.get(ctx, "/1/boards/"+boardID, url.Values{
		"fields":           {"id,name,prefs"},
		"labels":           {"all"},
		"lists":            {"all"},
		"cards":            {"all"},
		"card_attachments": {"true"},
		"checklists":       {"all"},
		"members":          {"all"},
		"member_fields":    {"id,fullName,username"},
		"actions":          {"commentCard"},
		"actions_limit":    {"1000"},
	})
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return trelloimport.Parse(response.Body)
}

// Download opens the content of a file attached to a card. A file that Trello announces as
// larger than maxBytes is refused; the caller limits the read too. The caller closes the body.
func (c *Client) Download(ctx context.Context, cardID, attachmentID, filename string, maxBytes int64) (io.ReadCloser, error) {
	if !trelloID.MatchString(cardID) || !trelloID.MatchString(attachmentID) {
		return nil, ErrNotFound
	}
	response, err := c.get(ctx, "/1/cards/"+cardID+"/attachments/"+attachmentID+"/download/"+url.PathEscape(filename), nil)
	if err != nil {
		return nil, err
	}
	if response.ContentLength > maxBytes {
		response.Body.Close()
		return nil, ErrTooLarge
	}
	return response.Body, nil
}

// DownloadPhoto opens a board background photo from its public address, without credentials.
// Only the photo hosts are fetched from; a photo that is announced as larger than maxBytes is
// refused, and the caller limits the read too. The caller closes the body.
func (c *Client) DownloadPhoto(ctx context.Context, photoURL string, maxBytes int64) (io.ReadCloser, error) {
	address, err := url.Parse(photoURL)
	if err != nil || address.User != nil || !c.isAllowedHost(address, photoHosts) {
		return nil, ErrHostNotAllowed
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, withoutAddress(err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("photo host answered %s", response.Status)
	}
	if response.ContentLength > maxBytes {
		response.Body.Close()
		return nil, ErrTooLarge
	}
	return response.Body, nil
}
