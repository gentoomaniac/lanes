package api

import (
	"net/http"
	"time"

	"github.com/rs/zerolog"
)

// statusRecorder remembers the status the handler answered with.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(body)
}

// Unwrap lets http.ResponseController reach the real writer (flushing, deadlines).
func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// withRequestLog logs every request at Info level once it is answered: the route pattern (never
// the path, which holds ids), the status and how long it took, and counts it in the metrics.
// The logger is read per request, because the server sets it up after the routes exist.
func withRequestLog(logger *zerolog.Logger, m *metrics, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		m.inFlight.Inc()
		defer m.inFlight.Dec()
		recorder := &statusRecorder{ResponseWriter: w}
		defer func() {
			status := recorder.status
			if status == 0 {
				status = http.StatusOK
			}
			took := time.Since(started)
			m.observeRequest(r.Pattern, r.Method, status, took)
			logger.Info().Str("route", r.Pattern).Int("status", status).Dur("duration", took).Msg("request")
		}()
		next(recorder, r)
	}
}
