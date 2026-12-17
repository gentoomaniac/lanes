package webpush

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"syscall"
	"time"

	"github.com/gentoomaniac/lanes/pkg/safenet"
)

const (
	// padTo hides the length of a message from the push service up to this many bytes.
	padTo = 256
	// maxAnswerBody is how much of an answer is read before the connection is reused or closed.
	maxAnswerBody = 4 << 10
)

// Subscription is what the browser gave the page: where to send and the keys to encrypt with.
type Subscription struct {
	Endpoint string
	P256dh   []byte
	Auth     []byte
}

// Urgency is the Urgency header of RFC 8030: how soon a dozing device should be woken.
type Urgency string

const (
	UrgencyLow    Urgency = "low"
	UrgencyNormal Urgency = "normal"
	UrgencyHigh   Urgency = "high"
)

// Message is one notification to one subscription.
type Message struct {
	Payload []byte
	TTL     time.Duration
	Urgency Urgency
}

// Outcome is what a send came to, by the status class the push service answered with.
type Outcome int

const (
	// Delivered: the push service accepted the message (2xx).
	Delivered Outcome = iota
	// Gone: the subscription no longer exists (404, 410) and is to be deleted.
	Gone
	// Retry: a later attempt may work (429, 5xx, no answer).
	Retry
	// Rejected: the push service refused the message (other statuses); retrying does not help.
	Rejected
)

// Result is the Outcome with what the caller logs and schedules by.
type Result struct {
	Outcome Outcome
	// Status is the HTTP status, 0 when there was no answer.
	Status int
	// RetryAfter is the Retry-After the push service asked for, 0 when it gave none.
	RetryAfter time.Duration
	// Err is the transport error, set only when there was no answer.
	Err error
}

// Sender sends encrypted messages to push services.
type Sender struct {
	Client *http.Client
	Signer *Signer
}

// NewClient is the HTTP client for push services, whose addresses come from users: it connects to
// public addresses only (checked at connect time, so DNS answers cannot lead it into the local
// network), on port 443, follows no redirects and uses no proxy from the environment.
func NewClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: refuseUnlessPublicHTTPS}
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:           nil,
			DialContext:     dialer.DialContext,
			MaxConnsPerHost: 8,
			IdleConnTimeout: 90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func refuseUnlessPublicHTTPS(network, address string, conn syscall.RawConn) error {
	if err := safenet.RefuseSpecialAddress(network, address, conn); err != nil {
		return err
	}
	if _, port, _ := net.SplitHostPort(address); port != "443" {
		return &net.AddrError{Err: "push services are reached on port 443 only", Addr: address}
	}
	return nil
}

// Send encrypts the message for the subscription and posts it. The caller has validated the
// endpoint; Send only needs its origin for the VAPID audience.
func (s *Sender) Send(ctx context.Context, sub Subscription, msg Message) Result {
	endpoint, err := url.Parse(sub.Endpoint)
	if err != nil {
		return Result{Outcome: Rejected, Err: err}
	}
	authorization, err := s.Signer.Authorization(endpoint.Scheme + "://" + endpoint.Host)
	if err != nil {
		return Result{Outcome: Rejected, Err: err}
	}
	body, err := Encrypt(msg.Payload, sub.P256dh, sub.Auth, padTo)
	if err != nil {
		return Result{Outcome: Rejected, Err: err}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{Outcome: Rejected, Err: err}
	}
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Content-Encoding", "aes128gcm")
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("TTL", strconv.Itoa(int(msg.TTL/time.Second)))
	request.Header.Set("Urgency", string(msg.Urgency))

	response, err := s.Client.Do(request)
	if err != nil {
		return Result{Outcome: Retry, Err: err}
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxAnswerBody))
	return classify(response)
}

func classify(response *http.Response) Result {
	result := Result{Status: response.StatusCode}
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		result.Outcome = Delivered
	case response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone:
		result.Outcome = Gone
	case response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500:
		result.Outcome = Retry
		if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 {
			result.RetryAfter = time.Duration(seconds) * time.Second
		}
	default:
		result.Outcome = Rejected
	}
	return result
}
