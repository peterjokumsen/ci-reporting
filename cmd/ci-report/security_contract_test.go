package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type unsafeTarEntry struct {
	name     string
	content  string
	mode     int64
	typeflag byte
	linkname string
}

func writeTarGzFixture(t *testing.T, path string, entries []unsafeTarEntry) {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for _, entry := range entries {
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{Name: entry.name, Mode: mode, Typeflag: typeflag, Linkname: entry.linkname}
		if typeflag == tar.TypeReg || typeflag == tar.TypeRegA {
			header.Size = int64(len(entry.content))
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := tarWriter.Write([]byte(entry.content)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeChecksumFixture(t *testing.T, path, name string) {
	t.Helper()
	cmd := exec.Command("sha256sum", name)
	cmd.Dir = filepath.Dir(path)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, output, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSecurityDocumentationAndWorkflowBoundaries(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	securityDoc := readContractFile(t, root, "docs/security.md")
	requireText(t, "docs/security.md", securityDoc,
		"Reporting a vulnerability",
		"trust boundaries",
		"Archive extraction",
		"Quotas and resource bounds",
		"Workflow permissions",
		"Supply-chain evaluation",
		"GitHub artifact attestations",
		"Safe usage for private repositories",
		"checksums are stored alongside release assets",
		"no `innerHTML`",
	)
	securityPolicy := readContractFile(t, root, "SECURITY.md")
	requireText(t, "SECURITY.md", securityPolicy, "GitHub Security Advisories", "docs/security.md")
	requireText(t, "docs/security.md", securityDoc,
		"scripts/archive-verification.sh",
		"bounded writers",
		"exact resolved workflow-ref commit",
		"job.workflow_sha",
		"decompressed stream",
		"signed asset redirect",
		"credential-free environments",
		"Audit and published v0.7.0 verification",
		"v0.7.0",
		"505624418",
		"c2014d80f5bc549ba07cd660356cb2de6ef3c029",
		"vcs.revision=c2014d80f5bc549ba07cd660356cb2de6ef3c029",
		"vcs.modified=false",
		"githubactions:S1192",
		"EXPECTED_RESULT: success",
		"Offline tests and contract checks",
		"Downloaded-asset verification",
		"Real pinned-consumer execution",
	)
	readme := readContractFile(t, root, "README.md")
	requireText(t, "README.md", readme, "docs/security.md")

	ci := readContractFile(t, root, ".github/workflows/ci.yml")
	requireText(t, "ci.yml", ci, "permissions:\n  contents: read", "go mod verify")
	rejectText(t, "ci.yml", ci, "permissions: write-all", "contents: write", "id-token: write\n      contents: write")

	publish := readContractFile(t, root, ".github/workflows/publish-release.yml")
	publishJob := workflowJobBlock(t, publish, "publish")
	rejectText(t, "publish-release job", publishJob, "\n    env:\n      GH_TOKEN:")
	for _, step := range []string{
		"Resolve and validate release target",
		"Checkout release commit",
		"Verify checked out release commit",
		"Build Go release sources",
		"Test Go release sources",
		"Install web dependencies",
		"Test web viewer",
		"Build web viewer",
		"Package and verify versioned release assets",
	} {
		block := workflowStepBlock(t, publish, step)
		if step == "Resolve and validate release target" {
			requireText(t, step, block, "GH_TOKEN: ${{ github.token }}")
			continue
		}
		rejectText(t, "publish-release step "+step, block, "GH_TOKEN", "secrets.", "github.token")
	}
	publishStep := workflowStepBlock(t, publish, "Publish verified release assets")
	requireText(t, "publish release step", publishStep, "GH_TOKEN: ${{ github.token }}")
	requireText(t, "publish-release build", workflowStepBlock(t, publish, "Build Go release sources"), "go mod verify")

	for _, relative := range []string{
		".github/workflows/reusable-report.yml",
		".github/workflows/reusable-publish.yml",
		".github/workflows/dogfood.yml",
	} {
		content := readContractFile(t, root, relative)
		rejectText(t, relative, content, "secrets.", "gh release view")
		if relative != ".github/workflows/dogfood.yml" {
			requireText(t, relative, content,
				"JOB_WORKFLOW_SHA: ${{ job.workflow_sha }}",
				"releases/tags/",
				"verify_release_metadata",
			)
		}
	}
	for _, relative := range []string{
		".github/workflows/reusable-report.yml",
		".github/workflows/reusable-publish.yml",
	} {
		content := readContractFile(t, root, relative)
		rejectText(t, relative, content, "contents: write", "pages: write", "id-token: write", "persist-credentials: true")
	}
}

func TestVerifyReleaseAssetsRejectsUnsafeArchives(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	tag := "v1.2.3"
	viewer := "ci-report-viewer-" + tag + ".tar.gz"
	cli := "ci-report-cli-" + tag + "-linux-amd64.tar.gz"
	validViewer := []unsafeTarEntry{
		{name: "index.html", content: "<html>viewer</html>"},
		{name: "version.json", content: `{"version":"` + tag + `","manifestSchemaVersion":1}`},
	}
	validCLI := []unsafeTarEntry{{name: "ci-report", content: "#!/usr/bin/env bash\necho 'ci-report " + tag + "'\n", mode: 0o755}}
	cases := []struct {
		name       string
		viewer     []unsafeTarEntry
		cli        []unsafeTarEntry
		want       string
		checksumFn func(*testing.T, string, string)
	}{
		{name: "path traversal", viewer: []unsafeTarEntry{{name: "../escape", content: "x"}, validViewer[0], validViewer[1]}, cli: validCLI, want: "unsafe archive path"},
		{name: "absolute path", viewer: []unsafeTarEntry{{name: "/tmp/escape", content: "x"}, validViewer[0], validViewer[1]}, cli: validCLI, want: "unsafe archive path"},
		{name: "symlink", viewer: []unsafeTarEntry{{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd", mode: 0o777}, validViewer[0], validViewer[1]}, cli: validCLI, want: "non-regular"},
		{name: "hardlink", viewer: []unsafeTarEntry{{name: "link", typeflag: tar.TypeLink, linkname: "index.html"}, validViewer[0], validViewer[1]}, cli: validCLI, want: "non-regular"},
		{name: "duplicate entry", viewer: []unsafeTarEntry{validViewer[0], validViewer[0], validViewer[1]}, cli: validCLI, want: "duplicate archive entry"},
		{name: "extra cli entry", viewer: validViewer, cli: []unsafeTarEntry{validCLI[0], {name: "extra", content: "x"}}, want: "only ci-report"},
		{name: "bad checksum filename", viewer: validViewer, cli: validCLI, want: "invalid checksum file", checksumFn: func(t *testing.T, dir, name string) {
			path := filepath.Join(dir, name+".sha256")
			if err := os.WriteFile(path, []byte(strings.Repeat("0", 64)+"  other.tar.gz\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "multiline checksum", viewer: validViewer, cli: validCLI, want: "exactly one checksum line", checksumFn: func(t *testing.T, dir, name string) {
			if err := os.WriteFile(filepath.Join(dir, name+".sha256"), []byte("line1\nline2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeTarGzFixture(t, filepath.Join(dir, viewer), tc.viewer)
			writeTarGzFixture(t, filepath.Join(dir, cli), tc.cli)
			writeChecksumFixture(t, filepath.Join(dir, viewer+".sha256"), viewer)
			writeChecksumFixture(t, filepath.Join(dir, cli+".sha256"), cli)
			if tc.checksumFn != nil {
				tc.checksumFn(t, dir, viewer)
			}
			output, err := exec.Command("bash", filepath.Join(root, "scripts", "verify-release-assets.sh"), tag, dir).CombinedOutput()
			if err == nil {
				t.Fatalf("verify-release-assets accepted unsafe case:\n%s", output)
			}
			if !strings.Contains(string(output), tc.want) {
				t.Fatalf("verify output missing %q:\n%s", tc.want, output)
			}
		})
	}
}

func TestCheckReleaseAvailabilityRejectsAmbiguousReleaseAndAssetSets(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	baseRelease := func(id int, tag string) map[string]any {
		return map[string]any{
			"id": id, "tag_name": tag, "draft": false, "prerelease": false,
			"html_url":         "https://github.com/o/r/releases/tag/" + tag,
			"target_commitish": strings.Repeat("a", 40),
			"assets": []any{
				map[string]any{"id": 11, "name": "ci-report-viewer-" + tag + ".tar.gz", "size": 10, "state": "uploaded"},
				map[string]any{"id": 12, "name": "ci-report-viewer-" + tag + ".tar.gz.sha256", "size": 10, "state": "uploaded"},
				map[string]any{"id": 13, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz", "size": 10, "state": "uploaded"},
				map[string]any{"id": 14, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256", "size": 10, "state": "uploaded"},
			},
		}
	}
	tag := "v1.2.3"
	duplicateReleaseA := baseRelease(1, tag)
	duplicateReleaseB := baseRelease(2, tag)
	duplicateAsset := baseRelease(3, tag)
	duplicateAsset["assets"] = append(duplicateAsset["assets"].([]any), map[string]any{"id": 15, "name": "ci-report-viewer-" + tag + ".tar.gz", "size": 10, "state": "uploaded"})
	unexpectedAsset := baseRelease(4, tag)
	unexpectedAsset["assets"] = append(unexpectedAsset["assets"].([]any), map[string]any{"id": 16, "name": "unexpected.bin", "size": 10, "state": "uploaded"})
	wrongCommit := baseRelease(5, tag)
	wrongCommit["target_commitish"] = strings.Repeat("b", 40)
	stringID := baseRelease(6, tag)
	stringID["id"] = "RE_kwDOExample"
	badState := baseRelease(7, tag)
	badState["assets"].([]any)[0].(map[string]any)["state"] = "starter"
	badSize := baseRelease(8, tag)
	badSize["assets"].([]any)[0].(map[string]any)["size"] = 0
	cases := []struct {
		name          string
		releases      []map[string]any
		wantReason    string
		wantID        string
		wantAvailable string
	}{
		{name: "duplicate release tag", releases: []map[string]any{duplicateReleaseA, duplicateReleaseB}, wantReason: "duplicate-release-tag", wantID: "1"},
		{name: "duplicate asset", releases: []map[string]any{duplicateAsset}, wantReason: "duplicate-release-assets:ci-report-viewer-" + tag + ".tar.gz", wantID: "3"},
		{name: "unexpected asset", releases: []map[string]any{unexpectedAsset}, wantReason: "unexpected-release-assets:unexpected.bin", wantID: "4"},
		{name: "wrong tag commit", releases: []map[string]any{wrongCommit}, wantReason: "invalid-release-metadata", wantID: "5"},
		{name: "graphql string id", releases: []map[string]any{stringID}, wantReason: "invalid-release-metadata", wantID: ""},
		{name: "non-uploaded asset", releases: []map[string]any{badState}, wantReason: "invalid-release-metadata", wantID: "7"},
		{name: "zero asset size", releases: []map[string]any{badSize}, wantReason: "invalid-release-metadata", wantID: "8"},
		{name: "verified REST metadata", releases: []map[string]any{baseRelease(9, tag)}, wantReason: "verified-assets-present", wantID: "9", wantAvailable: "true"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeJSONFixture(t, filepath.Join(dir, "releases.json"), tc.releases)
			writeJSONFixture(t, filepath.Join(dir, "tag-ref.json"), map[string]any{
				"ref": "refs/tags/" + tag, "object": map[string]any{"type": "commit", "sha": strings.Repeat("a", 40)},
			})
			writeExecutable(t, filepath.Join(dir, "gh"), "#!/usr/bin/env bash\nset -euo pipefail\nif [[ \"$1\" == \"api\" ]]; then\n  if [[ \"$2\" == */contents/scripts/package-sonar-local.sh* ]]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi\n  if [[ \"$2\" == */git/ref/tags/* ]]; then cat \"$MOCK_DIR/tag-ref.json\"; else cat \"$MOCK_DIR/releases.json\"; fi\n  exit 0\nfi\nexit 1\n")
			outputFile := filepath.Join(dir, "output.txt")
			output, err := runScript(t, root, "check-release-availability.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", tag, outputFile)
			if err != nil {
				t.Fatalf("script failed: %v\n%s", err, output)
			}
			data, err := os.ReadFile(outputFile)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			available := tc.wantAvailable
			if available == "" {
				available = "false"
			}
			wants := []string{"available=" + available, "reason=" + tc.wantReason}
			if tc.wantID != "" {
				wants = append(wants, "release_id="+tc.wantID)
			}
			for _, want := range wants {
				if !strings.Contains(text, want) {
					t.Fatalf("output missing %q:\n%s", want, text)
				}
			}
		})
	}
}

func TestCheckReleaseAvailabilityAcceptsCompleteStandaloneAssetSet(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	tag := "v1.2.3"
	nextID := 1
	asset := func(name string) map[string]any {
		entry := map[string]any{"id": nextID, "name": name, "size": 10, "state": "uploaded"}
		nextID++
		return entry
	}
	assets := []any{
		asset("ci-report-viewer-" + tag + ".tar.gz"),
		asset("ci-report-viewer-" + tag + ".tar.gz.sha256"),
		asset("ci-report-cli-" + tag + "-linux-amd64.tar.gz"),
		asset("ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256"),
	}
	for _, platform := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"} {
		name := "sonar-local-" + tag + "-" + platform + ".tar.gz"
		assets = append(assets, asset(name), asset(name+".sha256"))
	}
	releases := []map[string]any{{
		"id": 9, "tag_name": tag, "draft": false, "prerelease": false,
		"html_url":         "https://github.com/o/r/releases/tag/" + tag,
		"target_commitish": strings.Repeat("a", 40),
		"assets":           assets,
	}}
	dir := t.TempDir()
	writeJSONFixture(t, filepath.Join(dir, "releases.json"), releases)
	writeJSONFixture(t, filepath.Join(dir, "tag-ref.json"), map[string]any{
		"ref": "refs/tags/" + tag, "object": map[string]any{"type": "commit", "sha": strings.Repeat("a", 40)},
	})
	writeExecutable(t, filepath.Join(dir, "gh"), "#!/usr/bin/env bash\nset -euo pipefail\nif [[ \"$1\" == \"api\" ]]; then\n  if [[ \"$2\" == */contents/scripts/package-sonar-local.sh* ]]; then echo '{\"type\":\"file\",\"path\":\"scripts/package-sonar-local.sh\"}'; exit 0; fi\n  if [[ \"$2\" == */git/ref/tags/* ]]; then cat \"$MOCK_DIR/tag-ref.json\"; else cat \"$MOCK_DIR/releases.json\"; fi\n  exit 0\nfi\nexit 1\n")
	outputFile := filepath.Join(dir, "output.txt")
	output, err := runScript(t, root, "check-release-availability.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", tag, outputFile)
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "available=true") || !strings.Contains(string(data), "reason=verified-assets-present") {
		t.Fatalf("unexpected output: %s", data)
	}
	// Partial sonar-local set must fail closed.
	releases[0]["assets"] = assets[:5]
	writeJSONFixture(t, filepath.Join(dir, "releases.json"), releases)
	outputFile = filepath.Join(dir, "partial.txt")
	output, err = runScript(t, root, "check-release-availability.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", tag, outputFile)
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "available=false") || !strings.Contains(string(data), "missing-release-assets:sonar-local-") {
		t.Fatalf("partial sonar-local assets were not rejected: %s", data)
	}
	// Standalone source commit with legacy assets must be blocked as missing.
	legacyAssets := []any{
		map[string]any{"id": 31, "name": "ci-report-viewer-" + tag + ".tar.gz", "size": 10, "state": "uploaded"},
		map[string]any{"id": 32, "name": "ci-report-viewer-" + tag + ".tar.gz.sha256", "size": 10, "state": "uploaded"},
		map[string]any{"id": 33, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz", "size": 10, "state": "uploaded"},
		map[string]any{"id": 34, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256", "size": 10, "state": "uploaded"},
	}
	releases[0]["assets"] = legacyAssets
	writeJSONFixture(t, filepath.Join(dir, "releases.json"), releases)
	outputFile = filepath.Join(dir, "standalone-legacy.txt")
	output, err = runScript(t, root, "check-release-availability.sh", []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + dir}, "o/r", tag, outputFile)
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "available=false") || !strings.Contains(string(data), "missing-release-assets:sonar-local-") {
		t.Fatalf("standalone source with legacy assets was not rejected: %s", data)
	}
	// Legacy source commit with standalone assets must reject unexpected assets.
	legacyDir := t.TempDir()
	writeJSONFixture(t, filepath.Join(legacyDir, "releases.json"), []map[string]any{{
		"id": 9, "tag_name": tag, "draft": false, "prerelease": false,
		"html_url":         "https://github.com/o/r/releases/tag/" + tag,
		"target_commitish": strings.Repeat("a", 40), "assets": assets,
	}})
	writeJSONFixture(t, filepath.Join(legacyDir, "tag-ref.json"), map[string]any{
		"ref": "refs/tags/" + tag, "object": map[string]any{"type": "commit", "sha": strings.Repeat("a", 40)},
	})
	writeExecutable(t, filepath.Join(legacyDir, "gh"), "#!/usr/bin/env bash\nset -euo pipefail\nif [[ \"$1\" == \"api\" ]]; then\n  if [[ \"$2\" == */contents/scripts/package-sonar-local.sh* ]]; then echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi\n  if [[ \"$2\" == */git/ref/tags/* ]]; then cat \"$MOCK_DIR/tag-ref.json\"; else cat \"$MOCK_DIR/releases.json\"; fi\n  exit 0\nfi\nexit 1\n")
	outputFile = filepath.Join(legacyDir, "output.txt")
	output, err = runScript(t, root, "check-release-availability.sh", []string{"PATH=" + legacyDir + ":" + os.Getenv("PATH"), "MOCK_DIR=" + legacyDir}, "o/r", tag, outputFile)
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, output)
	}
	data, _ = os.ReadFile(outputFile)
	if !strings.Contains(string(data), "available=false") || !strings.Contains(string(data), "unexpected-release-assets:sonar-local-") {
		t.Fatalf("legacy source with standalone assets was not rejected: %s", data)
	}
}

func TestArchiveVerificationLibraryBoundsDownloadsAndExtraction(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	library := filepath.Join(root, "internal", "release", "assets", "archive-verification.sh")

	t.Run("bounded download rejects overflow and accepts boundary", func(t *testing.T) {
		dir := t.TempDir()
		script := `set -euo pipefail
source "$1"
download_bounded 8 "$2/ok.bin" bash -c "printf '12345678'"
if download_bounded 8 "$2/too-big.bin" bash -c "printf '123456789'"; then
  echo "oversized download unexpectedly succeeded" >&2
  exit 1
fi
test ! -e "$2/too-big.bin"
`
		cmd := exec.Command("bash", "-c", script, "_", library, dir)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bounded download test failed: %v\n%s", err, output)
		}
		data, err := os.ReadFile(filepath.Join(dir, "ok.bin"))
		if err != nil || string(data) != "12345678" {
			t.Fatalf("bounded download content = %q, %v", data, err)
		}
	})

	zipArchive := filepath.Join(t.TempDir(), "test.zip")
	var buffer bytes.Buffer
	zipWriter := zip.NewWriter(&buffer)
	for _, entry := range []struct{ name, content string }{{"dir/a.txt", "abc"}, {"dir/b.txt", "def"}} {
		writer, err := zipWriter.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipArchive, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		env  string
		want string
	}{
		"entry count":  {env: "ARCHIVE_MAX_ENTRIES=1", want: "exceeds"},
		"entry size":   {env: "ARCHIVE_MAX_ENTRY_BYTES=2", want: "exceeds"},
		"total size":   {env: "ARCHIVE_MAX_TOTAL_BYTES=5", want: "exceeds"},
		"decompressed": {env: "ARCHIVE_MAX_DECOMPRESSED_BYTES=5", want: "decompressed size limit"},
	} {
		t.Run("zip "+name, func(t *testing.T) {
			t.Parallel()
			dest := filepath.Join(t.TempDir(), "out")
			cmd := exec.Command("bash", library, "extract-zip", zipArchive, dest, "fixture")
			cmd.Env = append(os.Environ(), tc.env)
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), tc.want) {
				t.Fatalf("extract-zip error=%v output=%s", err, output)
			}
		})
	}

	tarArchive := filepath.Join(t.TempDir(), "test.tar.gz")
	writeTarGzFixture(t, tarArchive, []unsafeTarEntry{{name: "a.txt", content: "abc"}, {name: "b.txt", content: "def"}})
	for name, tc := range map[string]struct {
		env  string
		want string
	}{
		"entry count":  {env: "ARCHIVE_MAX_ENTRIES=1", want: "exceeds"},
		"entry size":   {env: "ARCHIVE_MAX_ENTRY_BYTES=2", want: "exceeds"},
		"total size":   {env: "ARCHIVE_MAX_TOTAL_BYTES=5", want: "exceeds"},
		"compressed":   {env: "ARCHIVE_MAX_COMPRESSED_BYTES=5", want: "compressed size limit"},
		"decompressed": {env: "ARCHIVE_MAX_DECOMPRESSED_BYTES=1024", want: "decompressed size limit"},
	} {
		t.Run("tar "+name, func(t *testing.T) {
			t.Parallel()
			dest := filepath.Join(t.TempDir(), "out")
			cmd := exec.Command("bash", library, "extract-tar-gz", tarArchive, dest, "fixture")
			cmd.Env = append(os.Environ(), tc.env)
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), tc.want) {
				t.Fatalf("extract-tar-gz error=%v output=%s", err, output)
			}
		})
	}

	t.Run("zip duplicate normalized paths rejected", func(t *testing.T) {
		dir := t.TempDir()
		archive := filepath.Join(dir, "duplicate.zip")
		var buffer bytes.Buffer
		writer := zip.NewWriter(&buffer)
		for _, name := range []string{"a.txt", "./a.txt"} {
			entry, err := writer.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archive, buffer.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", library, "extract-zip", archive, filepath.Join(dir, "out"), "fixture")
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "duplicate archive entry") {
			t.Fatalf("duplicate normalized zip accepted: err=%v output=%s", err, output)
		}
	})

	t.Run("tar duplicate normalized paths rejected", func(t *testing.T) {
		dir := t.TempDir()
		archive := filepath.Join(dir, "duplicate.tar.gz")
		writeTarGzFixture(t, archive, []unsafeTarEntry{
			{name: "a.txt", content: "one"},
			{name: "./a.txt", content: "two"},
		})
		cmd := exec.Command("bash", library, "extract-tar-gz", archive, filepath.Join(dir, "out"), "fixture")
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "duplicate archive entry") {
			t.Fatalf("duplicate normalized tar accepted: err=%v output=%s", err, output)
		}
	})

	countEntriesUnder := func(t *testing.T, root string) int {
		t.Helper()
		if _, err := os.Stat(root); os.IsNotExist(err) {
			return 0
		}
		count := 0
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if path != root {
				count++
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return count
	}

	t.Run("zip implicit parent directories count toward filesystem entry limit", func(t *testing.T) {
		dir := t.TempDir()
		archive := filepath.Join(dir, "nested.zip")
		var nested bytes.Buffer
		writer := zip.NewWriter(&nested)
		entry, err := writer.Create("deep/nested/file.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("content")); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archive, nested.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, "out")
		cmd := exec.Command("bash", library, "extract-zip", archive, dest, "fixture")
		cmd.Env = append(os.Environ(), "ARCHIVE_MAX_ENTRIES=2")
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "filesystem entries") {
			t.Fatalf("nested zip over filesystem entry limit accepted: err=%v output=%s", err, output)
		}
		if entries := countEntriesUnder(t, dest); entries > 2 {
			t.Fatalf("failed extraction exceeded filesystem entry limit: got %d entries, limit 2", entries)
		}
		boundaryDest := filepath.Join(dir, "boundary")
		cmd = exec.Command("bash", library, "extract-zip", archive, boundaryDest, "fixture")
		cmd.Env = append(os.Environ(), "ARCHIVE_MAX_ENTRIES=3")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("zip at exact filesystem entry boundary failed: %v\n%s", err, output)
		}
		if entries := countEntriesUnder(t, boundaryDest); entries != 3 {
			t.Fatalf("zip boundary entry count = %d, want 3", entries)
		}
	})

	t.Run("tar implicit parent directories count toward filesystem entry limit", func(t *testing.T) {
		dir := t.TempDir()
		archive := filepath.Join(dir, "nested.tar.gz")
		writeTarGzFixture(t, archive, []unsafeTarEntry{{name: "deep/nested/file.txt", content: "content"}})
		dest := filepath.Join(dir, "out")
		cmd := exec.Command("bash", library, "extract-tar-gz", archive, dest, "fixture")
		cmd.Env = append(os.Environ(), "ARCHIVE_MAX_ENTRIES=2")
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "filesystem entries") {
			t.Fatalf("nested tar over filesystem entry limit accepted: err=%v output=%s", err, output)
		}
		if entries := countEntriesUnder(t, dest); entries > 2 {
			t.Fatalf("failed tar extraction exceeded filesystem entry limit: got %d entries, limit 2", entries)
		}
		boundaryDest := filepath.Join(dir, "boundary")
		cmd = exec.Command("bash", library, "extract-tar-gz", archive, boundaryDest, "fixture")
		cmd.Env = append(os.Environ(), "ARCHIVE_MAX_ENTRIES=3")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("tar at exact filesystem entry boundary failed: %v\n%s", err, output)
		}
		if entries := countEntriesUnder(t, boundaryDest); entries != 3 {
			t.Fatalf("tar boundary entry count = %d, want 3", entries)
		}
	})

	t.Run("tar failed extraction never exceeds filesystem entry limit", func(t *testing.T) {
		dir := t.TempDir()
		archive := filepath.Join(dir, "conflict.tar.gz")
		writeTarGzFixture(t, archive, []unsafeTarEntry{
			{name: "a", content: "file"},
			{name: "a/b", content: "nested"},
		})
		dest := filepath.Join(dir, "out")
		cmd := exec.Command("bash", library, "extract-tar-gz", archive, dest, "fixture")
		cmd.Env = append(os.Environ(), "ARCHIVE_MAX_ENTRIES=2")
		output, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("conflicting tar extraction unexpectedly succeeded:\n%s", output)
		}
		if entries := countEntriesUnder(t, dest); entries > 2 {
			t.Fatalf("failed tar extraction exceeded filesystem entry limit: got %d entries, limit 2", entries)
		}
	})

	t.Run("zip failed extraction never exceeds filesystem entry limit", func(t *testing.T) {
		dir := t.TempDir()
		archive := filepath.Join(dir, "corrupt.zip")
		var payload bytes.Buffer
		writer := zip.NewWriter(&payload)
		for _, entry := range []struct{ name, content string }{{"ok.txt", "ok"}, {"bad.txt", "broken"}} {
			header := &zip.FileHeader{Name: entry.name, Method: zip.Store}
			file, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.Write([]byte(entry.content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		corrupt := payload.Bytes()
		index := bytes.Index(corrupt, []byte("broken"))
		if index < 0 {
			t.Fatal("could not locate corruptible zip payload")
		}
		corrupt[index] ^= 0xff
		if err := os.WriteFile(archive, corrupt, 0o644); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, "out")
		cmd := exec.Command("bash", library, "extract-zip", archive, dest, "fixture")
		cmd.Env = append(os.Environ(), "ARCHIVE_MAX_ENTRIES=2")
		output, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("corrupt zip extraction unexpectedly succeeded:\n%s", output)
		}
		if entries := countEntriesUnder(t, dest); entries > 2 {
			t.Fatalf("failed extraction exceeded filesystem entry limit: got %d entries, limit 2", entries)
		}
	})

	t.Run("gzip decompression bomb rejected before extraction", func(t *testing.T) {
		dir := t.TempDir()
		archive := filepath.Join(dir, "bomb.tar.gz")
		// A tiny compressed stream that expands far beyond the configured
		// decompressed-stream limit; metadata validation must never see it.
		var buffer bytes.Buffer
		gzipWriter := gzip.NewWriter(&buffer)
		if _, err := gzipWriter.Write(bytes.Repeat([]byte{0}, 1024*1024)); err != nil {
			t.Fatal(err)
		}
		if err := gzipWriter.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archive, buffer.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		if int64(buffer.Len()) >= 64*1024 {
			t.Fatalf("fixture is not a compression bomb: %d bytes", buffer.Len())
		}
		dest := filepath.Join(dir, "out")
		cmd := exec.Command("bash", library, "extract-tar-gz", archive, dest, "fixture")
		cmd.Env = append(os.Environ(), "ARCHIVE_MAX_DECOMPRESSED_BYTES=65536")
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "decompressed size limit") {
			t.Fatalf("decompression bomb accepted: err=%v output=%s", err, output)
		}
		if entries, statErr := os.ReadDir(dest); statErr == nil && len(entries) > 0 {
			t.Fatalf("decompression bomb must fail before extraction: %v", entries)
		}
	})
}

