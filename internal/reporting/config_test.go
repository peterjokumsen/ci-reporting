package reporting

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseConfigMinimalDefaultsAndStrictness(t *testing.T) {
	config, err := ParseConfig([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.SchemaVersion != ConfigSchemaVersion || config.TrustedBranch != "main" || config.MaxArtifactBytes != defaultMaxArtifactBytes {
		t.Fatalf("defaults not applied: %+v", config)
	}
	if config.producerID() != "ci-report" || config.producerLabel() != "CI report producer" {
		t.Fatalf("producer defaults = %q %q", config.producerID(), config.producerLabel())
	}
	if _, err := ParseConfig([]byte(`{"unknown":true}`)); err == nil {
		t.Fatal("unknown config field should be rejected")
	}
	if _, err := ParseConfig([]byte(`{"schemaVersion":1}{"schemaVersion":1}`)); err == nil {
		t.Fatal("multiple JSON documents should be rejected")
	}
	if _, err := ParseConfig([]byte(`{"schemaVersion":2}`)); err == nil {
		t.Fatal("unsupported schema version should be rejected")
	}
}

func TestParseConfigAdaptersAndValidation(t *testing.T) {
	raw := `{
	  "schemaVersion": 1,
	  "trustedBranch": "trunk",
	  "gate": {"job": "gate", "producer": "workflow", "requiredJobs": ["lint", {"id": "test", "label": "Unit tests"}]},
	  "artifacts": [
	    {"name": "coverage", "file": "coverage.out"},
	    {"name": "shots", "path": "screenshots"}
	  ],
	  "tests": [
	    {"id": "unit", "label": "Unit", "platform": "node", "job": "test", "adapter": "vitest-json", "path": "unit.json"}
	  ],
	  "coverage": [
	    {"id": "app", "label": "App", "job": "test", "adapter": "lcov", "path": "lcov.info"}
	  ],
	  "sonar": {"provider": "sonarcloud", "projectKey": "acme_widgets"},
	  "visual": {"job": "capture", "artifactName": "shots", "workflows": ["ci.yml"], "screenshotsPath": "screenshots"},
	  "links": [{"label": "Docs", "url": "https://example.com/docs", "kind": "docs"}],
	  "producer": {"id": "reporting", "label": "ACME report"}
	}`
	config, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if config.Gate.Job != "gate" || len(config.Gate.RequiredJobs) != 2 || config.Gate.RequiredJobs[1].Label != "Unit tests" {
		t.Fatalf("gate = %+v", config.Gate)
	}
	if config.Artifacts[0].Target != "coverage.out" || config.Tests[0].Producer != "test" || config.Tests[0].DiagnosticKey != "unit" {
		t.Fatalf("artifact/test defaults = %+v %+v", config.Artifacts, config.Tests)
	}
	if config.Coverage[0].Source != "lcov.info" || config.Coverage[0].ReportName != "App" {
		t.Fatalf("coverage defaults = %+v", config.Coverage[0])
	}
	if config.Sonar.Job != "sonar" || config.Visual.Branch != "main" || config.Visual.MaxRuns != 30 {
		t.Fatalf("sonar/visual defaults = %+v %+v", config.Sonar, config.Visual)
	}
	if config.producerID() != "reporting" || config.producerLabel() != "ACME report" {
		t.Fatalf("producer config = %q %q", config.producerID(), config.producerLabel())
	}

	invalid := []string{
		`{"maxArtifactBytes":-1}`,
		`{"gate":{"requiredJobs":[{"id":""}]}}`,
		`{"gate":{"requiredJobs":["lint","lint"]}}`,
		`{"gate":{"job":"gate"}}`,
		`{"artifacts":[{"name":"bad name","path":"x"}]}`,
		`{"artifacts":[{"name":"a","path":"x"},{"name":"a","path":"y"}]}`,
		`{"artifacts":[{"name":"a","path":"../x"}]}`,
		`{"artifacts":[{"name":"a","file":"x","path":"y"}]}`,
		`{"artifacts":[{"name":"a","file":"../x"}]}`,
		`{"artifacts":[{"name":"a","file":"x","target":"../x"}]}`,
		`{"artifacts":[{"name":"a","target":"x"}]}`,
		`{"tests":[{"id":"Bad ID","label":"x","platform":"go","job":"test","adapter":"go-test-json","path":"x"}]}`,
		`{"tests":[{"id":"t","label":"x","platform":"go","job":"test","adapter":"unknown","path":"x"}]}`,
		`{"tests":[{"id":"t","label":"x","platform":"go","job":"test","adapter":"go-test-json","path":"../x"}]}`,
		`{"coverage":[{"id":"Bad ID","label":"x","job":"test","adapter":"lcov","path":"x"}]}`,
		`{"coverage":[{"id":"c","label":"x","job":"test","adapter":"unknown","path":"x"}]}`,
		`{"coverage":[{"id":"c","label":"x","job":"test","adapter":"lcov","path":"../x"}]}`,
		`{"sonar":{"provider":"other","projectKey":"x"}}`,
		`{"sonar":{"provider":"sonarcloud","projectKey":"bad key"}}`,
		`{"visual":{"artifactName":"bad name","workflows":["ci.yml"]}}`,
		`{"visual":{"artifactName":"shots","workflows":[]}}`,
		`{"visual":{"artifactName":"shots","workflows":["ci.yml"],"screenshotsPath":"../x"}}`,
		`{"visual":{"artifactName":"shots","workflows":["ci.yml"],"expectedCoveragePath":"/abs"}}`,
		`{"visual":{"artifactName":"shots","workflows":["ci.yml"],"maxRuns":101}}`,
		`{"visual":{"artifactName":"shots","workflows":[""]}}`,
		`{"links":[{"label":"","url":"https://example.com","kind":"docs"}]}`,
		`{"links":[{"label":"x","url":"ftp://example.com","kind":"docs"}]}`,
		`{"links":[{"label":"x","url":"https://example.com","kind":"unknown"}]}`,
	}
	for _, input := range invalid {
		if _, err := ParseConfig([]byte(input)); err == nil {
			t.Errorf("expected config to be rejected: %s", input)
		}
	}
}

func TestLoadConfigReadsFileAndReportsErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("missing config should fail")
	}
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "parse report config") {
		t.Fatalf("invalid config error = %v", err)
	}
}
