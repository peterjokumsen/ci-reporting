package screenshotreport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetentionUnavailableSnapshotDiagnostic(t *testing.T) {
	root := t.TempDir()
	reportDir := filepath.Join(root, "report")
	writeRetentionReport(t, reportDir, retentionReportFixture{
		runID: 910, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	})
	output := filepath.Join(root, "site")
	if err := AssembleSite(AssembleOptions{
		Report: reportDir, Output: output, Kind: "nightly",
		UpdatedAt: RetentionTestUpdatedAt(910), RetainVisual: true,
		SnapshotUnavailableReason: "expired-snapshot",
	}); err != nil {
		t.Fatal(err)
	}
	manifest := loadManifestForTest(t, output)
	if manifest.Retention == nil || manifest.Retention.Status != RetentionStatusUnavailable ||
		manifest.Retention.Reason != "expired-snapshot" {
		t.Fatalf("retention diagnostic = %+v", manifest.Retention)
	}
	raw, err := os.ReadFile(filepath.Join(output, "nightly", DashboardFileName))
	if err != nil {
		t.Fatal(err)
	}
	var dashboard map[string]any
	if err := json.Unmarshal(raw, &dashboard); err != nil {
		t.Fatal(err)
	}
	visual := dashboard["visual"].(map[string]any)
	retention := visual["retention"].(map[string]any)
	if retention["status"] != RetentionStatusUnavailable || retention["reason"] != "expired-snapshot" {
		t.Fatalf("dashboard retention diagnostic = %+v", retention)
	}
	for _, bad := range []string{
		strings.Repeat("x", 129),
		"bad reason!",
	} {
		if err := AssembleSite(AssembleOptions{
			Report: reportDir, Output: filepath.Join(root, "bad"),
			Kind: "nightly", RetainVisual: true,
			SnapshotUnavailableReason: bad,
		}); err == nil {
			t.Fatalf("invalid snapshot reason %q should fail", bad)
		}
	}
}