func TestReleaseLifecycleDocumentationContracts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	releaseDoc := readContractFile(t, root, "docs/release.md")
	requireText(t, "docs/release.md", releaseDoc,
		"0.x to 1.0 transition and release-candidate approval",
		"Release-As: 1.0.0",
		"v1.0.0-rc.1",
		"Maintainer-only approval checklist",
		"Exact tags versus a mutable v1 alias",
		"not provided",
		"Dependabot",
		"ci_report_version",
		"Rollback runbook and checklists",
		"Published releases and tags are immutable",
		"rehearse-release.sh",
		"ci-release verify",
		"no network, no API token",
		"Published complete release",
		"Published missing/partial/duplicate/mismatched asset",
		"immutable asset ID",
		"concurrent same-filename replacement",
		"credential-free CLI execution",
		"canonical",
		"releases/tags",
		"independently packaged",
		"numeric REST release/asset IDs",
		"digest",
		"verify-published",
	)
}

func TestPinnedReleaseValidationDocumentationContracts(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	pinned := readContractFile(t, root, "docs/pinned-release-validation.md")
	requireText(t, "docs/pinned-release-validation.md", pinned,
		"Validation matrix",
		"pending",
		"#69", "#74", "#96", "#109", "#116", "#118", "#124",
		"Evidence record template",
		"bd87acb77a9579c0d903994eb85e159429d03a6734cb967f1cd40b22c9f8de24",
		"cb5326f20974def67b7157371593442810d44ed73b98484d35a69366a0656344",
		"25f1123308eb868617e1569f860d7f6c3f678b114293ec0cfcd63787ee83cb28",
		"1d6284e2529c354f95be264ef742432869a8df74ad4579d254658da9e4d1e816",
		"94045f51e2fedc7d554a2410ac803dde8ae2a5b2f6ffebdba696cbee27048671",
		"ff9408c1e526888d6c38932ba29e9fb5e5b18b8c9ea0e1054105615d917b1b75",
		"23124c57f95a35481383629581b7bc206b70e9727e1ec24151bfa2bd515c1fe8",
		"v0.7.0",
		"Evidence levels",
		"Verified release metadata",
		"Actual pinned-consumer evidence",
		"v1.0.0-rc.1",
		"prerelease=true",
		"v0.4.1",
		"570a4c6",
		"separately approved change",
		"Prepared exact-tag dogfood and consumer validation",
		"scripts/rehearse-release.sh",
		"candidate/pre-release tooling",
		"authorized release",
		"do not close without authorization",
		"releases/tags",
		"numeric",
		"independently packaged assets",
		"target_commitish",
		"uploaded",
	)
}

