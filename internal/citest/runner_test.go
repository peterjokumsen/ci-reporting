package citest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func writeFakeGo(t *testing.T, root, mode string) string {
	t.Helper()
	bin := t.TempDir()
	script := `#!/usr/bin/env python3
import glob, json, os, re, sys
MODE = __MODE__
REPO = __REPO__
args = sys.argv[1:]
profile = next((a.split("=", 1)[1] for a in args if a.startswith("-coverprofile=")), None)
if MODE == "coverage_only_fail":
    sys.exit(1)
packages = [a.lstrip("./") for a in args if a.startswith("./")]
pattern = args[args.index("-run") + 1]
if MODE == "malformed_json":
    open(profile, "w").write("mode: atomic\n")
    print("not-json")
    sys.exit(0)
if MODE == "no_json":
    open(profile, "w").write("mode: atomic\n")
    sys.exit(0)
events = []
exit_code = 0
for pkg in packages:
    full = "github.com/peterjokumsen/ci-reporting/" + pkg
    tests = []
    for path in glob.glob(os.path.join(REPO, pkg, "*_test.go")):
        text = open(path).read()
        for match in re.finditer(r"^func ((?:Test|Fuzz)\w+)\s*\(", text, re.M):
            if re.match(pattern, match.group(1)):
                tests.append(match.group(1))
    tests.sort()
    if MODE == "missing_test" and tests:
        tests = tests[:-1]
    if MODE == "extra_test" and tests:
        tests = tests + ["TestUnexpected"]
    events.append({"Action": "start", "Package": full})
    for index, test in enumerate(tests):
        events.append({"Action": "run", "Package": full, "Test": test})
        if MODE == "fail_test" and index == 0 and exit_code == 0:
            events.append({"Action": "fail", "Package": full, "Test": test})
            exit_code = 1
        else:
            events.append({"Action": "pass", "Package": full, "Test": test})
    if MODE == "duplicate_test" and tests:
        events.append({"Action": "pass", "Package": full, "Test": tests[0]})
    events.append({"Action": "pass", "Package": full})
for event in events:
    print(json.dumps(event))
if MODE != "skip_profile" and MODE != "coverage_only_missing":
    if MODE == "bad_profile":
        open(profile, "w").write("bad\n")
    else:
        open(profile, "w").write("mode: atomic\nexample.com/x/x.go:1.1,2.2 1 1\n")
sys.exit(exit_code)
`
	script = strings.ReplaceAll(script, "__MODE__", fmt.Sprintf("%q", mode))
	script = strings.ReplaceAll(script, "__REPO__", fmt.Sprintf("%q", root))
	path := filepath.Join(bin, "go")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func runShardOptions(t *testing.T, lane, shard, outputDir, goCommand string) RunOptions {
	t.Helper()
	return RunOptions{
		RepoRoot: repoRoot(t), Lane: lane, Shard: shard, OutputDir: outputDir,
		HeadSHA: testHeadSHA, RunID: testRunID, RunAttempt: "3", GoCommand: goCommand,
	}
}

func TestRunShardExecutesExactAssignmentsAndWritesCompleteArtifacts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	goCommand := writeFakeGo(t, root, "pass")
	plan := loadTestPlan(t)
	for _, key := range []ShardKey{
		{Lane: LaneUnit, Shard: "1"},
		{Lane: LaneReleaseLifecycle, Shard: "2"},
	} {
		t.Run(key.Lane+"-"+key.Shard, func(t *testing.T) {
			t.Parallel()
			out := filepath.Join(t.TempDir(), "shard")
			if err := RunShard(runShardOptions(t, key.Lane, key.Shard, out, goCommand)); err != nil {
				t.Fatalf("RunShard(%s/%s): %v", key.Lane, key.Shard, err)
			}
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(out, metadataFile))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.Status != "passed" || !metadata.CompleteCoverage || !sameAssignments(metadata.Assignments, plan.AssignmentsFor(key.Lane, key.Shard)) {
				t.Fatalf("metadata = %+v", metadata)
			}
			jsonData, err := os.ReadFile(filepath.Join(out, testResultsFile))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ValidateShardJSON(jsonData, plan.AssignmentsFor(key.Lane, key.Shard)); err != nil {
				t.Fatalf("shard JSON validation: %v", err)
			}
			coverage, err := os.ReadFile(filepath.Join(out, coverageOutFile))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseCoverageProfile(coverage); err != nil {
				t.Fatalf("shard coverage: %v", err)
			}
			coverageLane, coverageShard := plan.CoverageOnlyLaneShard()
			if key.Lane == coverageLane && key.Shard == coverageShard {
				if !sameStrings(metadata.CoverageOnly, plan.CoverageOnlyPackages()) {
					t.Fatalf("coverage-only ownership = %v", metadata.CoverageOnly)
				}
			} else if len(metadata.CoverageOnly) != 0 {
				t.Fatalf("unexpected coverage-only ownership on %s/%s: %v", key.Lane, key.Shard, metadata.CoverageOnly)
			}
		})
	}
}

