package release

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stagedAssets(t *testing.T, tag string) (string, map[string][]byte) {
	t.Helper()
	assets := validReleaseAssets(t, tag)
	return writeAssetsDir(t, assets), assets
}

func stagedLegacyAssets(t *testing.T, tag string) (string, map[string][]byte) {
	t.Helper()
	assets := legacyReleaseAssets(t, tag)
	return writeAssetsDir(t, assets), assets
}

func publishOptions(id int64, tag, sha, dir string) PublishOptions {
	return PublishOptions{Mode: ModePublishExisting, ReleaseID: id, Tag: tag, SHA: sha, AssetsDir: dir}
}

func assetByName(release *mockRelease, name string) []*mockAsset {
	var matches []*mockAsset
	for _, asset := range release.Assets {
		if asset.Name == name {
			matches = append(matches, asset)
		}
	}
	return matches
}

func regenerateViewerAssets(t *testing.T, assets map[string][]byte, tag, versionJSON string) {
	t.Helper()
	viewerName := viewerArchiveName(tag)
	viewer := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{
		"./index.html":   {Data: "<html>viewer</html>"},
		"./version.json": {Data: versionJSON},
	})
	assets[viewerName] = viewer
	assets[viewerName+".sha256"] = []byte(sha256Hex(viewer) + "  " + viewerName + "\n")
}

func regenerateCLIAssets(t *testing.T, assets map[string][]byte, tag, versionLine string) {
	t.Helper()
	cliName := cliArchiveName(tag)
	script := "#!/bin/sh\necho '" + versionLine + "'\n"
	cli := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{
		"ci-report": {Data: script, Mode: 0o755},
	})
	assets[cliName] = cli
	assets[cliName+".sha256"] = []byte(sha256Hex(cli) + "  " + cliName + "\n")
}

func TestPublishDraftUploadsVerifiesAndPublishes(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
	dir, assets := stagedLegacyAssets(t, "v1.2.3")
	client := newTestClient(t, m, nil)
	var out bytes.Buffer
	opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
	opts.Out = &out
	if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
		t.Fatalf("Publish failed: %v\nlogs: %s", err, out.String())
	}
	release := m.releaseSnapshot(testReleaseID)
	if release.Draft || release.Prerelease {
		t.Fatalf("release flags after publish: draft=%t prerelease=%t", release.Draft, release.Prerelease)
	}
	if release.Body != "release notes" {
		t.Fatalf("release notes changed: %q", release.Body)
	}
	if len(release.Assets) != len(legacyAssetNames("v1.2.3")) {
		t.Fatalf("asset count = %d, want %d", len(release.Assets), len(legacyAssetNames("v1.2.3")))
	}
	for _, name := range legacyAssetNames("v1.2.3") {
		matches := assetByName(release, name)
		if len(matches) != 1 {
			t.Fatalf("asset %s count = %d, want 1", name, len(matches))
		}
		if !bytes.Equal(matches[0].Data, assets[name]) {
			t.Errorf("asset %s data differs from staged file", name)
		}
	}
	requests := m.requestsSnapshot()
	uploadCount := 0
	patchCount := 0
	for _, req := range requests {
		if req.Method == "POST" && strings.HasPrefix(req.Path, "/uploads/") {
			uploadCount++
		}
		if req.Method == "PATCH" && req.Path == "/repos/"+testRepo+"/releases/500898224" {
			patchCount++
			if !strings.Contains(string(req.Body), `"draft":false`) || !strings.Contains(string(req.Body), `"prerelease":false`) {
				t.Errorf("unexpected PATCH payload: %s", req.Body)
			}
		}
	}
	if uploadCount != len(legacyAssetNames("v1.2.3")) || patchCount != 1 {
		t.Fatalf("uploads=%d patches=%d, want %d and 1", uploadCount, patchCount, len(legacyAssetNames("v1.2.3")))
	}
	if !strings.Contains(out.String(), "Published release ID") || !strings.Contains(out.String(), "Verified remote asset") {
		t.Fatalf("expected actionable publish logs, got:\n%s", out.String())
	}
}

