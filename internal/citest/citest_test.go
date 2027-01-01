package citest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testModulePath = "github.com/peterjokumsen/ci-reporting"

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func activePartition(t *testing.T) *Partition {
	t.Helper()
	partition, err := LoadPartition()
	if err != nil {
		t.Fatal(err)
	}
	return partition
}

func TestPartitionCoversEveryDiscoveredTestExactlyOnce(t *testing.T) {
	t.Parallel()
	partition := activePartition(t)
	if err := partition.ValidateSource(repoRoot(t)); err != nil {
		t.Fatalf("partition validation failed: %v", err)
	}
	seen := map[string]bool{}
	for _, assignment := range partition.Assignments {
		key := assignment.Package + "/" + assignment.Test
		if seen[key] {
			t.Fatalf("duplicate assignment %s", key)
		}
		seen[key] = true
	}
	if len(partition.ShardKeys()) == 0 {
		t.Fatal("partition must define shards")
	}
}

func TestPartitionRejectsMissingDuplicateAndUnknownTests(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(relative, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg/a_test.go", "package pkg\nimport \"testing\"\nfunc TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\n")
	base := func() *Partition {
		return &Partition{
			SchemaVersion: 1,
			Lanes: map[string]LaneConfig{
				"go-unit":              {Shards: []string{"1"}},
				"go-release-lifecycle": {Shards: []string{"1"}},
				"go-cli-integration":   {Shards: []string{"1"}},
				"go-release-packaging": {Shards: []string{"1"}},
			},
			Assignments: []TestAssignment{
				{Package: "pkg", Test: "TestA", Lane: "go-unit", Shard: "1"},
				{Package: "pkg", Test: "TestB", Lane: "go-release-lifecycle", Shard: "1"},
				{Package: "pkg", Test: "TestC", Lane: "go-cli-integration", Shard: "1"},
				{Package: "pkg", Test: "TestD", Lane: "go-release-packaging", Shard: "1"},
			},
		}
	}
	if err := base().ValidateSource(root); err == nil || !strings.Contains(err.Error(), "undiscovered") {
		t.Fatalf("undiscovered assignment error = %v", err)
	}
	missing := base()
	missing.Assignments = missing.Assignments[:1]
	if err := missing.ValidateSource(root); err == nil || !strings.Contains(err.Error(), "missing from partition") {
		t.Fatalf("missing assignment error = %v", err)
	}
	duplicate := base()
	duplicate.Assignments = append(duplicate.Assignments, TestAssignment{Package: "pkg", Test: "TestA", Lane: "go-cli-integration", Shard: "1"})
	if err := duplicate.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate assignment error = %v", err)
	}
}

func TestPartitionRequiresCoverageOnlyPackageOwnership(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(relative, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("cmd/tool/main.go", "package main\nfunc main() {}\n")
	write("pkg/a_test.go", "package pkg\nimport \"testing\"\nfunc TestA(t *testing.T) {}\n")
	partition := &Partition{
		SchemaVersion: 1,
		Lanes: map[string]LaneConfig{
			"go-unit":              {Shards: []string{"1"}},
			"go-release-lifecycle": {Shards: []string{"1"}},
			"go-cli-integration":   {Shards: []string{"1"}},
			"go-release-packaging": {Shards: []string{"1"}},
		},
		Assignments: []TestAssignment{
			{Package: "pkg", Test: "TestA", Lane: "go-unit", Shard: "1"},
		},
	}
	if err := partition.ValidateSource(root); err == nil || !strings.Contains(err.Error(), "coverageOnlyPackages") {
		t.Fatalf("missing coverage-only ownership error = %v", err)
	}
	partition.CoverageOnlyPackages = []string{"cmd/tool"}
	if err := partition.ValidateSource(root); err != nil {
		t.Fatalf("valid coverage-only ownership rejected: %v", err)
	}
	partition.CoverageOnlyPackages = []string{"cmd/tool", "cmd/tool"}
	if err := partition.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate coverage-only") {
		t.Fatalf("duplicate coverage-only package error = %v", err)
	}
}

