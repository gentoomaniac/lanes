package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

// scrape asks /metrics with the Authorization header given (none when empty).
func scrape(t *testing.T, e *env, authorization string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", e.url+"/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestMetricsAreOffWithoutAToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, authorization := range []string{"", "Bearer ", "Bearer anything"} {
		if status, _ := scrape(t, e, authorization); status != http.StatusNotFound {
			t.Errorf("Authorization %q: status %d, want 404", authorization, status)
		}
	}
}

func TestMetricsNeedTheBearerToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{MetricsToken: "s3cret", MaxUploadMB: 1}))
	for _, authorization := range []string{"", "s3cret", "Bearer wrong", "Bearer s3cret2", "Basic s3cret"} {
		if status, _ := scrape(t, e, authorization); status != http.StatusUnauthorized {
			t.Errorf("Authorization %q: status %d, want 401", authorization, status)
		}
	}
	if status, _ := scrape(t, e, "Bearer s3cret"); status != http.StatusOK {
		t.Errorf("right token: status %d, want 200", status)
	}
}

func TestMetricsShowTheRequestsAndTheInstance(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{
		MetricsToken: "s3cret", MaxUploadMB: 1, RegistrationMode: config.RegistrationOpen, BuildVersion: "1.2.3", BuildCommit: "abc1234",
	}))
	ada := e.register("ada")
	board := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plan"})
	ada.expect(http.StatusOK, "GET", path("/api/boards/%s", id(board)), nil)

	status, body := scrape(t, e, "Bearer s3cret")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	for _, series := range []string{
		`lanes_http_requests_total{method="GET",route="GET /api/boards/{id}",status="200"} 1`,
		`lanes_http_request_duration_seconds_count{method="GET",route="GET /api/boards/{id}"} 1`,
		`lanes_http_requests_in_flight 0`,
		`lanes_event_streams_open 0`,
		`lanes_build_info{commit="abc1234",version="1.2.3"} 1`,
		`lanes_users{state="active"} 1`,
		`lanes_users{state="deactivated"} 0`,
		`lanes_boards 1`,
		`lanes_cards 0`,
		`lanes_db_pool_max_connections`,
		`go_goroutines`,
		`process_start_time_seconds`,
	} {
		if !strings.Contains(body, series) {
			t.Errorf("no %q in the exposition", series)
		}
	}
	if strings.Contains(body, id(board)) {
		t.Error("a board id leaked into a label")
	}
}

func TestMetricsCountPasswordLogins(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{MetricsToken: "s3cret", MaxUploadMB: 1, RegistrationMode: config.RegistrationOpen}))
	e.register("ada")
	e.login("ada")
	anonymous := e.newClient()
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": "wrong-password"})
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "nobody@example.com", "password": "wrong-password"})

	_, body := scrape(t, e, "Bearer s3cret")
	for _, series := range []string{`lanes_logins_total{method="password",outcome="success"} 1`, `lanes_logins_total{method="password",outcome="failure"} 2`} {
		if !strings.Contains(body, series) {
			t.Errorf("no %q in the exposition", series)
		}
	}
	if strings.Contains(body, "ada@example.com") || strings.Contains(body, "wrong-password") {
		t.Error("what was typed leaked into the exposition")
	}
}
