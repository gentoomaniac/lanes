package api

import (
	"net/http"
	"strconv"
)

// pageParams reads the limit and before query parameters of a list that is paged backwards
// from the newest entry: before is the id of the oldest entry the client has.
func pageParams(r *http.Request, defaultLimit, maxLimit int) (limit int, before *string, err error) {
	if limit, err = pageLimit(r, defaultLimit, maxLimit); err != nil {
		return 0, nil, err
	}
	if raw := r.URL.Query().Get("before"); raw != "" {
		id, err := parseID(raw)
		if err != nil {
			return 0, nil, badRequest("before must be an id")
		}
		before = &id
	}
	return limit, before, nil
}

// pageLimit reads the limit query parameter.
func pageLimit(r *http.Request, defaultLimit, maxLimit int) (int, error) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return defaultLimit, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > maxLimit {
		return 0, badRequest("limit must be between 1 and " + strconv.Itoa(maxLimit))
	}
	return limit, nil
}

// trimPage cuts the extra row that a list fetched beyond its limit and tells whether it was
// there, which means there is a next page. A list asks for limit+1 rows for this.
func trimPage[T any](rows []T, limit int) (page []T, hasMore bool) {
	if len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}
