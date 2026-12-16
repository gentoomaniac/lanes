package api

import (
	"bytes"
	"net/http"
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
// slot covers loading and encoding the view, not sending it: the answer is buffered and written
// after the slot is released, because a slow client could otherwise hold a slot for as long as it
// likes (nothing bounds the response write). The views of logged-in users go through.
func (s *Server) gateAnonymousBoardRead(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, me *user) error {
		if me != nil {
			return h(w, r, me)
		}
		answer := &bufferedResponse{header: http.Header{}}
		err := func() error {
			release, err := acquireSlot(r.Context(), s.anonymousBoardReads, s.anonymousBoardReadWait)
			if err != nil {
				return err
			}
			defer release() // also when the handler panics, so the slot never leaks
			return h(answer, r, me)
		}()
		if err != nil {
			return err
		}
		answer.sendTo(w)
		return nil
	}
}
