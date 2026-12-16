package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestWriteErrorAsksToRetryForDeadlocksAndTimeouts(t *testing.T) {
	t.Parallel()
	for name, code := range map[string]string{"deadlock": "40P01", "lock timeout": "55P03", "statement timeout": "57014"} {
		recorder := httptest.NewRecorder()
		// Wrapped, as the errors that come out of a transaction callback are.
		err := fmt.Errorf("insert link: %w", &pgconn.PgError{Code: code})

		writeError(recorder, httptest.NewRequest(http.MethodPost, "/api/cards/x/links", nil), err)

		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("%s (%s): status %d, want 503", name, code, recorder.Code)
		}
	}
}