func TestCoverageMergeSumsCountsAndRejectsIncompatibleInputs(t *testing.T) {
	t.Parallel()
	first := []byte("mode: atomic\nexample.com/a/a.go:1.1,2.2 1 2\nexample.com/a/b.go:3.1,4.2 2 0\n")
	second := []byte("mode: atomic\nexample.com/a/b.go:3.1,4.2 2 4\nexample.com/a/a.go:1.1,2.2 1 3\n")
	merged, err := MergeCoverageProfiles([][]byte{first, second})
	if err != nil {
		t.Fatal(err)
	}
	want := "mode: atomic\nexample.com/a/a.go:1.1,2.2 1 5\nexample.com/a/b.go:3.1,4.2 2 4\n"
	if string(merged) != want {
		t.Fatalf("merged coverage = %q, want %q", merged, want)
	}
	headerOnly := []byte("mode: atomic\n")
	if merged, err := MergeCoverageProfiles([][]byte{headerOnly, headerOnly}); err != nil || string(merged) != "mode: atomic\n" {
		t.Fatalf("header-only merge = %q err=%v", merged, err)
	}
	for name, profiles := range map[string][][]byte{
		"missing mode":    {[]byte("example.com/a/a.go:1.1,2.2 1 1\n")},
		"non-atomic mode": {[]byte("mode: set\nexample.com/a/a.go:1.1,2.2 1 1\n")},
		"malformed line":  {[]byte("mode: atomic\nnot a coverage line\n")},
		"empty profile":   {[]byte{}},
		"statement drift": {[]byte("mode: atomic\nexample.com/a/a.go:1.1,2.2 1 1\n"), []byte("mode: atomic\nexample.com/a/a.go:1.1,2.2 2 1\n")},
		"duplicate block": {[]byte("mode: atomic\nexample.com/a/a.go:1.1,2.2 1 1\nexample.com/a/a.go:1.1,2.2 1 1\n")},
	} {
		if _, err := MergeCoverageProfiles(profiles); err == nil {
			t.Errorf("%s: expected merge failure", name)
		}
	}
	if _, err := MergeCoverageProfiles(nil); err == nil {
		t.Fatal("empty profile list should fail")
	}
}

func testJSONLine(t *testing.T, action, pkg, test string) string {
	t.Helper()
	event := map[string]any{"Time": "2027-01-01T00:00:00Z", "Action": action, "Package": testModulePath + "/" + pkg}
	if test != "" {
		event["Test"] = test
	}
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGoTestJSONMergePreservesFailuresAndSubtestsAndRejectsMalformed(t *testing.T) {
	t.Parallel()
	assignments := []TestAssignment{
		{Package: "pkg/a", Test: "TestA", Lane: "go-unit", Shard: "1"},
		{Package: "pkg/a", Test: "TestB", Lane: "go-unit", Shard: "1"},
	}
	stream := strings.Join([]string{
		testJSONLine(t, "start", "pkg/a", ""),
		testJSONLine(t, "run", "pkg/a", "TestA"),
		testJSONLine(t, "run", "pkg/a", "TestA/sub"),
		testJSONLine(t, "pass", "pkg/a", "TestA/sub"),
		testJSONLine(t, "pass", "pkg/a", "TestA"),
		testJSONLine(t, "run", "pkg/a", "TestB"),
		testJSONLine(t, "fail", "pkg/a", "TestB"),
		testJSONLine(t, "fail", "pkg/a", ""),
	}, "\n") + "\n"
	if _, err := ValidateShardJSON([]byte(stream), assignments); err != nil {
		t.Fatalf("valid stream rejected: %v", err)
	}
	merged, err := MergeGoTestJSONStreams([][]byte{[]byte(stream)})
	if err != nil {
		t.Fatal(err)
	}
	for _, preserved := range []string{"TestA/sub", `"Action":"fail"`, `"Test":"TestB"`} {
		if !strings.Contains(string(merged), preserved) {
			t.Fatalf("merged stream lost %q:\n%s", preserved, merged)
		}
	}
	for name, data := range map[string]string{
		"missing test":    testJSONLine(t, "pass", "pkg/a", "TestA") + "\n",
		"unassigned test": testJSONLine(t, "pass", "pkg/a", "TestA") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestB") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestC") + "\n",
		"duplicate test":  testJSONLine(t, "pass", "pkg/a", "TestA") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestA") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestB") + "\n",
		"malformed json":  "not-json\n",
		"empty stream":    "",
	} {
		if _, err := ValidateShardJSON([]byte(data), assignments); err == nil {
			t.Errorf("%s: expected JSON validation failure", name)
		}
	}
	if _, err := MergeGoTestJSONStreams([][]byte{[]byte("not-json\n")}); err == nil {
		t.Fatal("malformed JSON merge should fail")
	}
}

