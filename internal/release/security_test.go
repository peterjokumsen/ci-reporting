package release

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTarGzArchiveEnforcesEntryAndSizeLimits(t *testing.T) {
	data := makeRawTarGz(t, []*tar.Header{
		{Name: "one.txt", Mode: 0o644, Size: 3},
		{Name: "two.txt", Mode: 0o644, Size: 3},
	})
	cases := []struct {
		name   string
		limits archiveLimits
		want   string
	}{
		{name: "entry count", limits: archiveLimits{maxEntries: 1, maxEntryBytes: 100, maxTotalBytes: 100}, want: "exceeds 1 entries"},
		{name: "entry size", limits: archiveLimits{maxEntries: 10, maxEntryBytes: 2, maxTotalBytes: 100}, want: "exceeds 2 bytes"},
		{name: "total size", limits: archiveLimits{maxEntries: 10, maxEntryBytes: 100, maxTotalBytes: 5}, want: "exceeds 5 bytes total"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readTarGzArchiveWithLimits(data, tc.limits)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("readTarGzArchiveWithLimits error = %v, want %q", err, tc.want)
			}
		})
	}
	if entries, err := readTarGzArchiveWithLimits(data, archiveLimits{maxEntries: 2, maxEntryBytes: 3, maxTotalBytes: 6}); err != nil || len(entries) != 2 {
		t.Fatalf("valid archive limits returned entries=%v err=%v", entries, err)
	}
}

func TestReadTarGzRejectsDuplicateDirectoryAndEmptyNames(t *testing.T) {
	duplicateDirs := makeRawTarGz(t, []*tar.Header{
		{Name: "assets/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "assets/", Typeflag: tar.TypeDir, Mode: 0o755},
	})
	if _, err := readTarGzArchive(duplicateDirs); err == nil || !strings.Contains(err.Error(), "duplicate archive entry") {
		t.Fatalf("duplicate directory error = %v", err)
	}
	emptyName := makeRawTarGz(t, []*tar.Header{{Name: "   ", Mode: 0o644, Size: 0}})
	if _, err := readTarGzArchive(emptyName); err == nil || !strings.Contains(err.Error(), "unsafe archive entry") {
		t.Fatalf("empty name error = %v", err)
	}
}

func TestLoadAndVerifyLocalAssetsRejectsSymlinksAndExtraCLIEntries(t *testing.T) {
	tag := "v1.2.3"
	t.Run("symlinked expected asset", func(t *testing.T) {
		dir, assets := stagedAssets(t, tag)
		viewer := viewerArchiveName(tag)
		realPath := filepath.Join(t.TempDir(), viewer)
		if err := os.WriteFile(realPath, assets[viewer], 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, viewer)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realPath, filepath.Join(dir, viewer)); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadAndVerifyLocalAssets(context.Background(), tag, dir); err == nil || !strings.Contains(err.Error(), "non-symlink") {
			t.Fatalf("LoadAndVerifyLocalAssets error = %v, want symlink rejection", err)
		}
	})
	t.Run("extra cli archive entry", func(t *testing.T) {
		assets := validReleaseAssets(t, tag)
		cli := cliArchiveName(tag)
		archive := makeTarGz(t, map[string]struct {
			Data string
			Mode int64
		}{
			"ci-report": {Data: "#!/bin/sh\necho 'ci-report " + tag + "'\n", Mode: 0o755},
			"extra":     {Data: "unexpected"},
		})
		replaceArchiveWithChecksum(t, assets, cli, archive)
		if err := verifyAssetSet(context.Background(), tag, assets); err == nil || !strings.Contains(err.Error(), "must contain only ci-report") {
			t.Fatalf("verifyAssetSet error = %v, want extra CLI entry rejection", err)
		}
	})
}

