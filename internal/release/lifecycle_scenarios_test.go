package release

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestReleaseUpgradeAndRollbackLeftOldPublishedReleaseImmutable(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	oldSHA := testSHA
	newSHA := testOtherSHA
	setupValidLegacyRelease(m, 500, "v1.0.0", oldSHA, false)
	oldAssets := legacyReleaseAssets(t, "v1.0.0")
	for _, name := range legacyAssetNames("v1.0.0") {
		m.addAsset(500, name, oldAssets[name], "uploaded")
	}

	// Upgrade: publish a new exact release from a new main commit.
	m.legacySource[newSHA] = true
	m.setCompare(newSHA, "main", "ahead")
	m.setLightweightTag("v1.1.0", newSHA)
	m.addCheckRun(newSHA, "ci-success", newSHA, "completed", "success", "github-actions")
	m.addRelease(501, "v1.1.0", true, false, newSHA, "release notes")
	newDir, newAssets := stagedLegacyAssets(t, "v1.1.0")
	client := newTestClient(t, m, nil)
	if err := Publish(fastAssetContext(context.Background()), client, publishOptions(501, "v1.1.0", newSHA, newDir)); err != nil {
		t.Fatalf("upgrade publish failed: %v", err)
	}
	if release := m.releaseSnapshot(501); release == nil || release.Draft || len(release.Assets) != len(legacyAssetNames("v1.1.0")) {
		t.Fatalf("new release state = %+v", release)
	}

	// Rollback: verifying an older exact release is read-only and leaves both
	// it and the newer release untouched.
	oldDir, _ := stagedLegacyAssets(t, "v1.0.0")
	before := m.mutationCounts()
	var out bytes.Buffer
	opts := publishOptions(500, "v1.0.0", oldSHA, oldDir)
	opts.Mode = ModeVerifyPublished
	opts.Out = &out
	if err := Publish(fastAssetContext(context.Background()), client, opts); err != nil {
		t.Fatalf("rollback verification failed: %v", err)
	}
	after := m.mutationCounts()
	for method, count := range before {
		if after[method] != count {
			t.Fatalf("rollback verification mutated %s: before=%d after=%d", method, count, after[method])
		}
	}
	if !strings.Contains(out.String(), "Verified published release ID 500") {
		t.Fatalf("unexpected rollback verification output: %s", out.String())
	}
	for _, name := range legacyAssetNames("v1.0.0") {
		matches := assetByName(m.releaseSnapshot(500), name)
		if len(matches) != 1 || !bytes.Equal(matches[0].Data, oldAssets[name]) {
			t.Fatalf("rollback verification changed old asset %s", name)
		}
	}
	for _, name := range legacyAssetNames("v1.1.0") {
		matches := assetByName(m.releaseSnapshot(501), name)
		if len(matches) != 1 || !bytes.Equal(matches[0].Data, newAssets[name]) {
			t.Fatalf("upgrade release asset %s changed", name)
		}
	}
}

func TestInterruptedPublicationResumesFromUploadedAssetSubset(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
	dir, assets := stagedLegacyAssets(t, "v1.2.3")
	names := legacyAssetNames("v1.2.3")
	// Simulate a process interrupted after uploading two complete assets and
	// leaving one incomplete asset.
	for _, name := range names[:2] {
		m.addAsset(testReleaseID, name, assets[name], "uploaded")
	}
	m.addAsset(testReleaseID, names[2], assets[names[2]][:len(assets[names[2]])/2], "starter")
	client := newTestClient(t, m, nil)
	var out bytes.Buffer
	opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
	opts.Out = &out
	if err := Publish(fastAssetContext(context.Background()), client, opts); err != nil {
		t.Fatalf("resume publish failed: %v\nlogs: %s", err, out.String())
	}
	release := m.releaseSnapshot(testReleaseID)
	if release.Draft || len(release.Assets) != len(legacyAssetNames("v1.2.3")) {
		t.Fatalf("resumed release state: draft=%t assets=%d", release.Draft, len(release.Assets))
	}
	for _, name := range names {
		matches := assetByName(release, name)
		if len(matches) != 1 || !bytes.Equal(matches[0].Data, assets[name]) {
			t.Fatalf("resumed asset %s does not match staged bytes", name)
		}
	}
	if m.mutationCounts()["PATCH"] != 1 || m.mutationCounts()["DELETE"] != 1 {
		t.Fatalf("expected one replacement and one publish: %v", m.mutationCounts())
	}
}

func TestFinalPublicationRevalidatesRemoteAssetIdentityAndIntegrity(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, true)
	dir, assets := stagedLegacyAssets(t, "v1.2.3")
	viewer := viewerArchiveName("v1.2.3")
	checksumName := viewer + ".sha256"
	// Prepare replacement assets with the same filenames but new content/IDs.
	replacementViewer := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{
		"./index.html":   {Data: "<html>replaced</html>"},
		"./version.json": {Data: `{"version":"v1.2.3","manifestSchemaVersion":1}`},
	})
	replacementChecksum := []byte(sha256Hex(replacementViewer) + "  " + viewer + "\n")
	assetDownloads := 0
	m.after = func(method, path string) {
		if method != "GET" || !strings.Contains(path, "/releases/assets/") {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		assetDownloads++
		// After the initial remote asset verification completes, replace
		// the viewer archive and checksum with same-filename assets carrying new IDs.
		if assetDownloads != len(legacyAssetNames("v1.2.3")) {
			return
		}
		release := m.releases[testReleaseID]
		for _, asset := range release.Assets {
			switch asset.Name {
			case viewer:
				asset.ID = 990001
				asset.Data = replacementViewer
			case checksumName:
				asset.ID = 990002
				asset.Data = replacementChecksum
			}
		}
	}
	client := newTestClient(t, m, nil)
	var out bytes.Buffer
	opts := publishOptions(testReleaseID, "v1.2.3", testSHA, dir)
	opts.Out = &out
	err := Publish(fastAssetContext(context.Background()), client, opts)
	if err == nil || !strings.Contains(err.Error(), "changed identity") {
		t.Fatalf("Publish error = %v, want final asset identity revalidation failure\nlogs: %s", err, out.String())
	}
	release := m.releaseSnapshot(testReleaseID)
	if !release.Draft {
		t.Fatal("release must remain draft after concurrent asset replacement")
	}
	if mutations := m.mutationCounts(); mutations["PATCH"] != 0 {
		t.Fatalf("release was published despite changed asset identity: %v", mutations)
	}
	_ = assets
}
