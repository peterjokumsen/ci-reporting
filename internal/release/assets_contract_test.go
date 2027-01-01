package release

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileExistsAtCommitValidationAndErrors(t *testing.T) {
	t.Parallel()
	client, err := NewClient(testRepo, "token")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sha, path string
	}{
		{"bad", standaloneSourceMarkerPath},
		{testSHA, ""},
		{testSHA, "/absolute"},
		{testSHA, "../escape"},
		{testSHA, `scripts\bad`},
		{testSHA, "scripts//bad"},
	} {
		if _, err := client.FileExistsAtCommit(context.Background(), tc.sha, tc.path); err == nil {
			t.Errorf("FileExistsAtCommit(%q, %q) should fail", tc.sha, tc.path)
		}
	}
	m := newMockGitHub(t)
	client = newTestClient(t, m, nil)
	exists, err := client.FileExistsAtCommit(context.Background(), testSHA, standaloneSourceMarkerPath)
	if err != nil || !exists {
		t.Fatalf("existing marker = %t err=%v", exists, err)
	}
	exists, err = client.FileExistsAtCommit(context.Background(), testSHA, "scripts/other.sh")
	if err != nil || exists {
		t.Fatalf("missing marker = %t err=%v", exists, err)
	}
	m.legacySource[testSHA] = true
	exists, err = client.FileExistsAtCommit(context.Background(), testSHA, standaloneSourceMarkerPath)
	if err != nil || exists {
		t.Fatalf("legacy marker = %t err=%v", exists, err)
	}
	m.addFault("GET", "/repos/"+testRepo+"/contents/"+standaloneSourceMarkerPath, http.StatusInternalServerError, `{"message":"failed"}`)
	client.MaxAttempts = 1
	if _, err := client.FileExistsAtCommit(context.Background(), testSHA, standaloneSourceMarkerPath); err == nil {
		t.Fatal("API failure should fail closed")
	}
}

func TestSelectAssetContractValidation(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	client := newTestClient(t, m, nil)
	if _, err := selectAssetContract(context.Background(), client, "bad"); err == nil {
		t.Fatal("invalid commit SHA should fail")
	}
	contract, err := selectAssetContract(context.Background(), client, testSHA)
	if err != nil || contract != AssetContractStandalone {
		t.Fatalf("standalone contract = %q err=%v", contract, err)
	}
	m.legacySource[testSHA] = true
	contract, err = selectAssetContract(context.Background(), client, testSHA)
	if err != nil || contract != AssetContractLegacy {
		t.Fatalf("legacy contract = %q err=%v", contract, err)
	}
	m.addFault("GET", "/repos/"+testRepo+"/contents/"+standaloneSourceMarkerPath, http.StatusInternalServerError, `{"message":"failed"}`)
	client.MaxAttempts = 1
	if _, err := selectAssetContract(context.Background(), client, testSHA); err == nil {
		t.Fatal("contract API failure should fail closed")
	}
	for _, invalid := range []AssetContract{"", "unknown"} {
		if err := invalid.validate(); err == nil {
			t.Errorf("contract %q should be invalid", invalid)
		}
	}
	for _, valid := range []AssetContract{AssetContractLegacy, AssetContractStandalone} {
		if err := valid.validate(); err != nil {
			t.Errorf("contract %q should be valid: %v", valid, err)
		}
	}
}

