// params.go parses and validates the common query parameters
// (API_REFERENCE.md §6): pagination with a clamped limit and a
// validated from/to window. Invalid input yields 400 INVALID_REQUEST
// with a static message that never echoes the raw value.
package api

import (
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// pageParams is the validated pagination window of one request.
type pageParams struct {
	limit  int
	offset int
}

// parsePage extracts limit/offset (§6.1). Defaults: 50/0. Negative
// values are rejected; a limit above the maximum is clamped to 200
// ("dibatasi atau ditolak secara konsisten" — clamping is the chosen
// consistent behavior).
func parsePage(r *http.Request) (*pageParams, *apiError) {
	q := r.URL.Query()

	limit := defaultLimit
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil, invalidRequest("Parameter 'limit' must be an integer")
		}
		if n < 0 {
			return nil, invalidRequest("Parameter 'limit' must not be negative")
		}
		if n > maximumLimit {
			n = maximumLimit
		}
		limit = n
	}

	offset := 0
	if raw := q.Get("offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil, invalidRequest("Parameter 'offset' must be an integer")
		}
		if n < 0 {
			return nil, invalidRequest("Parameter 'offset' must not be negative")
		}
		offset = n
	}

	return &pageParams{limit: limit, offset: offset}, nil
}

// slice returns the [offset : offset+limit] window of items. The
// result is never nil, so an empty page serializes as [] and not null.
// An explicit limit=0 yields an empty page.
func (p *pageParams) slice[T any](items []T) []T {
	if p.limit <= 0 || p.offset >= len(items) {
		return []T{}
	}
	end := p.offset + p.limit
	if end > len(items) { // no overflow: limit <= 200 and offset < len(items)
		end = len(items)
	}
	return items[p.offset:end]
}

// parseListParam collects every occurrence of a repeatable filter
// parameter (e.g. ?severity=HIGH&severity=MEDIUM). Absent means no
// constraint.
func parseListParam(r *http.Request, name string) []string {
	vals := r.URL.Query()[name]
	if len(vals) == 0 {
		return nil
	}
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// parseTimeWindow extracts and validates from/to (§6.2). Timestamps
// are ISO 8601 (RFC 3339); offsets other than UTC are accepted and
// normalized, since time.Time carries the zone. from > to is a 400.
func parseTimeWindow(r *http.Request) (from, to *time.Time, apiErr *apiError) {
	q := r.URL.Query()

	if raw := q.Get("from"); raw != "" {
		t, err := parseTimeParam(q, "from")
		if err != nil {
			return nil, nil, invalidRequest("Parameter 'from' must be an ISO 8601 UTC timestamp")
		}
		from = &t
	}
	if raw := q.Get("to"); raw != "" {
		t, err := parseTimeParam(q, "to")
		if err != nil {
			return nil, nil, invalidRequest("Parameter 'to' must be an ISO 8601 UTC timestamp")
		}
		to = &t
	}
	if from != nil && to != nil && from.After(*to) {
		return nil, nil, invalidRequest("Parameter 'from' must not be greater than 'to'")
	}
	return from, to, nil
}

// parseTimeParam parses one RFC 3339 timestamp parameter.
func parseTimeParam(q url.Values, name string) (time.Time, error) {
	return time.Parse(time.RFC3339, q.Get(name))
}
