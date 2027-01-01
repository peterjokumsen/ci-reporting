package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testRepo = "peterjokumsen/ci-reporting"

type skipAssetArchiveVerificationKey struct{}

func init() {
	realVerify := verifyAssetArchiveSet
	verifyAssetArchiveSet = func(ctx context.Context, tag string, contract AssetContract, dir string) error {
		if skip, _ := ctx.Value(skipAssetArchiveVerificationKey{}).(bool); skip {
			return nil
		}
		return realVerify(ctx, tag, contract, dir)
	}
}

func fastAssetContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipAssetArchiveVerificationKey{}, true)
}

type mockAsset struct {
	ID           int64
	Name         string
	Data         []byte
	State        string
	Digest       string
	SizeOverride int64
	OverrideSize bool
}

type mockRelease struct {
	ID              int64
	TagName         string
	Name            string
	Draft           bool
	Prerelease      bool
	TargetCommitish string
	Body            string
	Assets          []*mockAsset
}

type mockTagObject struct {
	SHA        string
	TargetType string
	TargetSHA  string
}

type mockTag struct {
	Type string
	SHA  string
}

type mockCheckRun struct {
	Name       string
	HeadSHA    string
	Status     string
	Conclusion string
	AppSlug    string
}

type mockRequest struct {
	Method    string
	Path      string
	Query     url.Values
	Body      []byte
	UploadKey string
}

type mockFault struct {
	Status  int
	Body    string
	Headers map[string]string
}

type mockGitHub struct {
	t            *testing.T
	mu           sync.Mutex
	server       *httptest.Server
	releases     map[int64]*mockRelease
	tags         map[string]mockTag
	tagObjs      map[string]mockTagObject
	compares     map[string]string
	checks       map[string][]mockCheckRun
	legacySource map[string]bool
	nextRel      int64
	nextAsst     int64
	requests     []mockRequest
	faults       map[string][]mockFault
	after        func(method, path string)
}

func newMockGitHub(t *testing.T) *mockGitHub {
	t.Helper()
	m := &mockGitHub{
		t:            t,
		releases:     map[int64]*mockRelease{},
		tags:         map[string]mockTag{},
		tagObjs:      map[string]mockTagObject{},
		compares:     map[string]string{},
		checks:       map[string][]mockCheckRun{},
		legacySource: map[string]bool{},
		nextRel:      1000,
		nextAsst:     5000,
		faults:       map[string][]mockFault{},
	}
	m.server = httptest.NewServer(m)
	t.Cleanup(m.server.Close)
	return m
}

func newTestClient(t *testing.T, m *mockGitHub, log io.Writer) *Client {
	t.Helper()
	client, err := NewClient(testRepo, "test-secret-token-value")
	if err != nil {
		t.Fatal(err)
	}
	client.BaseURL = m.server.URL
	client.Log = log
	client.Backoff = func(attempt int) time.Duration { return time.Duration(attempt) * time.Millisecond }
	client.Sleep = func(_ context.Context, _ time.Duration) error { return nil }
	return client
}

func (m *mockGitHub) ensureNextLocked() {
	for id := range m.releases {
		if id >= m.nextRel {
			m.nextRel = id + 1
		}
	}
	for _, release := range m.releases {
		for _, asset := range release.Assets {
			if asset.ID >= m.nextAsst {
				m.nextAsst = asset.ID + 1
			}
		}
	}
}

func (m *mockGitHub) addRelease(id int64, tag string, draft, prerelease bool, target, body string) *mockRelease {
	m.mu.Lock()
	defer m.mu.Unlock()
	release := &mockRelease{
		ID:              id,
		TagName:         tag,
		Name:            tag,
		Draft:           draft,
		Prerelease:      prerelease,
		TargetCommitish: target,
		Body:            body,
	}
	m.releases[id] = release
	m.ensureNextLocked()
	return release
}

func (m *mockGitHub) setLightweightTag(tag, sha string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tags[tag] = mockTag{Type: "commit", SHA: sha}
}

func (m *mockGitHub) setAnnotatedTag(tag, tagObjectSHA, commitSHA string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tagObjs[tagObjectSHA] = mockTagObject{SHA: tagObjectSHA, TargetType: "commit", TargetSHA: commitSHA}
	m.tags[tag] = mockTag{Type: "tag", SHA: tagObjectSHA}
}

