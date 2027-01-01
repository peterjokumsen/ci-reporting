package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func extractWorkflowStepScript(t *testing.T, workflow, stepName string) string {
	t.Helper()
	lines := strings.Split(workflow, "\n")
	start := -1
	for index, line := range lines {
		if strings.TrimSpace(line) == "- name: "+stepName {
			start = index
			break
		}
	}
	if start < 0 {
		t.Fatalf("workflow step %q not found", stepName)
	}
	runIndex := -1
	runIndent := 0
	for index := start + 1; index < len(lines); index++ {
		trimmed := strings.TrimSpace(lines[index])
		if strings.HasPrefix(trimmed, "- name:") || strings.HasPrefix(trimmed, "- uses:") {
			break
		}
		if trimmed == "run: |" {
			runIndex = index
			runIndent = len(lines[index]) - len(strings.TrimLeft(lines[index], " "))
			break
		}
	}
	if runIndex < 0 {
		t.Fatalf("workflow step %q has no run block", stepName)
	}
	var script []string
	minIndent := -1
	for index := runIndex + 1; index < len(lines); index++ {
		line := lines[index]
		if strings.TrimSpace(line) == "" {
			if len(script) > 0 {
				script = append(script, "")
			}
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent <= runIndent {
			break
		}
		if minIndent < 0 || indent < minIndent {
			minIndent = indent
		}
		script = append(script, line)
	}
	if minIndent < 0 {
		t.Fatalf("workflow step %q has an empty run block", stepName)
	}
	for index, line := range script {
		if len(line) >= minIndent {
			script[index] = line[minIndent:]
		}
	}
	return strings.Join(script, "\n") + "\n"
}

func writeMockGH(t *testing.T, dir string) {
	t.Helper()
	script := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$MOCK_GH_DIR/calls.log"
args="$*"
if [[ "${MOCK_GH_FAIL:-}" == "list" && "$args" == *"/releases?per_page=100&page=1"* ]]; then
  echo "gh: HTTP 403: Resource not accessible by integration" >&2
  exit 1
fi
if [[ "${MOCK_GH_FAIL:-}" == "tag" && "$args" == *"/git/ref/tags/"* ]]; then
  echo "gh: HTTP 404: Not Found" >&2
  exit 1
fi
case "$args" in
  *"/releases?per_page=100&page=1"*) cat "$MOCK_GH_DIR/releases-page1.json"; exit 0 ;;
  *"/releases?per_page=100&page=2"*) cat "$MOCK_GH_DIR/releases-page2.json"; exit 0 ;;
  *"/git/ref/tags/v1.0.0"*) cat "$MOCK_GH_DIR/ref-v1.0.0.json"; exit 0 ;;
  *"/git/ref/tags/v1.1.0"*) cat "$MOCK_GH_DIR/ref-v1.1.0.json"; exit 0 ;;
  *"/git/tags/"*) cat "$MOCK_GH_DIR/tag-object.json"; exit 0 ;;
  *"-X POST"*"/dispatches"*)
    cat >> "$MOCK_GH_DIR/dispatches.log"
    printf '\n---\n' >> "$MOCK_GH_DIR/dispatches.log"
    exit 0
    ;;
