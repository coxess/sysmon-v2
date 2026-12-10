// panels_test.go — markup tests for the Milestone 12 dashboard panels
// (battery, thermal, services, activity feed). Hermetic: only checks
// the embedded markup, no network and no device state.
package dashboard

import (
	"strings"
	"testing"
)

func TestEmbeddedPageHasM12PanelContainers(t *testing.T) {
	body := string(dashboardHTML)
	// Every M12 panel card must exist in the markup so the polling
	// loaders in the script block have stable mount points.
	for _, id := range []string{
		"batteryPanel", "thermalPanel", "servicesPanel", "activityPanel",
	} {
		hits := strings.Count(body, `id="`+id+`"`)
		if hits != 1 {
			t.Errorf("panel container %q: expected exactly 1 occurrence, found %d", id, hits)
		}
	}
}

func TestEmbeddedPageM12PanelTitles(t *testing.T) {
	// Panel headings must stay in Indonesian (UI-language convention).
	for _, title := range []string{"Baterai", "Termal", "Layanan", "Aktivitas"} {
		if !strings.Contains(string(dashboardHTML), ">"+title+"</h2>") {
			t.Errorf("panel heading %q missing from embedded dashboard", title)
		}
	}
}

func TestEmbeddedPageReferencesM12EventTypes(t *testing.T) {
	// The fetch layer must target the frozen M12 event-type literals.
	for _, typ := range []string{
		"android.battery", "thermal.metrics", "service.status",
		"process.started", "process.stopped", "file.created", "file.modified",
	} {
		if !strings.Contains(string(dashboardHTML), `"`+typ+`"`) {
			t.Errorf("dashboard JS never references event type %q", typ)
		}
	}
}

func TestEmbeddedPageHasHonestVisibilityStrings(t *testing.T) {
	// The explicit unavailability messages required by the M12 DoD
	// (Honest Visibility: no fabricated zeros).
	for _, msg := range []string{
		"tidak tersedia",
		"tidak ada layanan dikonfigurasi",
		"belum ada aktivitas tercatat",
	} {
		if !strings.Contains(string(dashboardHTML), msg) {
			t.Errorf("honest-visibility string %q missing from embedded dashboard", msg)
		}
	}
}