func (m *mockGitHub) setTagObjectDetails(tagObjectSHA, targetType, targetSHA string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tagObjs[tagObjectSHA] = mockTagObject{SHA: tagObjectSHA, TargetType: targetType, TargetSHA: targetSHA}
}

func (m *mockGitHub) setCompare(base, head, status string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.compares[base+"..."+head] = status
}

func (m *mockGitHub) addCheckRun(sha, name, headSHA, status, conclusion, appSlug string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checks[sha] = append(m.checks[sha], mockCheckRun{Name: name, HeadSHA: headSHA, Status: status, Conclusion: conclusion, AppSlug: appSlug})
}

func (m *mockGitHub) addFault(method, path string, status int, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := method + " " + path
	m.faults[key] = append(m.faults[key], mockFault{Status: status, Body: body})
}

func (m *mockGitHub) addFaultWithHeaders(method, path string, status int, body string, headers map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := method + " " + path
	m.faults[key] = append(m.faults[key], mockFault{Status: status, Body: body, Headers: headers})
}

func (m *mockGitHub) addAsset(releaseID int64, name string, data []byte, state string) *mockAsset {
	m.mu.Lock()
	defer m.mu.Unlock()
	release := m.releases[releaseID]
	if release == nil {
		m.t.Fatalf("unknown release %d", releaseID)
	}
	asset := &mockAsset{ID: m.nextAsst, Name: name, Data: append([]byte(nil), data...), State: state}
	m.nextAsst++
	if asset.State == "" {
		asset.State = "uploaded"
	}
	release.Assets = append(release.Assets, asset)
	return asset
}

func (m *mockGitHub) releaseJSONLocked(release *mockRelease) map[string]any {
	assets := make([]map[string]any, 0, len(release.Assets))
	for _, asset := range release.Assets {
		size := int64(len(asset.Data))
		if asset.OverrideSize || asset.SizeOverride > 0 {
			size = asset.SizeOverride
		}
		state := asset.State
		if state == "" {
			state = "uploaded"
		}
		entry := map[string]any{
			"id":                   asset.ID,
			"name":                 asset.Name,
			"size":                 size,
			"state":                state,
			"url":                  fmt.Sprintf("%s/repos/%s/releases/assets/%d", m.server.URL, testRepo, asset.ID),
			"browser_download_url": fmt.Sprintf("%s/download/%d/%s", m.server.URL, asset.ID, url.PathEscape(asset.Name)),
		}
		if asset.Digest != "" {
			entry["digest"] = asset.Digest
		}
		assets = append(assets, entry)
	}
	return map[string]any{
		"id":               release.ID,
		"tag_name":         release.TagName,
		"name":             release.Name,
		"draft":            release.Draft,
		"prerelease":       release.Prerelease,
		"target_commitish": release.TargetCommitish,
		"body":             release.Body,
		"upload_url":       fmt.Sprintf("%s/uploads/releases/%d/assets{?name,label}", m.server.URL, release.ID),
		"html_url":         fmt.Sprintf("https://github.com/%s/releases/tag/%s", testRepo, release.TagName),
		"assets":           assets,
	}
}

func (m *mockGitHub) requestsSnapshot() []mockRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]mockRequest, len(m.requests))
	copy(result, m.requests)
	return result
}

func (m *mockGitHub) mutationCounts() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[string]int{}
	for _, req := range m.requests {
		if req.Method == http.MethodPost || req.Method == http.MethodPatch || req.Method == http.MethodDelete {
			counts[req.Method]++
		}
	}
	return counts
}

func (m *mockGitHub) releaseSnapshot(id int64) *mockRelease {
	m.mu.Lock()
	defer m.mu.Unlock()
	release := m.releases[id]
	if release == nil {
		return nil
	}
	copyRelease := *release
	copyRelease.Assets = make([]*mockAsset, 0, len(release.Assets))
	for _, asset := range release.Assets {
		copyAsset := *asset
		copyAsset.Data = append([]byte(nil), asset.Data...)
		copyRelease.Assets = append(copyRelease.Assets, &copyAsset)
	}
	return &copyRelease
}

func (m *mockGitHub) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if payload != nil {
		_ = json.NewEncoder(w).Encode(payload)
	}
}