func TestPublishDuplicateDispatchAndAlreadyPublishedAreIdempotent(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
	dir, _ := stagedLegacyAssets(t, "v1.2.3")
	client := newTestClient(t, m, nil)
	opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
	if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	mutationsAfterFirst := m.mutationCounts()
	var out bytes.Buffer
	opts.Out = &out
	if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
		t.Fatalf("duplicate Publish failed: %v", err)
	}
	afterDuplicate := m.mutationCounts()
	for method, count := range mutationsAfterFirst {
		if afterDuplicate[method] != count {
			t.Fatalf("duplicate dispatch performed %s mutation: before=%d after=%d", method, count, afterDuplicate[method])
		}
	}
	if afterDuplicate["POST"] != len(legacyAssetNames("v1.2.3")) || afterDuplicate["PATCH"] != 1 || afterDuplicate["DELETE"] != 0 {
		t.Fatalf("unexpected mutation totals after duplicate dispatch: %v", afterDuplicate)
	}
	if !strings.Contains(out.String(), "Verified published release") {
		t.Fatalf("expected published verification log, got: %s", out.String())
	}
	// A stale plan that expected verify-published also succeeds without mutation.
	verifyOpts := opts
	verifyOpts.Mode = ModeVerifyPublished
	var verifyOut bytes.Buffer
	verifyOpts.Out = &verifyOut
	if err := Publish(fastAssetContext(t.Context()), client, verifyOpts); err != nil {
		t.Fatalf("verify mode failed: %v", err)
	}
	if got := m.mutationCounts(); got["PATCH"] != 1 {
		t.Fatalf("verify mode mutated published release: %v", got)
	}
	// A stale plan that expected a draft (publish-existing) still verifies an already published release.
	publishOpts := opts
	publishOpts.Mode = ModePublishExisting
	if err := Publish(fastAssetContext(t.Context()), client, publishOpts); err != nil {
		t.Fatalf("stale publish-existing plan on published release failed: %v", err)
	}
	if got := m.mutationCounts(); got["PATCH"] != 1 {
		t.Fatalf("stale plan mutated published release: %v", got)
	}
}

func TestPublishResumesPartialDraftAndSkipsVerifiedAssets(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
	dir, assets := stagedLegacyAssets(t, "v1.2.3")
	names := legacyAssetNames("v1.2.3")
	viewer, viewerChecksum, cli, cliChecksum := names[0], names[1], names[2], names[3]
	m.addAsset(testReleaseID, viewer, assets[viewer], "uploaded")
	m.addAsset(testReleaseID, viewerChecksum, []byte("stale checksum"), "uploaded")
	m.addAsset(testReleaseID, cli, assets[cli], "starter")
	// cli checksum is missing entirely.
	client := newTestClient(t, m, nil)
	var out bytes.Buffer
	opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
	opts.Out = &out
	if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
		t.Fatalf("Publish failed: %v\nlogs: %s", err, out.String())
	}
	release := m.releaseSnapshot(testReleaseID)
	if release.Draft || len(release.Assets) != len(legacyAssetNames("v1.2.3")) {
		t.Fatalf("unexpected final release: draft=%t assets=%d", release.Draft, len(release.Assets))
	}
	for _, name := range names {
		matches := assetByName(release, name)
		if len(matches) != 1 || !bytes.Equal(matches[0].Data, assets[name]) {
			t.Fatalf("asset %s was not reconciled correctly", name)
		}
	}
	deletes, uploads := 0, 0
	for _, req := range m.requestsSnapshot() {
		if req.Method == "DELETE" {
			deletes++
		}
		if req.Method == "POST" && strings.HasPrefix(req.Path, "/uploads/") {
			uploads++
		}
	}
	if deletes != 2 || uploads != len(names)-1 {
		t.Fatalf("deletes=%d uploads=%d, want 2 deletes and %d uploads", deletes, uploads, len(names)-1)
	}
	if !strings.Contains(out.String(), "skipping upload") || !strings.Contains(out.String(), "incomplete state") || !strings.Contains(out.String(), "replacing") {
		t.Fatalf("expected reconciliation logs, got:\n%s", out.String())
	}
	_ = cliChecksum
}

func TestPublishDraftWithAllVerifiedAssetsSkipsUploads(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
	dir, assets := stagedLegacyAssets(t, "v1.2.3")
	for _, name := range legacyAssetNames("v1.2.3") {
		m.addAsset(testReleaseID, name, assets[name], "uploaded")
	}
	client := newTestClient(t, m, nil)
	if err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir)); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	counts := m.mutationCounts()
	if counts["POST"] != 0 || counts["DELETE"] != 0 || counts["PATCH"] != 1 {
		t.Fatalf("unexpected mutations when all assets already exist: %v", counts)
	}
}

func TestPublishDraftCleansDuplicateAssetsAndRejectsUnexpectedAssets(t *testing.T) {
	t.Parallel()
	t.Run("duplicates on draft are reconciled", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, assets := stagedLegacyAssets(t, "v1.2.3")
		names := legacyAssetNames("v1.2.3")
		m.addAsset(testReleaseID, names[0], assets[names[0]], "uploaded")
		m.addAsset(testReleaseID, names[0], []byte("duplicate stale data"), "uploaded")
		for _, name := range names[1:] {
			m.addAsset(testReleaseID, name, assets[name], "uploaded")
		}
		client := newTestClient(t, m, nil)
		var out bytes.Buffer
		opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
		opts.Out = &out
		if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
			t.Fatalf("Publish failed: %v\nlogs: %s", err, out.String())
		}
		release := m.releaseSnapshot(testReleaseID)
		if len(release.Assets) != len(legacyAssetNames("v1.2.3")) {
			t.Fatalf("duplicate draft assets were not cleaned: %d", len(release.Assets))
		}
		if !strings.Contains(out.String(), "Removing duplicate draft asset") {
			t.Fatalf("expected duplicate cleanup log, got: %s", out.String())
		}
	})
	t.Run("unexpected asset fails closed before mutation", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		m.addAsset(testReleaseID, "unexpected.txt", []byte("x"), "uploaded")
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "unexpected asset") {
			t.Fatalf("Publish error = %v, want unexpected asset failure", err)
		}
		if counts := m.mutationCounts(); counts["DELETE"] != 0 || counts["PATCH"] != 0 || counts["POST"] != 0 {
			t.Fatalf("unexpected asset caused mutations: %v", counts)
		}
		if !m.releaseSnapshot(testReleaseID).Draft {
			t.Fatal("release should remain draft")
		}
	})
}

