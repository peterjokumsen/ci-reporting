package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestPackageViewerReleaseAssetWithChecksumAndExtraction(t *testing.T) {
	root := repoRoot(t)
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<html>viewer</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "main.js"), []byte("console.log('viewer')"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "release")
	output, err := exec.Command(
		"bash",
		filepath.Join(root, "scripts", "package-viewer.sh"),
		"v1.2.3",
		dist,
		out,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("package-viewer failed: %v\n%s", err, output)
	}
	asset := filepath.Join(out, "ci-report-viewer-v1.2.3.tar.gz")
	if _, err := os.Stat(asset); err != nil {
		t.Fatal(err)
	}
	checksum, err := os.ReadFile(asset + ".sha256")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(asset)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(archive)
	if !strings.Contains(string(checksum), hex.EncodeToString(digest[:])) {
		t.Fatalf("checksum file = %q, want sha256 of asset", checksum)
	}
	file, err := os.Open(asset)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	tarReader := tar.NewReader(reader)
	extracted := map[string]string{}
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(tarReader)
		if err != nil {
			t.Fatal(err)
		}
		extracted[strings.TrimPrefix(header.Name, "./")] = string(content)
	}
	if extracted["index.html"] != "<html>viewer</html>" || extracted["main.js"] != "console.log('viewer')" {
		t.Fatalf("unexpected viewer archive contents: %+v", extracted)
	}
	var metadata struct {
		Version               string `json:"version"`
		ManifestSchemaVersion int    `json:"manifestSchemaVersion"`
	}
	if err := json.Unmarshal([]byte(extracted["version.json"]), &metadata); err != nil {
		t.Fatalf("version.json invalid: %v", err)
	}
	if metadata.Version != "v1.2.3" || metadata.ManifestSchemaVersion != 1 {
		t.Fatalf("version metadata = %+v", metadata)
	}
}

func TestPackageViewerRejectsInvalidTagAndMissingBuild(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "package-viewer.sh")
	if err := exec.Command("bash", script, "latest", t.TempDir(), t.TempDir()).Run(); err == nil {
		t.Fatal("non-version tag should be rejected")
	}
	if err := exec.Command("bash", script, "v1.2.3", t.TempDir(), t.TempDir()).Run(); err == nil {
		t.Fatal("missing viewer build should be rejected")
	}
}

func TestReleaseScriptsRejectNonSemanticTags(t *testing.T) {
	root := repoRoot(t)
	for _, script := range []string{"package-viewer.sh", "verify-release-assets.sh"} {
		for _, tag := range []string{"latest", "v1.2", "v1.2.3.4", "v1.2.3-", "v1.2.3-rc..1"} {
			args := []string{filepath.Join(root, "scripts", script), tag}
			if script == "package-viewer.sh" {
				args = append(args, t.TempDir(), t.TempDir())
			}
			if err := exec.Command("bash", args...).Run(); err == nil {
				t.Errorf("%s accepted invalid tag %q", script, tag)
			}
		}
	}
}

func TestVerifyReleaseAssetsValidatesViewerAndCli(t *testing.T) {
	root := repoRoot(t)
	releaseDir := t.TempDir()
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(
		"bash",
		filepath.Join(root, "scripts", "package-viewer.sh"),
		"v1.2.3",
		dist,
		releaseDir,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("package-viewer failed: %v\n%s", err, output)
	}
	cliStage := t.TempDir()
	cliScript := filepath.Join(cliStage, "ci-report")
	if err := os.WriteFile(cliScript, []byte("#!/usr/bin/env bash\necho 'ci-report v1.2.3'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cliAsset := filepath.Join(releaseDir, "ci-report-cli-v1.2.3-linux-amd64.tar.gz")
	if output, err := exec.Command("tar", "-C", cliStage, "-czf", cliAsset, "ci-report").CombinedOutput(); err != nil {
		t.Fatalf("tar cli failed: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", "-c", "cd \"$1\" && sha256sum \"$2\" > \"$2.sha256\"", "_", releaseDir, filepath.Base(cliAsset)).CombinedOutput(); err != nil {
		t.Fatalf("sha256sum cli failed: %v\n%s", err, output)
	}
	output, err = exec.Command(
		"bash",
		filepath.Join(root, "scripts", "verify-release-assets.sh"),
		"v1.2.3",
		releaseDir,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("verify-release-assets failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "Release assets verified for v1.2.3") {
		t.Fatalf("unexpected verify output: %s", output)
	}

	if err := os.WriteFile(cliScript, []byte("#!/usr/bin/env bash\necho 'ci-report v9.9.9'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("tar", "-C", cliStage, "-czf", cliAsset, "ci-report").CombinedOutput(); err != nil {
		t.Fatalf("tar cli failed: %v\n%s", err, output)
	}
	if output, err := exec.Command("bash", "-c", "cd \"$1\" && sha256sum \"$2\" > \"$2.sha256\"", "_", releaseDir, filepath.Base(cliAsset)).CombinedOutput(); err != nil {
		t.Fatalf("sha256sum cli failed: %v\n%s", err, output)
	}
	if err := exec.Command(
		"bash",
		filepath.Join(root, "scripts", "verify-release-assets.sh"),
		"v1.2.3",
		releaseDir,
	).Run(); err == nil {
		t.Fatal("mismatched CLI version should fail verification")
	}
}
