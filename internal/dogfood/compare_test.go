package dogfood

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunCompareWritesResults(t *testing.T) {
	dir := t.TempDir()
	results := filepath.Join(dir, "results.json")
	err := RunCompare(CompareOptions{
		Current:       filepath.Join(dir, "missing-current"),
		Baseline:      filepath.Join(dir, "missing-baseline"),
		Output:        filepath.Join(dir, "diff"),
		Results:       results,
		BaselineLabel: "missing baseline",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(results); err != nil {
		t.Fatalf("results missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "diff", "index.html")); err != nil {
		t.Fatalf("report missing: %v", err)
	}
}
