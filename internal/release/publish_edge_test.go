package release

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPublishCreatePrereleaseErrorBranches(t *testing.T) {
	t.Parallel()
	tag := "v0.2.0-rc.1"
	createPath := "/repos/" + testRepo + "/releases"
	tagPath := "/repos/" + testRepo + "/git/ref/tags/" + tag

	setupCreate := func(t *testing.T) (*mockGitHub, *Client, string) {
		t.Helper()
		m := newMockGitHub(t)
		m.legacySource[testSHA] = true
		m.setCompare(testSHA, "main", "ahead")
		m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
		dir, _ := stagedLegacyAssets(t, tag)
		return m, newTestClient(t, m, nil), dir
	}
	optsFor := func(dir string) PublishOptions {
		return PublishOptions{Mode: ModeCreatePrerelease, Tag: tag, SHA: testSHA, Prerelease: true, AssetsDir: dir}
	}

	t.Run("discovery permission error", func(t *testing.T) {
		t.Parallel()
		m, client, dir := setupCreate(t)
		m.addFault("GET", createPath, 403, `{"message":"Resource not accessible"}`)
		err := Publish(fastAssetContext(context.Background()), client, optsFor(dir))
		if err == nil || !strings.Contains(err.Error(), "failed to discover releases") {
			t.Fatalf("Publish error = %v, want discovery error", err)
		}
		if len(m.mutationCounts()) != 0 {
			t.Fatalf("discovery failure should not mutate: %v", m.mutationCounts())
		}
	})
	t.Run("tag check non-not-found error", func(t *testing.T) {
		t.Parallel()
		m, client, dir := setupCreate(t)
		m.addFault("GET", tagPath, 403, `{"message":"Resource not accessible"}`)
		err := Publish(fastAssetContext(context.Background()), client, optsFor(dir))
		if err == nil || !strings.Contains(err.Error(), "failed to check tag") {
			t.Fatalf("Publish error = %v, want tag check error", err)
		}
	})
	t.Run("create release permanent failure", func(t *testing.T) {
		t.Parallel()
		m, client, dir := setupCreate(t)
		m.addFault("POST", createPath, 422, `{"message":"Validation Failed"}`)
		err := Publish(fastAssetContext(context.Background()), client, optsFor(dir))
		if err == nil || !strings.Contains(err.Error(), "failed to create draft pre-release") {
			t.Fatalf("Publish error = %v, want create failure", err)
		}
		if m.mutationCounts()["PATCH"] != 0 {
			t.Fatalf("failed create should not publish: %v", m.mutationCounts())
		}
	})
	t.Run("created release has unexpected state", func(t *testing.T) {
		t.Parallel()
		m, client, dir := setupCreate(t)
		m.addFault("POST", createPath, 201, `{"id":999,"tag_name":"v0.2.0-rc.1","draft":false,"prerelease":true}`)
		err := Publish(fastAssetContext(context.Background()), client, optsFor(dir))
		if err == nil || !strings.Contains(err.Error(), "unexpected release state") {
			t.Fatalf("Publish error = %v, want unexpected release state", err)
		}
	})
	t.Run("created release targets wrong commit", func(t *testing.T) {
		t.Parallel()
		m, client, dir := setupCreate(t)
		m.addFault("POST", createPath, 201, `{"id":999,"tag_name":"v0.2.0-rc.1","draft":true,"prerelease":true,"target_commitish":"`+testOtherSHA+`"}`)
		err := Publish(fastAssetContext(context.Background()), client, optsFor(dir))
		if err == nil || !strings.Contains(err.Error(), "targets commit") {
			t.Fatalf("Publish error = %v, want target mismatch", err)
		}
	})
	t.Run("created release fails subsequent tag validation", func(t *testing.T) {
		t.Parallel()
		m, client, dir := setupCreate(t)
		m.addFault("POST", createPath, 201, `{"id":999,"tag_name":"v0.2.0-rc.1","draft":true,"prerelease":true,"target_commitish":"`+testSHA+`"}`)
		err := Publish(fastAssetContext(context.Background()), client, optsFor(dir))
		if err == nil || !strings.Contains(err.Error(), "failed validation") {
			t.Fatalf("Publish error = %v, want validation failure", err)
		}
	})
	t.Run("create conflict discovers published release and verifies it", func(t *testing.T) {
		t.Parallel()
		m, client, dir := setupCreate(t)
		assets := legacyReleaseAssets(t, tag)
		m.addFault("POST", createPath, 422, `{"message":"already_exists"}`)
		raced := false
		m.after = func(method, path string) {
			if method != "GET" || path != tagPath || raced {
				return
			}
			raced = true
			m.mu.Lock()
			release := &mockRelease{ID: 777, TagName: tag, Name: tag, Draft: false, Prerelease: true, TargetCommitish: testSHA}
			for _, name := range legacyAssetNames(tag) {
				release.Assets = append(release.Assets, &mockAsset{ID: m.nextAsst, Name: name, Data: append([]byte(nil), assets[name]...), State: "uploaded"})
				m.nextAsst++
			}
			m.releases[777] = release
			m.tags[tag] = mockTag{Type: "commit", SHA: testSHA}
			m.mu.Unlock()
		}
		if err := Publish(fastAssetContext(context.Background()), client, optsFor(dir)); err != nil {
			t.Fatalf("Publish failed: %v", err)
		}
		if snapshot := m.releaseSnapshot(777); snapshot == nil || snapshot.Draft || len(snapshot.Assets) != len(legacyAssetNames(tag)) {
			t.Fatalf("unexpected raced published release: %+v", snapshot)
		}
		if m.mutationCounts()["PATCH"] != 0 {
			t.Fatalf("published raced release must not be patched: %v", m.mutationCounts())
		}
	})
}