func TestRunShardFailureModes(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, testCase := range []struct {
		mode             string
		lane             string
		shard            string
		wantCompleteCov  bool
		wantCoverageFile bool
	}{
		{mode: "fail_test", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: true, wantCoverageFile: true},
		{mode: "malformed_json", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "no_json", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "missing_test", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "extra_test", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "duplicate_test", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "skip_profile", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "bad_profile", lane: LaneCLIIntegration, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "coverage_only_fail", lane: LaneUnit, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "coverage_only_missing", lane: LaneUnit, shard: "1", wantCompleteCov: false, wantCoverageFile: false},
	} {
		t.Run(testCase.mode, func(t *testing.T) {
			t.Parallel()
			goCommand := writeFakeGo(t, root, testCase.mode)
			out := filepath.Join(t.TempDir(), "shard")
			if err := RunShard(runShardOptions(t, testCase.lane, testCase.shard, out, goCommand)); err == nil {
				t.Fatalf("%s: RunShard should fail", testCase.mode)
			}
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(out, metadataFile))
			if err != nil {
				t.Fatalf("metadata not written for diagnostics: %v", err)
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.Status != "failed" || metadata.CompleteCoverage != testCase.wantCompleteCov {
				t.Fatalf("metadata = %+v", metadata)
			}
			_, statErr := os.Stat(filepath.Join(out, coverageOutFile))
			if (statErr == nil) != testCase.wantCoverageFile {
				t.Fatalf("coverage exists = %t, want %t", statErr == nil, testCase.wantCoverageFile)
			}
		})
	}
}

