package release

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	mismatchAssets := validReleaseAssets(t, tag)
	archiveName := sonarLocalArchiveName(tag, platform)
	mismatchScript := "#!/bin/sh\necho 'sonar-local v9.9.9'\n"
	mismatch := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{binaryName: {Data: mismatchScript, Mode: 0o755}})
	mismatchAssets[archiveName] = mismatch
	mismatchAssets[archiveName+checksumSuffix] = []byte(sha256Hex(mismatch) + "  " + archiveName + "\n")
	mismatchDir := writeAssetsDir(t, mismatchAssets)
	if err := VerifyLocalSonarLocalExecution(context.Background(), tag, mismatchDir); err == nil || !strings.Contains(err.Error(), `printed "sonar-local v9.9.9"`) {
		t.Fatalf("version mismatch error = %v", err)
	}

	// Missing help usage fails closed.
	helpAssets := validReleaseAssets(t, tag)
	badHelpScript := "#!/bin/sh\nif [ \"${1:-}\" = \"--version\" ]; then echo 'sonar-local " + tag + "'; else echo 'no usage'; fi\n"
	badHelp := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{binaryName: {Data: badHelpScript, Mode: 0o755}})
	helpAssets[archiveName] = badHelp
	helpAssets[archiveName+checksumSuffix] = []byte(sha256Hex(badHelp) + "  " + archiveName + "\n")
	helpDir := writeAssetsDir(t, helpAssets)
	if err := VerifyLocalSonarLocalExecution(context.Background(), tag, helpDir); err == nil || !strings.Contains(err.Error(), "missing usage") {
		t.Fatalf("bad help error = %v", err)
	}

	// Symlinked host archive is rejected.
	symlinkDir := writeAssetsDir(t, assets)
	hostPath := filepath.Join(symlinkDir, archiveName)
	realPath := filepath.Join(t.TempDir(), archiveName)
	if err := os.WriteFile(realPath, assets[archiveName], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hostPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, hostPath); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLocalSonarLocalExecution(context.Background(), tag, symlinkDir); err == nil || !strings.Contains(err.Error(), "non-symlink") {
		t.Fatalf("symlink error = %v", err)
	}
}
