package citest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestCoverageMergeRejectsMalformedBlocksAndOverflow(t *testing.T) {
	t.Parallel()
	invalid := map[string][]byte{
		"empty line":          []byte("mode: atomic\nexample.go:1.1,2.2 1 1\n\n"),
		"invalid integer":     []byte("mode: atomic\nexample.go:999999999999999999999.1,2.2 1 1\n"),
		"invalid block range": []byte("mode: atomic\nexample.go:0.0,1.1 1 1\n"),
		"invalid count":       []byte("mode: atomic\nexample.go:1.1,2.2 1 999999999999999999999999\n"),
		"negative start":      []byte("mode: atomic\nexample.go:-1.1,2.2 1 1\n"),
		"invalid path":        []byte("mode: atomic\n:1.1,2.2 1 1\n"),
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
