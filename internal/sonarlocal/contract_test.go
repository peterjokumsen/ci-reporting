package sonarlocal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	path := filepath.Join(repoRoot(t), "contracts", "sonar-local", "v1", "result.schema.json")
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

func TestCanonicalV1ExamplesAndFixturesValidateAgainstSchema(t *testing.T) {
	root := filepath.Join(repoRoot(t), "contracts", "sonar-local", "v1")
	schema := compileResultSchema(t)
	files, err := filepath.Glob(filepath.Join(root, "example-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 5 {
		t.Fatalf("expected examples covering Go, JavaScript, TypeScript, Python, mixed and submit; found %d", len(files))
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
			result, err := ParseResult(data)
			if err != nil {
				t.Fatalf("ParseResult failed: %v", err)
			}
			if result.SchemaVersion != ResultSchemaVersion {
				t.Fatalf("schemaVersion = %d", result.SchemaVersion)
			}
		})
	}
	schemaDoc := readRepoFile(t, repoRoot(t), "contracts/sonar-local/v1/result.schema.json")
	for _, required := range []string{
		`"$schema": "https://json-schema.org/draft/2020-12/schema"`,
		`"schemaVersion": 1`,
		`"sonar-local-result"`,
		`"go-coverprofile"`,
		`"cobertura"`,
		`"typescript"`,
		`"capability"`,
	} {
		if !strings.Contains(schemaDoc, required) {
			t.Errorf("result schema missing %s", required)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "..", "v2")); !os.IsNotExist(err) {
		t.Fatal("obsolete v2 contract directory must be removed")
	}
}

