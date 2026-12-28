package dogfood

import (
	"path/filepath"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/screenshotreport"
)

func TestRepositoryExpectedCoverageMatchesViewerCaptureMatrix(t *testing.T) {
	root := filepath.Join("..", "..")
	scenarios, err := screenshotreport.LoadExpectedCoverage(
		filepath.Join(root, ".github", "ci-report", "expected-coverage.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(scenarios) != 12 {
		t.Fatalf("expected 12 viewer scenarios, got %d", len(scenarios))
	}
	seen := map[string]bool{}
	states := map[string]bool{}
	themes := map[string]bool{}
	devices := map[string]bool{}
	for _, scenario := range scenarios {
		if scenario.App != "ci-report-viewer" || scenario.Platform != "web" {
			t.Errorf("unexpected scenario app/platform: %+v", scenario)
		}
		seen[scenario.Device+"/"+scenario.State] = true
		states[scenario.State] = true
		themes[scenario.Theme] = true
		devices[scenario.Device] = true
	}
	if len(seen) != len(scenarios) {
		t.Fatalf("duplicate viewer scenario keys: %+v", seen)
	}
	for _, device := range []string{"desktop-1280", "mobile-390"} {
		if !devices[device] {
			t.Errorf("missing device %s", device)
		}
	}
	for _, theme := range []string{"light", "dark"} {
		if !themes[theme] {
			t.Errorf("missing theme %s", theme)
		}
	}
	for _, wanted := range []string{
		"desktop-1280/overview-light", "desktop-1280/overview-dark",
		"desktop-1280/matrix-light", "desktop-1280/matrix-dark",
		"desktop-1280/comparison-light", "desktop-1280/comparison-dark",
		"mobile-390/overview-light", "mobile-390/overview-dark",
		"mobile-390/matrix-light", "mobile-390/matrix-dark",
		"mobile-390/comparison-light", "mobile-390/comparison-dark",
	} {
		if !seen[wanted] {
			t.Errorf("missing expected viewer scenario %s", wanted)
		}
	}
	if len(states) != 6 {
		t.Errorf("expected six themed state variants, got %d", len(states))
	}
}