func TestLocalAssetContractValidationBranches(t *testing.T) {
	t.Parallel()
	tag := "v0.6.0"
	legacy := legacyReleaseAssets(t, tag)
	full := validReleaseAssets(t, tag)

	if _, _, err := loadLocalAssets(context.Background(), "bad", t.TempDir()); err == nil {
		t.Fatal("invalid tag should fail")
	}
	if _, err := loadLocalAssetsForContract(tag, filepath.Join(t.TempDir(), "missing"), AssetContractLegacy); err == nil {
		t.Fatal("missing assets directory should fail")
	}
	if _, err := loadLocalAssetsForContract(tag, t.TempDir(), "bad"); err == nil {
		t.Fatal("invalid contract should fail")
	}
	dirWithDirectory := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirWithDirectory, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLocalAssetsForContract(tag, dirWithDirectory, AssetContractLegacy); err == nil || !strings.Contains(err.Error(), "unexpected directory") {
		t.Fatalf("directory entry error = %v", err)
	}
	if _, err := loadLocalAssetsForContract(tag, writeAssetsDir(t, legacy), AssetContractStandalone); err == nil {
		t.Fatal("legacy assets must fail standalone contract")
	}
	if _, err := loadLocalAssetsForContract(tag, writeAssetsDir(t, full), AssetContractLegacy); err == nil || !strings.Contains(err.Error(), "unexpected file") {
		t.Fatalf("standalone assets must fail legacy contract: %v", err)
	}
	partialLegacy := t.TempDir()
	for name, data := range legacy {
		if name == cliArchiveName(tag) {
			continue
		}
		if err := os.WriteFile(filepath.Join(partialLegacy, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := loadLocalAssets(context.Background(), tag, partialLegacy); err == nil || !strings.Contains(err.Error(), "missing release asset") {
		t.Fatalf("partial legacy assets error = %v", err)
	}
	partialNew := t.TempDir()
	for name, data := range legacy {
		if err := os.WriteFile(filepath.Join(partialNew, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(partialNew, sonarLocalArchiveName(tag, "linux-amd64")), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadLocalAssets(context.Background(), tag, partialNew); err == nil || !strings.Contains(err.Error(), "missing release asset") {
		t.Fatalf("partial standalone assets error = %v", err)
	}
	if _, _, err := loadLocalAssets(context.Background(), tag, t.TempDir()); err == nil || !strings.Contains(err.Error(), "missing release asset") {
		t.Fatalf("empty staged assets error = %v", err)
	}
	if err := verifyAssetSet(context.Background(), tag, map[string][]byte{"extra.bin": []byte("x")}); err == nil || !strings.Contains(err.Error(), "unexpected release asset") {
		t.Fatalf("unexpected asset error = %v", err)
	}
	if err := verifyAssetSet(context.Background(), tag, map[string][]byte{}); err == nil || !strings.Contains(err.Error(), "missing release asset") {
		t.Fatalf("missing asset error = %v", err)
	}
	if err := verifyAssetSet(context.Background(), "bad", legacy); err == nil {
		t.Fatal("invalid tag should fail verifyAssetSet")
	}
	if err := verifyAssetSetForContract(context.Background(), tag, "bad", legacy); err == nil {
		t.Fatal("invalid contract should fail verifyAssetSetForContract")
	}
	if err := verifyAssetSetForContract(context.Background(), tag, AssetContractLegacy, map[string][]byte{
		"unexpected": []byte("x"),
	}); err == nil || !strings.Contains(err.Error(), "unexpected release asset") {
		t.Fatalf("unexpected contract asset error = %v", err)
	}
	if err := verifyAssetSetForContract(context.Background(), tag, AssetContractLegacy, map[string][]byte{}); err == nil || !strings.Contains(err.Error(), "missing release asset") {
		t.Fatalf("missing contract asset error = %v", err)
	}
	if err := verifyAssetFilesWithScript(context.Background(), tag, "bad", t.TempDir()); err == nil {
		t.Fatal("invalid contract should fail archive verification")
	}
}

func TestLocalReleaseArchiveExecutionFailures(t *testing.T) {
	t.Parallel()
	tag := "v0.6.0"
	assets := validReleaseAssets(t, tag)
	hostPlatform, binaryName, err := localSonarLocalPlatform()
	if err != nil {
		t.Skip(err)
	}
	archiveName := sonarLocalArchiveName(tag, hostPlatform)
	corrupt := append([]byte(nil), assets[archiveName]...)
	corrupt = corrupt[:len(corrupt)/2]
	assets[archiveName] = corrupt
	dir := writeAssetsDir(t, assets)
	if err := VerifyLocalSonarLocalExecution(context.Background(), tag, dir); err == nil {
		t.Fatal("corrupt sonar-local archive should fail execution verification")
	}
	_ = binaryName
	cliName := cliArchiveName(tag)
	cliAssets := legacyReleaseAssets(t, tag)
	cliAssets[cliName] = []byte("not a gzip archive")
	cliDir := writeAssetsDir(t, cliAssets)
	if err := VerifyLocalCLIExecution(context.Background(), tag, cliDir); err == nil {
		t.Fatal("corrupt CLI archive should fail execution verification")
	}
}

func TestPublishLegacyContractValidationAndProvenanceErrors(t *testing.T) {
	t.Parallel()
	tag := "v0.6.0"
	t.Run("published contract mismatch", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, false)
		addReleaseAssets(m, testReleaseID, legacyReleaseAssets(t, tag), nil)
		client := newTestClient(t, m, nil)
		release, err := client.GetReleaseByID(context.Background(), testReleaseID)
		if err != nil {
			t.Fatal(err)
		}
		if err := verifyPublishedRelease(context.Background(), client, release, PublishOptions{Tag: tag, SHA: testSHA}, AssetContractStandalone); err == nil || !strings.Contains(err.Error(), "asset contract changed") {
			t.Fatalf("contract mismatch error = %v", err)
		}
	})
	t.Run("draft finalize contract mismatch", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, true)
		client := newTestClient(t, m, nil)
		if err := finalizeDraft(context.Background(), client, testReleaseID, PublishOptions{Tag: tag, SHA: testSHA}, AssetContractStandalone, verifiedRemoteAssets{}); err == nil || !strings.Contains(err.Error(), "asset contract changed") {
			t.Fatalf("finalize contract mismatch error = %v", err)
		}
	})
	t.Run("legacy draft local verification failure", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		setupValidRelease(m, testReleaseID, tag, testSHA, true)
		client := newTestClient(t, m, nil)
		err := Publish(context.Background(), client, PublishOptions{Mode: ModePublishExisting, ReleaseID: testReleaseID, Tag: tag, SHA: testSHA, AssetsDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "staged release assets failed verification") {
			t.Fatalf("legacy local asset failure = %v", err)
		}
		if mutations := m.mutationCounts(); len(mutations) != 0 {
			t.Fatalf("invalid legacy local assets mutated release: %v", mutations)
		}
	})
	t.Run("create prerelease legacy contract and provenance failure", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.setCompare(testSHA, "main", "ahead")
		m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
		m.legacySource[testSHA] = true
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{
			Event: EventWorkflowDispatch, Ref: "refs/heads/main", Tag: "v1.0.0-rc.1", DispatchSHA: testSHA,
		})
		if plan.Mode != ModeCreatePrerelease || plan.AssetContract != AssetContractLegacy {
			t.Fatalf("legacy prerelease plan = %+v", plan)
		}
		if err := Publish(context.Background(), client, PublishOptions{
			Mode: ModeCreatePrerelease, Tag: "v1.0.0-rc.1", SHA: testSHA, Prerelease: true, AssetsDir: t.TempDir(),
		}); err == nil || !strings.Contains(err.Error(), "staged release assets failed verification") {
			t.Fatalf("legacy prerelease local failure = %v", err)
		}
		m.addFault("GET", "/repos/"+testRepo+"/contents/"+standaloneSourceMarkerPath, http.StatusInternalServerError, `{"message":"failed"}`)
		client.MaxAttempts = 1
		if _, err := Resolve(context.Background(), client, ResolveRequest{
			Event: EventWorkflowDispatch, Ref: "refs/heads/main", Tag: "v1.0.1-rc.1", DispatchSHA: testSHA,
		}); err == nil || !strings.Contains(err.Error(), "asset contract") {
			t.Fatalf("prerelease provenance error = %v", err)
		}
	})
}