func TestPublishPublishedReleaseFailsClosedOnInvalidAssets(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*testing.T, map[string][]byte, map[string][]byte)
		want   string
	}{
		{
			name: "missing asset",
			mutate: func(t *testing.T, _ map[string][]byte, _ map[string][]byte) {
				// Handled by removing an asset before adding to mock.
			},
			want: "missing required asset",
		},
		{
			name:   "duplicate asset",
			mutate: func(t *testing.T, _ map[string][]byte, _ map[string][]byte) {},
			want:   "duplicate asset",
		},
		{
			name:   "partial asset size",
			mutate: func(t *testing.T, _ map[string][]byte, _ map[string][]byte) {},
			want:   "is incomplete",
		},
		{
			name: "checksum mismatch",
			mutate: func(t *testing.T, _ map[string][]byte, assets map[string][]byte) {
				assets[viewerArchiveName("v1.2.3")] = append([]byte(nil), assets[viewerArchiveName("v1.2.3")]...)
				assets[viewerArchiveName("v1.2.3")][0] ^= 0xff
			},
			want: "checksum mismatch",
		},
		{
			name: "viewer version mismatch",
			mutate: func(t *testing.T, _ map[string][]byte, assets map[string][]byte) {
				regenerateViewerAssets(t, assets, "v1.2.3", `{"version":"v9.9.9","manifestSchemaVersion":1}`)
			},
			want: "does not match release tag",
		},
		{
			name: "viewer schema mismatch",
			mutate: func(t *testing.T, _ map[string][]byte, assets map[string][]byte) {
				regenerateViewerAssets(t, assets, "v1.2.3", `{"version":"v1.2.3","manifestSchemaVersion":2}`)
			},
			want: "manifestSchemaVersion is 2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newMockGitHub(t)
			setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, false)
			dir, assets := stagedLegacyAssets(t, "v1.2.3")
			if tc.name == "checksum mismatch" || tc.name == "viewer version mismatch" || tc.name == "viewer schema mismatch" {
				tc.mutate(t, nil, assets)
			}
			names := legacyAssetNames("v1.2.3")
			switch tc.name {
			case "missing asset":
				for _, name := range names[:3] {
					m.addAsset(testReleaseID, name, assets[name], "uploaded")
				}
			case "duplicate asset":
				for _, name := range names {
					m.addAsset(testReleaseID, name, assets[name], "uploaded")
				}
				m.addAsset(testReleaseID, names[0], assets[names[0]], "uploaded")
			case "partial asset size":
				asset := m.addAsset(testReleaseID, names[0], assets[names[0]], "uploaded")
				asset.SizeOverride = int64(len(assets[names[0]]) + 5)
				for _, name := range names[1:] {
					m.addAsset(testReleaseID, name, assets[name], "uploaded")
				}
			default:
				for _, name := range names {
					m.addAsset(testReleaseID, name, assets[name], "uploaded")
				}
			}
			client := newTestClient(t, m, nil)
			opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
			opts.Mode = ModeVerifyPublished
			err := Publish(t.Context(), client, opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Publish error = %v, want containing %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), "refusing to modify published assets") {
				t.Fatalf("error should state published assets are not modified: %v", err)
			}
			for method, count := range m.mutationCounts() {
				if count != 0 {
					t.Fatalf("published release verification performed %s mutation (%d)", method, count)
				}
			}
		})
	}
}

