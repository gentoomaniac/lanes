package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

var errFileImportRunning = newError(http.StatusTooManyRequests, "another import of yours is still running, wait for it to finish")

// fileImportGate admits the imports and previews of Trello export files, which run inside the
// request (the account import has its own queue). A file is parsed into memory and an import
// writes for a long time, so without a gate a few users could hold the server's memory and
// database connections with valid exports. A user has one at a time; of all users a few run
// and a few more wait for a while, the rest are turned away at once, before their body is read.
type fileImportGate struct {
	// admitted holds a token for everyone who runs or waits; running for everyone who runs.
	admitted, running chan struct{}
	wait              time.Duration

	mu    sync.Mutex
	users map[string]bool
}

func newFileImportGate(lim limits) *fileImportGate {
	return &fileImportGate{
		admitted: make(chan struct{}, lim.FileImportSlots+lim.FileImportQueue),
		running:  make(chan struct{}, lim.FileImportSlots),
		wait:     lim.FileImportWait,
		users:    make(map[string]bool),
	}
}

// enter admits the user's import or preview; the caller calls the returned function when done.
func (g *fileImportGate) enter(ctx context.Context, userID string) (leave func(), err error) {
	g.mu.Lock()
	isRunning := g.users[userID]
	g.users[userID] = true
	g.mu.Unlock()
	if isRunning {
		return nil, errFileImportRunning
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
		return nil, errHashingBusy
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
