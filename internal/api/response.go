// response.go defines the standard response envelope of the API
// (API_REFERENCE.md §3) and the error codes (§7). Every response,
// success or error, carries meta.timestamp in UTC ISO 8601; list
// endpoints additionally carry limit, offset, total and has_more
// (§3.3).
package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Error codes (API_REFERENCE.md §7).
const (
	codeUnauthorized         = "UNAUTHORIZED"
	codeMethodNotAllowed     = "METHOD_NOT_ALLOWED"
	codeNotFound             = "RESOURCE_NOT_FOUND"
	codeInvalidRequest       = "INVALID_REQUEST"
	codeCollectorUnavailable = "COLLECTOR_UNAVAILABLE"
	codeDatabaseError        = "DATABASE_ERROR"
	codeInternal             = "INTERNAL_ERROR"
)

// meta is the response metadata block. Paginated endpoints set the
// limit/offset/total/has_more fields; single-resource endpoints only
// carry the timestamp.
type meta struct {
	Timestamp string `json:"timestamp"`
	Limit     *int   `json:"limit,omitempty"`
	Offset    *int   `json:"offset,omitempty"`
	Total     *int   `json:"total,omitempty"`
	HasMore   *bool  `json:"has_more,omitempty"`
}

// successEnvelope wraps any data payload (API_REFERENCE.md §3.1).
type successEnvelope struct {
	Success bool  `json:"success"`
	Data    any   `json:"data"`
	Meta    *meta `json:"meta"`
}

// errorBody carries the machine-readable error identity (§3.2).
type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// errorEnvelope wraps an error (API_REFERENCE.md §3.2).
type errorEnvelope struct {
	Success bool      `json:"success"`
	Error   errorBody `json:"error"`
	Meta    *meta     `json:"meta"`
}

// apiError is a handler-raised failure mapped to the standard error
// envelope. Handlers return it; the adapter writes it.
type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.code + ": " + e.message }

// newAPIError builds an apiError with a code from §7.
func newAPIError(status int, code, message string) *apiError {
	return &apiError{status: status, code: code, message: message}
}

// invalidRequest builds the 400 error for malformed query parameters.
func invalidRequest(message string) *apiError {
	return newAPIError(http.StatusBadRequest, codeInvalidRequest, message)
}

// nowMeta returns meta with only the UTC timestamp set.
func nowMeta() *meta {
	return &meta{Timestamp: time.Now().UTC().Format(time.RFC3339)}
}

// paginationMeta returns meta with the timestamp plus the pagination
// fields (API_REFERENCE.md §3.3). has_more is true when another page
// exists after the one just served.
func paginationMeta(limit, offset, total int) *meta {
	m := nowMeta()
	m.Limit = &limit
	m.Offset = &offset
	m.Total = &total
	hasMore := offset+limit < total
	m.HasMore = &hasMore
	return m
}

// writeJSON serializes payload with the given status.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	// Never emit HTML escaping of <, >, & in telemetry strings; the
	// output is application/json, not a HTML context.
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

// writeSuccess sends a success envelope.
func writeSuccess(w http.ResponseWriter, data any, m *meta) {
	writeJSON(w, http.StatusOK, successEnvelope{Success: true, Data: data, Meta: m})
}

// writeError sends the standard error envelope (API_REFERENCE.md
// §3.2). Messages are static strings: they must not echo query values
// or internal details (§7: no leaking of internals).
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{
		Success: false,
		Error:   errorBody{Code: code, Message: message},
		Meta:    nowMeta(),
	})
}

// writeAPIError maps a handler apiError to the envelope. Storage and
// unexpected errors are reported as DATABASE_ERROR / INTERNAL_ERROR
// without leaking internal details to the client; the detail goes to
// the server log instead.
func (s *Server) writeAPIError(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		writeError(w, ae.status, ae.code, ae.message)
		return
	}
	s.logger.Error("api: internal error", "err", err)
	writeError(w, http.StatusInternalServerError, codeInternal, "Internal server error")
}