func shardFixture(t *testing.T, partition *Partition, lane, shard string) ([]byte, ShardMetadata) {
	t.Helper()
	assignments := partition.AssignmentsFor(lane, shard)
	var lines []string
	byPackage := map[string][]string{}
	for _, assignment := range assignments {
		byPackage[assignment.Package] = append(byPackage[assignment.Package], assignment.Test)
	}
	for pkg, tests := range byPackage {
		lines = append(lines, testJSONLine(t, "start", pkg, ""))
		for _, test := range tests {
			lines = append(lines, testJSONLine(t, "run", pkg, test))
			lines = append(lines, testJSONLine(t, "pass", pkg, test))
		}
		lines = append(lines, testJSONLine(t, "pass", pkg, ""))
	}
	metadata := ShardMetadata{
		SchemaVersion: 1, Lane: lane, Shard: shard,
		HeadSHA: strings.Repeat("a", 40), RunID: "42", RunAttempt: "1",
		Assignments: assignments, Status: "passed", CompleteCoverage: true,
	}
	if coverageLane, coverageShard := partition.CoverageOnlyLaneShard(); lane == coverageLane && shard == coverageShard {
		metadata.CoverageOnly = append([]string(nil), partition.CoverageOnlyPackages...)
	}
	return []byte(strings.Join(lines, "\n") + "\n"), metadata
}

func writeShardArtifact(t *testing.T, dir string, metadata ShardMetadata, jsonData []byte, coverage string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	metadataBytes, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), append(metadataBytes, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go-test.json"), jsonData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "coverage.out"), []byte(coverage), 0o644); err != nil {
		t.Fatal(err)
	}
}

func validShardInputs(t *testing.T, partition *Partition) string {
	t.Helper()
	root := t.TempDir()
	for _, key := range partition.ShardKeys() {
		jsonData, metadata := shardFixture(t, partition, key.Lane, key.Shard)
		writeShardArtifact(t, filepath.Join(root, key.Lane+"-"+key.Shard), metadata, jsonData,
			"mode: atomic\nexample.com/x/x.go:1.1,2.2 1 1\n")
	}
	return root
}

func mergeOptions(inputDir string) MergeOptions {
	return MergeOptions{
		InputDir:     inputDir,
		CoveragePath: filepath.Join(inputDir, "out", "coverage.out"),
		JSONPath:     filepath.Join(inputDir, "out", "go-test.json"),
		HeadSHA:      strings.Repeat("a", 40), RunID: "42", RunAttempt: "1",
	}
}

