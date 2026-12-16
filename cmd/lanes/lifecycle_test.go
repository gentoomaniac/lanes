package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// running is a lifecycle under test: stop plays the signal, done receives the result of
// runUntilStopped.
type running struct {
	stop context.CancelFunc
	done chan error
	url  string
}

func start(t *testing.T, l lifecycle, handler http.Handler) running {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var stop context.CancelFunc
	l.stopped, stop = context.WithCancel(t.Context())
	l.server = &http.Server{Handler: handler}
	done := make(chan error, 1)
	go func() { done <- l.runUntilStopped(listener) }()
	return running{stop: stop, done: done, url: "http://" + listener.Addr().String()}
}

func (s running) result(t *testing.T) error {
	t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("runUntilStopped did not return")
		return nil
	}
}

// openStream opens a request that the handler holds until jobs end, and returns when the
// handler runs.
func openStream(t *testing.T, url string, entered <-chan struct{}) *http.Response {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	<-entered
	return resp
}

func TestShutdownEndsStreamsJoinsJobsAndClosesPoolLast(t *testing.T) {
	t.Parallel()
	jobsCtx, cancelJobs := context.WithCancel(t.Context())
	entered := make(chan struct{})
	var drained, jobEnded, poolClosed atomic.Bool
	jobStopped := make(chan struct{})
	go func() {
		<-jobsCtx.Done()
		time.Sleep(20 * time.Millisecond) // the job needs a moment to wind down
		jobEnded.Store(true)
		close(jobStopped)
	}()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(entered)
		<-jobsCtx.Done()
		drained.Store(true)
	})
	s := start(t, lifecycle{
		cancelJobs: cancelJobs,
		waitForJobs: func(ctx context.Context) []string {
			select {
			case <-jobStopped:
				return nil
			case <-ctx.Done():
				return []string{"job"}
			}
		},
		closePool: func() {
			if !drained.Load() || !jobEnded.Load() {
				t.Error("pool closed before the drain and the jobs were done")
			}
			poolClosed.Store(true)
		},
		timeout: 5 * time.Second,
	}, handler)
	resp := openStream(t, s.url, entered)

	begin := time.Now()
	s.stop()
	if err := s.result(t); err != nil {
		t.Fatalf("clean stop returned %v", err)
	}
	if !poolClosed.Load() {
		t.Error("pool was not closed")
	}
	if took := time.Since(begin); took > time.Second {
		t.Errorf("stop took %v", took)
	}
	resp.Body.Close()
	if _, err := http.Get(s.url); err == nil {
		t.Error("the server still accepts connections")
	}
}

func TestShutdownGivesUpAtTheDeadlineWhenAJobHangs(t *testing.T) {
	t.Parallel()
	var poolClosed atomic.Bool
	s := start(t, lifecycle{
		cancelJobs: func() {},
		waitForJobs: func(ctx context.Context) []string {
			<-ctx.Done()
			return []string{"hung job"}
		},
		closePool: func() { poolClosed.Store(true) },
		timeout:   50 * time.Millisecond,
	}, http.NotFoundHandler())

	s.stop()
	if err := s.result(t); !errors.Is(err, errShutdownDeadline) {
		t.Fatalf("got %v, want errShutdownDeadline", err)
	}
	if poolClosed.Load() {
		t.Error("pool closed although a job was still running")
	}
}

func TestShutdownGivesUpAtTheDeadlineWhenARequestHangs(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	s := start(t, lifecycle{
		cancelJobs:  func() {},
		waitForJobs: func(context.Context) []string { return nil },
		closePool:   func() { t.Error("pool closed with a request still running") },
		timeout:     50 * time.Millisecond,
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
	}))
	go http.Get(s.url) //nolint:errcheck,bodyclose // the connection is cut by the shutdown
	<-entered

	s.stop()
	if err := s.result(t); !errors.Is(err, errShutdownDeadline) {
		t.Fatalf("got %v, want errShutdownDeadline", err)
	}
}

// TestShutdownClosesAConnectionThatSentNoRequest covers the spare connection a browser opens
// ahead of need: http.Server.Shutdown alone waits 5 seconds for it.
func TestShutdownClosesAConnectionThatSentNoRequest(t *testing.T) {
	t.Parallel()
	s := start(t, lifecycle{
		cancelJobs:  func() {},
		waitForJobs: func(context.Context) []string { return nil },
		closePool:   func() {},
		timeout:     time.Second,
	}, http.NotFoundHandler())
	spare, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer spare.Close()
	// Accepting is asynchronous: once the server has answered a request, it has seen the spare.
	if _, err := http.Get(s.url); err != nil {
		t.Fatal(err)
	}

	s.stop()
	if err := s.result(t); err != nil {
		t.Fatalf("stop returned %v", err)
	}
}

// TestShutdownEndsALiveEventStream runs the real API: the browser's event stream must not hold
// the stop until the deadline.
func TestShutdownEndsALiveEventStream(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	jobsCtx, cancelJobs := context.WithCancel(t.Context())
	app := api.NewWithOptions(jobsCtx, pool, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, store,
		api.Options{PasswordCost: bcrypt.MinCost})
	s := start(t, lifecycle{
		cancelJobs:  cancelJobs,
		waitForJobs: app.Wait,
		closePool:   pool.Close,
		timeout:     5 * time.Second,
	}, app)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Jar: jar}
	registration, err := http.NewRequest("POST", s.url+"/api/auth/register",
		strings.NewReader(`{"email":"a@example.com","name":"a","password":"password-a-long"}`))
	if err != nil {
		t.Fatal(err)
	}
	registration.Header.Set("Content-Type", "application/json")
	registration.Header.Set("X-Requested-With", "lanes") // the CSRF guard of state-changing requests
	register, err := browser.Do(registration)
	if err != nil {
		t.Fatal(err)
	}
	register.Body.Close()
	if register.StatusCode != http.StatusCreated {
		t.Fatalf("register: %s", register.Status)
	}
	resp, err := browser.Get(s.url + "/api/me/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() && !strings.Contains(lines.Text(), "connected") {
	}

	begin := time.Now()
	s.stop()
	if err := s.result(t); err != nil {
		t.Fatalf("stop returned %v", err)
	}
	if took := time.Since(begin); took > 3*time.Second {
		t.Errorf("stop took %v with a stream open", took)
	}
}
