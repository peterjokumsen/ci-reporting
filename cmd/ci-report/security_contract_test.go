package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
	} {
		content := readContractFile(t, root, relative)
		rejectText(t, relative, content, "secrets.", "contents: write", "pages: write", "id-token: write", "persist-credentials: true")
	}
}

func TestVerifyReleaseAssetsRejectsUnsafeArchives(t *testing.T) {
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
		{name: "path traversal", viewer: []unsafeTarEntry{{name: "../escape", content: "x"}, validViewer[0], validViewer[1]}, cli: validCLI, want: "unsafe path"},
		{name: "absolute path", viewer: []unsafeTarEntry{{name: "/tmp/escape", content: "x"}, validViewer[0], validViewer[1]}, cli: validCLI, want: "unsafe path"},
		{name: "symlink", viewer: []unsafeTarEntry{{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd", mode: 0o777}, validViewer[0], validViewer[1]}, cli: validCLI, want: "non-regular"},
		{name: "hardlink", viewer: []unsafeTarEntry{{name: "link", typeflag: tar.TypeLink, linkname: "index.html"}, validViewer[0], validViewer[1]}, cli: validCLI, want: "non-regular"},
		{name: "duplicate entry", viewer: []unsafeTarEntry{validViewer[0], validViewer[0], validViewer[1]}, cli: validCLI, want: "duplicate entry"},
		{name: "extra cli entry", viewer: validViewer, cli: []unsafeTarEntry{validCLI[0], {name: "extra", content: "x"}}, want: "only the ci-report"},
		{name: "bad checksum filename", viewer: validViewer, cli: validCLI, want: "Checksum file", checksumFn: func(t *testing.T, dir, name string) {
			path := filepath.Join(dir, name+".sha256")
			if err := os.WriteFile(path, []byte(strings.Repeat("0", 64)+"  other.tar.gz\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "multiline checksum", viewer: validViewer, cli: validCLI, want: "exactly one line", checksumFn: func(t *testing.T, dir, name string) {
			if err := os.WriteFile(filepath.Join(dir, name+".sha256"), []byte("line1\nline2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
	root := repoRoot(t)
	baseRelease := func(id int, tag string) map[string]any {
		return map[string]any{
			"id": id, "tag_name": tag, "draft": false, "prerelease": false,
			"html_url": "https://github.com/o/r/releases/tag/" + tag,
			"assets": []any{
				map[string]any{"name": "ci-report-viewer-" + tag + ".tar.gz"},
				map[string]any{"name": "ci-report-viewer-" + tag + ".tar.gz.sha256"},
				map[string]any{"name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz"},
				map[string]any{"name": "ci-report-cli-" + tag + "-linux-amd64.tar.gz.sha256"},
			},
		}
	}
	tag := "v1.2.3"
	duplicateReleaseA := baseRelease(1, tag)
	duplicateReleaseB := baseRelease(2, tag)
	duplicateAsset := baseRelease(3, tag)
	duplicateAsset["assets"] = append(duplicateAsset["assets"].([]any), map[string]any{"name": "ci-report-viewer-" + tag + ".tar.gz"})
	unexpectedAsset := baseRelease(4, tag)
	unexpectedAsset["assets"] = append(unexpectedAsset["assets"].([]any), map[string]any{"name": "unexpected.bin"})
	cases := []struct {
		name       string
		releases   []map[string]any
		wantReason string
		wantID     string
	}{
		{name: "duplicate release tag", releases: []map[string]any{duplicateReleaseA, duplicateReleaseB}, wantReason: "duplicate-release-tag", wantID: "1"},
		{name: "duplicate asset", releases: []map[string]any{duplicateAsset}, wantReason: "duplicate-release-assets:ci-report-viewer-" + tag + ".tar.gz", wantID: "3"},
		{name: "unexpected asset", releases: []map[string]any{unexpectedAsset}, wantReason: "unexpected-release-assets:unexpected.bin", wantID: "4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeJSONFixture(t, filepath.Join(dir, "releases.json"), tc.releases)
			writeExecutable(t, filepath.Join(dir, "gh"), "#!/usr/bin/env bash\nset -euo pipefail\nif [[ \"$1\" == \"api\" ]]; then cat \"$MOCK_DIR/releases.json\"; exit 0; fi\nexit 1\n")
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
			for _, want := range []string{"available=false", "reason=" + tc.wantReason, "release_id=" + tc.wantID} {
				if !strings.Contains(text, want) {
					t.Fatalf("output missing %q:\n%s", want, text)
				}
			}
		})
	}
}