func TestPublishRejectsInvalidLocalAssetsBeforeRemoteMutation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*testing.T, map[string][]byte) []byte
		want   string
	}{
		{
			name: "missing file",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				delete(assets, cliArchiveName("v1.2.3"))
				return nil
			},
			want: "failed to read staged release asset",
		},
		{
			name: "unexpected file",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				assets["extra.txt"] = []byte("x")
				return nil
			},
			want: "unexpected file in staged release assets",
		},
		{
			name: "checksum filename mismatch",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				assets[viewerArchiveName("v1.2.3")+".sha256"] = []byte(strings.Repeat("0", 64) + "  other.tar.gz\n")
				return nil
			},
			want: "checksum references",
		},
		{
			name: "checksum digest mismatch",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				assets[cliArchiveName("v1.2.3")+".sha256"] = []byte(strings.Repeat("0", 64) + "  " + cliArchiveName("v1.2.3") + "\n")
				return nil
			},
			want: "checksum mismatch",
		},
		{
			name: "malformed checksum",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				assets[viewerArchiveName("v1.2.3")+".sha256"] = []byte("not a checksum\n")
				return nil
			},
			want: "invalid checksum file",
		},
		{
			name: "viewer missing version",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				viewer := makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"./index.html": {Data: "<html>viewer</html>"}})
				name := viewerArchiveName("v1.2.3")
				assets[name] = viewer
				assets[name+".sha256"] = []byte(sha256Hex(viewer) + "  " + name + "\n")
				return nil
			},
			want: "missing version.json",
		},
		{
			name: "viewer wrong version",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				regenerateViewerAssets(t, assets, "v1.2.3", `{"version":"v9.9.9","manifestSchemaVersion":1}`)
				return nil
			},
			want: "does not match release tag",
		},
		{
			name: "viewer schema mismatch",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				regenerateViewerAssets(t, assets, "v1.2.3", `{"version":"v1.2.3","manifestSchemaVersion":2}`)
				return nil
			},
			want: "manifestSchemaVersion is 2",
		},
		{
			name: "cli not executable",
			mutate: func(t *testing.T, assets map[string][]byte) []byte {
				name := cliArchiveName("v1.2.3")
				cli := makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"ci-report": {Data: "#!/bin/sh\necho 'ci-report v1.2.3'\n", Mode: 0o644}})
				assets[name] = cli
				assets[name+".sha256"] = []byte(sha256Hex(cli) + "  " + name + "\n")
				return nil
			},
			want: "not executable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newMockGitHub(t)
			setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
			assets := legacyReleaseAssets(t, "v1.2.3")
			tc.mutate(t, assets)
			dir := t.TempDir()
			for name, data := range assets {
				if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			client := newTestClient(t, m, nil)
			err := Publish(t.Context(), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Publish error = %v, want containing %q", err, tc.want)
			}
			if mutations := m.mutationCounts(); len(mutations) != 0 {
				t.Fatalf("invalid local assets must fail before remote mutation: %v", mutations)
			}
			for _, request := range m.requestsSnapshot() {
				if request.Method != http.MethodGet {
					t.Fatalf("invalid local assets must not perform non-GET request: %s %s", request.Method, request.Path)
				}
			}
			if !m.releaseSnapshot(testReleaseID).Draft {
				t.Fatal("release should remain draft")
			}
		})
	}
}

func TestPublishRejectsStaleOrConcurrentlyChangedState(t *testing.T) {
	t.Parallel()
	t.Run("tag moved before publish", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		m.setLightweightTag("v1.2.3", testOtherSHA)
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "points to commit") {
			t.Fatalf("Publish error = %v, want tag mismatch", err)
		}
		if m.mutationCounts()["POST"] != 0 || m.mutationCounts()["PATCH"] != 0 {
			t.Fatalf("stale tag should not mutate: %v", m.mutationCounts())
		}
		if !m.releaseSnapshot(testReleaseID).Draft {
			t.Fatal("release should remain draft")
		}
	})
	t.Run("tag moves after uploads before finalization", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		uploads := 0
		m.after = func(method, path string) {
			if method != "POST" || !strings.HasPrefix(path, "/uploads/") {
				return
			}
			m.mu.Lock()
			uploads++
			if uploads == len(legacyAssetNames("v1.2.3")) {
				m.tags["v1.2.3"] = mockTag{Type: "commit", SHA: testOtherSHA}
			}
			m.mu.Unlock()
		}
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "state changed before publishing") {
			t.Fatalf("Publish error = %v, want stale state rejection", err)
		}
		release := m.releaseSnapshot(testReleaseID)
		if !release.Draft {
			t.Fatal("release must stay draft when tag changes")
		}
		if len(assetByName(release, legacyAssetNames("v1.2.3")[0])) == 0 {
			t.Fatal("uploaded draft assets should remain recoverable")
		}
		if m.mutationCounts()["PATCH"] != 0 {
			t.Fatal("release must not be published after tag moved")
		}
	})
	t.Run("release published concurrently with incomplete assets fails closed", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		marked := false
		m.after = func(method, path string) {
			if method == "POST" && strings.HasPrefix(path, "/uploads/") && !marked {
				marked = true
				m.mu.Lock()
				m.releases[testReleaseID].Draft = false
				m.mu.Unlock()
			}
		}
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "refusing to modify published assets") {
			t.Fatalf("Publish error = %v, want published asset verification failure", err)
		}
		if m.mutationCounts()["PATCH"] != 0 || m.mutationCounts()["DELETE"] != 0 {
			t.Fatalf("must not mutate concurrently published release: %v", m.mutationCounts())
		}
	})
	t.Run("verify mode fails if release reverted to draft", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		client := newTestClient(t, m, nil)
		opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
		opts.Mode = ModeVerifyPublished
		err := Publish(fastAssetContext(t.Context()), client, opts)
		if err == nil || !strings.Contains(err.Error(), "expected published release, found draft") {
			t.Fatalf("Publish error = %v, want state changed error", err)
		}
		if m.mutationCounts()["PATCH"] != 0 || m.mutationCounts()["POST"] != 0 {
			t.Fatalf("verify mode must not mutate: %v", m.mutationCounts())
		}
	})
}

