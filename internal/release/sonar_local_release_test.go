package release

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Historical standalone assets remain verifiable for v0.7.0/v0.8.0 releases;
// future releases publish only the four ci-report assets.
func TestSonarLocalReleaseAssetsMetadataAndIsolatedExecution(t *testing.T) {
	t.Parallel()
	tag := "v1.2.3"
	assets := validReleaseAssets(t, tag)
	names := assetNames(tag)
	if len(names) != 14 {
		t.Fatalf("asset count = %d, want 14", len(names))
	}
	for _, platform := range sonarLocalPlatforms {
		name := sonarLocalArchiveName(tag, platform)
		if _, ok := assets[name]; !ok {
			t.Fatalf("missing sonar-local archive %s", name)
		}
		if _, ok := assets[name+checksumSuffix]; !ok {
			t.Fatalf("missing sonar-local checksum %s", name)
		}
	}
	dir := writeAssetsDir(t, assets)
	if _, err := LoadAndVerifyLocalAssets(context.Background(), tag, dir); err != nil {
		t.Fatalf("full release asset set failed verification: %v", err)
	}
	if err := VerifyLocalSonarLocalExecution(context.Background(), tag, dir); err != nil {
		t.Fatalf("sonar-local isolated execution failed: %v", err)
	}
	if err := VerifyLocalSonarLocalExecution(context.Background(), "bad", dir); err == nil {
		t.Fatal("invalid tag should fail")
	}
	if err := VerifyLocalSonarLocalExecution(context.Background(), tag, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing archive should fail")
	}

	platform, binaryName, err := localSonarLocalPlatform()
	if err != nil {
		t.Fatal(err)
	}
	if platform == "" || binaryName == "" {
		t.Fatal("host platform mapping is empty")
	}
	if _, _, err := sonarLocalPlatformFor("plan9", "amd64"); err == nil {
		t.Fatal("unsupported platform should fail")
	}

	// Version mismatch fails closed without exposing inherited credentials.
	mismatchDir := t.TempDir()
	mismatchBinary := filepath.Join(mismatchDir, binaryName)
	if err := os.WriteFile(mismatchBinary, []byte("#!/bin/sh\necho 'sonar-local v9.9.9'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runIsolatedSonarLocalCheck(context.Background(), tag, mismatchBinary, mismatchDir); err == nil || !strings.Contains(err.Error(), `printed "sonar-local v9.9.9"`) {
		t.Fatalf("version mismatch error = %v", err)
	}

	// Missing help usage fails closed.
	helpDir := t.TempDir()
	helpBinary := filepath.Join(helpDir, binaryName)
	badHelpScript := "#!/bin/sh\nif [ \"${1:-}\" = \"--version\" ]; then echo 'sonar-local " + tag + "'; else echo 'no usage'; fi\n"
	if err := os.WriteFile(helpBinary, []byte(badHelpScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runIsolatedSonarLocalCheck(context.Background(), tag, helpBinary, helpDir); err == nil || !strings.Contains(err.Error(), "missing usage") {
		t.Fatalf("bad help error = %v", err)
	}

	// Symlinked host archive is rejected.
	archiveName := sonarLocalArchiveName(tag, platform)
	symlinkDir := t.TempDir()
	hostPath := filepath.Join(symlinkDir, archiveName)
	realPath := filepath.Join(t.TempDir(), archiveName)
	if err := os.WriteFile(realPath, []byte("archive"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, hostPath); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLocalSonarLocalExecution(context.Background(), tag, symlinkDir); err == nil || !strings.Contains(err.Error(), "non-symlink") {
		t.Fatalf("symlink error = %v", err)
	}
}
