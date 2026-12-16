package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

var errFileImportRunning = newError(http.StatusTooManyRequests, "another import of yours is still running, wait for it to finish")

// userGate admits long requests that run inside the request: the imports and previews of Trello
// export files (the account import has its own queue) and the copies of template boards. A file
// is parsed into memory and an import or a copy writes for a long time, so without a gate a few
// users could hold the server's memory and database connections. A user has one at a time; of
// all users a few run and a few more wait for a while, the rest are turned away at once, before
// the work starts (for file imports that is before their body is read).
type userGate struct {
	// admitted holds a token for everyone who runs or waits; running for everyone who runs.
	admitted, running chan struct{}
	wait              time.Duration
	// runningErr is what a user gets who has a request in the gate already.
	runningErr error

	mu    sync.Mutex
	users map[string]bool
}

func newUserGate(slots, queue int, wait time.Duration, runningErr error) *userGate {
	return &userGate{
		admitted:   make(chan struct{}, slots+queue),
		running:    make(chan struct{}, slots),
		wait:       wait,
		runningErr: runningErr,
		users:      make(map[string]bool),
	}
}

func newFileImportGate(lim limits) *userGate {
	return newUserGate(lim.FileImportSlots, lim.FileImportQueue, lim.FileImportWait, errFileImportRunning)
}

// enter admits the user's request; the caller calls the returned function when done.
func (g *userGate) enter(ctx context.Context, userID string) (leave func(), err error) {
	g.mu.Lock()
	isRunning := g.users[userID]
	g.users[userID] = true
	g.mu.Unlock()
	if isRunning {
		return nil, g.runningErr
	}
	forgetUser := func() {
		g.mu.Lock()
		delete(g.users, userID)
		g.mu.Unlock()
	}
	select {
	case g.admitted <- struct{}{}:
	default:
		forgetUser()
		return nil, errBusy
	}
	releaseRunning, err := acquireSlot(ctx, g.running, g.wait)
	if err != nil {
		<-g.admitted
		forgetUser()
		return nil, err
	}
	return func() {
		releaseRunning()
		<-g.admitted
		forgetUser()
	}, nil
}

// admitFileImport applies the limits of file imports and previews and returns the request with
// the deadline of the whole import; leave must be called when the handler is done.
func (s *Server) admitFileImport(w http.ResponseWriter, r *http.Request, me *user) (admitted *http.Request, leave func(), err error) {
	if !s.fileImportStarts.allow(me.ID, 1) {
		return nil, nil, errTooManyTrelloImports
	}
	leaveGate, err := s.fileImports.enter(r.Context(), me.ID)
	if err != nil {
		return nil, nil, err
	}
	// The context ends the work; the connection's read deadline ends a body that trickles in, so
	// that it cannot hold a slot for longer than the import may take (the upload limit is longer).
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.fileImportDeadline))
	ctx, cancel := context.WithTimeout(r.Context(), s.fileImportDeadline)
	return r.WithContext(ctx), func() { cancel(); leaveGate() }, nil
}