func TestPublishRejectsMissingOrInvalidExistingRelease(t *testing.T) {
	t.Parallel()
	t.Run("missing release id", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(t.Context()), client, publishOptions(999, "v1.2.3", testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "release ID 999 was not found") {
			t.Fatalf("Publish error = %v, want missing release error", err)
		}
		if len(m.mutationCounts()) != 0 {
			t.Fatalf("missing release should not mutate: %v", m.mutationCounts())
		}
	})
	t.Run("invalid release metadata", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		m.releases[testReleaseID].TagName = "v9.9.9"
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "does not match expected tag") {
			t.Fatalf("Publish error = %v, want tag mismatch", err)
		}
		if len(m.mutationCounts()) != 0 {
			t.Fatalf("invalid release should not mutate: %v", m.mutationCounts())
		}
	})
}

func TestPublishManualPrereleaseCreateResumeAndVerification(t *testing.T) {
	t.Parallel()
	t.Run("create checks no orphan tag or unstable commit", func(t *testing.T) {
		t.Parallel()
		tag := "v0.3.0-rc.1"
		t.Run("tag appears without release", func(t *testing.T) {
			t.Parallel()
			m := newMockGitHub(t)
			m.legacySource[testSHA] = true
			m.setLightweightTag(tag, testSHA)
			m.setCompare(testSHA, "main", "ahead")
			m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
			dir, _ := stagedLegacyAssets(t, tag)
			client := newTestClient(t, m, nil)
			opts := PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir}
			err := Publish(fastAssetContext(t.Context()), client, opts)
			if err == nil || !strings.Contains(err.Error(), "without a release") {
				t.Fatalf("Publish error = %v, want orphan tag rejection", err)
			}
			if len(m.mutationCounts()) != 0 {
				t.Fatalf("orphan tag should not mutate: %v", m.mutationCounts())
			}
		})
		t.Run("dispatch commit not on main", func(t *testing.T) {
			t.Parallel()
			m := newMockGitHub(t)
			m.legacySource[testSHA] = true
			m.setCompare(testSHA, "main", "diverged")
			m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
			dir, _ := stagedLegacyAssets(t, tag)
			client := newTestClient(t, m, nil)
			opts := PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir}
			err := Publish(fastAssetContext(t.Context()), client, opts)
			if err == nil || !strings.Contains(err.Error(), "is not contained on main") {
				t.Fatalf("Publish error = %v, want main ancestry failure", err)
			}
			if len(m.mutationCounts()) != 0 {
				t.Fatalf("off-main commit should not mutate: %v", m.mutationCounts())
			}
		})
	})

	tag := "v0.2.0-rc.1"
	t.Run("creates draft prerelease then publishes", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		m.setCompare(testSHA, "main", "ahead")
		m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
		dir, _ := stagedLegacyAssets(t, tag)
		client := newTestClient(t, m, nil)
		var out bytes.Buffer
		opts := PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir, Out: &out}
		if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
			t.Fatalf("Publish failed: %v\nlogs: %s", err, out.String())
		}
		var created *mockRelease
		for _, release := range m.releases {
			if release.TagName == tag {
				created = release
			}
		}
		if created == nil {
			t.Fatal("prerelease was not created")
		}
		if created.Draft || !created.Prerelease || created.ID <= 0 {
			t.Fatalf("unexpected prerelease state: draft=%t prerelease=%t id=%d", created.Draft, created.Prerelease, created.ID)
		}
		if created.Body != "generated release notes" {
			t.Fatalf("expected generated release notes, got %q", created.Body)
		}
		if len(created.Assets) != len(legacyAssetNames(tag)) {
			t.Fatalf("asset count = %d, want %d", len(created.Assets), len(legacyAssetNames(tag)))
		}
		if tagRef, ok := m.tags[tag]; !ok || tagRef.SHA != testSHA {
			t.Fatalf("tag was not created at target commit: %+v", m.tags[tag])
		}
		var createBody map[string]any
		for _, req := range m.requestsSnapshot() {
			if req.Method == "POST" && req.Path == "/repos/"+testRepo+"/releases" {
				if err := json.Unmarshal(req.Body, &createBody); err != nil {
					t.Fatal(err)
				}
			}
		}
		for key, want := range map[string]any{"tag_name": tag, "target_commitish": testSHA, "name": tag, "draft": true, "prerelease": true, "generate_release_notes": true} {
			if createBody[key] != want {
				t.Errorf("create release %s = %#v, want %#v", key, createBody[key], want)
			}
		}
	})
	t.Run("resumes existing prerelease draft without creating duplicate release", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		m.releases[testReleaseID].Prerelease = true
		dir, _ := stagedLegacyAssets(t, tag)
		client := newTestClient(t, m, nil)
		opts := PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir}
		if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
			t.Fatalf("Publish failed: %v", err)
		}
		createCount := 0
		for _, req := range m.requestsSnapshot() {
			if req.Method == "POST" && req.Path == "/repos/"+testRepo+"/releases" {
				createCount++
			}
		}
		if createCount != 0 {
			t.Fatalf("duplicate release creation attempted: %d", createCount)
		}
		if m.releaseSnapshot(testReleaseID).Draft {
			t.Fatal("expected draft prerelease to be published")
		}
	})
	t.Run("verifies existing published prerelease without mutation", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, false)
		m.releases[testReleaseID].Prerelease = true
		_, assets := stagedLegacyAssets(t, tag)
		for _, name := range legacyAssetNames(tag) {
			m.addAsset(testReleaseID, name, assets[name], "uploaded")
		}
		dir := writeAssetsDir(t, assets)
		client := newTestClient(t, m, nil)
		opts := PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir}
		if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
			t.Fatalf("Publish failed: %v", err)
		}
		for method, count := range m.mutationCounts() {
			if count != 0 {
				t.Fatalf("published prerelease verification mutated %s (%d)", method, count)
			}
		}
	})
	t.Run("inconsistent existing prerelease fails closed", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		m.releases[testReleaseID].Prerelease = true
		m.releases[testReleaseID].TargetCommitish = testOtherSHA
		dir, _ := stagedLegacyAssets(t, tag)
		client := newTestClient(t, m, nil)
		opts := PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir}
		err := Publish(fastAssetContext(t.Context()), client, opts)
		if err == nil || !strings.Contains(err.Error(), "inconsistent state") {
			t.Fatalf("Publish error = %v, want inconsistent existing release error", err)
		}
		if m.mutationCounts()["PATCH"] != 0 || m.mutationCounts()["POST"] != 0 {
			t.Fatalf("inconsistent release should not be mutated: %v", m.mutationCounts())
		}
	})
	t.Run("create race discovers release created concurrently", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		m.setCompare(testSHA, "main", "ahead")
		m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
		dir, _ := stagedLegacyAssets(t, tag)
		raced := false
		m.after = func(method, path string) {
			if method != "GET" || !strings.HasSuffix(path, "/git/ref/tags/"+tag) || raced {
				return
			}
			raced = true
			m.mu.Lock()
			m.releases[777] = &mockRelease{ID: 777, TagName: tag, Name: tag, Draft: true, Prerelease: true, TargetCommitish: testSHA}
			m.tags[tag] = mockTag{Type: "commit", SHA: testSHA}
			m.mu.Unlock()
		}
		client := newTestClient(t, m, nil)
		opts := PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir}
		if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
			t.Fatalf("Publish failed: %v", err)
		}
		createFailures := 0
		for _, req := range m.requestsSnapshot() {
			if req.Method == "POST" && req.Path == "/repos/"+testRepo+"/releases" {
				createFailures++
			}
		}
		if createFailures != 1 {
			t.Fatalf("expected one create attempt before conflict discovery, got %d", createFailures)
		}
		if m.releaseSnapshot(777).Draft {
			t.Fatal("discovered raced release should be published")
		}
		if m.releaseSnapshot(testReleaseID) != nil {
			t.Fatal("should not create a duplicate release")
		}
	})
	t.Run("option validation rejects invalid combinations", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		client := newTestClient(t, m, nil)
		cases := []struct {
			name string
			opts PublishOptions
			want string
		}{
			{"stable create", PublishOptions{Mode: ModeCreatePrerelease, Tag: "v1.2.3", SHA: testSHA, AssetsDir: "/tmp"}, "requires a pre-release tag"},
			{"create with id", PublishOptions{Mode: ModeCreatePrerelease, ReleaseID: 1, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: "/tmp"}, "must not specify release_id"},
			{"publish without id", PublishOptions{Mode: ModePublishExisting, Tag: "v1.2.3", SHA: testSHA, AssetsDir: "/tmp"}, "requires a positive immutable release_id"},
			{"prerelease flag mismatch", PublishOptions{Mode: ModePublishExisting, ReleaseID: 1, Tag: "v1.2.3", SHA: testSHA, Prerelease: true, AssetsDir: "/tmp"}, "inconsistent with tag"},
			{"invalid sha", PublishOptions{Mode: ModePublishExisting, ReleaseID: 1, Tag: "v1.2.3", SHA: "nope", AssetsDir: "/tmp"}, "valid 40-character lowercase commit SHA"},
			{"invalid tag", PublishOptions{Mode: ModePublishExisting, ReleaseID: 1, Tag: "latest", SHA: testSHA, AssetsDir: "/tmp"}, "invalid release tag"},
			{"missing assets dir", PublishOptions{Mode: ModePublishExisting, ReleaseID: 1, Tag: "v1.2.3", SHA: testSHA}, "requires an assets directory"},
			{"unsupported mode", PublishOptions{Mode: "other", ReleaseID: 1, Tag: "v1.2.3", SHA: testSHA, AssetsDir: "/tmp"}, "unsupported publish mode"},
		}
		for _, tc := range cases {
			err := Publish(fastAssetContext(t.Context()), client, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: error = %v, want containing %q", tc.name, err, tc.want)
			}
		}
		if len(m.requestsSnapshot()) != 0 {
			t.Fatalf("invalid options should not call API: %v", requestPaths(m.requestsSnapshot()))
		}
	})
}

