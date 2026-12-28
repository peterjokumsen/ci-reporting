package release

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

func TestCLIValidationAndOutputHelpers(t *testing.T) {
	env := map[string]string{
		"GITHUB_TOKEN":      "token-value",
		"GITHUB_REPOSITORY": testRepo,
		"GITHUB_EVENT_NAME": EventWorkflowDispatch,
		"GITHUB_REF":        "refs/heads/feature",
		"INPUT_VERSION":     "v0.1.0",
	}
	var stdout, stderr bytes.Buffer
	code := RunCLI(context.Background(), []string{"plan", "--outputs-file", t.TempDir() + "/out"}, &stdout, &stderr, func(key string) string { return env[key] })
	if code != 1 || !strings.Contains(stderr.String(), "must run from refs/heads/main") {
		t.Fatalf("non-main dispatch: code=%d stderr=%s", code, stderr.String())
	}
	if strings.Contains(stdout.String()+stderr.String(), "token-value") {
		t.Fatal("token leaked in error output")
	}

	if err := WriteGitHubOutputs("", Plan{Mode: ModeVerifyPublished}); err != nil {
		t.Fatalf("empty output path should be a no-op: %v", err)
	}
	createOutputs := t.TempDir() + "/create-outputs"
	if err := WriteGitHubOutputs(createOutputs, Plan{Mode: ModeCreatePrerelease, Tag: "v0.2.0-rc.1", SHA: testSHA, Prerelease: true, Draft: true}); err != nil {
		t.Fatal(err)
	}
	createData, err := os.ReadFile(createOutputs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(createData), "release_id=\n") || !strings.Contains(string(createData), "mode=create-prerelease\n") {
		t.Fatalf("unexpected create-prerelease outputs: %q", string(createData))
	}
	if err := WriteGitHubOutputs(t.TempDir(), Plan{Mode: ModeVerifyPublished}); err == nil {
		t.Fatal("writing outputs to a directory should fail")
	}
	if envDefault(nil, "ANY") != "" {
		t.Fatal("nil getenv should return empty string")
	}
	if got := baseURLFromEnv(func(string) string { return "" }); got != "https://api.github.com" {
		t.Fatalf("default base URL = %q", got)
	}
	if got := tokenFromEnv(func(key string) string {
		if key == "GITHUB_TOKEN" {
			return "fallback"
		}
		return ""
	}); got != "fallback" {
		t.Fatalf("token fallback = %q", got)
	}

	// Publish option validation happens before any API call; exercise CLI flag parsing.
	envPublish := map[string]string{
		"GH_TOKEN":           "token-value",
		"GITHUB_API_URL":     "http://127.0.0.1:1",
		"GITHUB_REPOSITORY":  testRepo,
		"RELEASE_MODE":       "unsupported",
		"RELEASE_TAG":        "v0.1.0",
		"RELEASE_SHA":        testSHA,
		"RELEASE_ASSETS_DIR": t.TempDir(),
	}
	stderr.Reset()
	code = RunCLI(context.Background(), []string{"publish", "--prerelease=false"}, &stdout, &stderr, func(key string) string { return envPublish[key] })
	if code != 1 || !strings.Contains(stderr.String(), "unsupported publish mode") {
		t.Fatalf("invalid publish mode: code=%d stderr=%s", code, stderr.String())
	}
}

func TestValidateRepoAndUploadURLFallback(t *testing.T) {
	for _, repo := range []string{"", "only-owner", "owner/repo/extra", "bad owner/repo"} {
		if _, err := NewClient(repo, "token"); err == nil {
			t.Errorf("NewClient(%q) should fail", repo)
		}
	}
	client, err := NewClient(testRepo, "token")
	if err != nil {
		t.Fatal(err)
	}
	release := &Release{ID: 42, UploadURL: "https://uploads.github.com/repos/o/r/releases/42/assets{?name,label}"}
	uploadURL, err := client.uploadURL(release, "asset name.bin")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(uploadURL, "name=asset+name.bin") && !strings.Contains(uploadURL, "name=asset%20name.bin") {
		t.Fatalf("unexpected upload URL: %s", uploadURL)
	}
	release.UploadURL = ""
	fallback, err := client.uploadURL(release, "file.bin")
	if err != nil {
		t.Fatal(err)
	}
	if fallback != "https://api.github.com/repos/"+testRepo+"/releases/42/assets?name=file.bin" {
		t.Fatalf("unexpected fallback upload URL: %s", fallback)
	}
}
