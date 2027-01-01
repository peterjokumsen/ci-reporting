package release

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndVerifyLocalAssetsRejectsSymlinksAndExtraCLIEntries(t *testing.T) {
	t.Parallel()
	tag := "v1.2.3"
	t.Run("symlinked expected asset", func(t *testing.T) {
		t.Parallel()
		dir, assets := stagedLegacyAssets(t, tag)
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
		t.Parallel()
		assets := legacyReleaseAssets(t, tag)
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
	t.Parallel()
	t.Run("untrusted absolute url", func(t *testing.T) {
		t.Parallel()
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
		t.Parallel()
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
		t.Parallel()
		m := newMockGitHub(t)
		m.addFault("GET", "/repos/"+testRepo+"/releases/500898224", 403, `{"message":"echo test-secret-token-value"}`)
		client := newTestClient(t, m, nil)
		_, err := Resolve(context.Background(), client, ResolveRequest{Event: EventRepositoryDispatch, Tag: "v0.1.0", ReleaseID: "500898224", ExpectedSHA: testSHA})
		if err == nil || strings.Contains(err.Error(), "test-secret-token-value") || !strings.Contains(err.Error(), "[redacted]") {
			t.Fatalf("Resolve error = %v, want redacted secret", err)
		}
	})
	t.Run("limited response reader rejects overflow", func(t *testing.T) {
		t.Parallel()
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
	t.Parallel()
	m := newMockGitHub(t)
	setupValidLegacyRelease(m, testReleaseID, "v1.2.3", testSHA, false)
	assets := legacyReleaseAssets(t, "v1.2.3")
	viewer := viewerArchiveName("v1.2.3")
	asset := m.addAsset(testReleaseID, viewer, assets[viewer], "uploaded")
	asset.SizeOverride = int64(len(assets[viewer]) + 1)
	for _, name := range legacyAssetNames("v1.2.3")[1:] {
		m.addAsset(testReleaseID, name, assets[name], "uploaded")
	}
	client := newTestClient(t, m, nil)
	release, err := client.GetReleaseByID(context.Background(), testReleaseID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = verifyRemoteAssets(context.Background(), client, release, "v1.2.3", AssetContractLegacy, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "is incomplete") {
		t.Fatalf("verifyRemoteAssets error = %v, want incomplete asset rejection", err)
	}
}

func TestReleaseClientRequiresHTTPSRestrictsRedirectsAndRedactsSignedURLs(t *testing.T) {
	t.Parallel()
	client, err := NewClient(testRepo, "raw-secret-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.resolveURL("http://api.github.com/repos/o/r"); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("http production endpoint error = %v, want HTTPS rejection", err)
	}
	localClient := &Client{BaseURL: "http://127.0.0.1:8080"}
	if _, err := localClient.resolveURL("http://127.0.0.1:8080/test"); err != nil {
		t.Fatalf("loopback http should remain allowed for local tests: %v", err)
	}
	if _, err := client.resolveURL(`https://api.github.com/x?signature=secret`); err != nil {
		t.Fatalf("trusted HTTPS URL rejected: %v", err)
	}

	t.Run("redirect to untrusted host rejected for normal requests", func(t *testing.T) {
		t.Parallel()
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"https://evil.example/next?signature=secret"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		})
		c := &Client{BaseURL: "https://api.github.com", Repo: testRepo, Token: "raw-secret-token", HTTP: &http.Client{Transport: transport}, MaxAttempts: 1}
		_, err := c.GetReleaseByID(context.Background(), 1)
		if err == nil || !strings.Contains(err.Error(), "untrusted host") {
			t.Fatalf("redirect error = %v, want untrusted host rejection", err)
		}
		if strings.Contains(err.Error(), "signature=secret") || strings.Contains(err.Error(), "raw-secret-token") {
			t.Fatalf("redirect error leaked sensitive data: %s", err)
		}
	})

	t.Run("asset redirects strip credentials on untrusted HTTPS host", func(t *testing.T) {
		t.Parallel()
		requests := 0
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			if requests == 1 {
				if req.Header.Get("Authorization") == "" {
					t.Fatal("initial API request missing authorization")
				}
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://release-assets.githubusercontent.com/signed?signature=secret"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}
			if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
				t.Fatalf("credentials leaked to redirect host: %v", req.Header)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("asset")), Header: http.Header{}, Request: req}, nil
		})
		c := &Client{BaseURL: "https://api.github.com", Repo: testRepo, Token: "raw-secret-token", HTTP: &http.Client{Transport: transport}, MaxAttempts: 1}
		data, err := c.DownloadAsset(context.Background(), 42)
		if err != nil || string(data) != "asset" {
			t.Fatalf("asset download = %q err=%v", data, err)
		}
		if requests != 2 {
			t.Fatalf("requests = %d, want 2", requests)
		}
	})

	t.Run("transport error redacts signed URL query and token", func(t *testing.T) {
		t.Parallel()
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, &url.Error{Op: "Get", URL: "https://api.github.com/repos/o/r/releases/1?signature=secret&token=raw-secret-token", Err: errors.New("dial failed raw-secret-token")}
		})
		c := &Client{BaseURL: "https://api.github.com", Repo: testRepo, Token: "raw-secret-token", HTTP: &http.Client{Transport: transport}, MaxAttempts: 1}
		_, err := c.GetReleaseByID(context.Background(), 1)
		if err == nil {
			t.Fatal("expected transport failure")
		}
		for _, forbidden := range []string{"signature=secret", "raw-secret-token"} {
			if strings.Contains(err.Error(), forbidden) {
				t.Fatalf("transport error leaked %q: %s", forbidden, err)
			}
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestReleaseClientDefensiveBranches(t *testing.T) {
	t.Parallel()
	t.Run("invalid base url and scheme", func(t *testing.T) {
		t.Parallel()
		c := &Client{BaseURL: "://invalid"}
		if _, err := c.resolveURL("/x"); err == nil {
			t.Fatal("invalid base URL should fail")
		}
		c = &Client{BaseURL: "http://api.github.com"}
		if _, err := c.resolveURL("/x"); err == nil || !strings.Contains(err.Error(), "HTTPS") {
			t.Fatalf("insecure base URL error = %v", err)
		}
		if err := validateEndpointURL(nil); err == nil {
			t.Fatal("nil endpoint URL should fail")
		}
	})
	t.Run("enterprise uploads host allowed", func(t *testing.T) {
		t.Parallel()
		c := &Client{BaseURL: "https://api.enterprise.example"}
		if !c.allowedAbsoluteHost("uploads.enterprise.example") || !c.allowedAbsoluteHost("API.ENTERPRISE.EXAMPLE") {
			t.Fatal("expected enterprise API/uploads hosts to be allowed")
		}
		if c.allowedAbsoluteHost("evil.example") {
			t.Fatal("untrusted host should be rejected")
		}
	})
	t.Run("redirect policy blocks insecure userinfo and loops", func(t *testing.T) {
		t.Parallel()
		for name, location := range map[string]string{
			"insecure": "http://evil.example/next",
			"userinfo": "https://user:pass@api.github.com/next",
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{location}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
				})
				c := &Client{BaseURL: "https://api.github.com", Repo: testRepo, Token: "token", HTTP: &http.Client{Transport: transport}, MaxAttempts: 1}
				if _, err := c.GetReleaseByID(context.Background(), 1); err == nil {
					t.Fatal("unsafe redirect should fail")
				}
			})
		}
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://api.github.com/loop"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		})
		c := &Client{BaseURL: "https://api.github.com", Repo: testRepo, Token: "token", HTTP: &http.Client{Transport: transport}, MaxAttempts: 1}
		if _, err := c.GetReleaseByID(context.Background(), 1); err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") {
			t.Fatalf("redirect loop error = %v", err)
		}
	})
	t.Run("base redirect policy error propagated", func(t *testing.T) {
		t.Parallel()
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://api.github.com/next"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		})
		c := &Client{BaseURL: "https://api.github.com", Repo: testRepo, Token: "token", MaxAttempts: 1,
			HTTP: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("custom redirect denial") }}}
		if _, err := c.GetReleaseByID(context.Background(), 1); err == nil || !strings.Contains(err.Error(), "custom redirect denial") {
			t.Fatalf("base redirect policy error = %v", err)
		}
	})
	t.Run("plain transport error sanitized", func(t *testing.T) {
		t.Parallel()
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("plain failure raw-secret-token")
		})
		c := &Client{BaseURL: "https://api.github.com", Repo: testRepo, Token: "raw-secret-token", HTTP: &http.Client{Transport: transport}, MaxAttempts: 1}
		_, err := c.GetReleaseByID(context.Background(), 1)
		if err == nil || strings.Contains(err.Error(), "raw-secret-token") || !strings.Contains(err.Error(), "plain failure") {
			t.Fatalf("plain transport error = %v", err)
		}
	})
	t.Run("absolute URL trusted https and token redaction pattern", func(t *testing.T) {
		t.Parallel()
		c := &Client{BaseURL: "https://api.github.com"}
		if _, err := c.resolveURL("https://api.github.com/x?q=1"); err != nil {
			t.Fatalf("trusted absolute URL rejected: %v", err)
		}
		if _, err := c.resolveURL("ftp://api.github.com/x"); err == nil {
			t.Fatal("unsupported absolute scheme should fail")
		}
		if _, err := c.resolveURL("https://api.github.com.evil/x"); err == nil {
			t.Fatal("host suffix spoof should fail")
		}
		if got := redactCredentials("ghp_1234567890 https://x.test/a?signature=secret", "other"); strings.Contains(got, "1234567890") || strings.Contains(got, "signature=secret") {
			t.Fatalf("redaction failed: %s", got)
		}
	})
}