func TestMergeShardsValidatesProvenanceCompletenessAndWritesCompleteEvidence(t *testing.T) {
	t.Parallel()
	partition := activePartition(t)
	inputDir := validShardInputs(t, partition)
	options := mergeOptions(inputDir)
	if err := MergeShards(options); err != nil {
		t.Fatalf("valid shard merge failed: %v", err)
	}
	coverage, err := os.ReadFile(options.CoveragePath)
	if err != nil {
		t.Fatal(err)
	}
	count := len(partition.ShardKeys())
	wantCoverage := fmt.Sprintf("mode: atomic\nexample.com/x/x.go:1.1,2.2 1 %d\n", count)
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
	if len(result.Terminal) != len(partition.Assignments) {
		t.Fatalf("merged terminal tests = %d, want %d", len(result.Terminal), len(partition.Assignments))
	}

	for name, mutate := range map[string]func(string) error{
		"missing shard": func(dir string) error {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if entry.IsDir() {
					return os.RemoveAll(filepath.Join(dir, entry.Name()))
				}
			}
			return nil
		},
		"wrong attempt": func(dir string) error {
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, "go-unit-1", "metadata.json"))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.RunAttempt = "2"
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, "go-unit-1", "metadata.json"), out, 0o644)
		},
		"duplicate shard": func(dir string) error {
			return os.MkdirAll(filepath.Join(dir, "duplicate"), 0o755)
		},
		"incomplete coverage": func(dir string) error {
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, "go-unit-1", "metadata.json"))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.CompleteCoverage = false
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, "go-unit-1", "metadata.json"), out, 0o644)
		},
		"malformed coverage": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "go-unit-1", "coverage.out"), []byte("bad\n"), 0o644)
		},
		"malformed json": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "go-unit-1", "go-test.json"), []byte("not-json\n"), 0o644)
		},
		"missing coverage-only ownership": func(dir string) error {
			var metadata ShardMetadata
			data, err := os.ReadFile(filepath.Join(dir, "go-unit-1", "metadata.json"))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				return err
			}
			metadata.CoverageOnly = nil
			out, _ := json.Marshal(metadata)
			return os.WriteFile(filepath.Join(dir, "go-unit-1", "metadata.json"), out, 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := copyTree(inputDir, dir); err != nil {
				t.Fatal(err)
			}
			if err := mutate(dir); err != nil {
				t.Fatal(err)
			}
			opts := mergeOptions(dir)
			if err := MergeShards(opts); err == nil {
				t.Fatalf("%s: expected merge failure", name)
			}
			if _, err := os.Stat(opts.CoveragePath); err == nil {
				t.Fatal("failed merge must not leave canonical coverage")
			}
		})
	}
}

func copyTree(source, destination string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if relative == "out" || strings.HasPrefix(relative, "out"+string(os.PathSeparator)) {
			return nil
		}
		target := filepath.Join(destination, relative)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
}