func (m *mockGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	body, _ := io.ReadAll(r.Body)
	m.requests = append(m.requests, mockRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Body: body})
	faultKey := r.Method + " " + r.URL.Path
	if faults := m.faults[faultKey]; len(faults) > 0 {
		fault := faults[0]
		m.faults[faultKey] = faults[1:]
		m.mu.Unlock()
		for key, value := range fault.Headers {
			w.Header().Set(key, value)
		}
		if fault.Body != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(fault.Status)
		_, _ = io.WriteString(w, fault.Body)
		return
	}
	status, payload, raw, headers := m.handleLocked(r, body)
	after := m.after
	m.mu.Unlock()
	if after != nil {
		after(r.Method, r.URL.Path)
	}
	for key, value := range headers {
		w.Header().Set(key, value)
	}
	if raw != nil {
		w.WriteHeader(status)
		_, _ = w.Write(raw)
		return
	}
	if payload == nil {
		w.WriteHeader(status)
		return
	}
	m.writeJSON(w, status, payload)
}

func (m *mockGitHub) handleLocked(r *http.Request, body []byte) (int, any, []byte, map[string]string) {
	path := r.URL.Path
	prefix := "/repos/" + testRepo
	if path == prefix+"/releases" && r.Method == http.MethodPost {
		var req createReleaseRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return http.StatusUnprocessableEntity, map[string]any{"message": "invalid request"}, nil, nil
		}
		for _, release := range m.releases {
			if release.TagName == req.TagName {
				return http.StatusUnprocessableEntity, map[string]any{"message": "already_exists"}, nil, nil
			}
		}
		if _, ok := m.tags[req.TagName]; !ok {
			m.tags[req.TagName] = mockTag{Type: "commit", SHA: req.TargetCommitish}
		}
		release := &mockRelease{
			ID:              m.nextRel,
			TagName:         req.TagName,
			Name:            req.Name,
			Draft:           req.Draft,
			Prerelease:      req.Prerelease,
			TargetCommitish: req.TargetCommitish,
		}
		if req.GenerateReleaseNotes {
			release.Body = "generated release notes"
		}
		m.nextRel++
		m.releases[release.ID] = release
		return http.StatusCreated, m.releaseJSONLocked(release), nil, nil
	}
	if path == prefix+"/releases" && r.Method == http.MethodGet {
		ids := make([]int64, 0, len(m.releases))
		for id := range m.releases {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		perPage := parseIntDefault(r.URL.Query().Get("per_page"), 30)
		page := parseIntDefault(r.URL.Query().Get("page"), 1)
		if perPage <= 0 {
			perPage = 30
		}
		if page <= 0 {
			page = 1
		}
		start := (page - 1) * perPage
		end := start + perPage
		if start > len(ids) {
			start = len(ids)
		}
		if end > len(ids) {
			end = len(ids)
		}
		result := make([]map[string]any, 0, end-start)
		for _, id := range ids[start:end] {
			result = append(result, m.releaseJSONLocked(m.releases[id]))
		}
		return http.StatusOK, result, nil, nil
	}
	if strings.HasPrefix(path, prefix+"/releases/tags/") {
		return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
	}
	if strings.HasPrefix(path, prefix+"/releases/assets/") && r.Method == http.MethodGet {
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, prefix+"/releases/assets/"), 10, 64)
		asset := m.findAssetLocked(id)
		if asset == nil {
			return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
		}
		return http.StatusOK, nil, append([]byte(nil), asset.Data...), map[string]string{"Content-Type": "application/octet-stream"}
	}
	if strings.HasPrefix(path, prefix+"/releases/assets/") && r.Method == http.MethodDelete {
		id, _ := strconv.ParseInt(strings.TrimPrefix(path, prefix+"/releases/assets/"), 10, 64)
		if !m.deleteAssetLocked(id) {
			return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
		}
		return http.StatusNoContent, nil, nil, nil
	}
	if strings.HasPrefix(path, prefix+"/releases/") {
		idPart := strings.TrimPrefix(path, prefix+"/releases/")
		id, err := strconv.ParseInt(idPart, 10, 64)
		if err == nil {
			release := m.releases[id]
			if release == nil {
				return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
			}
			switch r.Method {
			case http.MethodGet:
				return http.StatusOK, m.releaseJSONLocked(release), nil, nil
			case http.MethodPatch:
				var req struct {
					Draft      *bool `json:"draft"`
					Prerelease *bool `json:"prerelease"`
				}
				if err := json.Unmarshal(body, &req); err != nil {
					return http.StatusUnprocessableEntity, map[string]any{"message": "invalid request"}, nil, nil
				}
				if req.Draft != nil {
					release.Draft = *req.Draft
				}
				if req.Prerelease != nil {
					release.Prerelease = *req.Prerelease
				}
				return http.StatusOK, m.releaseJSONLocked(release), nil, nil
			}
		}
	}
	if strings.HasPrefix(path, "/uploads/releases/") && r.Method == http.MethodPost {
		rest := strings.TrimPrefix(path, "/uploads/releases/")
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[1] == "assets" {
			id, _ := strconv.ParseInt(parts[0], 10, 64)
			release := m.releases[id]
			if release == nil {
				return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
			}
			name := r.URL.Query().Get("name")
			asset := &mockAsset{ID: m.nextAsst, Name: name, Data: append([]byte(nil), body...), State: "uploaded"}
			m.nextAsst++
			release.Assets = append(release.Assets, asset)
			size := int64(len(asset.Data))
			return http.StatusCreated, map[string]any{"id": asset.ID, "name": asset.Name, "size": size, "state": asset.State}, nil, nil
		}
	}
	if strings.HasPrefix(path, prefix+"/contents/") && r.Method == http.MethodGet {
		relative := strings.TrimPrefix(path, prefix+"/contents/")
		ref := r.URL.Query().Get("ref")
		if !isValidSHA(ref) {
			return http.StatusUnprocessableEntity, map[string]any{"message": "invalid ref"}, nil, nil
		}
		if relative != standaloneSourceMarkerPath || m.legacySource[ref] {
			return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
		}
		return http.StatusOK, map[string]any{"type": "file", "path": relative, "sha": strings.Repeat("b", 40)}, nil, nil
	}
	if strings.HasPrefix(path, prefix+"/git/ref/tags/") {
		tag := strings.TrimPrefix(path, prefix+"/git/ref/tags/")
		found, ok := m.tags[tag]
		if !ok {
			return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
		}
		return http.StatusOK, map[string]any{
			"ref":    "refs/tags/" + tag,
			"object": map[string]any{"sha": found.SHA, "type": found.Type},
		}, nil, nil
	}
	if strings.HasPrefix(path, prefix+"/git/tags/") {
		sha := strings.TrimPrefix(path, prefix+"/git/tags/")
		found, ok := m.tagObjs[sha]
		if !ok {
			return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
		}
		return http.StatusOK, map[string]any{
			"sha":    found.SHA,
			"object": map[string]any{"sha": found.TargetSHA, "type": found.TargetType},
		}, nil, nil
	}
	if strings.HasPrefix(path, prefix+"/compare/") {
		key := strings.TrimPrefix(path, prefix+"/compare/")
		status, ok := m.compares[key]
		if !ok {
			return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
		}
		return http.StatusOK, map[string]any{"status": status}, nil, nil
	}
	if strings.Contains(path, "/commits/") && strings.HasSuffix(path, "/check-runs") && r.Method == http.MethodGet {
		sha := strings.TrimSuffix(strings.TrimPrefix(path, prefix+"/commits/"), "/check-runs")
		runs := m.checks[sha]
		perPage := parseIntDefault(r.URL.Query().Get("per_page"), 30)
		page := parseIntDefault(r.URL.Query().Get("page"), 1)
		if perPage <= 0 {
			perPage = 30
		}
		if page <= 0 {
			page = 1
		}
		start := (page - 1) * perPage
		end := start + perPage
		if start > len(runs) {
			start = len(runs)
		}
		if end > len(runs) {
			end = len(runs)
		}
		payload := make([]map[string]any, 0, end-start)
		for _, run := range runs[start:end] {
			item := map[string]any{
				"name":       run.Name,
				"head_sha":   run.HeadSHA,
				"status":     run.Status,
				"conclusion": run.Conclusion,
			}
			if run.AppSlug != "" {
				item["app"] = map[string]any{"slug": run.AppSlug}
			}
			payload = append(payload, item)
		}
		return http.StatusOK, map[string]any{"total_count": len(runs), "check_runs": payload}, nil, nil
	}
	return http.StatusNotFound, map[string]any{"message": "Not Found"}, nil, nil
}

