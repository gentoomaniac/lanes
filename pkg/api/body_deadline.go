package api

import (
	"errors"
	"io"
	"net/http"
	"time"
)

// limitedBody is the body of r with a size limit and, when it has a body at all, an absolute
// read deadline that ends once the body is read. The deadline is the connection's, so it
// interrupts a read that is blocked on a slow client; it must not outlive the body, or the
// server would cancel a request whose handler runs on afterwards.
func limitedBody(w http.ResponseWriter, r *http.Request, maxBytes int64, readTimeout time.Duration) io.ReadCloser {
	body := http.MaxBytesReader(w, r.Body, maxBytes)
	if r.Body == http.NoBody {
		return body
	}
	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
		return body // a writer without deadlines, as in unit tests
	}
	return &deadlineBody{ReadCloser: body, controller: controller}
}

type deadlineBody struct {
	io.ReadCloser
	controller *http.ResponseController
}

// Read clears the deadline when the body has ended. A failed read keeps it: the connection is
// not worth keeping after a timeout, and the server must not wait for the rest of the body
// again when it answers.
func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		_ = b.controller.SetReadDeadline(time.Time{})
	}
	return n, err
}
