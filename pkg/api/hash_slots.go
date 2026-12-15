package api

import (
	"context"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var errHashingBusy = newError(http.StatusServiceUnavailable, "busy, try again")

// acquireSlot waits briefly for the one token of a slot channel; the caller releases it with the
// returned function.
func acquireSlot(ctx context.Context, slots chan struct{}, wait time.Duration) (release func(), err error) {
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-timeout.C:
		return nil, errHashingBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// acquireHashSlot waits for one of the few bcrypt slots.
func (s *Server) acquireHashSlot(ctx context.Context) (release func(), err error) {
	return acquireSlot(ctx, s.hashSlots, s.hashSlotWait)
}

// hashPassword is bcrypt under the limit on concurrent hashes.
func (s *Server) hashPassword(ctx context.Context, password string) (string, error) {
	release, err := s.acquireHashSlot(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}
