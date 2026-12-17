package webpush_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/webpush"
	"github.com/gentoomaniac/lanes/pkg/webpush/pushtest"
)

func newSender(t *testing.T) (*webpush.Sender, *pushtest.Server) {
	t.Helper()
	server := pushtest.New(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &webpush.Sender{Client: server.TrustedClient(), Signer: webpush.NewSigner(key, "mailto:push@lanes.example.com")}, server
}

func TestSendEncryptsForTheSubscriptionAndSetsTheHeaders(t *testing.T) {
	sender, server := newSender(t)
	receiver := server.Subscribe()

	result := sender.Send(context.Background(), receiver.Subscription,
		webpush.Message{Payload: []byte(`{"title":"Anna"}`), TTL: time.Hour, Urgency: webpush.UrgencyHigh})

	if result.Outcome != webpush.Delivered || result.Status != http.StatusCreated {
		t.Fatalf("result = %+v", result)
	}
	messages := server.Messages()
	if len(messages) != 1 || string(messages[0].Payload) != `{"title":"Anna"}` {
		t.Fatalf("messages = %+v", messages)
	}
	if got := messages[0].Header.Get("TTL"); got != "3600" {
		t.Errorf("TTL = %q", got)
	}
	if got := messages[0].Header.Get("Urgency"); got != "high" {
		t.Errorf("Urgency = %q", got)
	}
	if problems := server.Problems(); len(problems) > 0 {
		t.Errorf("the push service refused the request: %v", problems)
	}
}

func TestSendClassifiesTheAnswer(t *testing.T) {
	tests := []struct {
		reply      pushtest.Reply
		outcome    webpush.Outcome
		retryAfter time.Duration
	}{
		{pushtest.Reply{Status: 201}, webpush.Delivered, 0},
		{pushtest.Reply{Status: 404}, webpush.Gone, 0},
		{pushtest.Reply{Status: 410}, webpush.Gone, 0},
		{pushtest.Reply{Status: 429, RetryAfter: 30 * time.Second}, webpush.Retry, 30 * time.Second},
		{pushtest.Reply{Status: 503}, webpush.Retry, 0},
		{pushtest.Reply{Status: 400}, webpush.Rejected, 0},
		{pushtest.Reply{Status: 403}, webpush.Rejected, 0},
		{pushtest.Reply{Status: 413}, webpush.Rejected, 0},
		{pushtest.Reply{Status: 302, Location: "https://other.example.net/"}, webpush.Rejected, 0},
	}
	for _, test := range tests {
		sender, server := newSender(t)
		receiver := server.Subscribe()
		server.Script(test.reply)

		result := sender.Send(context.Background(), receiver.Subscription,
			webpush.Message{Payload: []byte("x"), TTL: time.Hour, Urgency: webpush.UrgencyNormal})

		if result.Outcome != test.outcome || result.Status != test.reply.Status || result.RetryAfter != test.retryAfter {
			t.Errorf("status %d: result = %+v, want outcome %v and retry after %v", test.reply.Status, result, test.outcome, test.retryAfter)
		}
		if len(server.Messages()) != 1 {
			t.Errorf("status %d: %d requests, a redirect must not be followed", test.reply.Status, len(server.Messages()))
		}
	}
}

func TestSendWithoutAnAnswerIsRetriedLater(t *testing.T) {
	sender, server := newSender(t)
	receiver := server.Subscribe()
	receiver.Subscription.Endpoint = "https://127.0.0.1:1/push/1" // nothing listens there

	result := sender.Send(context.Background(), receiver.Subscription,
		webpush.Message{Payload: []byte("x"), TTL: time.Hour, Urgency: webpush.UrgencyNormal})

	if result.Outcome != webpush.Retry || result.Err == nil {
		t.Errorf("result = %+v", result)
	}
}

func TestSendRefusesAMessageThatDoesNotEncrypt(t *testing.T) {
	sender, server := newSender(t)
	receiver := server.Subscribe()
	receiver.Subscription.Auth = []byte("short")

	result := sender.Send(context.Background(), receiver.Subscription, webpush.Message{Payload: []byte("x")})

	if result.Outcome != webpush.Rejected || len(server.Messages()) != 0 {
		t.Errorf("result = %+v, %d requests", result, len(server.Messages()))
	}
}

func TestTheDefaultClientRefusesWhatIsNotAPublicHTTPSAddress(t *testing.T) {
	server := pushtest.New(t) // 127.0.0.1 on a high port: refused twice over
	receiver := server.Subscribe()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sender := &webpush.Sender{Client: webpush.NewClient(), Signer: webpush.NewSigner(key, "https://lanes.example.com")}

	result := sender.Send(context.Background(), receiver.Subscription, webpush.Message{Payload: []byte("x")})

	if result.Err == nil || len(server.Messages()) != 0 {
		t.Errorf("result = %+v, %d requests reached the server", result, len(server.Messages()))
	}
}
