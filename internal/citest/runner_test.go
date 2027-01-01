package citest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeGo(t *testing.T, root, mode string) string {
	t.Helper()
	bin := t.TempDir()
	script := `#!/usr/bin/env python3
import json, os, re, sys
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
manifest = json.load(open(os.path.join(REPO, "internal/citest/partition.json")))
events = []
exit_code = 0
for pkg in packages:
    full = "github.com/peterjokumsen/ci-reporting/" + pkg
    tests = sorted(a["test"] for a in manifest["assignments"] if a["package"] == pkg and re.match(pattern, a["test"]))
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
		HeadSHA: strings.Repeat("a", 40), RunID: "42", RunAttempt: "1",
		GoCommand: goCommand,
	}
}

func TestRunShardExecutesExactAssignmentsAndWritesCompleteArtifacts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	goCommand := writeFakeGo(t, root, "pass")
	partition := activePartition(t)
	for _, key := range []ShardKey{
		{Lane: "go-unit", Shard: "1"},
		{Lane: "go-release-lifecycle", Shard: "2"},
	} {
		t.Run(key.Lane+"-"+key.Shard, func(t *testing.T) {
			t.Parallel()
			out := filepath.Join(t.TempDir(), "shard")
			if err := RunShard(runShardOptions(t, key.Lane, key.Shard, out, goCommand)); err != nil {
				t.Fatalf("RunShard(%s/%s): %v", key.Lane, key.Shard, err)
			}
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(out, "metadata.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.Status != "passed" || !metadata.CompleteCoverage {
				t.Fatalf("metadata = %+v", metadata)
			}
			if !sameAssignments(metadata.Assignments, partition.AssignmentsFor(key.Lane, key.Shard)) {
				t.Fatal("metadata assignments changed")
			}
			jsonData, err := os.ReadFile(filepath.Join(out, "go-test.json"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ValidateShardJSON(jsonData, partition.AssignmentsFor(key.Lane, key.Shard)); err != nil {
				t.Fatalf("shard JSON validation: %v", err)
			}
			coverage, err := os.ReadFile(filepath.Join(out, "coverage.out"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseCoverageProfile(coverage); err != nil {
				t.Fatalf("shard coverage: %v", err)
			}
			coverageLane, coverageShard := partition.CoverageOnlyLaneShard()
			if key.Lane == coverageLane && key.Shard == coverageShard {
				if !sameStrings(metadata.CoverageOnly, partition.CoverageOnlyPackages) {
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
		{mode: "fail_test", lane: "go-cli-integration", shard: "1", wantCompleteCov: true, wantCoverageFile: true},
		{mode: "malformed_json", lane: "go-cli-integration", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "no_json", lane: "go-cli-integration", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "missing_test", lane: "go-cli-integration", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "extra_test", lane: "go-cli-integration", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "duplicate_test", lane: "go-cli-integration", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "skip_profile", lane: "go-cli-integration", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "bad_profile", lane: "go-cli-integration", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "coverage_only_fail", lane: "go-unit", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
		{mode: "coverage_only_missing", lane: "go-unit", shard: "1", wantCompleteCov: false, wantCoverageFile: false},
	} {
		t.Run(testCase.mode, func(t *testing.T) {
			t.Parallel()
			goCommand := writeFakeGo(t, root, testCase.mode)
			out := filepath.Join(t.TempDir(), "shard")
			err := RunShard(runShardOptions(t, testCase.lane, testCase.shard, out, goCommand))
			if err == nil {
				t.Fatalf("%s: RunShard should fail", testCase.mode)
			}
			metadataData, readErr := os.ReadFile(filepath.Join(out, "metadata.json"))
			if readErr != nil {
				t.Fatalf("metadata not written for diagnostics: %v", readErr)
			}
			var metadata ShardMetadata
			if err := json.Unmarshal(metadataData, &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.Status != "failed" {
				t.Fatalf("metadata status = %q, want failed", metadata.Status)
			}
			if metadata.CompleteCoverage != testCase.wantCompleteCov {
				t.Fatalf("completeCoverage = %t, want %t", metadata.CompleteCoverage, testCase.wantCompleteCov)
			}
			_, statErr := os.Stat(filepath.Join(out, "coverage.out"))
			if (statErr == nil) != testCase.wantCoverageFile {
				t.Fatalf("coverage.out exists = %t, want %t (err=%v)", statErr == nil, testCase.wantCoverageFile, statErr)
			}
		})
	}
}

func TestRunShardOptionValidationAndErrors(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	goCommand := writeFakeGo(t, root, "pass")
	valid := runShardOptions(t, "go-unit", "1", filepath.Join(t.TempDir(), "out"), goCommand)

	if err := RunShard(RunOptions{}); err == nil {
		t.Fatal("empty options should fail")
	}
	bad := valid
	bad.HeadSHA = ""
	if err := RunShard(bad); err == nil {
		t.Fatal("missing head sha should fail")
	}
	bad = valid
	bad.RunID = ""
	if err := RunShard(bad); err == nil {
		t.Fatal("missing run id should fail")
	}
	bad = valid
	bad.RunAttempt = ""
	if err := RunShard(bad); err == nil {
		t.Fatal("missing run attempt should fail")
	}
	bad = valid
	bad.Lane = "missing-lane"
	if err := RunShard(bad); err == nil {
		t.Fatal("unknown lane should fail")
	}
	nonEmpty := filepath.Join(t.TempDir(), "nonempty")
	if err := os.MkdirAll(nonEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonEmpty, "stale"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad = valid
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

func TestMergeShardsRejectsMalformedMetadataAndMissingFiles(t *testing.T) {
	t.Parallel()
	partition := activePartition(t)
	for name, mutate := range map[string]func(string) error{
		"non-directory input": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "stray-file"), []byte("x"), 0o644)
		},
		"missing metadata": func(dir string) error {
			return os.Remove(filepath.Join(dir, "go-unit-1", "metadata.json"))
		},
		"malformed metadata": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "go-unit-1", "metadata.json"), []byte("not-json"), 0o644)
		},
		"unknown metadata field": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "go-unit-1", "metadata.json"), []byte(`{"schemaVersion":1,"extra":true}`), 0o644)
		},
		"missing coverage file": func(dir string) error {
			return os.Remove(filepath.Join(dir, "go-unit-1", "coverage.out"))
		},
		"missing json file": func(dir string) error {
			return os.Remove(filepath.Join(dir, "go-unit-1", "go-test.json"))
		},
		"wrong assignments": func(dir string) error {
			var metadata ShardMetadata
			path := filepath.Join(dir, "go-unit-1", "metadata.json")
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.Assignments = metadata.Assignments[:1]
			out, _ := json.Marshal(metadata)
			return os.WriteFile(path, out, 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			input := validShardInputs(t, partition)
			if err := mutate(input); err != nil {
				t.Fatal(err)
			}
			if err := MergeShards(mergeOptions(input)); err == nil {
				t.Fatalf("%s: MergeShards should fail", name)
			}
		})
	}
	if err := MergeShards(MergeOptions{}); err == nil {
		t.Fatal("empty merge options should fail")
	}
	if err := MergeShards(MergeOptions{InputDir: t.TempDir(), CoveragePath: "c", JSONPath: "j"}); err == nil {
		t.Fatal("missing provenance should fail")
	}
}
