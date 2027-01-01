package release

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func addReleaseAssets(m *mockGitHub, releaseID int64, assets map[string][]byte, skip map[string]bool) {
	for _, name := range sortedAssetNames(assets) {
		if skip[name] {
			continue
		}
		m.addAsset(releaseID, name, assets[name], "uploaded")
	}
}

func sortedAssetNames(assets map[string][]byte) []string {
	names := make([]string, 0, len(assets))
	for name := range assets {
		names = append(names, name)
	}
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	return names
}

func TestLegacyReleaseContractsFromVerifiedSourceProvenance(t *testing.T) {
	t.Parallel()
	tag := "v0.6.0"
	legacy := legacyReleaseAssets(t, tag)
	standalone := validReleaseAssets(t, tag)

	t.Run("legacy published release passive verification", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, false)
		addReleaseAssets(m, testReleaseID, legacy, nil)
		client := newTestClient(t, m, nil)
		var out bytes.Buffer
		opts := PublishOptions{Mode: ModeVerifyPublished, ReleaseID: testReleaseID, Tag: tag, SHA: testSHA, Out: &out}
		if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
			t.Fatalf("legacy published verification failed: %v", err)
		}
		if !strings.Contains(out.String(), "with all 4 assets") {
			t.Fatalf("legacy verification output = %q", out.String())
		}
		if mutations := m.mutationCounts(); len(mutations) != 0 {
			t.Fatalf("published verification mutated release: %v", mutations)
		}
		plan := mustPlan(t, client, ResolveRequest{Event: EventRepositoryDispatch, Tag: tag, ReleaseID: "500898224", ExpectedSHA: testSHA})
		if plan.AssetContract != AssetContractLegacy {
			t.Fatalf("legacy source plan contract = %q", plan.AssetContract)
		}
	})

	t.Run("legacy published release rejects full standalone asset set", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, false)
		addReleaseAssets(m, testReleaseID, standalone, nil)
		client := newTestClient(t, m, nil)
		if err := Publish(fastAssetContext(t.Context()), client, PublishOptions{Mode: ModeVerifyPublished, ReleaseID: testReleaseID, Tag: tag, SHA: testSHA}); err == nil {
			t.Fatal("legacy source must reject standalone remote asset set")
		}
		if mutations := m.mutationCounts(); len(mutations) != 0 {
			t.Fatalf("failed verification mutated release: %v", mutations)
		}
	})

	t.Run("published partial and corrupted assets fail closed", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, false)
		addReleaseAssets(m, testReleaseID, legacy, map[string]bool{cliArchiveName(tag): true})
		client := newTestClient(t, m, nil)
		if err := Publish(fastAssetContext(t.Context()), client, PublishOptions{Mode: ModeVerifyPublished, ReleaseID: testReleaseID, Tag: tag, SHA: testSHA}); err == nil {
			t.Fatal("legacy release missing archive must fail verification")
		}
		if mutations := m.mutationCounts(); len(mutations) != 0 {
			t.Fatalf("partial legacy verification mutated release: %v", mutations)
		}
		m2 := newMockGitHub(t)
		m2.legacySource[testSHA] = true
		setupValidRelease(m2, testReleaseID, tag, testSHA, false)
		corrupt := map[string][]byte{}
		for name, data := range legacy {
			corrupt[name] = append([]byte(nil), data...)
		}
		corrupt[cliArchiveName(tag)] = append(corrupt[cliArchiveName(tag)], []byte("corrupt")...)
		addReleaseAssets(m2, testReleaseID, corrupt, nil)
		client2 := newTestClient(t, m2, nil)
		if err := Publish(t.Context(), client2, PublishOptions{Mode: ModeVerifyPublished, ReleaseID: testReleaseID, Tag: tag, SHA: testSHA}); err == nil {
			t.Fatal("legacy release with corrupted archive/checksum must fail verification")
		}
		m3 := newMockGitHub(t)
		setupValidRelease(m3, testReleaseID, tag, testSHA, false)
		partialStandalone := make(map[string][]byte)
		for name, data := range standalone {
			if strings.HasPrefix(name, "sonar-local-"+tag+"-windows-") {
				continue
			}
			partialStandalone[name] = data
		}
		addReleaseAssets(m3, testReleaseID, partialStandalone, nil)
		client3 := newTestClient(t, m3, nil)
		if err := Publish(fastAssetContext(t.Context()), client3, PublishOptions{Mode: ModeVerifyPublished, ReleaseID: testReleaseID, Tag: tag, SHA: testSHA}); err == nil {
			t.Fatal("standalone release missing platform asset must fail verification")
		}
		if mutations := m3.mutationCounts(); len(mutations) != 0 {
			t.Fatalf("partial standalone verification mutated release: %v", mutations)
		}
	})

	t.Run("legacy pending draft recovery", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, true)
		already := map[string]bool{cliArchiveName(tag): true}
		for _, name := range sortedAssetNames(legacy) {
			if !already[name] {
				m.addAsset(testReleaseID, name, legacy[name], "uploaded")
			}
		}
		dir := writeAssetsDir(t, legacy)
		client := newTestClient(t, m, nil)
		var out bytes.Buffer
		opts := publishOptions(testReleaseID, tag, testSHA, dir)
		opts.Out = &out
		if err := Publish(fastAssetContext(t.Context()), client, opts); err != nil {
			t.Fatalf("legacy draft recovery failed: %v", err)
		}
		release := m.releaseSnapshot(testReleaseID)
		if release.Draft || len(release.Assets) != len(legacyAssetNames(tag)) {
			t.Fatalf("legacy recovered release state: draft=%t assets=%d", release.Draft, len(release.Assets))
		}
		for _, asset := range release.Assets {
			if strings.HasPrefix(asset.Name, "sonar-local-") {
				t.Fatalf("legacy draft recovery uploaded unexpected standalone asset %s", asset.Name)
			}
		}
		if !strings.Contains(out.String(), "contract=legacy") {
			t.Fatalf("legacy recovery log missing contract: %s", out.String())
		}
	})

	t.Run("new source rejects legacy staged and remote assets", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, tag, testSHA, true)
		dir := writeAssetsDir(t, legacy)
		client := newTestClient(t, m, nil)
		if err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, tag, testSHA, dir)); err == nil {
			t.Fatal("new source must reject legacy staged asset set")
		}
		if mutations := m.mutationCounts(); len(mutations) != 0 {
			t.Fatalf("rejected legacy assets mutated release: %v", mutations)
		}
		clientTwo := newTestClient(t, m, nil)
		if err := Publish(fastAssetContext(t.Context()), clientTwo, publishOptions(testReleaseID, tag, testSHA, writeAssetsDir(t, standalone))); err != nil {
			t.Fatalf("new source standalone draft publish failed: %v", err)
		}
		if release := m.releaseSnapshot(testReleaseID); release.Draft || len(release.Assets) != len(standalone) {
			t.Fatalf("new release state: draft=%t assets=%d", release.Draft, len(release.Assets))
		}
	})

	t.Run("legacy source rejects standalone staged assets", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, true)
		client := newTestClient(t, m, nil)
		dir := writeAssetsDir(t, standalone)
		if err := Publish(fastAssetContext(t.Context()), client, publishOptions(testReleaseID, tag, testSHA, dir)); err == nil {
			t.Fatal("legacy source must reject standalone staged assets")
		}
		if mutations := m.mutationCounts(); len(mutations) != 0 {
			t.Fatalf("rejected assets mutated release: %v", mutations)
		}
	})

	t.Run("provenance lookup failure fails closed", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, tag, testSHA, false)
		addReleaseAssets(m, testReleaseID, standalone, nil)
		m.addFault("GET", "/repos/"+testRepo+"/contents/"+standaloneSourceMarkerPath, http.StatusInternalServerError, `{"message":"server error"}`)
		client := newTestClient(t, m, nil)
		client.MaxAttempts = 1
		if err := Publish(fastAssetContext(t.Context()), client, PublishOptions{Mode: ModeVerifyPublished, ReleaseID: testReleaseID, Tag: tag, SHA: testSHA}); err == nil || !strings.Contains(err.Error(), "asset contract") {
			t.Fatalf("provenance failure error = %v", err)
		}
		m.addFault("GET", "/repos/"+testRepo+"/contents/"+standaloneSourceMarkerPath, http.StatusInternalServerError, `{"message":"server error"}`)
		if _, err := Resolve(context.Background(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: tag, ReleaseID: "500898224", ExpectedSHA: testSHA}); err == nil || !strings.Contains(err.Error(), "asset contract") {
			t.Fatalf("resolve provenance failure error = %v", err)
		}
	})
}