func parseIntDefault(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func (m *mockGitHub) findAssetLocked(id int64) *mockAsset {
	for _, release := range m.releases {
		for _, asset := range release.Assets {
			if asset.ID == id {
				return asset
			}
		}
	}
	return nil
}

func (m *mockGitHub) deleteAssetLocked(id int64) bool {
	for _, release := range m.releases {
		for index, asset := range release.Assets {
			if asset.ID == id {
				release.Assets = append(release.Assets[:index], release.Assets[index+1:]...)
				return true
			}
		}
	}
	return false
}

func makeTarGz(t *testing.T, entries map[string]struct {
	Data string
	Mode int64
}) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry := entries[name]
		mode := entry.Mode
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{Name: name, Mode: mode, Size: int64(len(entry.Data))}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write([]byte(entry.Data)); err != nil {
			t.Fatal(err)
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

func testReleaseAssets(t *testing.T, tag string, standalone bool) map[string][]byte {
	t.Helper()
	viewer := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{
		"./index.html":   {Data: "<html>viewer</html>"},
		"./version.json": {Data: fmt.Sprintf(`{"version":%q,"manifestSchemaVersion":1}`, tag)},
	})
	cliScript := fmt.Sprintf("#!/bin/sh\necho 'ci-report %s'\n", tag)
	cli := makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{
		"ci-report": {Data: cliScript, Mode: 0o755},
	})
	viewerAsset := "ci-report-viewer-" + tag + ".tar.gz"
	cliAsset := "ci-report-cli-" + tag + "-linux-amd64.tar.gz"
	digest := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	assets := map[string][]byte{
		viewerAsset:             viewer,
		viewerAsset + ".sha256": []byte(digest(viewer) + "  " + viewerAsset + "\n"),
		cliAsset:                cli,
		cliAsset + ".sha256":    []byte(digest(cli) + "  " + cliAsset + "\n"),
	}
	if !standalone {
		return assets
	}
	for _, platform := range sonarLocalPlatforms {
		binary := "sonar-local"
		if strings.HasPrefix(platform, "windows-") {
			binary = "sonar-local.exe"
		}
		script := fmt.Sprintf("#!/bin/sh\nif [ \"${1:-}\" = \"--version\" ]; then echo 'sonar-local %s'; else echo 'Usage: sonar-local [options]' >&2; exit 0; fi\n", tag)
		archive := makeTarGz(t, map[string]struct {
			Data string
			Mode int64
		}{
			binary: {Data: script, Mode: 0o755},
		})
		name := sonarLocalArchiveName(tag, platform)
		assets[name] = archive
		assets[name+".sha256"] = []byte(digest(archive) + "  " + name + "\n")
	}
	return assets
}