func TestVerifyLocalCLIExecutionRejectsVersionMismatchWithoutCredentials(t *testing.T) {
	tag := "v1.2.3"
	assets := legacyReleaseAssets(t, tag)
	script := "#!/usr/bin/env bash\nset -euo pipefail\nif [[ -n \"${GH_TOKEN:-}${GITHUB_TOKEN:-}\" ]]; then echo leaked >&2; exit 9; fi\necho 'ci-report v9.9.9'\n"
	replaceArchiveWithChecksum(t, assets, cliArchiveName(tag), makeTarGz(t, map[string]struct {
		Data string
		Mode int64
	}{"ci-report": {Data: script, Mode: 0o755}}))
	dir := writeAssetsDir(t, assets)
	if err := VerifyLocalCLIExecution(context.Background(), tag, dir); err == nil || !strings.Contains(err.Error(), "printed \"ci-report v9.9.9\"") {
		t.Fatalf("VerifyLocalCLIExecution error = %v, want version mismatch", err)
	}
	// A matching executable succeeds even when the parent process has tokens in
	// its environment because execution uses a scrubbed environment.
	valid, _ := stagedLegacyAssets(t, tag)
	t.Setenv("GH_TOKEN", "parent-secret-token")
	t.Setenv("GITHUB_TOKEN", "parent-secret-token")
	if err := VerifyLocalCLIExecution(context.Background(), tag, valid); err != nil {
		t.Fatalf("valid CLI execution failed: %v", err)
	}
}

