package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func replaceArchiveWithChecksum(t *testing.T, assets map[string][]byte, archive string, data []byte) {
	t.Helper()
	assets[archive] = data
	assets[archive+checksumSuffix] = []byte(sha256Hex(data) + "  " + archive + "\n")
}

func TestAssetVerificationRejectsMalformedArchivesAndChecksums(t *testing.T) {
	t.Parallel()
	tag := "v1.2.3"
	viewer := viewerArchiveName(tag)
	cli := cliArchiveName(tag)
	versionJSON := fmt.Sprintf(`{"version":%q,"manifestSchemaVersion":1}`, tag)
	cases := []struct {
		name   string
		mutate func(map[string][]byte)
		want   string
	}{
		{
			name: "viewer invalid gzip",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, viewer, []byte("not gzip"))
			},
			want: "opening gzip stream",
		},
		{
			name: "viewer missing index",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, viewer, makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"./version.json": {Data: versionJSON}}))
			},
			want: "missing index.html",
		},
		{
			name: "viewer empty index",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, viewer, makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"./index.html": {Data: ""}, "./version.json": {Data: versionJSON}}))
			},
			want: "empty index.html",
		},
		{
			name: "viewer missing version",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, viewer, makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"./index.html": {Data: "viewer"}}))
			},
			want: "missing version.json",
		},
		{
			name: "viewer invalid version json",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, viewer, makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"./index.html": {Data: "viewer"}, "./version.json": {Data: "{"}}))
			},
			want: "not valid JSON",
		},
		{
			name: "viewer path traversal",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, viewer, makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"../escape": {Data: "evil"}, "./index.html": {Data: "viewer"}, "./version.json": {Data: versionJSON}}))
			},
			want: "path traversal",
		},
		{
			name: "cli invalid gzip",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, cli, []byte("not gzip"))
			},
			want: "opening gzip stream",
		},
		{
			name: "cli missing binary",
			mutate: func(assets map[string][]byte) {
				replaceArchiveWithChecksum(t, assets, cli, makeTarGz(t, map[string]struct {
					Data string
					Mode int64
				}{"README": {Data: "readme"}}))
			},
			want: "missing ci-report",
		},
		{
			name: "checksum empty",
			mutate: func(assets map[string][]byte) {
				assets[viewer+checksumSuffix] = []byte{}
			},
			want: "checksum file is empty",
		},
		{
			name: "checksum multiline",
			mutate: func(assets map[string][]byte) {
				assets[viewer+checksumSuffix] = []byte(strings.Repeat("0", 64) + "  " + viewer + "\n" + strings.Repeat("0", 64) + "  " + viewer + "\n")
			},
			want: "expected exactly one checksum line",
		},
		{
			name: "checksum invalid digest",
			mutate: func(assets map[string][]byte) {
				assets[viewer+checksumSuffix] = []byte("not-a-digest  " + viewer + "\n")
			},
			want: "invalid SHA-256 digest",
		},
		{
			name: "checksum invalid fields",
			mutate: func(assets map[string][]byte) {
				assets[viewer+checksumSuffix] = []byte("only-one-field\n")
			},
			want: "expected '<sha256>  <filename>'",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assets := legacyReleaseAssets(t, tag)
			tc.mutate(assets)
			err := verifyAssetSet(t.Context(), tag, assets)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("verifyAssetSet error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func makeRawTarGz(t *testing.T, headers []*tar.Header) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for _, header := range headers {
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := tarWriter.Write([]byte(strings.Repeat("x", int(header.Size)))); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestArchiveScriptRejectsUnsafeArchiveEntries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		headers []*tar.Header
		want    string
	}{
		{
			name:    "absolute path",
			headers: []*tar.Header{{Name: "/etc/passwd", Mode: 0o644, Size: 1}},
			want:    "unsafe archive path",
		},
		{
			name:    "backslash path",
			headers: []*tar.Header{{Name: `dir\file`, Mode: 0o644, Size: 1}},
			want:    "unsafe archive path",
		},
		{
			name:    "duplicate entries",
			headers: []*tar.Header{{Name: "file", Mode: 0o644, Size: 1}, {Name: "file", Mode: 0o644, Size: 1}},
			want:    "duplicate archive entry",
		},
		{
			name:    "symlink entry",
			headers: []*tar.Header{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "target", Mode: 0o777}},
			want:    "non-regular",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			archive := filepath.Join(root, "fixture.tar.gz")
			if err := os.WriteFile(archive, makeRawTarGz(t, tc.headers), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := runArchiveScript(context.Background(), "extract-tar-gz", archive, filepath.Join(root, "out"), "fixture")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("archive script error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestClientErrorClassificationAndResponseDecoding(t *testing.T) {
	t.Parallel()
	releasePath := "/repos/" + testRepo + "/releases/500898224"

	t.Run("unauthorized is permission error", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		m.addFault("GET", releasePath, 401, `{"message":"Bad credentials"}`)
		client := newTestClient(t, m, nil)
		_, err := Resolve(context.Background(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if err == nil || !strings.Contains(err.Error(), "authentication or authorization failed") || !strings.Contains(err.Error(), "HTTP 401") {
			t.Fatalf("Resolve error = %v, want HTTP 401 permission classification", err)
		}
	})
	t.Run("too many requests is retried", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		m.addFault("GET", releasePath, 429, `{"message":"too many requests"}`)
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if plan.ReleaseID != testReleaseID {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		count := 0
		for _, req := range m.requestsSnapshot() {
			if req.Path == releasePath {
				count++
			}
		}
		if count != 2 {
			t.Fatalf("expected retry after 429, got %d requests", count)
		}
	})
	t.Run("retry-after 403 is rate limited and retried", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
		m.addFaultWithHeaders("GET", releasePath, 403, `{"message":"secondary rate limit"}`, map[string]string{"Retry-After": "1"})
		client := newTestClient(t, m, nil)
		plan := mustPlan(t, client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if plan.ReleaseID != testReleaseID {
			t.Fatalf("unexpected plan: %+v", plan)
		}
	})
	t.Run("upload response decode error", func(t *testing.T) {
		t.Parallel()
		m := newMockGitHub(t)
		client := newTestClient(t, m, nil)
		release := &Release{ID: 42, UploadURL: m.server.URL + "/uploads/releases/42/assets{?name,label}"}
		m.addFault("POST", "/uploads/releases/42/assets", 200, "not-json")
		_, err := client.UploadAsset(context.Background(), release, "asset.bin", []byte("data"))
		if err == nil || !strings.Contains(err.Error(), "decoding uploaded asset") {
			t.Fatalf("UploadAsset error = %v, want decode error", err)
		}
	})
	t.Run("sendJSON marshal error and URL/helper branches", func(t *testing.T) {
		t.Parallel()
		client, err := NewClient(testRepo, "token")
		if err != nil {
			t.Fatal(err)
		}
		if err := client.sendJSON(context.Background(), "POST", "/x", make(chan int), nil); err == nil || !strings.Contains(err.Error(), "encoding GitHub API request") {
			t.Fatalf("sendJSON error = %v, want marshal error", err)
		}
		if _, err := (&Client{}).resolveURL("/x"); err == nil {
			t.Fatal("empty base URL should fail")
		}
		if got := extractMessage(nil); got != "" {
			t.Fatalf("extractMessage(nil) = %q", got)
		}
		if got := extractMessage([]byte(`{"message":"trimmed   message"}`)); got != "trimmed message" {
			t.Fatalf("extractMessage JSON = %q", got)
		}
		long := extractMessage([]byte(strings.Repeat("a", 600)))
		if len(long) != 503 || !strings.HasSuffix(long, "...") {
			t.Fatalf("extractMessage long length = %d", len(long))
		}
	})
}

func TestCheckRunPaginationFindsSuccessOnSecondPage(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	setupValidRelease(m, testReleaseID, "v0.1.0", testSHA, true)
	m.checks[testSHA] = nil
	for index := 0; index < 100; index++ {
		m.addCheckRun(testSHA, fmt.Sprintf("ci-other-%d", index), testSHA, "completed", "success", "github-actions")
	}
	m.addCheckRun(testSHA, "ci-success", testSHA, "completed", "success", "github-actions")
	client := newTestClient(t, m, nil)
	plan := mustPlan(t, client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
	if plan.ReleaseID != testReleaseID {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	pages := map[string]bool{}
	for _, req := range m.requestsSnapshot() {
		if strings.HasSuffix(req.Path, "/check-runs") {
			pages[req.Query.Get("page")] = true
		}
	}
	if !pages["1"] || !pages["2"] {
		t.Fatalf("expected check-run pagination pages 1 and 2, got %v", pages)
	}
}

func TestInvalidCommitAndCheckRunErrors(t *testing.T) {
	t.Parallel()
	m := newMockGitHub(t)
	client := newTestClient(t, m, nil)
	if err := validateCommit(context.Background(), client, "bad", "main"); err == nil || !strings.Contains(err.Error(), "invalid release commit SHA") {
		t.Fatalf("validateCommit invalid SHA error = %v", err)
	}
	m.addFault("GET", "/repos/"+testRepo+"/compare/"+testSHA+"...main", 500, `{"message":"boom"}`)
	client.MaxAttempts = 1
	if err := validateCommit(context.Background(), client, testSHA, "main"); err == nil || !strings.Contains(err.Error(), "failed to verify commit") {
		t.Fatalf("validateCommit compare error = %v", err)
	}
	if err := describeMissingCISuccess(testSHA, 0, nil); err == nil || !strings.Contains(err.Error(), "no ci-success check run") {
		t.Fatalf("describeMissingCISuccess empty error = %v", err)
	}
	if err := describeMissingCISuccess(testSHA, 1, []string{"failed"}); err == nil || !strings.Contains(err.Error(), "observed failed") {
		t.Fatalf("describeMissingCISuccess observed error = %v", err)
	}
	if got := checkRunAppSlug(checkRun{}); got != "" {
		t.Fatalf("checkRunAppSlug nil = %q", got)
	}
}
