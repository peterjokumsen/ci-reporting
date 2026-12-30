package sonarlocal

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const testCandidateSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func compileResultSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	root := repoRoot(t)
	path := filepath.Join(root, "contracts", "sonar-local", "v1", "result.schema.json")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	document, err := jsonschema.UnmarshalJSON(file)
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	object, ok := document.(map[string]any)
	if !ok {
		t.Fatal("schema must be an object")
	}
	id, _ := object["$id"].(string)
	if id == "" {
		t.Fatal("schema missing $id")
	}
	if err := compiler.AddResource(id, object); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

func validateResultAgainstSchema(t *testing.T, schema *jsonschema.Schema, result Result) {
	t.Helper()
	data, err := result.MarshalJSONBytes()
	if err != nil {
		t.Fatal(err)
	}
	document, err := jsonschema.UnmarshalJSON(strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(document); err != nil {
		t.Fatalf("result schema validation failed: %v\n%s", err, data)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("result runtime validation failed: %v\n%s", err, data)
	}
}

func TestResultExamplesValidateAgainstVersionedSchema(t *testing.T) {
	schema := compileResultSchema(t)
	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "contracts", "sonar-local", "v1", "example-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no sonar-local examples found")
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			document, err := jsonschema.UnmarshalJSON(strings.NewReader(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(document); err != nil {
				t.Fatalf("schema validation failed: %v", err)
			}
			var result Result
			if err := json.Unmarshal(data, &result); err != nil {
				t.Fatal(err)
			}
			if err := result.Validate(); err != nil {
				t.Fatalf("runtime validation failed: %v", err)
			}
		})
	}
	schemaDoc, err := os.ReadFile(filepath.Join(root, "contracts", "sonar-local", "v1", "result.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{`"$schema": "https://json-schema.org/draft/2020-12/schema"`, `"schemaVersion": 1`, `"sonar-local-result"`} {
		if !strings.Contains(string(schemaDoc), required) {
			t.Errorf("result schema missing %s", required)
		}
	}
}

func TestTargetValidationAndProposalAreReservedAndUnique(t *testing.T) {
	first, err := ProposeTarget("local-", testCandidateSHA, strings.NewReader("12345678"))
	if err != nil {
		t.Fatal(err)
	}
	if first != "local-aaaaaaaaaaaa-3132333435363738" {
		t.Fatalf("proposed target = %q", first)
	}
	if err := ValidateTarget("local-", first, testCandidateSHA); err != nil {
		t.Fatalf("proposed target should validate: %v", err)
	}
	second, err := ProposeTarget("local-", testCandidateSHA, strings.NewReader("abcdefgh"))
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("target runs must be unique")
	}
	for _, tc := range []struct {
		name   string
		prefix string
		target string
		sha    string
	}{
		{name: "official main", prefix: "local-", target: "main", sha: testCandidateSHA},
		{name: "official master", prefix: "local-", target: "master", sha: testCandidateSHA},
		{name: "pull request", prefix: "local-", target: "pull/1", sha: testCandidateSHA},
		{name: "missing prefix", prefix: "local-", target: "feature-a", sha: testCandidateSHA},
		{name: "wrong sha", prefix: "local-", target: "local-bbbbbbbbbbbb-0123456789abcdef", sha: testCandidateSHA},
		{name: "short nonce", prefix: "local-", target: "local-aaaaaaaaaaaa-short", sha: testCandidateSHA},
		{name: "placeholder nonce", prefix: "local-", target: "local-aaaaaaaaaaaa-000000000000", sha: testCandidateSHA},
		{name: "bad prefix", prefix: "main", target: "local-aaaaaaaaaaaa-0123456789abcdef", sha: testCandidateSHA},
		{name: "short sha", prefix: "local-", target: "local-aaaaaaaaaaaa-0123456789abcdef", sha: "abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateTarget(tc.prefix, tc.target, tc.sha); err == nil {
				t.Fatalf("expected target validation failure for %q", tc.target)
			}
		})
	}
	if _, err := ProposeTarget("local-", testCandidateSHA, strings.NewReader("short")); err == nil {
		t.Fatal("short random source should fail")
	}
}