func TestPublishRetriesOnlyTransientFailures(t *testing.T) {
	t.Parallel()
	uploadPath := func(id int64) string { return fmt.Sprintf("/uploads/releases/%d/assets", id) }
	releasePath := "/repos/" + testRepo + "/releases/500898224"

	t.Run("transient upload retries and succeeds", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		m.addFault("POST", uploadPath(testReleaseID), 500, `{"message":"temporary failure"}`)
		client := newTestClient(t, m, nil)
		if err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir)); err != nil {
			t.Fatalf("Publish failed: %v", err)
		}
		attempts := 0
		for _, req := range m.requestsSnapshot() {
			if req.Method == "POST" && req.Path == uploadPath(testReleaseID) {
				attempts++
			}
		}
		if attempts < 2 {
			t.Fatalf("expected upload retry, attempts=%d", attempts)
		}
		if m.releaseSnapshot(testReleaseID).Draft {
			t.Fatal("release should be published after retry")
		}
	})
	t.Run("persistent upload transient failure leaves recoverable draft", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		for range 3 {
			m.addFault("POST", uploadPath(testReleaseID), 503, `{"message":"unavailable"}`)
		}
		client := newTestClient(t, m, nil)
		client.MaxAttempts = 3
		var out bytes.Buffer
		opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
		opts.Out = &out
		err := Publish(fastAssetContext(t.Context()), client, opts)
		if err == nil || !strings.Contains(err.Error(), "failed to upload asset") {
			t.Fatalf("Publish error = %v, want upload failure", err)
		}
		if !m.releaseSnapshot(testReleaseID).Draft {
			t.Fatal("release should remain draft")
		}
		if m.mutationCounts()["PATCH"] != 0 {
			t.Fatal("failed upload must not publish release")
		}
		attempts := 0
		for _, req := range m.requestsSnapshot() {
			if req.Method == "POST" && req.Path == uploadPath(testReleaseID) {
				attempts++
			}
		}
		if attempts != 3 {
			t.Fatalf("upload attempts = %d, want 3", attempts)
		}
	})
	t.Run("transient publish patch retries", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		m.addFault("PATCH", releasePath, 500, `{"message":"temporary"}`)
		client := newTestClient(t, m, nil)
		if err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir)); err != nil {
			t.Fatalf("Publish failed: %v", err)
		}
		patches := 0
		for _, req := range m.requestsSnapshot() {
			if req.Method == "PATCH" && req.Path == releasePath {
				patches++
			}
		}
		if patches != 2 {
			t.Fatalf("PATCH attempts = %d, want 2", patches)
		}
	})
	t.Run("persistent publish patch failure remains draft", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
		dir, _ := stagedLegacyAssets(t, "v1.2.3")
		for range 3 {
			m.addFault("PATCH", releasePath, 500, `{"message":"temporary"}`)
		}
		client := newTestClient(t, m, nil)
		client.MaxAttempts = 3
		err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, "v1.2.3", testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "remains draft and recoverable") {
			t.Fatalf("Publish error = %v, want recoverable draft failure", err)
		}
		if !m.releaseSnapshot(testReleaseID).Draft {
			t.Fatal("release should remain draft")
		}
		patches := 0
		for _, req := range m.requestsSnapshot() {
			if req.Method == "PATCH" && req.Path == releasePath {
				patches++
			}
		}
		if patches != 3 {
			t.Fatalf("PATCH attempts = %d, want 3", patches)
		}
	})
}