func TestClientBlocksUntrustedHostsAndRedactsResponseSecrets(t *testing.T) {
	t.Run("untrusted absolute url", func(t *testing.T) {
		client, err := NewClient(testRepo, "super-secret-token")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.resolveURL("https://evil.example/upload"); err == nil || !strings.Contains(err.Error(), "untrusted host") {
			t.Fatalf("resolveURL error = %v, want untrusted host rejection", err)
		}
		if _, err := client.resolveURL("https://user:pass@api.github.com/x"); err == nil || !strings.Contains(err.Error(), "URL credentials") {
			t.Fatalf("resolveURL error = %v, want userinfo rejection", err)
		}
		if _, err := client.resolveURL("https://uploads.github.com/repos/o/r/releases/1/assets"); err != nil {
			t.Fatalf("uploads.github.com should be allowed: %v", err)
		}
	})
	t.Run("malicious upload url does not receive token", func(t *testing.T) {
		m := newMockGitHub(t)
		client := newTestClient(t, m, nil)
		release := &Release{ID: 42, UploadURL: "https://evil.example/uploads{?name,label}"}
		_, err := client.UploadAsset(context.Background(), release, "asset.bin", []byte("data"))
		if err == nil || !strings.Contains(err.Error(), "untrusted host") {
			t.Fatalf("UploadAsset error = %v, want untrusted host rejection", err)
		}
		if strings.Contains(err.Error(), "test-secret-token-value") {
			t.Fatal("upload error leaked token")
		}
	})
	t.Run("response message cannot echo token", func(t *testing.T) {
		m := newMockGitHub(t)
		m.addFault("GET", "/repos/"+testRepo+"/releases/500898224", 403, `{"message":"echo test-secret-token-value"}`)
		client := newTestClient(t, m, nil)
		_, err := Resolve(context.Background(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if err == nil || strings.Contains(err.Error(), "test-secret-token-value") || !strings.Contains(err.Error(), "[redacted]") {
			t.Fatalf("Resolve error = %v, want redacted secret", err)
		}
	})
	t.Run("limited response reader rejects overflow", func(t *testing.T) {
		if _, err := readLimited(bytes.NewReader([]byte("12345")), 4); err == nil || !strings.Contains(err.Error(), "exceeds 4 bytes") {
			t.Fatalf("readLimited error = %v", err)
		}
		if data, err := readLimited(bytes.NewReader([]byte("1234")), 4); err != nil || string(data) != "1234" {
			t.Fatalf("readLimited boundary = %q, %v", data, err)
		}
		if got, err := readLimited(strings.NewReader("abc"), 0); err != nil || got == nil {
			t.Fatalf("readLimited unbounded = %v, %v", got, err)
		}
	})
}

func TestVerifyRemoteAssetsRejectsTruncatedDownload(t *testing.T) {
	m := newMockGitHub(t)
	setupValidRelease(m, testReleaseID, "v1.2.3", testSHA, false)
	assets := validReleaseAssets(t, "v1.2.3")
	viewer := viewerArchiveName("v1.2.3")
	asset := m.addAsset(testReleaseID, viewer, assets[viewer], "uploaded")
	asset.SizeOverride = int64(len(assets[viewer]) + 1)
	for _, name := range assetNames("v1.2.3")[1:] {
		m.addAsset(testReleaseID, name, assets[name], "uploaded")
	}
	client := newTestClient(t, m, nil)
	release, err := client.GetReleaseByID(context.Background(), testReleaseID)
	if err != nil {
		t.Fatal(err)
	}
	err = verifyRemoteAssets(context.Background(), client, release, "v1.2.3", nil)
	if err == nil || !strings.Contains(err.Error(), "is incomplete") {
		t.Fatalf("verifyRemoteAssets error = %v, want incomplete asset rejection", err)
	}
}

func TestReadTarGzFuzzSeeds(t *testing.T) {
	// Ensure malformed compressed input never panics through the public verifier.
	for _, data := range [][]byte{nil, []byte("not gzip"), []byte{0x1f, 0x8b, 0x08, 0x00}} {
		if _, err := readTarGzArchive(data); err == nil {
			t.Fatalf("expected error for malformed archive %v", data)
		}
	}
}
