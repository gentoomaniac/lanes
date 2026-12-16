package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// bufferedResponse keeps what a handler writes, so that it can be sent after the handler is done.
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	b.WriteHeader(http.StatusOK)
	return b.body.Write(p)
}

// sendTo writes the buffered answer to w. A failed or short write is an error: the writer may
// still hold the buffer.
func (b *bufferedResponse) sendTo(w http.ResponseWriter) error {
	for name, values := range b.header {
		w.Header()[name] = values
	}
	if b.status == 0 {
		return nil
	}
	w.WriteHeader(b.status)
	n, err := w.Write(b.body.Bytes())
	if err == nil && n < b.body.Len() {
		err = io.ErrShortWrite
	}
	return err
}

// gateAnonymousBoardRead lets only a few board views of logged-out visitors run at once. The
// slot covers loading, encoding and sending the view: the answer is buffered, so the database
// work is done before the send, but the buffer stays alive until the send ends, and only the slot
// bounds how many buffers that is. The send has an absolute write deadline and, beyond it, the
// connection is closed (closeConnectionAfter), so a client cannot hold slot and buffer for longer. The views of logged-in users go through.
func (s *Server) gateAnonymousBoardRead(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, me *user) error {
		if me != nil {
			return h(w, r, me)
		}
		release, err := acquireSlot(r.Context(), s.anonymousBoardReads, s.anonymousBoardReadWait)
		if err != nil {
			return err
		}
		defer release() // also when the handler panics, so the slot never leaks
		answer := &bufferedResponse{header: http.Header{}}
		if err := h(answer, r, me); err != nil {
			return err
		}
		// net/http clears the deadline after the response itself; clearing it here as well is
		// harmless and keeps the deadline from reaching anything a wrapper does next. Writers
		// without deadlines (httptest recorders, some wrappers) answer ErrNotSupported and are
		// sent to without one.
		out := http.NewResponseController(w)
		err = out.SetWriteDeadline(time.Now().Add(s.anonymousBoardSendTimeout))
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			log.Debug().Err(err).Msg("set the write deadline of an anonymous board view")
		}
		defer func() { _ = out.SetWriteDeadline(time.Time{}) }()
		endSend := closeConnectionAfter(r.Context(), s.anonymousBoardSendTimeout)
		sent := false
		defer func() { endSend(sent) }() // also on a panic, which counts as a failed send
		sent = answer.sendTo(w) == nil
		return nil
	}
}

type connectionKey struct{}

// WithConnection makes the connection of a request known to the handlers, see
// closeConnectionAfter. http.Server.ConnContext is the place to call it.
func WithConnection(ctx context.Context, conn io.Closer) context.Context {
	return context.WithValue(ctx, connectionKey{}, conn)
}

// closeConnectionAfter closes the connection of the request when the returned function has not
// been called within d, or is called with sent false. The write deadline does not bound a send on
// HTTP/2: it is a stream reset that queues behind the data frame being written, which a slow
// reader that keeps accepting bytes can stretch for as long as it likes. A reset can also make
// the write return an error while the frame, which holds the whole buffered answer, is still
// queued; the slot must not be freed before that buffer is gone, so a failed send closes the
// connection too. Other streams of that connection end with it; the client is an anonymous one
// that did not take its answer in time. Without a connection in the context (tests) nothing is
// closed.
func closeConnectionAfter(ctx context.Context, d time.Duration) (end func(sent bool)) {
	conn, ok := ctx.Value(connectionKey{}).(io.Closer)
	if !ok {
		return func(bool) {}
	}
	var mu sync.Mutex
	finished := false
	timer := time.AfterFunc(d, func() {
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			_ = conn.Close()
		}
	})
	return func(sent bool) {
		mu.Lock()
		defer mu.Unlock()
		if !finished && !sent {
			_ = conn.Close()
		}
		finished = true
		timer.Stop()
	}
}