func writePackagingFixture(t *testing.T, root, tag string) {
	t.Helper()
	for _, platform := range SonarLocalPlatforms {
		dir := filepath.Join(root, "artifact-"+platform)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		archiveName := "sonar-local-" + tag + "-" + platform + ".tar.gz"
		archive := []byte("archive-" + platform)
		digest := sha256.Sum256(archive)
		if err := os.WriteFile(filepath.Join(dir, archiveName), archive, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, archiveName+".sha256"), []byte(hex.EncodeToString(digest[:])+"  "+archiveName+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		includesCLI := platform == "linux-amd64"
		if includesCLI {
			if err := os.WriteFile(filepath.Join(dir, "ci-report"), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		metadata := PackagingMetadata{
			SchemaVersion: 1, HeadSHA: strings.Repeat("a", 40), RunID: "42", RunAttempt: "1",
			Tag: tag, Platform: platform, IncludesCiReport: includesCLI,
		}
		data, err := json.MarshalIndent(metadata, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "metadata.json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreparePackagingInputsValidatesFivePlatformsAndProvenance(t *testing.T) {
	t.Parallel()
	tag := "v0.0.0-rehearsal"
	prepare := func(input, output string) error {
		return PreparePackagingInputs(PreparePackagingOptions{
			InputDir: input, OutputDir: output, Tag: tag,
			HeadSHA: strings.Repeat("a", 40), RunID: "42", RunAttempt: "1",
		})
	}
	input := t.TempDir()
	writePackagingFixture(t, input, tag)
	output := filepath.Join(t.TempDir(), "prebuilt")
	if err := prepare(input, output); err != nil {
		t.Fatalf("valid packaging inputs failed: %v", err)
	}
	manifestData, err := os.ReadFile(filepath.Join(output, "packaging-inputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest PackagingInputs
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Platforms) != len(SonarLocalPlatforms) || !manifest.IncludesCiReport {
		t.Fatalf("packaging manifest = %+v", manifest)
	}
	for _, name := range []string{
		"sonar-local-" + tag + "-linux-amd64.tar.gz",
		"sonar-local-" + tag + "-windows-amd64.tar.gz.sha256",
		"ci-report",
	} {
		if _, err := os.Stat(filepath.Join(output, name)); err != nil {
			t.Errorf("missing staged prebuilt file %s: %v", name, err)
		}
	}
	if info, err := os.Stat(filepath.Join(output, "ci-report")); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("staged ci-report must be executable: mode=%v err=%v", info.Mode(), err)
	}

	for name, mutate := range map[string]func(string) error{
		"wrong sha": func(dir string) error {
			return rewritePackagingMetadata(dir, "linux-amd64", func(m *PackagingMetadata) { m.HeadSHA = strings.Repeat("b", 40) })
		},
		"wrong run": func(dir string) error {
			return rewritePackagingMetadata(dir, "linux-amd64", func(m *PackagingMetadata) { m.RunID = "43" })
		},
		"wrong attempt": func(dir string) error {
			return rewritePackagingMetadata(dir, "linux-amd64", func(m *PackagingMetadata) { m.RunAttempt = "2" })
		},
		"wrong tag": func(dir string) error {
			return rewritePackagingMetadata(dir, "linux-amd64", func(m *PackagingMetadata) { m.Tag = "v1.2.3" })
		},
		"missing platform": func(dir string) error { return os.RemoveAll(filepath.Join(dir, "artifact-darwin-arm64")) },
		"duplicate platform": func(dir string) error {
			return copyDir(filepath.Join(dir, "artifact-linux-amd64"), filepath.Join(dir, "artifact-duplicate"))
		},
		"checksum mismatch": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "artifact-linux-arm64", "sonar-local-"+tag+"-linux-arm64.tar.gz.sha256"), []byte(strings.Repeat("0", 64)+"  sonar-local-"+tag+"-linux-arm64.tar.gz\n"), 0o644)
		},
		"missing ci-report": func(dir string) error { return os.Remove(filepath.Join(dir, "artifact-linux-amd64", "ci-report")) },
		"empty ci-report": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "artifact-linux-amd64", "ci-report"), nil, 0o644)
		},
		"unexpected platform": func(dir string) error {
			return rewritePackagingMetadata(dir, "linux-amd64", func(m *PackagingMetadata) { m.Platform = "plan9-amd64" })
		},
		"unexpected file": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "artifact-linux-amd64", "extra.txt"), []byte("x"), 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := copyDir(input, dir); err != nil {
				t.Fatal(err)
			}
			if err := mutate(dir); err != nil {
				t.Fatal(err)
			}
			if err := prepare(dir, filepath.Join(t.TempDir(), "out")); err == nil {
				t.Fatalf("%s: expected validation failure", name)
			}
		})
	}
	nonEmpty := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(nonEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonEmpty, "stale"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepare(input, nonEmpty); err == nil {
		t.Fatal("non-empty packaging output directory should fail")
	}
}

func rewritePackagingMetadata(root, platform string, mutate func(*PackagingMetadata)) error {
	path := filepath.Join(root, "artifact-"+platform, "metadata.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var metadata PackagingMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return err
	}
	mutate(&metadata)
	out, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o644)
}

func copyDir(source, destination string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
}

func validSyntheticPartition() *Partition {
	return &Partition{
		SchemaVersion: 1,
		Lanes: map[string]LaneConfig{
			"go-unit":              {Shards: []string{"1"}},
			"go-release-lifecycle": {Shards: []string{"1"}},
			"go-cli-integration":   {Shards: []string{"1"}},
			"go-release-packaging": {Shards: []string{"1"}},
		},
		Assignments: []TestAssignment{
			{Package: "pkg", Test: "TestA", Lane: "go-unit", Shard: "1"},
			{Package: "pkg", Test: "TestB", Lane: "go-release-lifecycle", Shard: "1"},
			{Package: "pkg", Test: "TestC", Lane: "go-cli-integration", Shard: "1"},
			{Package: "pkg", Test: "TestD", Lane: "go-release-packaging", Shard: "1"},
		},
	}
}