esac
echo "unexpected gh invocation: $args" >&2
exit 1
`
	ghPath := filepath.Join(dir, "gh")
	if err := os.WriteFile(ghPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeJSONFile(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseWorkflowDispatchesPendingDraftsByReleaseIDAndResolvedSHA(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/release.yml")
	script := extractWorkflowStepScript(t, workflow, "Dispatch pending release drafts")
	dir := t.TempDir()
	writeMockGH(t, dir)

	const (
		lightweightSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		annotatedSHA   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		tagObjectSHA   = "cccccccccccccccccccccccccccccccccccccccc"
	)
	page1 := make([]map[string]any, 0, 100)
	for index := 1; index < 100; index++ {
		page1 = append(page1, map[string]any{"id": index, "tag_name": "v0." + strings.Repeat("0", 1) + ".0", "draft": false, "prerelease": false})
	}
	page1 = append(page1, map[string]any{"id": 101, "tag_name": "v1.0.0", "draft": true, "prerelease": false})
	page2 := []map[string]any{
		{"id": 202, "tag_name": "v1.1.0", "draft": true, "prerelease": false},
		{"id": 303, "tag_name": "v1.2.0-rc.1", "draft": true, "prerelease": true},
		{"id": 404, "tag_name": "v1.3.0", "draft": false, "prerelease": false},
		{"id": 505, "tag_name": "nightly", "draft": true, "prerelease": false},
	}
	writeJSONFile(t, filepath.Join(dir, "releases-page1.json"), page1)
	writeJSONFile(t, filepath.Join(dir, "releases-page2.json"), page2)
	writeJSONFile(t, filepath.Join(dir, "ref-v1.0.0.json"), map[string]any{
		"ref":    "refs/tags/v1.0.0",
		"object": map[string]any{"sha": lightweightSHA, "type": "commit"},
	})
	writeJSONFile(t, filepath.Join(dir, "ref-v1.1.0.json"), map[string]any{
		"ref":    "refs/tags/v1.1.0",
		"object": map[string]any{"sha": tagObjectSHA, "type": "tag"},
	})
	writeJSONFile(t, filepath.Join(dir, "tag-object.json"), map[string]any{
		"sha":    tagObjectSHA,
		"object": map[string]any{"sha": annotatedSHA, "type": "commit"},
	})
	scriptPath := filepath.Join(dir, "dispatch.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(context.Background(), "bash", scriptPath)
	cmd.Env = append(os.Environ(),
		"PATH="+dir+":"+os.Getenv("PATH"),
		"MOCK_GH_DIR="+dir,
		"GITHUB_REPOSITORY=peterjokumsen/ci-reporting",
		"GH_TOKEN=secret-token",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("dispatch script failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "Pending stable draft releases dispatched: 2") {
		t.Fatalf("unexpected dispatch output:\n%s", output)
	}
	if strings.Contains(string(output), "secret-token") {
		t.Fatal("dispatch output leaked token")
	}
	dispatchLog, err := os.ReadFile(filepath.Join(dir, "dispatches.log"))
	if err != nil {
		t.Fatal(err)
	}
	entries := strings.Split(string(dispatchLog), "\n---\n")
	type dispatchPayload struct {
		EventType     string `json:"event_type"`
		ClientPayload struct {
			ReleaseID int64  `json:"release_id"`
			Tag       string `json:"tag"`
			SHA       string `json:"sha"`
		} `json:"client_payload"`
	}
	var payloads []dispatchPayload
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		var payload dispatchPayload
		if err := json.Unmarshal([]byte(entry), &payload); err != nil {
			t.Fatalf("invalid dispatch payload %q: %v", entry, err)
		}
		payloads = append(payloads, payload)
	}
	if len(payloads) != 2 {
		t.Fatalf("dispatch payload count = %d, want 2: %+v", len(payloads), payloads)
	}
	want := []struct {
		id  int64
		tag string
		sha string
	}{
		{101, "v1.0.0", lightweightSHA},
		{202, "v1.1.0", annotatedSHA},
	}
	for index, expected := range want {
		payload := payloads[index]
		if payload.EventType != "publish-release" || payload.ClientPayload.ReleaseID != expected.id || payload.ClientPayload.Tag != expected.tag || payload.ClientPayload.SHA != expected.sha {
			t.Errorf("dispatch %d = %+v, want release_id=%d tag=%s sha=%s", index, payload, expected.id, expected.tag, expected.sha)
		}
	}
	calls, err := os.ReadFile(filepath.Join(dir, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
		if !strings.Contains(call, "repos/peterjokumsen/ci-reporting") {
			t.Errorf("gh call missing explicit repository context: %s", call)
		}
	}
}

func TestReleaseWorkflowDispatchFailsClearlyOnAPIErrors(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/release.yml")
	script := extractWorkflowStepScript(t, workflow, "Dispatch pending release drafts")
	for _, mode := range []string{"list", "tag"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			writeMockGH(t, dir)
			writeJSONFile(t, filepath.Join(dir, "releases-page1.json"), []map[string]any{
				{"id": 101, "tag_name": "v1.0.0", "draft": true, "prerelease": false},
			})
			writeJSONFile(t, filepath.Join(dir, "ref-v1.0.0.json"), map[string]any{
				"ref":    "refs/tags/v1.0.0",
				"object": map[string]any{"sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "type": "commit"},
			})
			scriptPath := filepath.Join(dir, "dispatch.sh")
			if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(context.Background(), "bash", scriptPath)
			cmd.Env = append(os.Environ(),
				"PATH="+dir+":"+os.Getenv("PATH"),
				"MOCK_GH_DIR="+dir,
				"MOCK_GH_FAIL="+mode,
				"GITHUB_REPOSITORY=peterjokumsen/ci-reporting",
			)
			output, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("dispatch script should fail for %s error", mode)
			}
			expectedMessage := map[string]string{
				"list": "Failed to list releases page 1",
				"tag":  "Failed to resolve tag v1.0.0",
			}[mode]
			if !strings.Contains(string(output), expectedMessage) {
				t.Fatalf("output missing %q:\n%s", expectedMessage, output)
			}
			if _, err := os.Stat(filepath.Join(dir, "dispatches.log")); !os.IsNotExist(err) {
				t.Fatalf("no dispatch should be sent after error, stat err=%v", err)
			}
		})
	}
}

func TestPublishReleaseWorkflowVerifiesStableTagSourceMetadata(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	workflow := readContractFile(t, root, ".github/workflows/publish-release.yml")
	script := extractWorkflowStepScript(t, workflow, "Verify checked out release commit")
	run := func(t *testing.T, tag, packageVersion, manifestVersion, fallbackVersion string) (string, error) {
		dir := t.TempDir()
		source := filepath.Join(dir, "source")
		if err := os.MkdirAll(filepath.Join(source, "web"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(source, "internal", "version"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, "web", "package.json"), []byte(`{"version":"`+packageVersion+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, ".release-please-manifest.json"), []byte(`{".":"`+manifestVersion+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, "internal", "version", "version.go"), []byte("package version\nconst FallbackVersion = \""+fallbackVersion+"\" // x-release-please-version\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git := func(args ...string) string {
			cmd := exec.Command("git", append([]string{"-C", source}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("git %v failed: %v\n%s", args, err, output)
			}
			return strings.TrimSpace(string(output))
		}
		git("init", "-q")
		git("add", ".")
		git("commit", "-q", "-m", "release")
		sha := git("rev-parse", "HEAD")
		scriptPath := filepath.Join(dir, "verify.sh")
		if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", scriptPath)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TARGET_SHA="+sha, "RELEASE_TAG="+tag)
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	if output, err := run(t, "v1.2.3", "1.2.3", "1.2.3", "v1.2.3"); err != nil {
		t.Fatalf("valid stable release metadata failed: %v\n%s", err, output)
	}
	// Prereleases may target a main commit before version files are bumped.
	if output, err := run(t, "v1.2.3-rc.1", "0.6.0", "0.6.0", "v0.6.0"); err != nil {
		t.Fatalf("prerelease metadata should not require stable bump: %v\n%s", err, output)
	}
	for name, tc := range map[string]struct{ pkg, manifest, fallback string }{
		"package mismatch":  {"1.2.4", "1.2.3", "v1.2.3"},
		"manifest mismatch": {"1.2.3", "1.2.4", "v1.2.3"},
		"fallback mismatch": {"1.2.3", "1.2.3", "v1.2.4"},
	} {
		t.Run(name, func(t *testing.T) {
			if output, err := run(t, "v1.2.3", tc.pkg, tc.manifest, tc.fallback); err == nil || !strings.Contains(output, "mismatches stable tag") {
				t.Fatalf("expected source metadata rejection, err=%v output=%s", err, output)
			}
		})
	}
}