func TestCLIPublishUsesExplicitRepositoryAndEnvironment(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
	dir, _ := stagedLegacyAssets(t, "v1.2.3")
	env := map[string]string{
		"GH_TOKEN":           "cli-secret",
		"GITHUB_API_URL":     m.server.URL,
		"GITHUB_REPOSITORY":  testRepo,
		"RELEASE_MODE":       ModePublishExisting,
		"RELEASE_ID":         "500898224",
		"RELEASE_TAG":        "v1.2.3",
		"RELEASE_SHA":        testSHA,
		"RELEASE_PRERELEASE": "false",
		"RELEASE_ASSETS_DIR": dir,
	}
	var stdout, stderr bytes.Buffer
	code := RunCLI(fastAssetContext(context.Background()), []string{"publish"}, &stdout, &stderr, func(key string) string { return env[key] })
	if code != 0 {
		t.Fatalf("publish exited %d: %s", code, stderr.String())
	}
	if strings.Contains(stdout.String()+stderr.String(), "cli-secret") {
		t.Fatal("CLI publish leaked token")
	}
	if m.releaseSnapshot(testReleaseID).Draft {
		t.Fatal("CLI publish did not publish release")
	}
	if !strings.Contains(stdout.String(), "Published release ID") {
		t.Fatalf("unexpected publish output: %s", stdout.String())
	}

	stderr.Reset()
	env["RELEASE_ID"] = "not-a-number"
	code = RunCLI(fastAssetContext(context.Background()), []string{"publish"}, &stdout, &stderr, func(key string) string { return env[key] })
	if code != 1 || !strings.Contains(stderr.String(), "release-id must be a positive integer") {
		t.Fatalf("invalid release id: code=%d stderr=%s", code, stderr.String())
	}
}

