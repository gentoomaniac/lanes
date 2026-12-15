package api

import (
	"context"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var errHashingBusy = newError(http.StatusServiceUnavailable, "busy, try again")

// acquireHashSlot waits briefly for one of the few bcrypt slots; the caller releases it with the
// returned function.
func (s *Server) acquireHashSlot(ctx context.Context) (release func(), err error) {
	timeout := time.NewTimer(s.hashSlotWait)
	defer timeout.Stop()
	select {
	case s.hashSlots <- struct{}{}:
		return func() { <-s.hashSlots }, nil
	case <-timeout.C:
		return nil, errHashingBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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