func TestReleaseVerificationDefensiveBranches(t *testing.T) {
	t.Parallel()
	t.Run("remote asset snapshot identity and content checks", func(t *testing.T) {
		t.Parallel()
		expected := verifiedRemoteAssets{"a": {ID: 1, SHA256: "hash"}}
		if err := verifyRemoteAssetSnapshot(expected, verifiedRemoteAssets{"a": {ID: 2, SHA256: "hash"}}); err == nil || !strings.Contains(err.Error(), "changed identity") {
			t.Fatalf("identity change error = %v", err)
		}
		if err := verifyRemoteAssetSnapshot(expected, verifiedRemoteAssets{"a": {ID: 1, SHA256: "other"}}); err == nil || !strings.Contains(err.Error(), "changed content") {
			t.Fatalf("content change error = %v", err)
		}
		if err := verifyRemoteAssetSnapshot(expected, verifiedRemoteAssets{}); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("missing snapshot error = %v", err)
		}
		if err := verifyRemoteAssetSnapshot(expected, expected); err != nil {
			t.Fatalf("matching snapshot failed: %v", err)
		}
	})
	t.Run("run archive script command error", func(t *testing.T) {
		t.Parallel()
		if _, err := runArchiveScript(context.Background(), "unknown-command"); err == nil || !strings.Contains(err.Error(), "Unknown archive verification command") {
			t.Fatalf("unknown command error = %v", err)
		}
		if _, err := runArchiveScript(context.Background(), "verify-release-dir", "bad-tag", t.TempDir()); err == nil {
			t.Fatal("invalid tag should fail")
		}
	})
	t.Run("verify local CLI execution rejects missing and symlink archives", func(t *testing.T) {
		t.Parallel()
		tag := "v1.2.3"
		if err := VerifyLocalCLIExecution(context.Background(), tag, filepath.Join(t.TempDir(), "missing")); err == nil {
			t.Fatal("missing CLI archive should fail")
		}
		if err := VerifyLocalCLIExecution(context.Background(), "bad", t.TempDir()); err == nil {
			t.Fatal("invalid tag should fail")
		}
		dir, assets := stagedLegacyAssets(t, tag)
		archive := cliArchiveName(tag)
		realPath := filepath.Join(t.TempDir(), archive)
		if err := os.WriteFile(realPath, assets[archive], 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, archive)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realPath, filepath.Join(dir, archive)); err != nil {
			t.Fatal(err)
		}
		if err := VerifyLocalCLIExecution(context.Background(), tag, dir); err == nil || !strings.Contains(err.Error(), "non-symlink") {
			t.Fatalf("symlink CLI archive error = %v", err)
		}
	})
	t.Run("remote asset metadata edge cases", func(t *testing.T) {
		t.Parallel()
		tag := "v1.2.3"
		m := newMockGitHub(t)
		setupValidLegacyRelease(m, testReleaseID, tag, testSHA, false)
		assets := legacyReleaseAssets(t, tag)
		for _, name := range legacyAssetNames(tag) {
			m.addAsset(testReleaseID, name, assets[name], "uploaded")
		}
		client := newTestClient(t, m, nil)
		if _, err := verifyRemoteAssets(context.Background(), client, nil, tag, AssetContractLegacy, nil, nil); err == nil || !strings.Contains(err.Error(), "identity") {
			t.Fatalf("nil release error = %v", err)
		}
		release, err := client.GetReleaseByID(context.Background(), testReleaseID)
		if err != nil {
			t.Fatal(err)
		}
		release.Assets[0].State = "starter"
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, nil, nil); err == nil || !strings.Contains(err.Error(), "expected uploaded") {
			t.Fatalf("asset state error = %v", err)
		}
		release.Assets[0].State = ""
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, nil, nil); err == nil || !strings.Contains(err.Error(), "expected uploaded") {
			t.Fatalf("missing asset state error = %v", err)
		}
		release.Assets[0].State = "uploaded"
		release.Assets[0].Size = 0
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, nil, nil); err == nil || !strings.Contains(err.Error(), "invalid size") {
			t.Fatalf("zero asset size error = %v", err)
		}
		release.Assets[0].Size = 999999
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, nil, nil); err == nil || !strings.Contains(err.Error(), "is incomplete") {
			t.Fatalf("asset size error = %v", err)
		}
		release.Assets[0].Size = int64(len(assets[legacyAssetNames(tag)[0]]))
		release.Assets[0].Digest = "md5:bad"
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, nil, nil); err == nil || !strings.Contains(err.Error(), "invalid digest") {
			t.Fatalf("invalid digest error = %v", err)
		}
		release.Assets[0].Digest = "sha256:" + strings.Repeat("0", 64)
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, nil, nil); err == nil || !strings.Contains(err.Error(), "digest does not match") {
			t.Fatalf("digest mismatch error = %v", err)
		}
		release.Assets[0].Digest = ""
		release.Assets[0].Size = 0
		release.Assets[0].State = "uploaded"
		release.Assets[0].Size = int64(len(assets[legacyAssetNames(tag)[0]]))
		local := legacyReleaseAssets(t, tag)
		local[legacyAssetNames(tag)[0]] = []byte("different")
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, local, nil); err == nil || !strings.Contains(err.Error(), "does not match the verified staged asset") {
			t.Fatalf("local mismatch error = %v", err)
		}
		if _, err := verifyRemoteAssets(context.Background(), client, release, tag, AssetContractLegacy, assets, io.Discard); err != nil {
			t.Fatalf("valid remote verification failed: %v", err)
		}
	})
	t.Run("archive script extraction failure paths", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		missing := filepath.Join(root, "missing.tar.gz")
		if _, err := runArchiveScript(context.Background(), "extract-tar-gz", missing, filepath.Join(root, "out"), "fixture"); err == nil {
			t.Fatal("missing tar should fail")
		}
		badZip := filepath.Join(root, "bad.zip")
		if err := os.WriteFile(badZip, []byte("not zip"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := runArchiveScript(context.Background(), "extract-zip", badZip, filepath.Join(root, "zip-out"), "fixture"); err == nil {
			t.Fatal("invalid zip should fail")
		}
		if _, err := runArchiveScript(context.Background(), "extract-viewer", "v1.2.3", root, filepath.Join(root, "viewer")); err == nil {
			t.Fatal("missing release assets should fail viewer verification")
		}
		if _, err := runArchiveScript(context.Background(), "verify-release-metadata", "v1.2.3", `{}`); err == nil {
			t.Fatal("invalid release metadata should fail")
		}
	})
}