func TestPublishDuplicateDispatchWithIndependentlyPackagedAssetsIsIdempotent(t *testing.T) {
	t.Parallel()
	tag := "v1.2.3"
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
	dirA, assetsA := stagedLegacyAssets(t, tag)
	client := newTestClient(t, m, nil)
	if err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, tag, testSHA, dirA)); err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	mutationsAfterFirst := m.mutationCounts()

	assetsB := legacyReleaseAssets(t, tag)
	viewerB := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{
		"./index.html":   {Data: "<html>independent rebuild</html>"},
		"./version.json": {Data: `{"version":"` + tag + `","manifestSchemaVersion":1}`},
	})
	replaceArchiveWithChecksum(t, assetsB, viewerArchiveName(tag), viewerB)
	cliB := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{
		"ci-report": {Data: "#!/bin/sh\n# independent rebuild\necho 'ci-report " + tag + "'\n", Mode: 0o755},
	})
	replaceArchiveWithChecksum(t, assetsB, cliArchiveName(tag), cliB)
	if bytes.Equal(assetsA[viewerArchiveName(tag)], assetsB[viewerArchiveName(tag)]) || bytes.Equal(assetsA[cliArchiveName(tag)], assetsB[cliArchiveName(tag)]) {
		t.Fatal("independently packaged fixtures must differ from published bytes")
	}
	dirB := writeAssetsDir(t, assetsB)

	// Freshly built archives for a duplicate dispatch must not be required to
	// byte-match previously published assets.
	verifyOpts := publishOptions(testReleaseID, tag, testSHA, dirB)
	verifyOpts.Mode = ModeVerifyPublished
	var out bytes.Buffer
	verifyOpts.Out = &out
	if err := Publish(fastAssetContext(t.Context()), client, verifyOpts); err != nil {
		t.Fatalf("verify-published with independently packaged local assets failed: %v", err)
	}
	if got := m.mutationCounts(); len(got) != len(mutationsAfterFirst) {
		t.Fatalf("verify-published mutated release: before=%v after=%v", mutationsAfterFirst, got)
	}
	for method, count := range mutationsAfterFirst {
		if got := m.mutationCounts()[method]; got != count {
			t.Fatalf("verify-published performed %s mutation: before=%d after=%d", method, count, got)
		}
	}
	if !strings.Contains(out.String(), "Verified published release") {
		t.Fatalf("expected published verification log, got: %s", out.String())
	}

	// Published verification also works with no staged assets at all.
	noAssets := verifyOpts
	noAssets.AssetsDir = ""
	if err := Publish(fastAssetContext(t.Context()), client, noAssets); err != nil {
		t.Fatalf("verify-published without local assets failed: %v", err)
	}
	if got := m.mutationCounts(); got["POST"] != mutationsAfterFirst["POST"] || got["PATCH"] != mutationsAfterFirst["PATCH"] || got["DELETE"] != mutationsAfterFirst["DELETE"] {
		t.Fatalf("assetless published verification mutated release: %v", got)
	}

	// A stale publish-existing plan also verifies the published release with
	// independently packaged staged assets without replacing published bytes.
	staleOpts := publishOptions(testReleaseID, tag, testSHA, dirB)
	if err := Publish(fastAssetContext(t.Context()), client, staleOpts); err != nil {
		t.Fatalf("stale publish-existing duplicate dispatch failed: %v", err)
	}
	if got := m.mutationCounts(); got["POST"] != mutationsAfterFirst["POST"] || got["PATCH"] != mutationsAfterFirst["PATCH"] || got["DELETE"] != mutationsAfterFirst["DELETE"] {
		t.Fatalf("stale duplicate dispatch mutated release: %v", got)
	}
	release := m.releaseSnapshot(testReleaseID)
	for _, name := range legacyAssetNames(tag) {
		matches := assetByName(release, name)
		if len(matches) != 1 || !bytes.Equal(matches[0].Data, assetsA[name]) {
			t.Fatalf("published asset %s changed during duplicate dispatch", name)
		}
	}
}
