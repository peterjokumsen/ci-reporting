package sonarlocal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupSnapshotHelperFiles(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(relative, content string) {
		t.Helper()
		target := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/app\n\ngo 1.27\n")
	write("src/main.go", "package src\n")
	write("web/src/app.ts", "export const answer = 42\n")
	write("src/app.py", "answer = 42\n")
	return root
}

func TestSnapshotNormalizationHelpersCoverAllFormatsAndFailClosedPaths(t *testing.T) {
	root := setupSnapshotHelperFiles(t)
	if _, err := normalizeCoverageReportForSnapshot(nil, "unsupported", root, root, ".", ""); err == nil {
		t.Fatal("unsupported format should fail")
	}
	if _, err := normalizeCoverageReportForSnapshot([]byte("mode: atomic\nbad\n"), FormatGoCoverprofile, root, root, ".", ""); err == nil {
		t.Fatal("invalid Go record should fail")
	}
	if _, err := normalizeCoverageReportForSnapshot([]byte("mode: atomic\nsrc/missing.go:1.1,2.2 1 1\n"), FormatGoCoverprofile, root, root, ".", ""); err == nil {
		t.Fatal("missing Go source should fail")
	}
	goOutput, err := normalizeCoverageReportForSnapshot([]byte("mode: atomic\nsrc/main.go:1.1,2.2 1 1\n"), FormatGoCoverprofile, root, root, ".", "example.com/app")
	if err != nil || !strings.Contains(string(goOutput), "example.com/app/src/main.go:") {
		t.Fatalf("Go module normalization = %q, %v", goOutput, err)
	}
	goRelative, err := normalizeCoverageReportForSnapshot([]byte("mode: atomic\r\nsrc/main.go:1.1,2.2 1 1\r\n"), FormatGoCoverprofile, root, root, ".", "")
	if err != nil || !strings.Contains(string(goRelative), "\nsrc/main.go:") || !strings.HasSuffix(string(goRelative), "\n") {
		t.Fatalf("Go relative normalization = %q, %v", goRelative, err)
	}
	if _, err := normalizeGoSourcePath(root, root, ".", "", "   "); err == nil {
		t.Fatal("empty Go source path should fail")
	}
	if _, err := normalizeGoSourcePath(root, root, ".", "example.com/app", "example.com/app/src/missing.go"); err == nil {
		t.Fatal("module-prefixed missing Go source should fail")
	}
	if _, err := normalizeGoSourcePath(root, root, ".", "example.com/app", "src/missing.go"); err == nil {
		t.Fatal("relative missing Go source should fail")
	}

	lcovOutput, err := normalizeLCOVSnapshot([]byte("TN:\nSF:src/app.ts\nDA:1,1\nend_of_record\n"), root, root, "web", "")
	if err != nil || !strings.Contains(string(lcovOutput), "SF:web/src/app.ts") || !strings.Contains(string(lcovOutput), "TN:\n") {
		t.Fatalf("LCOV normalization = %q, %v", lcovOutput, err)
	}
	if _, err := normalizeLCOVSnapshot([]byte("SF:src/missing.ts\nDA:1,1\nend_of_record\n"), root, root, ".", ""); err == nil {
		t.Fatal("missing LCOV source should fail")
	}

	cobertura := `<coverage><packages><package name="src"><classes><class name="App" filename="src/app.py" version="1"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`
	coberturaOutput, err := normalizeCoberturaSnapshot([]byte(cobertura), root, root, ".", "")
	if err != nil || !strings.Contains(string(coberturaOutput), `filename="src/app.py"`) {
		t.Fatalf("Cobertura normalization = %q, %v", coberturaOutput, err)
	}
	if _, err := normalizeCoberturaSnapshot([]byte(`<coverage><class`), root, root, ".", ""); err == nil {
		t.Fatal("malformed Cobertura XML should fail")
	}
	if _, err := normalizeCoberturaSnapshot([]byte(`<coverage><classes><class filename="src/missing.py"/></classes></coverage>`), root, root, ".", ""); err == nil {
		t.Fatal("missing Cobertura source should fail")
	}

	for _, raw := range []string{"", "a\x00b", "https://example.test/a.ts", "..", "../outside.ts"} {
		if _, err := resolveSnapshotSourcePath(root, root, ".", raw); err == nil {
			t.Errorf("resolveSnapshotSourcePath(%q) should fail", raw)
		}
	}
	absolute := filepath.Join(root, "src", "main.go")
	if got, err := resolveSnapshotSourcePath(root, root, ".", absolute); err != nil || got != "src/main.go" {
		t.Fatalf("absolute source normalization = %q, %v", got, err)
	}
	if err := validateSnapshotSourceExists(root, "../outside.go"); err == nil {
		t.Fatal("unsafe snapshot source path should fail")
	}
	if err := validateSnapshotSourceExists(root, "src"); err == nil {
		t.Fatal("directory snapshot source should fail")
	}
	if got := readModulePath(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Fatalf("missing go.mod module = %q", got)
	}
	noModule := filepath.Join(t.TempDir(), "go.mod")
	if err := os.WriteFile(noModule, []byte("go 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readModulePath(noModule); got != "" {
		t.Fatalf("module-less go.mod = %q", got)
	}
	quoted := filepath.Join(t.TempDir(), "go.mod")
	if err := os.WriteFile(quoted, []byte("module \"quoted.example/app\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readModulePath(quoted); got != "quoted.example/app" {
		t.Fatalf("quoted module = %q", got)
	}
	config := snapshotConfig("")
	undeclared := CoverageReport{Language: LanguageGo, Format: FormatGoCoverprofile, Path: "other.out"}
	if _, err := coverageCommandWorkingDirectory(config, undeclared); err == nil {
		t.Fatal("undeclared report should fail")
	}
}

func TestSnapshotRemoveAndErrorBranches(t *testing.T) {
	if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), t.TempDir(), CandidateSnapshot{}); err != nil {
		t.Fatalf("empty snapshot removal = %v", err)
	}
	repo := t.TempDir()
	writeSnapshotFixture(t, repo)
	sha := runGitCommand(t, repo, "rev-parse", "HEAD")
	// Missing worktree remove path still attempts prune and returns the remove error.
	if err := (GitWorktreeSnapshotter{}).Remove(context.Background(), repo, CandidateSnapshot{Root: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("missing worktree removal should return an error")
	}
	if err := runSnapshotGit(context.Background(), repo, "rev-parse", "--verify", "--quiet", "missing-ref"); err == nil {
		t.Fatal("invalid git subcommand should fail")
	}
	t.Setenv("PATH", "")
	if err := runSnapshotGit(context.Background(), repo, "status"); err == nil {
		t.Fatal("unresolvable git should fail")
	}
	t.Setenv("PATH", filepath.Dir("/usr/bin/git")+":"+os.Getenv("PATH"))

	// Mkdir parent failure: repo root is a regular file.
	fileRepo := filepath.Join(t.TempDir(), "repo-file")
	if err := os.WriteFile(fileRepo, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), fileRepo, testCandidateSHA, nil, snapshotConfig("")); err == nil {
		t.Fatal("snapshot parent as file should fail")
	}
	// Worktree add failure with valid-shaped missing commit.
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, strings.Repeat("c", 40), nil, snapshotConfig("")); err == nil {
		t.Fatal("missing commit worktree should fail")
	}
	// Report status / path / language-format / read / normalization failures.
	baseReports := writeSnapshotReports(t, repo)
	for name, mutate := range map[string]func(*CoverageReport){
		"status":          func(r *CoverageReport) { r.Status = CoverageStatusMissing },
		"path":            func(r *CoverageReport) { r.Path = "../outside.out" },
		"language-format": func(r *CoverageReport) { r.Language = LanguagePython },
		"missing-file":    func(r *CoverageReport) { r.Path = "coverage/missing.out" },
		"digest":          func(r *CoverageReport) { r.SHA256 = strings.Repeat("0", 64) },
	} {
		t.Run("report "+name, func(t *testing.T) {
			reports := append([]CoverageReport(nil), baseReports...)
			mutate(&reports[0])
			if name == "missing-file" {
				config := snapshotConfig("")
				config.Coverage.Commands[0].Reports = append(config.Coverage.Commands[0].Reports, CoverageReportSpec{Path: "coverage/missing.out", Format: FormatGoCoverprofile, Language: LanguageGo})
				if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, config); err == nil {
					t.Fatal("missing report file should fail")
				}
				return
			}
			if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, reports, snapshotConfig("")); err == nil {
				t.Fatal("invalid report metadata should fail")
			}
		})
	}
	// Undeclared report fails after file read.
	undeclared := append([]CoverageReport(nil), baseReports...)
	undeclared[0].Language = LanguageJavaScript
	undeclared[0].Format = FormatLCOV
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, undeclared, snapshotConfig("")); err == nil {
		t.Fatal("undeclared report should fail")
	}
	// Normalization failure from invalid report contents.
	invalidData := []byte("mode: atomic\nbad\n")
	if err := os.WriteFile(filepath.Join(repo, "coverage/go/coverage.out"), invalidData, 0o644); err != nil {
		t.Fatal(err)
	}
	invalidReport := append([]CoverageReport(nil), baseReports...)
	invalidReport[0].Bytes = int64(len(invalidData))
	invalidReport[0].SHA256 = DigestData(invalidData)
	if _, err := (GitWorktreeSnapshotter{}).Create(context.Background(), repo, sha, invalidReport, snapshotConfig("")); err == nil {
		t.Fatal("normalization failure should fail")
	}

}