func TestCoverageParsersAndStatusAreFailClosed(t *testing.T) {
	validGo := []byte("mode: atomic\nexample.com/pkg/file.go:1.1,2.2 1 1\n")
	if err := ParseGoCoverage(validGo); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{
		nil,
		[]byte("mode: atomic\n"),
		[]byte("mode: bad\nexample.com/pkg/file.go:1.1,2.2 1 1\n"),
		[]byte("mode: atomic\nnot a record\n"),
	} {
		if err := ParseGoCoverage(invalid); err == nil {
			t.Errorf("expected invalid Go coverage for %q", invalid)
		}
	}
	validLCOV := []byte("SF:src/app.ts\nDA:1,1\nend_of_record\n")
	if err := ParseLCOV(validLCOV); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{
		nil,
		[]byte("SF:src/app.ts\nend_of_record\n"),
		[]byte("SF:\nDA:1,1\nend_of_record\n"),
		[]byte("SF:src/app.ts\nDA:1,1\n"),
		[]byte("SF:src/app.ts\nDA:1,1\nend_of_record\nSF:src/other.ts\n"),
	} {
		if err := ParseLCOV(invalid); err == nil {
			t.Errorf("expected invalid LCOV for %q", invalid)
		}
	}
	if DigestData(validGo) == "" || len(DigestData(validGo)) != 64 {
		t.Fatal("unexpected digest")
	}
	goReport := CoverageReport{Language: "go", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("a", 64)}
	webReport := CoverageReport{Language: "javascript", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("b", 64)}
	if got := ComputeCoverageStatus([]CoverageReport{goReport, webReport}); got != CoverageFull {
		t.Fatalf("coverage status = %q", got)
	}
	if got := ComputeCoverageStatus([]CoverageReport{goReport}); got != CoveragePartial {
		t.Fatalf("partial coverage status = %q", got)
	}
	if got := ComputeCoverageStatus([]CoverageReport{{Language: "go", Status: CoverageStatusMissing}, {Language: "javascript", Status: CoverageStatusInvalid}}); got != CoverageUnavailable {
		t.Fatalf("unavailable coverage status = %q", got)
	}
	if err := ValidateCoverageDigest(goReport); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCoverageDigest(CoverageReport{Language: "go", Status: CoverageStatusMissing}); err == nil {
		t.Fatal("missing coverage should fail digest validation")
	}
}