func TestCanonicalV1DigestManifestCoversAllContractJSON(t *testing.T) {
	root := filepath.Join(repoRoot(t), "contracts", "sonar-local", "v1")
	manifestData, err := os.ReadFile(filepath.Join(root, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(manifestData)), "\n") {
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 || len(parts[0]) != 64 {
			t.Fatalf("malformed SHA256SUMS line %q", line)
		}
		listed[parts[1]] = parts[0]
	}
	actualFiles := map[string]bool{}
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		actualFiles[relative] = true
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		if listed[relative] != digest {
			t.Errorf("digest mismatch for %s: manifest=%q actual=%q", relative, listed[relative], digest)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for relative := range actualFiles {
		if _, ok := listed[relative]; !ok {
			t.Errorf("SHA256SUMS is missing %s", relative)
		}
	}
	for relative := range listed {
		if !actualFiles[relative] {
			t.Errorf("SHA256SUMS lists missing file %s", relative)
		}
	}
}

func TestCanonicalV1ConformanceManifest(t *testing.T) {
	root := filepath.Join(repoRoot(t), "contracts", "sonar-local", "v1")
	manifestPath := filepath.Join(root, "fixtures", "compatibility.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Contract string `json:"contract"`
		Version  int    `json:"version"`
		Cases    []struct {
			File         string `json:"file"`
			Schema       string `json:"schema"`
			Valid        bool   `json:"valid"`
			RuntimeValid *bool  `json:"runtimeValid"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Contract != ContractName || manifest.Version != ResultSchemaVersion || len(manifest.Cases) == 0 {
		t.Fatalf("invalid conformance manifest: %+v", manifest)
	}
	for _, tc := range manifest.Cases {
		t.Run(tc.File+"_"+filepath.Base(tc.Schema), func(t *testing.T) {
			fixtureData, err := os.ReadFile(filepath.Join(filepath.Dir(manifestPath), filepath.FromSlash(tc.File)))
			if err != nil {
				t.Fatal(err)
			}
			schemaData, err := os.ReadFile(filepath.Join(filepath.Dir(manifestPath), filepath.FromSlash(tc.Schema)))
			if err != nil {
				t.Fatal(err)
			}
			compiler := jsonschema.NewCompiler()
			schemaDoc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(schemaData)))
			if err != nil {
				t.Fatal(err)
			}
			object, ok := schemaDoc.(map[string]any)
			if !ok {
				t.Fatal("schema must be an object")
			}
			id, _ := object["$id"].(string)
			if err := compiler.AddResource(id, object); err != nil {
				t.Fatal(err)
			}
			schema, err := compiler.Compile(id)
			if err != nil {
				t.Fatal(err)
			}
			document, err := jsonschema.UnmarshalJSON(strings.NewReader(string(fixtureData)))
			if err != nil {
				t.Fatal(err)
			}
			schemaErr := schema.Validate(document)
			if tc.Valid && schemaErr != nil {
				t.Fatalf("expected schema validity, got %v", schemaErr)
			}
			if !tc.Valid && schemaErr == nil {
				t.Fatal("expected schema rejection")
			}
			if tc.Valid && tc.RuntimeValid != nil {
				var result Result
				if err := json.Unmarshal(fixtureData, &result); err != nil {
					t.Fatal(err)
				}
				runtimeErr := result.Validate()
				if *tc.RuntimeValid && runtimeErr != nil {
					t.Fatalf("expected runtime validity, got %v", runtimeErr)
				}
				if !*tc.RuntimeValid && runtimeErr == nil {
					t.Fatal("expected runtime validation rejection")
				}
			}
		})
	}
}

func TestParseResultRejectsMalformedUnknownAndTrailingContent(t *testing.T) {
	example, err := os.ReadFile(filepath.Join(repoRoot(t), "contracts", "sonar-local", "v1", "example-preflight.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseResult(example); err != nil {
		t.Fatalf("valid example rejected: %v", err)
	}
	for name, content := range map[string]string{
		"malformed":      "{",
		"unknown field":  strings.Replace(string(example), `"mode": "preflight",`, `"mode": "preflight", "extra": true,`, 1),
		"trailing":       string(example) + `{"extra":true}`,
		"unknown schema": strings.Replace(string(example), `"schemaVersion": 1`, `"schemaVersion": 2`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseResult([]byte(content)); err == nil {
				t.Fatal("expected parse/validation rejection")
			}
		})
	}
}

func TestResultValidationRejectsMalformedContractFields(t *testing.T) {
	base := NewResult(ModePreflight, "2026-12-30T12:00:00Z")
	base.Candidate.CommitSHA = testCandidateSHA
	base.Finalize()
	if err := base.Validate(); err != nil {
		t.Fatalf("valid base result rejected: %v", err)
	}
	validReport := CoverageReport{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "coverage.out", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("a", 64)}
	cases := []struct {
		name   string
		mutate func(*Result)
	}{
		{name: "schema", mutate: func(r *Result) { r.SchemaVersion = 99 }},
		{name: "contract", mutate: func(r *Result) { r.Contract = "other" }},
		{name: "mode", mutate: func(r *Result) { r.Mode = "other" }},
		{name: "status", mutate: func(r *Result) { r.Status = "other" }},
		{name: "exit", mutate: func(r *Result) { r.ExitCode = 9 }},
		{name: "advisory", mutate: func(r *Result) { r.Advisory = false }},
		{name: "generatedAt", mutate: func(r *Result) { r.GeneratedAt = "not-a-time" }},
		{name: "coverage", mutate: func(r *Result) { r.Scope.Coverage = "other" }},
		{name: "coverage mismatch", mutate: func(r *Result) {
			r.Scope.Coverage = CoverageFull
			r.Scope.Reports = []CoverageReport{validReport}
			r.Scope.Coverage = CoveragePartial
		}},
		{name: "unsupported language", mutate: func(r *Result) {
			r.Scope.Reports = []CoverageReport{{Language: "rust", Format: FormatLCOV, Path: "x", Status: CoverageStatusMissing}}
		}},
		{name: "language relabel", mutate: func(r *Result) {
			r.Scope.Reports = []CoverageReport{{Language: LanguagePython, Format: FormatLCOV, Path: "x", Status: CoverageStatusMissing}}
		}},
		{name: "invalid coverage status", mutate: func(r *Result) {
			r.Scope.Reports = []CoverageReport{{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "x", Status: "other"}}
		}},
		{name: "invalid coverage digest", mutate: func(r *Result) {
			r.Scope.Coverage = CoverageFull
			r.Scope.Reports = []CoverageReport{{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "x", Status: CoverageStatusAvailable, Bytes: 1}}
		}},
		{name: "unavailable report includes digest", mutate: func(r *Result) {
			r.Scope.Reports = []CoverageReport{{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "x", Status: CoverageStatusMissing, Bytes: 1, SHA256: strings.Repeat("a", 64)}}
		}},
		{name: "coverage path unsafe", mutate: func(r *Result) {
			r.Scope.Reports = []CoverageReport{{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "../x", Status: CoverageStatusMissing}}
		}},
		{name: "capability plan", mutate: func(r *Result) { r.Capability.Plan = "BOGUS" }},
		{name: "capability visibility", mutate: func(r *Result) { r.Capability.ProjectVisibility = "BOGUS" }},
		{name: "capability analysis mode", mutate: func(r *Result) { r.Capability.AnalysisMode = "BOGUS" }},
		{name: "capability branch", mutate: func(r *Result) { r.Capability.BranchAnalysis = "BOGUS" }},
		{name: "capability free eligible", mutate: func(r *Result) {
			r.Capability = CapabilityEvidence{Plan: PlanFree, ProjectVisibility: VisibilityPublic, AnalysisMode: AnalysisModeCI, BranchAnalysis: BranchEligible}
		}},
		{name: "capability oss private eligible", mutate: func(r *Result) {
			r.Capability = CapabilityEvidence{Plan: PlanOSS, ProjectVisibility: VisibilityPrivate, AnalysisMode: AnalysisModeCI, BranchAnalysis: BranchEligible}
		}},
		{name: "capability automatic eligible", mutate: func(r *Result) {
			r.Capability = CapabilityEvidence{Plan: PlanPaid, ProjectVisibility: VisibilityPrivate, AnalysisMode: AnalysisModeAutomatic, BranchAnalysis: BranchEligible}
		}},
		{name: "capability unknown eligible", mutate: func(r *Result) {
			r.Capability = CapabilityEvidence{Plan: CapabilityUnknown, ProjectVisibility: VisibilityPublic, AnalysisMode: AnalysisModeCI, BranchAnalysis: BranchEligible}
		}},
		{name: "task without id", mutate: func(r *Result) { r.Task = &TaskEvidence{Status: "SUCCESS", AnalysisID: "a"} }},
		{name: "task revision invalid", mutate: func(r *Result) { r.Task = &TaskEvidence{ID: "t", Status: "SUCCESS", Revision: "bad"} }},
		{name: "task revision mismatch", mutate: func(r *Result) {
			r.Task = &TaskEvidence{ID: "t", Status: "SUCCESS", Revision: strings.Repeat("b", 40)}
		}},
		{name: "gate without task", mutate: func(r *Result) { r.Gate.Status = GatePassed }},
		{name: "findings without task", mutate: func(r *Result) { r.FindingsStatus = FindingsAvailable }},
		{name: "gate status", mutate: func(r *Result) { r.Gate.Status = "BOGUS" }},
		{name: "gate condition", mutate: func(r *Result) { r.Gate.Conditions = []GateCondition{{}} }},
		{name: "findingsStatus", mutate: func(r *Result) { r.FindingsStatus = "other" }},
		{name: "findingsTotal", mutate: func(r *Result) { r.FindingsTotal = 2 }},
		{name: "finding invalid", mutate: func(r *Result) {
			r.Findings = []Finding{{Key: "k"}}
			r.FindingsTotal = 1
		}},
		{name: "diagnostic severity", mutate: func(r *Result) { r.Diagnostics = []Diagnostic{{Code: "c", Severity: "bad", Message: "m"}} }},
		{name: "diagnostic missing fields", mutate: func(r *Result) { r.Diagnostics = []Diagnostic{{Severity: "error"}} }},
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
	validTask := base
	validTask.Mode = ModeSubmit
	validTask.Candidate.CommitSHA = testCandidateSHA
	validTask.Task = &TaskEvidence{ID: "t", Status: "SUCCESS", AnalysisID: "a", Revision: testCandidateSHA}
	validTask.Gate.Status = GatePassed
	validTask.FindingsStatus = FindingsAvailable
	validTask.Findings = []Finding{{
		Key: "k", Rule: "r", Type: "BUG", Severity: "MAJOR", File: "src/a.py", Message: "m",
		Link: "https://sonarcloud.io/project/issues?id=x&issues=k",
	}}
	validTask.FindingsTotal = 1
	validTask.Scope.Coverage = CoverageFull
	validTask.Scope.Reports = []CoverageReport{{
		Language: LanguagePython, Format: FormatCobertura, Path: "coverage/python/coverage.xml",
		Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("a", 64),
	}}
	if err := validTask.Validate(); err != nil {
		t.Fatalf("valid submitted task result rejected: %v", err)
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
	if _, err := ProposeTarget("local-", "bad", strings.NewReader("12345678")); err == nil {
		t.Fatal("invalid sha should fail")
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
	validLCOV := []byte("SF:src/app.ts\nDA:1,1\nDA:2,0\nend_of_record\n")
	if err := ParseLCOV(validLCOV); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{
		nil,
		[]byte("SF:src/app.ts\nend_of_record\n"),
		[]byte("SF:\nDA:1,1\nend_of_record\n"),
		[]byte("SF:src/app.ts\nDA:1,1\n"),
		[]byte("SF:src/app.ts\nDA:bad\nend_of_record\n"),
		[]byte("DA:1,1\nend_of_record\n"),
		[]byte("end_of_record\n"),
		[]byte("SF:src/app.ts\nDA:1,1\nend_of_record\nSF:src/other.ts\n"),
	} {
		if err := ParseLCOV(invalid); err == nil {
			t.Errorf("expected invalid LCOV for %q", invalid)
		}
	}
	validCobertura := []byte(`<?xml version="1.0"?><coverage line-rate="0.5"><packages><package name="pkg"><classes><class name="A" filename="pkg/a.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`)
	if err := ParseCobertura(validCobertura); err != nil {
		t.Fatalf("valid Cobertura rejected: %v", err)
	}
	for _, invalid := range [][]byte{
		nil,
		[]byte(`<coverage/>`),
		[]byte(`<notcoverage/>`),
		[]byte(`<coverage><classes><class filename=""><lines><line number="1" hits="1"/></lines></class></classes></coverage>`),
		[]byte(`<coverage><classes><class filename="a.py"><lines><line number="0" hits="1"/></lines></class></classes></coverage>`),
		[]byte(`<coverage><classes><class filename="a.py"><lines><line number="1" hits="-1"/></lines></class></classes></coverage>`),
		[]byte(`<coverage><classes><class filename="a.py"><lines><line number="1"/></lines></class></classes></coverage>`),
		[]byte(`<coverage><classes><class filename="a.py"></class></classes></coverage>`),
		[]byte(`<coverage><classes><class filename="..\\a.py"><lines><line number="1" hits="1"/></lines></class></classes></coverage>`),
		[]byte(`<coverage><coverage/></coverage>`),
	} {
		if err := ParseCobertura(invalid); err == nil {
			t.Errorf("expected invalid Cobertura for %q", invalid)
		}
	}
	if err := ValidateCoverageReportData(FormatCobertura, validCobertura); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCoverageReportData("unknown", validGo); err == nil {
		t.Fatal("unknown format should fail")
	}
	if DigestData(validGo) == "" || len(DigestData(validGo)) != 64 {
		t.Fatal("unexpected digest")
	}
	goReport := CoverageReport{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "go.out", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("a", 64)}
	pyReport := CoverageReport{Language: LanguagePython, Format: FormatCobertura, Path: "py.xml", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("b", 64)}
	tsReport := CoverageReport{Language: LanguageTypeScript, Format: FormatLCOV, Path: "ts.info", Status: CoverageStatusAvailable, Bytes: 10, SHA256: strings.Repeat("c", 64)}
	if got := ComputeCoverageStatus([]CoverageReport{goReport, pyReport, tsReport}); got != CoverageFull {
		t.Fatalf("mixed coverage status = %q", got)
	}
	if got := ComputeCoverageStatus([]CoverageReport{goReport, {Path: "missing"}}); got != CoveragePartial {
		t.Fatalf("partial coverage status = %q", got)
	}
	if got := ComputeCoverageStatus([]CoverageReport{{Status: CoverageStatusMissing}}); got != CoverageUnavailable {
		t.Fatalf("unavailable coverage status = %q", got)
	}
	if got := ComputeCoverageStatus(nil); got != CoverageUnavailable {
		t.Fatalf("empty coverage status = %q", got)
	}
	if err := ValidateCoverageDigest(goReport); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCoverageDigest(CoverageReport{Language: LanguageGo, Status: CoverageStatusMissing}); err == nil {
		t.Fatal("missing coverage should fail digest validation")
	}
	for _, format := range []string{FormatGoCoverprofile, FormatLCOV, FormatCobertura} {
		switch format {
		case FormatGoCoverprofile:
			if err := ValidateCoverageLanguageFormat(LanguageGo, format); err != nil {
				t.Fatal(err)
			}
		case FormatLCOV:
			if err := ValidateCoverageLanguageFormat(LanguageJavaScript, format); err != nil {
				t.Fatal(err)
			}
		case FormatCobertura:
			if err := ValidateCoverageLanguageFormat(LanguagePython, format); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := ValidateCoverageLanguageFormat(LanguagePython, FormatGoCoverprofile); err == nil {
		t.Fatal("relabeling should fail")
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
	if err := ValidateScannerMetadata(ScannerMetadata{ProjectKey: config.ProjectKey, ServerURL: "https://sonarcloud.io", DashboardURL: "https://evil.invalid/dashboard", CETaskID: "AY1"}, config, "local-aaaaaaaaaaaa-0123456789abcdef"); err == nil {
		t.Fatal("wrong dashboard host should fail")
	}
	if err := ValidateScannerMetadata(ScannerMetadata{ProjectKey: config.ProjectKey, ServerURL: "https://sonarcloud.io", DashboardURL: "https://sonarcloud.io/dashboard?id=" + config.ProjectKey + "&branch=other", CETaskID: "AY1"}, config, "local-aaaaaaaaaaaa-0123456789abcdef"); err == nil {
		t.Fatal("wrong dashboard branch should fail")
	}

	raw := RawIssue{
		Key: "issue-1", Rule: "go:S1", Type: "CODE_SMELL", Severity: "MAJOR",
		Component: config.ProjectKey + ":internal/a.go", Project: config.ProjectKey, Line: 12,
		Message: "Fix this.", Impacts: []struct {
			SoftwareQuality string `json:"softwareQuality"`
			Severity        string `json:"severity"`
		}{{SoftwareQuality: "MAINTAINABILITY", Severity: "MEDIUM"}, {SoftwareQuality: "", Severity: ""}},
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
		{Key: "k", Rule: "r", Type: "BUG", Severity: "MAJOR", Component: config.ProjectKey + ":a", Project: config.ProjectKey, Message: "m", Line: -1},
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
