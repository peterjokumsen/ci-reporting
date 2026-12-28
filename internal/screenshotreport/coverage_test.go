package screenshotreport

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseExpectedCoverageAcceptsArrayAndEnvelope(t *testing.T) {
	arrayJSON := `[{"platform":"web","app":"consumer-app","device":"desktop","state":"ready","theme":"light"}]`
	scenarios, err := ParseExpectedCoverage([]byte(arrayJSON))
	if err != nil {
		t.Fatalf("parse array: %v", err)
	}
	if len(scenarios) != 1 || scenarios[0].App != "consumer-app" || scenarios[0].Theme != "light" {
		t.Fatalf("array scenarios = %+v", scenarios)
	}

	envelopeJSON := `{"expected":[{"platform":"mobile","app":"consumer-mobile","device":"phone","state":"ready","outcome":"not-run"}]}`
	scenarios, err = ParseExpectedCoverage([]byte(envelopeJSON))
	if err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	if len(scenarios) != 1 || scenarios[0].Platform != PlatformMobile || scenarios[0].Outcome != "not-run" {
		t.Fatalf("envelope scenarios = %+v", scenarios)
	}

	empty, err := ParseExpectedCoverage([]byte(`{"expected":[]}`))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty config = %+v, err=%v", empty, err)
	}
}

func TestParseExpectedCoverageRejectsInvalidInput(t *testing.T) {
	cases := map[string]string{
		"empty":          ``,
		"null":           `null`,
		"missing-env":    `{}`,
		"wrong-type":     `{"expected":"nope"}`,
		"bad-platform":   `[{"platform":"desktop","app":"a","device":"d","state":"s"}]`,
		"bad-theme":      `[{"platform":"web","app":"a","device":"d","state":"s","theme":"sepia"}]`,
		"bad-outcome":    `[{"platform":"web","app":"a","device":"d","state":"s","outcome":"ignored"}]`,
		"missing-state":  `[{"platform":"web","app":"a","device":"d","state":" "}]`,
		"duplicate-cell": `[{"platform":"web","app":"a","device":"d","state":"s"},{"platform":"web","app":"a","device":"d","state":"s"}]`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseExpectedCoverage([]byte(raw)); err == nil {
				t.Fatalf("expected error for %s", raw)
			}
		})
	}
}

func TestLoadExpectedCoverageReadsFileAndReportsErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "coverage.json")
	data := `{"expected":[{"platform":"web","app":"consumer-app","device":"desktop","state":"ready"}]}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	scenarios, err := LoadExpectedCoverage(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(scenarios) != 1 || scenarios[0].App != "consumer-app" {
		t.Fatalf("scenarios = %+v", scenarios)
	}
	if _, err := LoadExpectedCoverage(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("expected missing file error")
	}
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadExpectedCoverage(path); err == nil {
		t.Fatal("expected malformed config error")
	}
}
