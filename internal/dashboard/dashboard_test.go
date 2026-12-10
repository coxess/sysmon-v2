// dashboard_test.go — hermetic unit tests for the embedded dashboard
// handler (Milestone 11). Pure in-memory: httptest only, no network
// and no device state.
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerServesEmbeddedPage(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body: %.200s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("expected text/html Content-Type, got %q", ct)
	}
	body := rec.Body.String()
	// Distinctive marker of the v2 dashboard.
	if !strings.Contains(body, "Android Sysmon") {
		t.Fatal("dashboard page missing the 'Android Sysmon' marker")
	}
	// The trend chart must be a plain canvas (v1-style 2d context), not
	// an external charting library.
	if !strings.Contains(body, "<canvas") {
		t.Fatal("dashboard page missing the <canvas> trend chart")
	}
}

func TestEmbeddedPageHasNoExternalAssets(t *testing.T) {
	body := string(dashboardHTML)
	low := strings.ToLower(body)
	for _, banned := range []string{"<script src=", "<link ", "http://", "https://", "cdn."} {
		if strings.Contains(low, banned) {
			t.Errorf("embedded page references external asset %q; the dashboard must be fully self-contained", banned)
		}
	}
}

func TestHandlerRepeatable(t *testing.T) {
	h := Handler()
	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK || rec.Body.Len() != len(dashboardHTML) {
			t.Fatalf("call %d: expected repeatable 200 with full page, got %d (%d bytes)",
				i, rec.Code, rec.Body.Len())
		}
	}
}
