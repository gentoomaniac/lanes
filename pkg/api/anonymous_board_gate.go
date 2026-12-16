package api

import (
	"bytes"
	"errors"
	"net/http"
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

// sendTo writes the buffered answer to w.
func (b *bufferedResponse) sendTo(w http.ResponseWriter) {
	for name, values := range b.header {
		w.Header()[name] = values
	}
	if b.status == 0 {
		return
	}
	w.WriteHeader(b.status)
	_, _ = w.Write(b.body.Bytes())
}

// gateAnonymousBoardRead lets only a few board views of logged-out visitors run at once. The
// slot covers loading, encoding and sending the view: the answer is buffered, so the database
// work is done before the send, but the buffer stays alive until the send ends, and only the slot
// bounds how many buffers that is. The send has an absolute write deadline, so a client that
// stops reading cannot hold slot and buffer for longer. The views of logged-in users go through.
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
		// The server has no WriteTimeout, so net/http does not re-arm the deadline for the next
		// request on a kept-alive connection: it is cleared here. Writers without deadlines
		// (httptest recorders, some wrappers) answer ErrNotSupported and are sent to without one.
		out := http.NewResponseController(w)
		err = out.SetWriteDeadline(time.Now().Add(s.anonymousBoardSendTimeout))
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			log.Debug().Err(err).Msg("set the write deadline of an anonymous board view")
		}
		defer func() { _ = out.SetWriteDeadline(time.Time{}) }()
		answer.sendTo(w)
		return nil
	}
}
