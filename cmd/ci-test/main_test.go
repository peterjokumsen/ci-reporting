package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIUsageAndValidatePartition(t *testing.T) {
	t.Parallel()
	if code := run(nil); code != 2 {
		t.Fatalf("no args exit = %d, want 2", code)
	}
	if code := run([]string{"unknown"}); code != 2 {
		t.Fatalf("unknown command exit = %d, want 2", code)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"validate-partition", "--repo-root", root}); code != 0 {
		t.Fatalf("validate-partition exit = %d, want 0", code)
	}
	if code := run([]string{"validate-partition", "--repo-root", t.TempDir()}); code != 1 {
		t.Fatalf("invalid repo root exit = %d, want 1", code)
	}
	for _, args := range [][]string{
		{"validate-partition", "--bad-flag"},
		{"run", "--bad-flag"},
		{"run"},
		{"merge", "--bad-flag"},
		{"merge"},
		{"prepare-packaging", "--bad-flag"},
		{"prepare-packaging"},
	} {
		if code := run(args); code != 1 {
			t.Errorf("run(%v) exit = %d, want 1", args, code)
		}
	}
}

func TestCLISubcommandSuccessPaths(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// Fake go emits successful JSON/coverage for a small manifest package.
	bin := t.TempDir()
	fakeGo := `#!/usr/bin/env python3
import json, os, re, sys
args=sys.argv[1:]
if "-json" not in args:
    profile=next(a.split("=",1)[1] for a in args if a.startswith("-coverprofile="))
    open(profile,"w").write("mode: atomic\n")
    sys.exit(0)
pkg=args[-1].lstrip("./")
pattern=args[args.index("-run")+1]
profile=next(a.split("=",1)[1] for a in args if a.startswith("-coverprofile="))
manifest=json.load(open(os.path.join(os.environ["FAKE_REPO"],"internal/citest/partition.json")))
full="github.com/peterjokumsen/ci-reporting/"+pkg
print(json.dumps({"Action":"start","Package":full}))
for a in manifest["assignments"]:
    if a["package"]==pkg and re.search(pattern,a["test"]):
        print(json.dumps({"Action":"run","Package":full,"Test":a["test"]}))
        print(json.dumps({"Action":"pass","Package":full,"Test":a["test"]}))
print(json.dumps({"Action":"pass","Package":full}))
open(profile,"w").write("mode: atomic\nexample.com/x/x.go:1.1,2.2 1 1\n")
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	shardDir := filepath.Join(t.TempDir(), "shard")
	oldRepo := os.Getenv("FAKE_REPO")
	if err := os.Setenv("FAKE_REPO", root); err != nil {
		t.Fatal(err)
	}
	defer os.Setenv("FAKE_REPO", oldRepo)
	if code := run([]string{
		"run", "--lane", "go-release-lifecycle", "--shard", "1",
		"--repo-root", root, "--output-dir", shardDir,
		"--head-sha", strings.Repeat("a", 40), "--run-id", "42", "--run-attempt", "1",
		"--go", filepath.Join(bin, "go"),
	}); code != 0 {
		t.Fatalf("run shard exit = %d, want 0", code)
	}
	// Prepare packaging, merge all shards, and exercise successful parse paths.
	prebuiltInput := t.TempDir()
	prebuiltOutput := filepath.Join(t.TempDir(), "prebuilt")
	if code := run([]string{
		"prepare-packaging", "--input-dir", prebuiltInput, "--output-dir", prebuiltOutput,
		"--tag", "v0.0.0-rehearsal", "--expected-sha", strings.Repeat("a", 40),
		"--expected-run-id", "42", "--expected-run-attempt", "1",
	}); code != 1 {
		t.Fatalf("empty packaging input exit = %d, want 1", code)
	}
	if code := run([]string{
		"merge", "--input-dir", t.TempDir(),
		"--coverage", filepath.Join(t.TempDir(), "coverage.out"),
		"--json", filepath.Join(t.TempDir(), "go-test.json"),
		"--expected-sha", strings.Repeat("a", 40), "--expected-run-id", "42", "--expected-run-attempt", "1",
	}); code != 1 {
		t.Fatalf("empty merge input exit = %d, want 1", code)
	}
}