func TestLockFailureBranchesAndIdempotentRelease(t *testing.T) {
	repo := t.TempDir()
	release, err := (FileTargetLock{}).Lock(context.Background(), repo, testTarget)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatalf("second release should be a no-op: %v", err)
	}
	// Lock directory creation fails when .cache is a file.
	blocked := t.TempDir()
	if err := os.WriteFile(filepath.Join(blocked, ".cache"), []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (FileTargetLock{}).Lock(context.Background(), blocked, testTarget); err == nil {
		t.Fatal("lock directory creation should fail")
	}
}

type apiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f apiRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestHTTPClientHardeningCoverageBranches(t *testing.T) {
	t.Run("custom redirect callback and too many redirects", func(t *testing.T) {
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("final") == "1" {
				_, _ = w.Write([]byte(`{"organization":{"key":"org","subscription":"PAID"}}`))
				return
			}
			http.Redirect(w, r, server.URL+r.URL.Path+"?organization=org&final=1", http.StatusFound)
		}))
		defer server.Close()
		customErr := errors.New("custom redirect policy")
		baseClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return customErr }}
		client, err := NewHTTPClient(HTTPOptions{BaseURL: server.URL, Client: baseClient, MaxAttempts: 1, Sleep: func(context.Context, time.Duration) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.CheckOrganization(context.Background(), "org"); !errors.Is(err, customErr) {
			t.Fatalf("custom redirect callback error = %v", err)
		}
		loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, r.URL.String(), http.StatusFound)
		}))
		defer loop.Close()
		loopClient, err := NewHTTPClient(HTTPOptions{BaseURL: loop.URL, MaxAttempts: 1, Sleep: func(context.Context, time.Duration) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := loopClient.CheckOrganization(context.Background(), "org"); err == nil || !strings.Contains(err.Error(), "too many") {
			t.Fatalf("redirect loop error = %v", err)
		}
	})
	t.Run("response outside approved origin", func(t *testing.T) {
		transportClient := &http.Client{Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			other, _ := http.NewRequest(http.MethodGet, "https://evil.example/steal", nil)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{}`)), Header: http.Header{}, Request: other}, nil
		})}
		client, err := NewHTTPClient(HTTPOptions{BaseURL: "https://sonarcloud.io", Client: transportClient, MaxAttempts: 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.CheckOrganization(context.Background(), "org"); err == nil || !strings.Contains(err.Error(), "approved host") {
			t.Fatalf("off-origin response error = %v", err)
		}
	})
	t.Run("retry sleep failure", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()
		client, err := NewHTTPClient(HTTPOptions{BaseURL: server.URL, MaxAttempts: 2, BaseDelay: time.Nanosecond, MaxDelay: time.Nanosecond,
			Sleep: func(context.Context, time.Duration) error { return errors.New("sleep interrupted") }})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.CheckOrganization(context.Background(), "org"); err == nil || !strings.Contains(err.Error(), "sleep interrupted") {
			t.Fatalf("sleep failure error = %v", err)
		}
	})
	t.Run("max pages and gate/issues errors", func(t *testing.T) {
		pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/project_analyses/search" {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":1,"total":10},"analyses":[{"key":"a1","revision":"r1"}]}`))
				return
			}
			if r.URL.Path == "/api/issues/search" {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":1,"total":10},"issues":[` + issueJSON("i1") + `]}`))
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer pages.Close()
		client, err := NewHTTPClient(HTTPOptions{BaseURL: pages.URL, MaxAttempts: 1, PageSize: 1, MaxPages: 2, Sleep: func(context.Context, time.Duration) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.SearchAnalyses(context.Background(), "org", "proj", "branch"); err == nil || !strings.Contains(err.Error(), "more than 2 pages") {
			t.Fatalf("max pages analyses error = %v", err)
		}
		if _, err := client.SearchIssues(context.Background(), "org", "proj", "branch"); err == nil || !strings.Contains(err.Error(), "more than 2 pages") {
			t.Fatalf("max pages issues error = %v", err)
		}
		errorClient, err := NewHTTPClient(HTTPOptions{BaseURL: pages.URL, MaxAttempts: 1, Sleep: func(context.Context, time.Duration) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := errorClient.GetGate(context.Background(), "org", "proj", "analysis"); err == nil {
			t.Fatal("gate HTTP error should fail")
		}
		if _, err := errorClient.GetTask(context.Background(), "task"); err == nil {
			t.Fatal("task HTTP error should fail")
		}
		if _, err := errorClient.CheckProject(context.Background(), "org", "proj"); err == nil {
			t.Fatal("project HTTP error should fail")
		}
		if err := errorClient.getJSON(context.Background(), "/api/error", nil, &struct{}{}); err == nil {
			t.Fatal("getJSON HTTP error should fail")
		}
	})
	t.Run("page size and delay bounds", func(t *testing.T) {
		client, err := NewHTTPClient(HTTPOptions{BaseURL: "https://sonarcloud.io", PageSize: 999, MaxAttempts: 99, BaseDelay: time.Second, MaxDelay: time.Microsecond})
		if err != nil {
			t.Fatal(err)
		}
		if client.pageSize != 500 || client.maxAttempts != 5 || client.retryDelay(2) != time.Microsecond {
			t.Fatalf("bounded client settings = %+v delay=%v", client, client.retryDelay(2))
		}
		if sameAPIOrigin(nil, &url.URL{Host: "x"}) || sameAPIOrigin(&url.URL{Host: "x"}, nil) {
			t.Fatal("nil origin should not match")
		}
	})
}

func TestPageValidationRemainingBranches(t *testing.T) {
	// Exercise negative-count protection and exact expected counts.
	if err := validatePage("/x", 1, -1, pagingInfo{PageIndex: 1, PageSize: 2, Total: -1}, 0, 2); err == nil {
		t.Fatal("negative total should fail")
	}
	if err := validatePage("/x", 1, -1, pagingInfo{PageIndex: 1, PageSize: 2, Total: 1}, -1, 2); err == nil {
		t.Fatal("negative item count should fail")
	}
	if err := validatePage("/x", 2, 1, pagingInfo{PageIndex: 2, PageSize: 2, Total: 1}, 0, 2); err != nil {
		t.Fatalf("out-of-range page should clamp expected count to zero: %v", err)
	}
	sha := sha256.Sum256([]byte("lock-test"))
	target := "local-aaaaaaaaaaaa-" + hex.EncodeToString(sha[:8])
	lockDir := filepath.Join(t.TempDir(), ".cache", "sonar-local", "locks")
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(target))
	if err := os.Mkdir(filepath.Join(lockDir, hex.EncodeToString(sum[:])+".lock"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Dir(filepath.Dir(filepath.Dir(lockDir)))
	if _, err := (FileTargetLock{}).Lock(context.Background(), repo, target); err == nil {
		t.Fatal("lock path directory open should fail")
	}
}
