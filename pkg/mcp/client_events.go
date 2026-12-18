package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	eventsPath = "/api/me/events"
	// maxEventLineBytes is how much of a line is kept. A longer line is cut, and a frame whose
	// data was cut is delivered without data: the stream goes on, because the data of a frame
	// can be long (a notification names everybody a comment mentions) and the consumers only
	// need to know which frame it is.
	maxEventLineBytes = 8 << 10
	// eventFrameBuffer is how many parsed frames wait for the consumer before the reader does.
	eventFrameBuffer = 32
)

// eventFrame is one Server-Sent Events frame of the API's stream: its event name and its JSON.
type eventFrame struct {
	Name string
	Data json.RawMessage
}

// eventStream is an open GET /api/me/events.
type eventStream struct {
	// Frames delivers the frames of the stream and is closed when the stream has ended, whatever
	// the reason: the API ended it, the connection broke, a line was too long or Close was called.
	Frames <-chan eventFrame
	cancel context.CancelFunc
}

// Close ends the stream. It may be called more than once.
func (s *eventStream) Close() { s.cancel() }

// openEvents opens the API's event stream with the client's token and returns once the API has
// accepted it, so a refusal (the token, a board the token cannot read, a cap) is the error. An
// in-process client calls the handler itself, so the stream has the rules of every other one.
// The stream ends with ctx or Close.
func (c *Client) openEvents(ctx context.Context, query url.Values) (*eventStream, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := c.newRequest(ctx, http.MethodGet, eventsPath, query, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	var body io.ReadCloser
	if c.api != nil {
		body, err = serveStream(c.api, withClientAddress(req))
	} else {
		body, err = c.dialStream(req)
	}
	if err != nil {
		cancel()
		return nil, err
	}
	frames := make(chan eventFrame, eventFrameBuffer)
	go readEventFrames(ctx, body, frames)
	return &eventStream{Frames: frames, cancel: cancel}, nil
}

// dialStream sends the request over the network and returns the body of the answer. Unlike the
// client of the calls it has no request timeout, which would cut a stream that is meant to stay.
func (c *Client) dialStream(req *http.Request) (io.ReadCloser, error) {
	streamClient := *c.http
	streamClient.Timeout = 0
	resp, err := streamClient.Do(req)
	if err != nil {
		// net/http errors name the URL, never the headers, so the token stays out of them.
		return nil, fmt.Errorf("cannot reach Lanes: %w", err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, refusal(resp, io.LimitReader(resp.Body, maxEventLineBytes))
	}
	return resp.Body, nil
}

// refusal is the error of an answer that is not a stream.
func refusal(resp *http.Response, body io.Reader) error {
	data, _ := io.ReadAll(body)
	apiErr := apiError(resp.StatusCode, data)
	apiErr.RetryAfter = resp.Header.Get("Retry-After")
	return apiErr
}

// serveStream runs the handler for req on a goroutine of its own and returns the body it writes,
// once the handler has started its answer. The handler stops when req's context ends.
func serveStream(handler http.Handler, req *http.Request) (io.ReadCloser, error) {
	reader, writer := io.Pipe()
	w := &streamWriter{header: http.Header{}, status: http.StatusOK, pipe: writer, started: make(chan struct{})}
	go func() {
		defer func() {
			// A panic in a handler is the server's to recover; here nothing else would.
			if recovered := recover(); recovered != nil {
				w.start()
				writer.CloseWithError(fmt.Errorf("the API failed: %v", recovered))
			}
		}()
		handler.ServeHTTP(w, req)
		w.start() // a handler that wrote nothing is answered, too
		writer.Close()
	}()
	// The reader of an ended context must not wait for a handler that is slow to notice.
	context.AfterFunc(req.Context(), func() { reader.CloseWithError(req.Context().Err()) })

	select {
	case <-w.started:
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
	if w.status >= 300 {
		defer reader.Close()
		return nil, refusal(&http.Response{StatusCode: w.status, Header: w.header}, io.LimitReader(reader, maxEventLineBytes))
	}
	return reader, nil
}

// streamWriter is the ResponseWriter of an in-process stream. What the handler writes goes through
// a pipe to the reader of the stream, which the frame reader never leaves unread.
type streamWriter struct {
	header http.Header
	status int
	pipe   *io.PipeWriter
	// started is closed once the handler has begun its answer: the status is final from then on.
	started chan struct{}
	once    sync.Once
}

func (w *streamWriter) start() { w.once.Do(func() { close(w.started) }) }

func (w *streamWriter) Header() http.Header { return w.header }

func (w *streamWriter) WriteHeader(status int) {
	select {
	case <-w.started:
	default:
		w.status = status
	}
}

func (w *streamWriter) Write(data []byte) (int, error) {
	w.start()
	return w.pipe.Write(data)
}

func (w *streamWriter) Flush() { w.start() }

// SetWriteDeadline is called by the handler's ResponseController; a pipe that is always read
// needs no deadline.
func (w *streamWriter) SetWriteDeadline(time.Time) error { return nil }

// readEventFrames parses body into frames until it ends, then closes body and frames. Comment
// lines (the connection notice and the pings) are no frames.
func readEventFrames(ctx context.Context, body io.ReadCloser, frames chan<- eventFrame) {
	defer close(frames)
	defer body.Close()
	lines := bufio.NewReader(body)
	var frame eventFrame
	for {
		line, isCut, err := readCutLine(lines)
		if err != nil {
			return
		}
		switch {
		case line == "":
			if frame.Name == "" {
				continue
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
			frame = eventFrame{}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event: "):
			frame.Name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && !isCut:
			frame.Data = json.RawMessage(strings.TrimPrefix(line, "data: "))
		}
	}
}

// readCutLine reads a line and keeps at most maxEventLineBytes of it, reading and dropping the
// rest.
func readCutLine(r *bufio.Reader) (line string, isCut bool, err error) {
	var kept []byte
	for {
		part, isPrefix, err := r.ReadLine()
		if err != nil {
			return "", false, err
		}
		if room := maxEventLineBytes - len(kept); len(part) > room {
			kept, isCut = append(kept, part[:room]...), true
		} else {
			kept = append(kept, part...)
		}
		if !isPrefix {
			return string(kept), isCut, nil
		}
	}
}