func TestPublishReconcileAndFinalizeErrorBranches(t *testing.T) {
	t.Parallel()
	tag := "v1.2.3"
	uploadPath := "/uploads/releases/500898224/assets"

	t.Run("delete mismatched draft asset failure", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		dir, _ := stagedLegacyAssets(t, tag)
		asset := m.addAsset(testReleaseID, viewerArchiveName(tag), []byte("wrong"), "uploaded")
		m.addFault("DELETE", "/repos/"+testRepo+"/releases/assets/"+itoa(asset.ID), 500, `{"message":"delete failed"}`)
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(context.Background()), client, publishOptions(testReleaseID, tag, testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "failed to remove mismatched draft asset") {
			t.Fatalf("Publish error = %v, want delete failure", err)
		}
		if !m.releaseSnapshot(testReleaseID).Draft || m.mutationCounts()["PATCH"] != 0 {
			t.Fatalf("delete failure must leave draft: %v", m.mutationCounts())
		}
	})
	t.Run("delete incomplete draft asset failure", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		dir, _ := stagedLegacyAssets(t, tag)
		asset := m.addAsset(testReleaseID, viewerArchiveName(tag), []byte("partial"), "starter")
		m.addFault("DELETE", "/repos/"+testRepo+"/releases/assets/"+itoa(asset.ID), 500, `{"message":"delete failed"}`)
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(context.Background()), client, publishOptions(testReleaseID, tag, testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "failed to remove incomplete draft asset") {
			t.Fatalf("Publish error = %v, want incomplete delete failure", err)
		}
	})
	t.Run("duplicate draft asset delete failure", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		dir, assets := stagedLegacyAssets(t, tag)
		m.addAsset(testReleaseID, viewerArchiveName(tag), assets[viewerArchiveName(tag)], "uploaded")
		duplicate := m.addAsset(testReleaseID, viewerArchiveName(tag), []byte("duplicate"), "uploaded")
		m.addFault("DELETE", "/repos/"+testRepo+"/releases/assets/"+itoa(duplicate.ID), 500, `{"message":"delete failed"}`)
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(context.Background()), client, publishOptions(testReleaseID, tag, testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "failed to remove duplicate draft asset") {
			t.Fatalf("Publish error = %v, want duplicate delete failure", err)
		}
	})
	t.Run("download existing draft asset failure", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		dir, assets := stagedLegacyAssets(t, tag)
		asset := m.addAsset(testReleaseID, viewerArchiveName(tag), assets[viewerArchiveName(tag)], "uploaded")
		m.addFault("GET", "/repos/"+testRepo+"/releases/assets/"+itoa(asset.ID), 500, `{"message":"download failed"}`)
		client := newTestClient(t, m, nil)
		client.MaxAttempts = 1
		err := Publish(fastAssetContext(context.Background()), client, publishOptions(testReleaseID, tag, testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "failed to inspect existing draft asset") {
			t.Fatalf("Publish error = %v, want download failure", err)
		}
	})
	t.Run("uploaded asset name mismatch", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		dir, _ := stagedLegacyAssets(t, tag)
		m.addFault("POST", uploadPath, 201, `{"id":99,"name":"wrong-name","size":4,"state":"uploaded"}`)
		client := newTestClient(t, m, nil)
		err := Publish(fastAssetContext(context.Background()), client, publishOptions(testReleaseID, tag, testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "does not match requested") {
			t.Fatalf("Publish error = %v, want asset name mismatch", err)
		}
		if !m.releaseSnapshot(testReleaseID).Draft {
			t.Fatal("release should stay draft")
		}
	})
	t.Run("retry wait error", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		dir, _ := stagedLegacyAssets(t, tag)
		m.addFault("POST", uploadPath, 500, `{"message":"temporary"}`)
		client := newTestClient(t, m, nil)
		client.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
		err := Publish(fastAssetContext(context.Background()), client, publishOptions(testReleaseID, tag, testSHA, dir))
		if err == nil || !strings.Contains(err.Error(), "waiting to retry upload") {
			t.Fatalf("Publish error = %v, want wait error", err)
		}
	})
	t.Run("final published release verification failure", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, true)
		dir, _ := stagedLegacyAssets(t, tag)
		m.after = func(method, path string) {
			if method == "PATCH" && path == "/repos/"+testRepo+"/releases/500898224" {
				m.mu.Lock()
				m.releases[testReleaseID].Assets = nil
				m.mu.Unlock()
			}
		}
		client := newTestClient(t, m, nil)
		var out bytes.Buffer
		opts := publishOptions(testReleaseID, tag, testSHA, dir)
		opts.Out = &out
		err := Publish(fastAssetContext(context.Background()), client, opts)
		if err == nil || !strings.Contains(err.Error(), "failed final verification") || !strings.Contains(err.Error(), "missing required asset") {
			t.Fatalf("Publish error = %v, want final verification failure", err)
		}
	})
}

func itoa(value int64) string {
	return strconv.FormatInt(value, 10)
}