func TestVerifyReleaseMetadataSupportsRCAndRejectsInconsistentState(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	library := filepath.Join(root, "scripts", "archive-verification.sh")
	commit := strings.Repeat("a", 40)
	makeMetadata := func(tag string, draft, prerelease bool, target string, mutate func([]any) []any) []byte {
		assets := []any{
			map[string]any{"id": 1, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz", "state": "uploaded", "size": 100, "digest": "sha256:" + strings.Repeat("1", 64)},
			map[string]any{"id": 2, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256", "state": "uploaded", "size": 106, "digest": "sha256:" + strings.Repeat("2", 64)},
			map[string]any{"id": 3, "name": "ci-report-viewer-" + tag + ".tar.gz", "state": "uploaded", "size": 200, "digest": "sha256:" + strings.Repeat("3", 64)},
			map[string]any{"id": 4, "name": "ci-report-viewer-" + tag + ".tar.gz.sha256", "state": "uploaded", "size": 97, "digest": "sha256:" + strings.Repeat("4", 64)},
		}
		if mutate != nil {
			assets = mutate(assets)
		}
		data, err := json.Marshal(map[string]any{
			"id": 42, "html_url": "https://github.com/peterjokumsen/ci-reporting/releases/tag/" + tag,
			"tag_name": tag, "draft": draft, "prerelease": prerelease,
			"target_commitish": target, "assets": assets,
		})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	verify := func(tag string, metadata []byte, expectedCommit, contract string) error {
		args := []string{library, "verify-release-metadata", tag, string(metadata), expectedCommit}
		if contract != "" {
			args = append(args, contract)
		}
		cmd := exec.Command("bash", args...)
		return cmd.Run()
	}
	if err := verify("v1.0.0-rc.1", makeMetadata("v1.0.0-rc.1", false, true, commit, nil), commit, ""); err != nil {
		t.Fatalf("valid RC metadata rejected: %v", err)
	}
	if err := verify("v1.0.0", makeMetadata("v1.0.0", false, false, commit, nil), commit, "legacy"); err != nil {
		t.Fatalf("valid stable legacy metadata rejected: %v", err)
	}
	fullMetadata := func(tag string, dropLast bool) []byte {
		assets := []any{
			map[string]any{"id": 1, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz", "state": "uploaded", "size": 10},
			map[string]any{"id": 2, "name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256", "state": "uploaded", "size": 10},
			map[string]any{"id": 3, "name": "ci-report-viewer-" + tag + ".tar.gz", "state": "uploaded", "size": 10},
			map[string]any{"id": 4, "name": "ci-report-viewer-" + tag + ".tar.gz.sha256", "state": "uploaded", "size": 10},
		}
		nextID := 5
		for _, platform := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"} {
			name := "sonar-local-" + tag + "-" + platform + ".tar.gz"
			assets = append(assets,
				map[string]any{"id": nextID, "name": name, "state": "uploaded", "size": 10},
				map[string]any{"id": nextID + 1, "name": name + ".sha256", "state": "uploaded", "size": 10},
			)
			nextID += 2
		}
		if dropLast {
			assets = assets[:len(assets)-1]
		}
		data, err := json.Marshal(map[string]any{
			"id": 42, "html_url": "https://github.com/peterjokumsen/ci-reporting/releases/tag/" + tag,
			"tag_name": tag, "draft": false, "prerelease": false,
			"target_commitish": commit, "assets": assets,
		})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := verify("v1.0.0", fullMetadata("v1.0.0", false), commit, "standalone"); err != nil {
		t.Fatalf("valid standalone release metadata rejected: %v", err)
	}
	if err := verify("v1.0.0", fullMetadata("v1.0.0", false), commit, ""); err != nil {
		t.Fatalf("valid source-unbound full metadata rejected offline: %v", err)
	}
	if err := verify("v1.0.0", fullMetadata("v1.0.0", true), commit, "standalone"); err == nil {
		t.Fatal("partial sonar-local asset metadata should be rejected")
	}
	if err := verify("v1.0.0", makeMetadata("v1.0.0", false, false, commit, nil), commit, "standalone"); err == nil {
		t.Fatal("legacy metadata must fail explicit standalone contract")
	}
	if err := verify("v1.0.0", fullMetadata("v1.0.0", false), commit, "legacy"); err == nil {
		t.Fatal("standalone metadata must fail explicit legacy contract")
	}
	// Missing expected commit still requires exact matching provided target when supplied.
	if err := verify("v1.0.0-rc.1", makeMetadata("v1.0.0-rc.1", false, true, commit, nil), strings.Repeat("b", 40), ""); err == nil {
		t.Fatal("mismatched tag commit should be rejected")
	}
	cases := map[string][]byte{
		"RC marked stable": makeMetadata("v1.0.0-rc.1", false, false, commit, nil),
		"stable marked RC": makeMetadata("v1.0.0", false, true, commit, nil),
		"draft release":    makeMetadata("v1.0.0-rc.1", true, true, commit, nil),
		"target mismatch":  makeMetadata("v1.0.0-rc.1", false, true, strings.Repeat("c", 40), nil),
		"missing asset": func() []byte {
			return makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any { return assets[:3] })
		}(),
		"duplicate asset id": makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any {
			assets[3].(map[string]any)["id"] = 1
			return assets
		}),
		"unexpected asset": makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any {
			assets[0].(map[string]any)["name"] = "unexpected.bin"
			return assets
		}),
		"not uploaded": makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any {
			assets[0].(map[string]any)["state"] = "starter"
			return assets
		}),
		"missing state": makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any {
			delete(assets[0].(map[string]any), "state")
			return assets
		}),
		"zero size": makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any {
			assets[0].(map[string]any)["size"] = 0
			return assets
		}),
		"string node id": makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any {
			assets[0].(map[string]any)["id"] = "RA_kwDOExample"
			return assets
		}),
		"invalid digest": makeMetadata("v1.0.0-rc.1", false, true, commit, func(assets []any) []any {
			assets[0].(map[string]any)["digest"] = "sha256:not-hex"
			return assets
		}),
		"branch target": makeMetadata("v1.0.0-rc.1", false, true, "main", nil),
		"graphql shape": func() []byte {
			return []byte(`{"id":"RE_kwDOExample","isDraft":false,"isPrerelease":true,"tagName":"v1.0.0-rc.1","targetCommitish":"` + commit + `","assets":[]}`)
		}(),
	}
	for name, metadata := range cases {
		t.Run(name, func(t *testing.T) {
			tag := "v1.0.0-rc.1"
			if strings.Contains(name, "stable marked") {
				tag = "v1.0.0"
			}
			if err := verify(tag, metadata, commit, ""); err == nil {
				t.Fatalf("inconsistent metadata should fail: %s", metadata)
			}
		})
	}
}
