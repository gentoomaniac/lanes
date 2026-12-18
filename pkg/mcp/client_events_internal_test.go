package mcp

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func endOf(t *testing.T, stream *eventStream) {
	t.Helper()
	select {
	case frame, ok := <-stream.Frames:
		if ok {
			t.Fatalf("the stream went on with %v", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end")
	}
}

func TestTheFrameReaderTakesFramesAndSkipsComments(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(": connected\n\nevent: board\ndata: {\"type\":\"card.created\"}\n\n: ping\n\nevent: access\ndata: {}\n\n"))
	})
	stream, err := NewInProcessClient(api, "lanes_x").openEvents(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, second := <-stream.Frames, <-stream.Frames
	if first.Name != "board" || string(first.Data) != `{"type":"card.created"}` || second.Name != "access" {
		t.Errorf("frames %v and %v", first, second)
	}
	endOf(t, stream)
}

func TestALongLineLosesItsDataAndNotTheStream(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("event: notification\ndata: " + strings.Repeat("x", 3*maxEventLineBytes) + "\n\nevent: board\ndata: {}\n\n"))
	})
	stream, err := NewInProcessClient(api, "lanes_x").openEvents(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, second := <-stream.Frames, <-stream.Frames
	if first.Name != "notification" || first.Data != nil || second.Name != "board" || string(second.Data) != "{}" {
		t.Errorf("frames %v and %v, want the first without data and the second whole", first, second)
	}
}

func TestClosingAnInProcessStreamStopsTheHandler(t *testing.T) {
	stopped := make(chan struct{})
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(": connected\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(stopped)
	})
	stream, err := NewInProcessClient(api, "lanes_x").openEvents(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	stream.Close()

	endOf(t, stream)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler still runs")
	}
}

func TestAHandlerThatPanicsEndsTheStreamInsteadOfTheProcess(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(": connected\n\n"))
		panic("boom")
	})
	stream, err := NewInProcessClient(api, "lanes_x").openEvents(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	endOf(t, stream)
}

func TestAnInProcessRefusalKeepsTheAPIsStatusAndMessage(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"too many open live streams for tokens"}`))
	})
	_, err := NewInProcessClient(api, "lanes_x").openEvents(t.Context(), nil)
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.Status != http.StatusTooManyRequests || apiErr.RetryAfter != "7" || !strings.Contains(apiErr.Message, "for tokens") {
		t.Errorf("error %v, want the 429 of the API with its message and Retry-After", err)
	}
}
