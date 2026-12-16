package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"
)

// errShutdownDeadline is what runUntilStopped returns when the stop did not finish in time.
var errShutdownDeadline = errors.New("shutdown did not finish before its deadline")

// lifecycle is what runUntilStopped needs to stop the server.
type lifecycle struct {
	server *http.Server
	// stopped ends when the process was asked to stop (SIGINT, SIGTERM).
	stopped context.Context
	// cancelJobs ends the live streams and the background jobs.
	cancelJobs context.CancelFunc
	// waitForJobs returns the names of the jobs that were still running when ctx ended.
	waitForJobs func(ctx context.Context) []string
	// closePool closes the database pool. It waits for every connection to come back, so it only
	// runs once nothing can hold one.
	closePool func()
	timeout   time.Duration
}

// runUntilStopped serves on listener until l.stopped ends or serving fails, then stops in order:
// no new connections, the streams and jobs cancelled, the HTTP drain and the jobs awaited within
// one deadline, the pool closed. It returns errShutdownDeadline when something was still running
// at the deadline; the pool is then left open for the process exit to drop, as a stuck job may
// hold a connection.
func (l lifecycle) runUntilStopped(listener net.Listener) error {
	served := make(chan error, 1)
	go func() { served <- l.server.Serve(listener) }()

	select {
	case err := <-served:
		l.cancelJobs()
		return err
	case <-l.stopped.Done():
	}

	log.Info().Msg("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
	defer cancel()
	drained := make(chan error, 1)
	go func() { drained <- l.server.Shutdown(ctx) }()
	l.cancelJobs()
	drainErr := <-drained
	unfinished := l.waitForJobs(ctx)

	if drainErr != nil || len(unfinished) > 0 {
		log.Error().Err(drainErr).Strs("unfinished_jobs", unfinished).Dur("deadline", l.timeout).Msg("shutdown timed out")
		l.server.Close() //nolint:errcheck // cutting off what the drain left
		return errShutdownDeadline
	}
	l.closePool()
	log.Info().Msg("stopped")
	return nil
}