func validReleaseAssets(t *testing.T, tag string) map[string][]byte {
	t.Helper()
	return testReleaseAssets(t, tag, true)
}

func legacyReleaseAssets(t *testing.T, tag string) map[string][]byte {
	t.Helper()
	return testReleaseAssets(t, tag, false)
}

func writeAssetsDir(t *testing.T, assets map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range assets {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func setupValidRelease(m *mockGitHub, id int64, tag, sha string, draft bool) *mockRelease {
	release := m.addRelease(id, tag, draft, isPrereleaseTag(tag), sha, "release notes")
	m.setLightweightTag(tag, sha)
	m.setCompare(sha, "main", "ahead")
	m.addCheckRun(sha, "ci-success", sha, "completed", "success", "github-actions")
	return release
}

func setupValidLegacyRelease(m *mockGitHub, id int64, tag, sha string, draft bool) *mockRelease {
	m.legacySource[sha] = true
	return setupValidRelease(m, id, tag, sha, draft)
}

func mustPlan(t *testing.T, client *Client, req ResolveRequest) Plan {
	t.Helper()
	plan, err := Resolve(t.Context(), client, req)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	return plan
}

func requestPaths(requests []mockRequest) []string {
	paths := make([]string, 0, len(requests))
	for _, request := range requests {
		paths = append(paths, request.Method+" "+request.Path)
	}
	return paths
}
