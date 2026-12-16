package api

import (
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"
)

// pageParams reads the limit and before query parameters of a list that is paged backwards
// from the newest entry: before is the id of the oldest entry the client has.
func pageParams(r *http.Request, defaultLimit, maxLimit int) (limit int, before *string, err error) {
	limit = defaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if limit, err = strconv.Atoi(raw); err != nil || limit < 1 || limit > maxLimit {
			return 0, nil, badRequest("limit must be between 1 and " + strconv.Itoa(maxLimit))
		}
	}
	if raw := r.URL.Query().Get("before"); raw != "" {
		var parsed pgtype.UUID
		if err := parsed.Scan(raw); err != nil {
			return 0, nil, badRequest("before must be an id")
		}
		before = &raw
	}
	return limit, before, nil
}