func TestScannerMetadataAndFindingsNormalization(t *testing.T) {
	config, err := LoadConfig(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := ParseReportTask([]byte("projectKey=peterjokumsen_ci-reporting\nserverUrl=https://sonarcloud.io\ndashboardUrl=https://sonarcloud.io/dashboard?id=peterjokumsen_ci-reporting&branch=local-aaaaaaaaaaaa-0123456789abcdef\nceTaskId=AY123\nceTaskUrl=https://sonarcloud.io/api/ce/task?id=AY123\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateScannerMetadata(metadata, config, "local-aaaaaaaaaaaa-0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		"missing-separator\n",
		"projectKey=other\nserverUrl=https://sonarcloud.io\nceTaskId=AY1\n",
		"projectKey=peterjokumsen_ci-reporting\nserverUrl=https://evil.invalid\nceTaskId=AY1\n",
		"projectKey=peterjokumsen_ci-reporting\nserverUrl=https://sonarcloud.io\n",
	} {
		md, parseErr := ParseReportTask([]byte(invalid))
		if parseErr == nil {
			if validateErr := ValidateScannerMetadata(md, config, "local-aaaaaaaaaaaa-0123456789abcdef"); validateErr == nil {
				t.Errorf("expected metadata rejection for %q", invalid)
			}
		}
	}
	if _, err := ParseReportTask([]byte("projectKey=x\nserverUrl=https://sonarcloud.io\nceTaskId=bad id\n")); err == nil {
		t.Fatal("invalid task ID should fail")
	}
	if err := ValidateScannerMetadata(ScannerMetadata{ProjectKey: config.ProjectKey, ServerURL: "https://sonarcloud.io", DashboardURL: "https://sonarcloud.io/dashboard?id=x", CETaskID: "AY1"}, config, "local-aaaaaaaaaaaa-0123456789abcdef"); err == nil {
		t.Fatal("wrong dashboard project should fail")
	}

	raw := RawIssue{
		Key: "issue-1", Rule: "go:S1", Type: "CODE_SMELL", Severity: "MAJOR",
		Component: config.ProjectKey + ":internal/a.go", Project: config.ProjectKey, Line: 12,
		Message: "Fix this.", Impacts: []struct {
			SoftwareQuality string `json:"softwareQuality"`
			Severity        string `json:"severity"`
		}{{SoftwareQuality: "MAINTAINABILITY", Severity: "MEDIUM"}},
	}
	findings, err := NormalizeFindings([]RawIssue{raw}, config, "local-aaaaaaaaaaaa-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].File != "internal/a.go" || findings[0].Line == nil || *findings[0].Line != 12 || findings[0].Link == "" || len(findings[0].Impacts) != 1 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
	if strings.Contains(findings[0].Link, "token") {
		t.Fatal("finding link must not contain credential context")
	}
	fileLevel := raw
	fileLevel.Key = "issue-0"
	fileLevel.Line = 0
	sorted, err := NormalizeFindings([]RawIssue{raw, fileLevel}, config, "local-aaaaaaaaaaaa-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if len(sorted) != 2 || sorted[0].Line != nil || sorted[1].Line == nil {
		t.Fatalf("findings not deterministically sorted: %+v", sorted)
	}
	for _, invalid := range []RawIssue{
		{Key: "", Rule: "r", Type: "BUG", Severity: "MAJOR", Component: config.ProjectKey + ":a", Project: config.ProjectKey, Message: "m"},
		{Key: "k", Rule: "r", Type: "BUG", Severity: "MAJOR", Component: config.ProjectKey + ":a", Project: "other", Message: "m"},
		{Key: "k", Rule: "r", Type: "BUG", Severity: "MAJOR", Component: "other:a", Project: config.ProjectKey, Message: "m"},
		{Key: "k", Rule: "r", Type: "BUG", Severity: "MAJOR", Component: config.ProjectKey + ":../a", Project: config.ProjectKey, Message: "m"},
		{Key: "k", Rule: "r", Type: "UNKNOWN", Severity: "MAJOR", Component: config.ProjectKey + ":a", Project: config.ProjectKey, Message: "m"},
	} {
		if _, err := NormalizeFindings([]RawIssue{invalid}, config, "local-aaaaaaaaaaaa-0123456789abcdef"); err == nil {
			t.Errorf("expected invalid issue rejection: %+v", invalid)
		}
	}
	if _, err := NormalizeFindings([]RawIssue{raw, raw}, config, "local-aaaaaaaaaaaa-0123456789abcdef"); err == nil {
		t.Fatal("duplicate issue keys should fail")
	}
}

func TestGateNormalizationAndResultValidation(t *testing.T) {
	for raw, want := range map[string]string{"OK": GatePassed, "error": GateFailed, "Warn": GateWarning} {
		got, err := NormalizeGateStatus(raw)
		if err != nil || got != want {
			t.Errorf("NormalizeGateStatus(%q) = %q, %v", raw, got, err)
		}
	}
	if _, err := NormalizeGateStatus("NONE"); err == nil {
		t.Fatal("unknown gate status should fail")
	}
	result := NewResult(ModePreflight, time.Now().UTC().Format(time.RFC3339))
	result.Candidate.CommitSHA = testCandidateSHA
	result.Finalize()
	if err := result.Validate(); err != nil {
		t.Fatalf("valid result rejected: %v", err)
	}
	invalid := result
	invalid.ExitCode = 9
	if err := invalid.Validate(); err == nil {
		t.Fatal("exit/status mismatch should fail validation")
	}
	invalid = result
	invalid.Advisory = false
	if err := invalid.Validate(); err == nil {
		t.Fatal("non-advisory result should fail validation")
	}
	invalid = result
	invalid.Findings = []Finding{{Key: "x"}}
	if err := invalid.Validate(); err == nil {
		t.Fatal("findings total mismatch should fail validation")
	}
}

func TestResultValidationRejectsMalformedContractFields(t *testing.T) {
	base := NewResult(ModePreflight, "2026-12-30T12:00:00Z")
	base.Candidate.CommitSHA = testCandidateSHA
	base.Finalize()
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(*Result)
	}{
		{name: "schema", mutate: func(r *Result) { r.SchemaVersion = 2 }},
		{name: "contract", mutate: func(r *Result) { r.Contract = "other" }},
		{name: "mode", mutate: func(r *Result) { r.Mode = "other" }},
		{name: "status", mutate: func(r *Result) { r.Status = "other" }},
		{name: "exit", mutate: func(r *Result) { r.ExitCode = 9 }},
		{name: "advisory", mutate: func(r *Result) { r.Advisory = false }},
		{name: "generatedAt", mutate: func(r *Result) { r.GeneratedAt = "not-a-time" }},
		{name: "coverage", mutate: func(r *Result) { r.Scope.Coverage = "other" }},
		{name: "findingsStatus", mutate: func(r *Result) { r.FindingsStatus = "other" }},
		{name: "findingsTotal", mutate: func(r *Result) { r.FindingsTotal = 2 }},
		{name: "limitations", mutate: func(r *Result) { r.Limitations = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clone := base
			tc.mutate(&clone)
			if err := clone.Validate(); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
	for status, want := range map[string]int{
		StatusPassed: 0, StatusInvalid: 1, StatusBlocked: 2, StatusUnavailable: 3,
		StatusGateFailed: 4, StatusFindings: 5, "unknown": 3,
	} {
		if got := ExitCodeForStatus(status); got != want {
			t.Errorf("ExitCodeForStatus(%q) = %d, want %d", status, got, want)
		}
	}
	for _, status := range []string{StatusInvalid, StatusUnavailable, StatusGateFailed, StatusFindings} {
		result := NewResult(ModePreflight, "2026-12-30T12:00:00Z")
		result.RecordFailure(status, "", "code", "message")
		if result.Status != status || result.Diagnostics[len(result.Diagnostics)-1].Severity != "error" {
			t.Fatalf("RecordFailure(%q) = %+v", status, result)
		}
	}
	high := NewResult(ModePreflight, "2026-12-30T12:00:00Z")
	high.RecordFailure(StatusUnavailable, "error", "a", "first")
	high.RecordFailure(StatusGateFailed, "error", "b", "second")
	if high.Status != StatusUnavailable {
		t.Fatalf("higher-priority failure overwritten: %+v", high.Status)
	}
	for index := 0; index < 110; index++ {
		high.AddDiagnostic("error", "code", "message")
	}
	if len(high.Diagnostics) != 100 {
		t.Fatalf("diagnostics not bounded: %d", len(high.Diagnostics))
	}
	high.Finalize()
	if high.Findings == nil || high.Diagnostics == nil || high.Scope.Reports == nil || high.Gate.Conditions == nil {
		t.Fatal("Finalize must initialize non-nil collections")
	}
}

func TestScannerPlatformMappingFailsClosed(t *testing.T) {
	for goos, goarch := range map[string]string{
		"linux/amd64": "linux-x64", "linux/arm64": "linux-aarch64",
		"darwin/amd64": "macosx-x64", "darwin/arm64": "macosx-aarch64",
		"windows/amd64": "windows-x64",
	} {
		parts := strings.Split(goos, "/")
		flavor, binary, err := scannerPlatform(parts[0], parts[1])
		if err != nil || flavor != goarch || binary == "" {
			t.Errorf("scannerPlatform(%s,%s) = %q %q %v", parts[0], parts[1], flavor, binary, err)
		}
	}
	if _, _, err := scannerPlatform("plan9", "amd64"); err == nil {
		t.Fatal("unsupported platform should fail")
	}
}

func TestRedactSecretsAndSleepContext(t *testing.T) {
	redacted := RedactSecrets("token=abc password:def Authorization: Bearer secret-value token secret-token", "secret-token")
	for _, secret := range []string{"abc", "def", "secret-value", "secret-token"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("redaction left secret %q in %q", secret, redacted)
		}
	}
	if err := sleepContext(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepContext(ctx, time.Second); err == nil {
		t.Fatal("canceled sleep should fail")
	}
	if err := sleepContext(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
}