func TestPartitionValidationRejectsMalformedManifests(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(*Partition){
		"nil":             func(p *Partition) { *p = Partition{} },
		"schema":          func(p *Partition) { p.SchemaVersion = 2 },
		"missing lane":    func(p *Partition) { delete(p.Lanes, "go-unit") },
		"extra lane":      func(p *Partition) { p.Lanes["extra"] = LaneConfig{Shards: []string{"1"}} },
		"no shards":       func(p *Partition) { p.Lanes["go-unit"] = LaneConfig{} },
		"invalid shard":   func(p *Partition) { p.Lanes["go-unit"] = LaneConfig{Shards: []string{"Bad"}} },
		"duplicate shard": func(p *Partition) { p.Lanes["go-unit"] = LaneConfig{Shards: []string{"1", "1"}} },
		"bad package":     func(p *Partition) { p.Assignments[0].Package = "../escape" },
		"bad test":        func(p *Partition) { p.Assignments[0].Test = "helper" },
		"bad lane":        func(p *Partition) { p.Assignments[0].Lane = "Bad" },
		"unknown lane":    func(p *Partition) { p.Assignments[0].Lane = "missing" },
		"unknown shard":   func(p *Partition) { p.Assignments[0].Shard = "2" },
		"duplicate test":  func(p *Partition) { p.Assignments[1] = p.Assignments[0] },
		"empty shard":     func(p *Partition) { p.Lanes["go-unit"] = LaneConfig{Shards: []string{"1", "2"}} },
		"duplicate coverage only package": func(p *Partition) {
			p.CoverageOnlyPackages = []string{"cmd/tool", "cmd/tool"}
		},
		"invalid coverage only package": func(p *Partition) {
			p.CoverageOnlyPackages = []string{"../escape"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			partition := validSyntheticPartition()
			mutate(partition)
			if err := partition.Validate(); err == nil {
				t.Fatalf("%s: Validate should fail", name)
			}
		})
	}
	if err := validSyntheticPartition().Validate(); err != nil {
		t.Fatalf("baseline synthetic partition invalid: %v", err)
	}
}

func TestCoverageMergeRejectsMalformedBlocksAndOverflow(t *testing.T) {
	t.Parallel()
	invalid := map[string][]byte{
		"empty line":          []byte("mode: atomic\nexample.go:1.1,2.2 1 1\n\n"),
		"invalid integer":     []byte("mode: atomic\nexample.go:999999999999999999999.1,2.2 1 1\n"),
		"invalid block range": []byte("mode: atomic\nexample.go:0.0,1.1 1 1\n"),
		"invalid count":       []byte("mode: atomic\nexample.go:1.1,2.2 1 999999999999999999999999\n"),
	}
	for name, data := range invalid {
		if _, err := ParseCoverageProfile(data); err == nil {
			t.Errorf("%s: ParseCoverageProfile should fail", name)
		}
	}
	overflow := []byte("mode: atomic\nexample.go:1.1,2.2 1 9223372036854775807\n")
	if _, err := MergeCoverageProfiles([][]byte{overflow, overflow}); err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("overflow error = %v", err)
	}
	if _, err := MergeCoverageFiles([]string{filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("missing coverage file should fail")
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteCoverageProfile(filepath.Join(blocked, "child.out"), []byte("mode: atomic\n")); err == nil {
		t.Fatal("coverage write into file parent should fail")
	}
}

func TestGoTestJSONValidationRejectsMissingPackageAndNoTerminalResults(t *testing.T) {
	t.Parallel()
	for name, data := range map[string]string{
		"terminal without package": `{"Action":"pass","Test":"TestA"}` + "\n",
		"no terminal results":      `{"Action":"run","Package":"p","Test":"TestA"}` + "\n",
		"malformed json":           `{bad` + "\n",
	} {
		if _, err := ValidateGoTestJSONStream([]byte(data)); err == nil {
			t.Errorf("%s: ValidateGoTestJSONStream should fail", name)
		}
	}
}
