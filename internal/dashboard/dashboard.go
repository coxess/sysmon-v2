// Package dashboard serves the embedded single-file web dashboard of
// Android Sysmon (IMPLEMENTATION_PLAN.md Milestone 11,
// API_REFERENCE.md §5.0). The page is one HTML document with inline
// CSS and JS — no external or CDN assets — adapted from the visual
// language of the legacy v1 dashboard (dark theme, cards, canvas 2d
// charts, Indonesian labels).
//
// The page itself carries no monitoring data and no secrets, which is
// why it is served unauthenticated (API_REFERENCE.md §5.0): the
// browser fetches /health and /api/v1/* directly with a Bearer token
// the user enters once and that is kept in localStorage; a 401 makes
// the page drop the token and ask again. Panels always render an
// explicit "tidak tersedia" state when data is missing — fabricated
// zeros are never shown (Honest Visibility), and there is no battery
// panel because the Android collector does not exist yet.
package dashboard

import (
	_ "embed"
	"net/http"
)

// dashboardHTML is the complete single-file dashboard, compiled into
// the binary so a deployment needs no asset directory.
//
//go:embed dashboard.html
var dashboardHTML []byte

// Handler returns an http.Handler serving the embedded dashboard
// page. Method and path scoping are the caller's concern —
// internal/api registers it under the Go 1.22+ pattern "GET /{$}", so
// only GET / reaches this handler and every other route keeps the
// JSON 404 envelope. The http.Handler signature (not
// http.HandlerFunc) is fixed so such registrations can pass it to
// mux.Handle directly; any request that does reach it is answered
// with the same full page.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// The page is code, not cacheable content: force re-fetch so
		// UI fixes land on the device without a hard refresh.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(dashboardHTML)
	})
}