func TestRunShardOptionValidationAndErrors(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	goCommand := writeFakeGo(t, root, "pass")
	valid := runShardOptions(t, LaneUnit, "1", filepath.Join(t.TempDir(), "out"), goCommand)
	if err := RunShard(RunOptions{}); err == nil {
		t.Fatal("empty options should fail")
	}
	for name, mutate := range map[string]func(*RunOptions){
		"head sha":     func(o *RunOptions) { o.HeadSHA = "" },
		"run id":       func(o *RunOptions) { o.RunID = "" },
		"run attempt":  func(o *RunOptions) { o.RunAttempt = "" },
		"unknown lane": func(o *RunOptions) { o.Lane = "missing-lane" },
	} {
		bad := valid
		mutate(&bad)
		if err := RunShard(bad); err == nil {
			t.Errorf("%s: options should fail", name)
		}
	}
	nonEmpty := filepath.Join(t.TempDir(), "nonempty")
	if err := os.MkdirAll(nonEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonEmpty, "stale"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := valid
	bad.OutputDir = nonEmpty
	if err := RunShard(bad); err == nil {
		t.Fatal("non-empty output directory should fail")
	}
	bad = valid
	bad.GoCommand = filepath.Join(t.TempDir(), "missing-go")
	bad.OutputDir = filepath.Join(t.TempDir(), "missing-command")
	if err := RunShard(bad); err == nil {
		t.Fatal("missing go command should fail")
	}
}

func makeShardSelection(t *testing.T, plan *Plan, dir string) Selection {
	t.Helper()
	selection := Selection{
		SchemaVersion: 1, Mode: selectModeShards, RunID: testRunID, RunAttempt: 2, HeadSHA: testHeadSHA, RunHeadSHA: testHeadSHA,
	}
	for index, key := range plan.ShardKeys() {
		attempt := 1
		if index%2 == 0 {
			attempt = 2
		}
		artifact := SelectionArtifact{
			ID: int64(100 + index), Name: ShardArtifactName(key.Lane, key.Shard, attempt),
			Digest: validDigestFor(fmt.Sprintf("%02d", index)), ProducerJob: ShardProducerJob(key.Lane, key.Shard),
			ProducerAttempt: attempt, Lane: key.Lane, Shard: key.Shard,
			JobStartedAt: testTime(10), JobCompletedAt: testTime(50),
		}
		selection.Artifacts = append(selection.Artifacts, artifact)
	}
	return selection
}

func shardJSONStream(t *testing.T, assignments []Assignment) []byte {
	t.Helper()
	var lines []string
	packages := map[string][]string{}
	for _, assignment := range assignments {
		packages[assignment.Package] = append(packages[assignment.Package], assignment.Test)
	}
	names := make([]string, 0, len(packages))
	for pkg := range packages {
		names = append(names, pkg)
	}
	sort.Strings(names)
	for _, pkg := range names {
		full := testModulePath + "/" + pkg
		lines = append(lines, testJSONLine(t, "start", pkg, ""))
		tests := packages[pkg]
		sort.Strings(tests)
		for _, test := range tests {
			lines = append(lines, testJSONLine(t, "run", pkg, test))
			lines = append(lines, testJSONLine(t, "pass", pkg, test))
		}
		lines = append(lines, testJSONLine(t, "pass", pkg, ""))
		_ = full
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func writeShardDirectory(t *testing.T, root string, plan *Plan, selection Selection, key ShardKey, artifact SelectionArtifact) {
	t.Helper()
	dir := filepath.Join(root, artifact.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	coverageLane, coverageShard := plan.CoverageOnlyLaneShard()
	var coverageOnly []string
	if key.Lane == coverageLane && key.Shard == coverageShard {
		coverageOnly = plan.CoverageOnlyPackages()
	}
	metadata := ShardMetadata{
		SchemaVersion: 1, Lane: key.Lane, Shard: key.Shard, HeadSHA: testHeadSHA,
		RunID: testRunID, RunAttempt: strconv.Itoa(artifact.ProducerAttempt),
		Assignments: plan.AssignmentsFor(key.Lane, key.Shard), CoverageOnly: coverageOnly,
		Status: "passed", CompleteCoverage: true,
	}
	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, metadataFile), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, coverageOutFile), []byte("mode: atomic\nexample.com/x/x.go:1.1,2.2 1 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, testResultsFile), shardJSONStream(t, plan.AssignmentsFor(key.Lane, key.Shard)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeShardFixture(t *testing.T, plan *Plan) (string, string) {
	t.Helper()
	root := t.TempDir()
	selection := makeShardSelection(t, plan, root)
	for _, artifact := range selection.Artifacts {
		writeShardDirectory(t, root, plan, selection, ShardKey{artifact.Lane, artifact.Shard}, artifact)
	}
	selectionPath := filepath.Join(t.TempDir(), "selection.json")
	if err := writeSelection(selectionPath, selection); err != nil {
		t.Fatal(err)
	}
	return root, selectionPath
}

func mergeOptionsFixture(root, selectionPath, outDir string) MergeOptions {
	return MergeOptions{
		RepoRoot: repoRootForTest(), InputDir: root, SelectionPath: selectionPath,
		CoveragePath: filepath.Join(outDir, coverageOutFile), JSONPath: filepath.Join(outDir, testResultsFile),
		ExpectedRunID: testRunID, ExpectedHeadSHA: testHeadSHA,
	}
}

func repoRootForTest() string {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	return root
}

func TestMergeShardsValidatesSelectedProvenanceAndWritesCompleteEvidence(t *testing.T) {
	t.Parallel()
	plan := loadTestPlan(t)
	root, selectionPath := writeShardFixture(t, plan)
	options := mergeOptionsFixture(root, selectionPath, filepath.Join(t.TempDir(), "merged"))
	if err := MergeShards(options); err != nil {
		t.Fatalf("valid merge failed: %v", err)
	}
	coverage, err := os.ReadFile(options.CoveragePath)
	if err != nil {
		t.Fatal(err)
	}
	wantCoverage := fmt.Sprintf("mode: atomic\nexample.com/x/x.go:1.1,2.2 1 %d\n", len(plan.ShardKeys()))
	if string(coverage) != wantCoverage {
		t.Fatalf("merged coverage = %q, want %q", coverage, wantCoverage)
	}
	jsonData, err := os.ReadFile(options.JSONPath)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ValidateGoTestJSONStream(jsonData)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Terminal) != plan.AssignmentCount() {
		t.Fatalf("merged terminal tests = %d, want %d", len(result.Terminal), plan.AssignmentCount())
	}
}

func TestMergeShardsRejectsMissingDuplicateStaleAndMalformedEvidence(t *testing.T) {
	t.Parallel()
	plan := loadTestPlan(t)
	for name, mutate := range map[string]func(string, string) error{
		"missing shard directory": func(root, _ string) error {
			entries, _ := os.ReadDir(root)
			return os.RemoveAll(filepath.Join(root, entries[0].Name()))
		},
		"extra directory": func(root, _ string) error {
			return os.MkdirAll(filepath.Join(root, "unexpected"), 0o755)
		},
		"symlink directory": func(root, _ string) error {
			entries, _ := os.ReadDir(root)
			target := filepath.Join(root, entries[0].Name()+"-real")
			if err := os.Rename(filepath.Join(root, entries[0].Name()), target); err != nil {
				return err
			}
			return os.Symlink(target, filepath.Join(root, entries[0].Name()))
		},
		"wrong metadata attempt": func(root, _ string) error {
			dir := firstShardDir(t, root)
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, metadataFile))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.RunAttempt = "9"
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, metadataFile), out, 0o644)
		},
		"wrong metadata head sha": func(root, _ string) error {
			dir := firstShardDir(t, root)
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, metadataFile))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.HeadSHA = strings.Repeat("b", 40)
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, metadataFile), out, 0o644)
		},
		"wrong assignments": func(root, _ string) error {
			dir := firstShardDir(t, root)
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, metadataFile))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.Assignments = metadata.Assignments[:1]
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, metadataFile), out, 0o644)
		},
		"wrong coverage ownership": func(root, _ string) error {
			dir := firstShardDir(t, root)
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, metadataFile))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.CoverageOnly = []string{"unexpected"}
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, metadataFile), out, 0o644)
		},
		"incomplete coverage": func(root, _ string) error {
			dir := firstShardDir(t, root)
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, metadataFile))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.CompleteCoverage = false
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, metadataFile), out, 0o644)
		},
		"malformed metadata": func(root, _ string) error {
			return os.WriteFile(filepath.Join(firstShardDir(t, root), metadataFile), []byte(`{"schemaVersion":1,"extra":true}`), 0o644)
		},
		"missing metadata": func(root, _ string) error {
			return os.Remove(filepath.Join(firstShardDir(t, root), metadataFile))
		},
		"malformed coverage": func(root, _ string) error {
			return os.WriteFile(filepath.Join(firstShardDir(t, root), coverageOutFile), []byte("bad\n"), 0o644)
		},
		"missing coverage": func(root, _ string) error {
			return os.Remove(filepath.Join(firstShardDir(t, root), coverageOutFile))
		},
		"malformed json": func(root, _ string) error {
			return os.WriteFile(filepath.Join(firstShardDir(t, root), testResultsFile), []byte("not-json\n"), 0o644)
		},
		"missing json": func(root, _ string) error {
			return os.Remove(filepath.Join(firstShardDir(t, root), testResultsFile))
		},
		"selection mode": func(_, selectionPath string) error {
			var selection Selection
			data, err := os.ReadFile(selectionPath)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &selection); err != nil {
				return err
			}
			selection.Mode = selectModePackaging
			return writeSelection(selectionPath, selection)
		},
		"selection missing shard": func(_, selectionPath string) error {
			var selection Selection
			data, err := os.ReadFile(selectionPath)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &selection); err != nil {
				return err
			}
			selection.Artifacts = selection.Artifacts[:len(selection.Artifacts)-1]
			return writeSelection(selectionPath, selection)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, selectionPath := writeShardFixture(t, plan)
			if err := mutate(root, selectionPath); err != nil {
				t.Fatal(err)
			}
			options := mergeOptionsFixture(root, selectionPath, filepath.Join(t.TempDir(), "merged"))
			if err := MergeShards(options); err == nil {
				t.Fatalf("%s: MergeShards should fail", name)
			}
			if _, err := os.Stat(options.CoveragePath); err == nil {
				t.Fatal("failed merge must not leave canonical coverage")
			}
		})
	}
	if err := MergeShards(MergeOptions{}); err == nil {
		t.Fatal("empty merge options should fail")
	}
}

func firstShardDir(t *testing.T, root string) string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		t.Fatalf("no shard directories in %s: %v", root, err)
	}
	return filepath.Join(root, entries[0].Name())
}