func TestLegacyLocalAssetVerificationAndOfflineCommand(t *testing.T) {
	t.Parallel()
	tag := "v0.6.0"
	legacy := legacyReleaseAssets(t, tag)
	dir := writeAssetsDir(t, legacy)
	files, err := LoadAndVerifyLocalAssets(context.Background(), tag, dir)
	if err != nil {
		t.Fatalf("legacy local asset verification failed: %v", err)
	}
	if len(files) != len(legacyAssetNames(tag)) {
		t.Fatalf("legacy local files = %d", len(files))
	}
	if err := VerifyLocalCLIExecution(context.Background(), tag, dir); err != nil {
		t.Fatalf("legacy CLI execution verification failed: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := RunCLI(context.Background(), []string{"verify", "--tag", tag, "--assets-dir", dir}, &stdout, &stderr, func(string) string { return "" })
	if code != 0 {
		t.Fatalf("legacy offline verify exit=%d stderr=%s", code, stderr.String())
	}
	// Partial/mixed legacy/new sets remain rejected.
	partial := t.TempDir()
	for _, name := range legacyAssetNames(tag) {
		data := legacy[name]
		if name == cliArchiveName(tag)+".sha256" {
			continue
		}
		if err := os.WriteFile(filepath.Join(partial, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := LoadAndVerifyLocalAssets(context.Background(), tag, partial); err == nil {
		t.Fatal("partial legacy asset set must fail")
	}
}
