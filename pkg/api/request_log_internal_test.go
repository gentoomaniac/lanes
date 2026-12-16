package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func serveLogged(t *testing.T, level zerolog.Level, path string) string {
	t.Helper()
	var out bytes.Buffer
	logger := zerolog.New(&out).Level(level)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /things/{id}", withRequestLog(&logger, newMetrics(config.Config{}), func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	mux.HandleFunc("GET /plain", withRequestLog(&logger, newMetrics(config.Config{}), func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	return out.String()
}

func TestRequestLogHasRouteStatusAndDuration(t *testing.T) {
	var entry map[string]any
	if err := json.Unmarshal([]byte(serveLogged(t, zerolog.InfoLevel, "/things/secret-id")), &entry); err != nil {
		t.Fatal(err)
	}
	if entry["route"] != "GET /things/{id}" || entry["status"] != 418.0 || entry["level"] != "info" {
		t.Errorf("entry %v", entry)
	}
	if _, ok := entry["duration"]; !ok {
		t.Errorf("no duration in %v", entry)
	}
}

func TestRequestLogCountsAnImplicitOK(t *testing.T) {
	var entry map[string]any
	if err := json.Unmarshal([]byte(serveLogged(t, zerolog.InfoLevel, "/plain")), &entry); err != nil {
		t.Fatal(err)
	}
	if entry["status"] != 200.0 {
		t.Errorf("entry %v", entry)
	}
}

func TestRequestLogIsOffAtTheDefaultLevel(t *testing.T) {
	if got := serveLogged(t, zerolog.ErrorLevel, "/plain"); got != "" {
		t.Errorf("logged %s", got)
	}
}
