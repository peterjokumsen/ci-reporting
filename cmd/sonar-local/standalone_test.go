package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type sonarLocalPackageFixture struct {
	releaseDir string
	callsLog   string
	output     string
	err        error
}

func runSonarLocalPackageFixture(t *testing.T, emittedVersion string) sonarLocalPackageFixture {
	t.Helper()
	root := repoRoot(t)
	bin := t.TempDir()
	callsLog := filepath.Join(t.TempDir(), "go-calls.log")
	fakeGo := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "env" ]]; then
  case "${2:-}" in
    GOHOSTOS) echo linux ;;
    GOHOSTARCH) echo amd64 ;;
    *) echo "unexpected go env args: $*" >&2; exit 2 ;;
  esac
  exit 0
fi
if [[ "${1:-}" != "build" ]]; then
  echo "unexpected go command: $*" >&2
  exit 2
fi
shift
out=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -ldflags) shift 2 ;;
    *) shift ;;
  esac
done
[[ -n "$out" ]] || { echo "missing build output" >&2; exit 2; }
mkdir -p "$(dirname "$out")"
printf '#!/usr/bin/env bash\nif [[ "${1:-}" == "--version" ]]; then echo "sonar-local %s"; else echo "Usage: sonar-local [options]" >&2; fi\n' "` + emittedVersion + `" > "$out"
chmod 755 "$out"
printf '%s/%s\n' "${GOOS:-}" "${GOARCH:-}" >> "$GO_CALL_LOG"
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	releaseDir := filepath.Join(t.TempDir(), "release")
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "package-sonar-local.sh"), "v1.2.3", root, releaseDir)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GO_CALL_LOG="+callsLog)
	output, err := cmd.CombinedOutput()
	return sonarLocalPackageFixture{releaseDir: releaseDir, callsLog: callsLog, output: string(output), err: err}
}

func TestPackageSonarLocalScriptBuildsAllPlatforms(t *testing.T) {
	t.Parallel()
	fixture := runSonarLocalPackageFixture(t, "v1.2.3")
	if fixture.err != nil {
		t.Fatalf("package-sonar-local failed: %v\n%s", fixture.err, fixture.output)
	}
	if !strings.Contains(fixture.output, "Packaged standalone sonar-local assets for v1.2.3") {
		t.Fatalf("unexpected packaging output: %s", fixture.output)
	}
	platforms := []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"}
	for _, platform := range platforms {
		binary := "sonar-local"
		if strings.HasPrefix(platform, "windows-") {
			binary += ".exe"
		}
		archiveName := "sonar-local-v1.2.3-" + platform + ".tar.gz"
		archivePath := filepath.Join(fixture.releaseDir, archiveName)
		data, err := os.ReadFile(archivePath)
		if err != nil {
			t.Fatalf("read %s: %v", archiveName, err)
		}
		file, err := os.Open(archivePath)
		if err != nil {
			t.Fatal(err)
		}
		gzipReader, err := gzip.NewReader(file)
		if err != nil {
			t.Fatalf("gzip %s: %v", archiveName, err)
		}
		tarReader := tar.NewReader(gzipReader)
		header, err := tarReader.Next()
		if err != nil {
			t.Fatalf("read %s: %v", archiveName, err)
		}
		if header.Name != binary || header.Mode&0o111 == 0 {
			t.Fatalf("%s first entry = %s mode=%o, want executable %s", archiveName, header.Name, header.Mode, binary)
		}
		if _, err := tarReader.Next(); err != io.EOF {
			t.Fatalf("%s has unexpected extra entries: %v", archiveName, err)
		}
		gzipReader.Close()
		file.Close()

		checksum, err := os.ReadFile(archivePath + ".sha256")
		if err != nil {
			t.Fatalf("read checksum %s: %v", archiveName, err)
		}
		digest := sha256.Sum256(data)
		if !strings.Contains(string(checksum), hex.EncodeToString(digest[:])+"  "+archiveName) {
			t.Fatalf("checksum %s = %q", archiveName, checksum)
		}
	}
	calls, err := os.ReadFile(fixture.callsLog)
	if err != nil {
		t.Fatal(err)
	}
	gotTargets := strings.Fields(string(calls))
	wantTargets := []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"}
	if strings.Join(gotTargets, ",") != strings.Join(wantTargets, ",") {
		t.Fatalf("built targets = %v, want %v", gotTargets, wantTargets)
	}
}

func TestPackageSonarLocalScriptRejectsHostVersionMismatch(t *testing.T) {
	t.Parallel()
	fixture := runSonarLocalPackageFixture(t, "v9.9.9")
	if fixture.err == nil || !strings.Contains(fixture.output, "does not match v1.2.3") {
		t.Fatalf("expected host version mismatch failure: err=%v output=%s", fixture.err, fixture.output)
	}
}
