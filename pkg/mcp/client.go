// Package mcp is the Model Context Protocol server of Lanes. Its tools call the JSON API like any
// other client, so a token has exactly the rights of its user, whether the tools run in the
// `lanes mcp` process on an agent's machine or inside the server behind /mcp.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// inProcessBase is the host of in-process requests; it never reaches a network.
const inProcessBase = "http://lanes.invalid"

// Client calls the Lanes API with one bearer token.
type Client struct {
	http  *http.Client
	base  string
	token string
	// api is the handler of an in-process client, nil for one that uses the network.
	api http.Handler
	// getOnly makes call refuse every method but GET, for code that must not write.
	getOnly bool
}

// APIError is an error answer of the API; Message is the text the API gave.
type APIError struct {
	Status  int
	Message string
	// RetryAfter is the API's Retry-After header, set with 429.
	RetryAfter string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
}

// apiTransport is the clients' own connection pool, not http.DefaultTransport, which anything in the
// process may close (httptest.Server.Close does in the tests).
var apiTransport = http.DefaultTransport.(*http.Transport).Clone()

// NewClient talks to the Lanes instance at baseURL over HTTP.
func NewClient(baseURL, token string) *Client {
	return &Client{
		http:  &http.Client{Timeout: 30 * time.Second, Transport: apiTransport},
		base:  strings.TrimSuffix(baseURL, "/"),
		token: token,
	}
}

// NewInProcessClient calls the API handler directly, through the same routes, authentication and
// permission checks as a request over the network.
func NewInProcessClient(api http.Handler, token string) *Client {
	return &Client{
		http:  &http.Client{Transport: handlerTransport{api}},
		base:  inProcessBase,
		token: token,
		api:   api,
	}
}

// readOnly returns a copy of the client that refuses everything but GET. A read token is refused
// by the API anyway; this makes the mistake fail in the tests of the code that has it.
func (c *Client) readOnly() *Client {
	readOnly := *c
	readOnly.getOnly = true
	return &readOnly
}

// maxResponseBytes bounds what one API answer may weigh, whichever transport carries it.
const maxResponseBytes = 16 << 20

// clientAddressKey is the context key of the address of the caller of /mcp (see NewHTTPHandler).
type clientAddressKey struct{}

// handlerTransport serves requests with a handler instead of the network.
type handlerTransport struct{ handler http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = withClientAddress(r)
	recorder := &boundedRecorder{header: http.Header{}, status: http.StatusOK}
	t.handler.ServeHTTP(recorder, r)
	// A handler that returned because the request's context ended did not answer; what it wrote
	// is not an answer, whatever its status says.
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if recorder.tooBig {
		return nil, fmt.Errorf("the API answer is larger than %d MiB", maxResponseBytes>>20)
	}
	return &http.Response{
		StatusCode: recorder.status, Status: http.StatusText(recorder.status), Header: recorder.header,
		Body: io.NopCloser(&recorder.body), Request: r, ContentLength: int64(recorder.body.Len()),
	}, nil
}

// withClientAddress gives an in-process request the address of the caller of /mcp, if the context
// has one, so that the API's logs and limits see the caller.
func withClientAddress(r *http.Request) *http.Request {
	address, ok := r.Context().Value(clientAddressKey{}).(string)
	if !ok {
		return r
	}
	r = r.Clone(r.Context())
	r.RemoteAddr = address
	return r
}

// boundedRecorder collects a handler's answer, refusing to hold more than maxResponseBytes.
type boundedRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	tooBig bool
}

func (b *boundedRecorder) Header() http.Header { return b.header }

func (b *boundedRecorder) WriteHeader(status int) { b.status = status }

func (b *boundedRecorder) Write(data []byte) (int, error) {
	if b.body.Len()+len(data) > maxResponseBytes {
		b.tooBig = true
		return 0, errors.New("response too large")
	}
	return b.body.Write(data)
}

// call sends one request. body, when not nil, is sent as JSON; the JSON response is decoded into
// out when out is not nil.
func (c *Client) call(ctx context.Context, method, path string, query url.Values, body, out any) error {
	if c.getOnly && method != http.MethodGet {
		return fmt.Errorf("a read-only client cannot %s %s", method, path)
	}
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := c.newRequest(ctx, method, path, query, payload)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// net/http errors name the URL, never the headers, so the token stays out of them.
		return fmt.Errorf("cannot reach Lanes: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		apiErr := apiError(resp.StatusCode, data)
		apiErr.RetryAfter = resp.Header.Get("Retry-After")
		return apiErr
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.Unmarshal(data, out)
}

// newRequest builds a request to the API that carries the token.
func (c *Client) newRequest(ctx context.Context, method, path string, query url.Values, payload io.Reader) (*http.Request, error) {
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	return req, nil
}

func apiError(status int, data []byte) *APIError {
	var body struct {
		Error string `json:"error"`
	}
	message := http.StatusText(status)
	if json.Unmarshal(data, &body) == nil && body.Error != "" {
		message = body.Error
	}
	return &APIError{Status: status, Message: message}
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.call(ctx, http.MethodGet, path, query, nil, out)
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	return c.call(ctx, http.MethodPost, path, nil, body, out)
}

func (c *Client) patch(ctx context.Context, path string, body, out any) error {
	return c.call(ctx, http.MethodPatch, path, nil, body, out)
}

func (c *Client) put(ctx context.Context, path string) error {
	return c.call(ctx, http.MethodPut, path, nil, nil, nil)
}

// putJSON is a PUT that replaces something with a body, unlike put, which only sets a mark.
func (c *Client) putJSON(ctx context.Context, path string, body, out any) error {
	return c.call(ctx, http.MethodPut, path, nil, body, out)
}

func (c *Client) delete(ctx context.Context, path string) error {
	return c.call(ctx, http.MethodDelete, path, nil, nil, nil)
}
