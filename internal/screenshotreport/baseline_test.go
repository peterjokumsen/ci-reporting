package screenshotreport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	artifacterr "github.com/peterjokumsen/ci-reporting/internal/artifact"
	"github.com/peterjokumsen/ci-reporting/internal/runattempt"
)

type fakeDownload struct {
	pngs         int
	topLevelOnly bool
	corrupt      bool
	corruptData  bool
	truncated    bool
	oversized    bool
	symlink      bool
	rawArchive   []byte
	files        map[string][]byte
	err          error
}

func encodeTinyPNG() ([]byte, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func writeTinyPNG(path string) error {
	data, err := encodeTinyPNG()
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func corruptPNGData() ([]byte, error) {
	data, err := encodeTinyPNG()
	if err != nil {
		return nil, err
	}
	if len(data) <= 42 {
		return nil, errors.New("encoded PNG too small")
	}
	data[41] ^= 0xff
	return data, nil
}

func truncatedPNGData() ([]byte, error) {
	data, err := encodeTinyPNG()
	if err != nil {
		return nil, err
	}
	if len(data) <= 16 {
		return nil, errors.New("encoded PNG too small")
	}
	return data[:len(data)-12], nil
}

func pngDataWithDimensions(width, height uint32) ([]byte, error) {
	data, err := encodeTinyPNG()
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(data[16:20], width)
	binary.BigEndian.PutUint32(data[20:24], height)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	return data, nil
}

func oversizedPNGData() ([]byte, error) {
	return pngDataWithDimensions(MaxScreenshotDimension+1, 1)
}

func oversizedPixelPNGData() ([]byte, error) {
	return pngDataWithDimensions(8192, 5000)
}

type fakeGh struct {
	runs          map[string]string
	artifacts     map[string]string
	artifactPages map[string]string
	attempts      map[string]string
	downloads     map[string]fakeDownload
	calls         []string
	runnerFail    map[string]error
	rawAttempts   bool
	onArtifacts   func()
}

func (fake *fakeGh) runner(ctx context.Context, args ...string) ([]byte, error) {
	_ = ctx
	fake.calls = append(fake.calls, strings.Join(args, " "))
	if len(args) == 0 {
		return nil, errors.New("missing args")
	}
	switch {
	case len(args) >= 2 && args[0] == "run" && args[1] == "list":
		workflow := flagValue(args, "--workflow")
		if err := fake.runnerFail["list:"+workflow]; err != nil {
			return nil, err
		}
		body, ok := fake.runs[workflow]
		if !ok {
			return []byte("[]"), nil
		}
		if body == "ERR" {
			return nil, errors.New("gh list failed")
		}
		return []byte(body), nil
	case args[0] == "api":
		return fake.api(args[1])
	default:
		return nil, fmt.Errorf("unexpected gh args %v", args)
	}
}

func (fake *fakeGh) api(rawPath string) ([]byte, error) {
	endpoint := strings.SplitN(rawPath, "?", 2)[0]
	if err := fake.runnerFail["api:"+endpoint]; err != nil {
		return nil, err
	}
	if matches := regexp.MustCompile(`/actions/artifacts/([0-9]+)/zip$`).FindStringSubmatch(endpoint); len(matches) == 2 {
		return fake.downloadZip(matches[1])
	}
	if matches := regexp.MustCompile(`runs/([0-9]+)/artifacts$`).FindStringSubmatch(endpoint); len(matches) == 2 {
		if fake.onArtifacts != nil {
			fake.onArtifacts()
		}
		if fake.artifactPages != nil {
			page := regexp.MustCompile(`[?&]page=([0-9]+)`).FindStringSubmatch(rawPath)
			pageNumber := "1"
			if len(page) == 2 {
				pageNumber = page[1]
			}
			if body, ok := fake.artifactPages[matches[1]+":"+pageNumber]; ok {
				return []byte(body), nil
			}
		}
		body, ok := fake.artifacts[matches[1]]
		if !ok {
			return []byte(`{"artifacts":[]}`), nil
		}
		return []byte(body), nil
	}
	if matches := regexp.MustCompile(`runs/([0-9]+)/attempts/([0-9]+)$`).FindStringSubmatch(endpoint); len(matches) == 3 {
		attempt := 0
		if _, err := fmt.Sscanf(matches[2], "%d", &attempt); err != nil {
			return nil, err
		}
		return fake.attemptMetadata(matches[1], attempt)
	}
	if matches := regexp.MustCompile(`runs/([0-9]+)$`).FindStringSubmatch(endpoint); len(matches) == 2 {
		return fake.attemptMetadata(matches[1], 0)
	}
	return nil, fmt.Errorf("unexpected api path %q", rawPath)
}

func (fake *fakeGh) attemptMetadata(runID string, attempt int) ([]byte, error) {
	key := runID
	if attempt > 0 {
		key = fmt.Sprintf("%s:%d", runID, attempt)
	}
	if body, ok := fake.attempts[key]; ok {
		if fake.rawAttempts {
			return []byte(body), nil
		}
		return []byte(normalizeFakeAttempt(body)), nil
	}
	if attempt > 0 {
		if body, ok := fake.attempts[runID]; ok {
			var latest struct {
				RunAttempt int `json:"run_attempt"`
			}
			if json.Unmarshal([]byte(body), &latest) == nil && latest.RunAttempt == attempt {
				if fake.rawAttempts {
					return []byte(body), nil
				}
				return []byte(normalizeFakeAttempt(body)), nil
			}
		}
	}
	type listedRun struct {
		DatabaseID int64  `json:"databaseId"`
		Attempt    int    `json:"attempt"`
		CreatedAt  string `json:"createdAt"`
		HeadSha    string `json:"headSha"`
		Conclusion string `json:"conclusion"`
	}
	for _, body := range fake.runs {
		var listed []listedRun
		if err := json.Unmarshal([]byte(body), &listed); err != nil {
			continue
		}
		for _, run := range listed {
			if fmt.Sprintf("%d", run.DatabaseID) != runID {
				continue
			}
			latest := run.Attempt
			if latest <= 0 {
				latest = 1
			}
			if attempt > 0 && attempt != latest {
				return nil, fmt.Errorf("unexpected attempt %d for run %s", attempt, runID)
			}
			return json.Marshal(map[string]any{
				"id":             run.DatabaseID,
				"run_attempt":    latest,
				"head_sha":       run.HeadSha,
				"run_started_at": run.CreatedAt,
				"status":         "completed",
				"conclusion":     run.Conclusion,
				"repository":     map[string]any{"full_name": "org/repo"},
			})
		}
	}
	return nil, fmt.Errorf("unexpected run metadata request %q", key)
}

func normalizeFakeAttempt(body string) string {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		return body
	}
	if _, ok := decoded["repository"]; !ok {
		decoded["repository"] = map[string]any{"full_name": "org/repo"}
	}
	if _, ok := decoded["status"]; !ok {
		decoded["status"] = "completed"
	}
	if _, ok := decoded["conclusion"]; !ok {
		decoded["conclusion"] = "success"
	}
	normalized, err := json.Marshal(decoded)
	if err != nil {
		return body
	}
	return string(normalized)
}

func (fake *fakeGh) downloadZip(artifactID string) ([]byte, error) {
	download, ok := fake.downloads[artifactID]
	if !ok {
		return nil, fmt.Errorf("unexpected artifact download %s", artifactID)
	}
	if download.err != nil {
		return nil, download.err
	}
	if download.rawArchive != nil {
		return download.rawArchive, nil
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	if download.files != nil {
		for path, data := range download.files {
			header := &zip.FileHeader{Name: filepath.ToSlash(path), Method: zip.Deflate}
			entry, err := writer.CreateHeader(header)
			if err != nil {
				return nil, err
			}
			if _, err := entry.Write(data); err != nil {
				return nil, err
			}
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		return buffer.Bytes(), nil
	}
	for index := range download.pngs {
		path := filepath.Join("consumer-dashboard", "desktop-chrome", fmt.Sprintf("state-%d.png", index))
		if download.topLevelOnly {
			path = fmt.Sprintf("state-%d.png", index)
		}
		var data []byte
		var err error
		switch {
		case download.truncated:
			data, err = truncatedPNGData()
		case download.corruptData:
			data, err = corruptPNGData()
		case download.oversized:
			data, err = oversizedPNGData()
		case download.corrupt:
			data = []byte("not-a-png")
		default:
			data, err = encodeTinyPNG()
		}
		if err != nil {
			return nil, err
		}
		header := &zip.FileHeader{Name: filepath.ToSlash(path), Method: zip.Deflate}
		if download.symlink {
			header.SetMode(os.ModeSymlink | 0o777)
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write(data); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func flagValue(args []string, name string) string {
	for index := range len(args) - 1 {
		if args[index] == name {
			return args[index+1]
		}
	}
	return ""
}

func TestSelectBaselineChoosesLatestValidAcrossWorkflows(t *testing.T) {
	root := t.TempDir()
	destination := filepath.Join(root, "baseline")
	if err := os.MkdirAll(filepath.Join(destination, "stale"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "stale", "old.png"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": `[
				{"databaseId":100,"attempt":2,"conclusion":"success","createdAt":"2026-12-21T18:00:00Z","headSha":"552e432b703fc3fcbca3e6717b95780d1ccf6610","url":"https://example.test/runs/100"},
				{"databaseId":101,"attempt":1,"conclusion":"success","createdAt":"2026-12-20T18:00:00Z","headSha":"387d3efcdffb61e67af44a65270cf109c2c85756","url":"https://example.test/runs/101"}
			]`,
			"ci.yml": `[
				{"databaseId":201,"conclusion":"failure","createdAt":"2026-12-22T11:00:00Z","headSha":"0d0edae905cc4e79cad8d123e66a87b7ee5f7f90","url":"https://example.test/runs/201"},
				{"databaseId":200,"conclusion":"success","createdAt":"2026-12-22T10:00:00Z","headSha":"f6f16a14a563c8a97f128a3036d2566f6311857e","url":"https://example.test/runs/200"}
			]`,
			"ignored.yml": `[
				{"databaseId":900,"conclusion":"success","createdAt":"2026-12-22T12:00:00Z","headSha":"7e4897fd2ca7302452530290fc16cedeaa7ef949","url":"https://example.test/runs/900"}
			]`,
		},
		artifacts: map[string]string{
			"200": `{"artifacts":[{"id":1,"name":"web-screenshots","expired":true,"created_at":"2026-12-22T10:01:00Z","expires_at":"2026-03-22T10:00:00Z"}]}`,
			"201": `{"artifacts":[{"id":2,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T11:01:00Z"}]}`,
			"100": `{"artifacts":[{"id":3,"name":"playwright-report-web"},{"id":4,"name":"web-screenshots","expired":false,"created_at":"2026-12-21T18:01:00Z","expires_at":"2027-03-21T18:00:00Z"}]}`,
		},
		downloads: map[string]fakeDownload{
			"4": {pngs: 3},
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"nightly-e2e.yml", "ci.yml"},
		ArtifactName: "web-screenshots",
		Destination:  destination,
		Repository:   "org/repo",
		ExcludeRunID: 999,
		MaxRuns:      10,
		Runner:       fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable {
		t.Fatalf("status = %q, want available", selection.Status)
	}
	if selection.Label != "nightly-e2e.yml run #100" {
		t.Fatalf("label = %q", selection.Label)
	}
	if selection.PNGCount != 3 || selection.Workflow != "nightly-e2e.yml" {
		t.Fatalf("selection = %+v", selection)
	}
	if selection.Run == nil || selection.Run.Commit != "552e432b703fc3fcbca3e6717b95780d1ccf6610" ||
		selection.Run.Attempt != 2 ||
		selection.Run.RunURL != "https://example.test/runs/100" ||
		selection.Run.Branch != "main" ||
		selection.Run.CapturedAt != "2026-12-21T18:01:00Z" ||
		selection.Run.Status != "succeeded" || selection.Run.Scope != "full" {
		t.Fatalf("run = %+v", selection.Run)
	}
	if _, err := os.Stat(filepath.Join(destination, "stale", "old.png")); !os.IsNotExist(err) {
		t.Fatalf("stale baseline file should have been removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, "consumer-dashboard", "desktop-chrome", "state-0.png")); err != nil {
		t.Fatalf("downloaded baseline missing: %v", err)
	}
	joinedCalls := strings.Join(fake.calls, "\n")
	if !strings.Contains(joinedCalls, "run list --repo org/repo --workflow nightly-e2e.yml") {
		t.Fatalf("expected run listing to be scoped to the configured repository: %s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "name=web-screenshots") {
		t.Fatalf("expected server-side artifact name filtering: %s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "api repos/org/repo/actions/runs/200/artifacts") ||
		!strings.Contains(joinedCalls, "api repos/org/repo/actions/runs/100/artifacts") {
		t.Fatalf("expected newest successful runs to be inspected first: %s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "api repos/org/repo/actions/artifacts/4/zip") {
		t.Fatalf("expected exact attempt artifact download by id: %s", joinedCalls)
	}
	if strings.Contains(joinedCalls, "runs/101/artifacts") {
		t.Fatalf("should stop after selecting valid latest artifact: %s", joinedCalls)
	}
}

func TestSelectBaselineScopesArtifactToRecordedAttempt(t *testing.T) {
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": `[
				{"databaseId":700,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"6c753244899742f22d80a4472787cc480c60e7ce","url":"https://example.test/runs/700"}
			]`,
		},
		attempts: map[string]string{
			"700": `{"id":700,"run_attempt":2,"head_sha":"6c753244899742f22d80a4472787cc480c60e7ce","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
		},
		artifacts: map[string]string{
			"700": `{"artifacts":[
				{"id":70,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T09:30:00Z"},
				{"id":71,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T10:01:00Z"}
			]}`,
		},
		downloads: map[string]fakeDownload{
			"71": {pngs: 2},
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable || selection.Run == nil ||
		selection.Run.RunID != int64(700) || selection.Run.Attempt != 2 || selection.PNGCount != 2 {
		t.Fatalf("selection = %+v run = %+v", selection, selection.Run)
	}
	joinedCalls := strings.Join(fake.calls, "\n")
	if !strings.Contains(joinedCalls, "api repos/org/repo/actions/artifacts/71/zip") {
		t.Fatalf("expected latest attempt artifact download: %s", joinedCalls)
	}
	if strings.Contains(joinedCalls, "actions/artifacts/70/zip") {
		t.Fatalf("older attempt artifact must not be downloaded: %s", joinedCalls)
	}
}

func TestSelectBaselineFallsBackPastPartialRerunArtifact(t *testing.T) {
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": `[
				{"databaseId":800,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"6e1a5f0e80441454b842ddbb4a7be67f0f428d0f","url":"https://example.test/runs/800"},
				{"databaseId":799,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T08:00:00Z","headSha":"387d3efcdffb61e67af44a65270cf109c2c85756","url":"https://example.test/runs/799"}
			]`,
		},
		attempts: map[string]string{
			"800": `{"id":800,"run_attempt":2,"head_sha":"6e1a5f0e80441454b842ddbb4a7be67f0f428d0f","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
		},
		artifacts: map[string]string{
			"800": `{"artifacts":[{"id":80,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T09:30:00Z"}]}`,
			"799": `{"artifacts":[{"id":79,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T08:30:00Z"}]}`,
		},
		downloads: map[string]fakeDownload{
			"79": {pngs: 1},
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable || selection.Run == nil ||
		selection.Run.RunID != int64(799) || selection.Run.Attempt != 1 ||
		selection.Run.Commit != "387d3efcdffb61e67af44a65270cf109c2c85756" || selection.PNGCount != 1 {
		t.Fatalf("selection = %+v run = %+v", selection, selection.Run)
	}
	joinedCalls := strings.Join(fake.calls, "\n")
	if strings.Contains(joinedCalls, "actions/artifacts/80/zip") {
		t.Fatalf("partial rerun artifact from attempt 1 must not be attributed to attempt 2: %s", joinedCalls)
	}
	if !strings.Contains(joinedCalls, "actions/artifacts/79/zip") {
		t.Fatalf("expected older valid run artifact download: %s", joinedCalls)
	}
}

func TestSelectBaselineUsesHistoricalListedAttemptWindow(t *testing.T) {
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": `[
				{"databaseId":900,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"9f4ec6d0f2ae16551d600db3261072c8c99f4c1f","url":"https://example.test/runs/900"}
			]`,
		},
		attempts: map[string]string{
			"900":   `{"id":900,"run_attempt":2,"head_sha":"9f4ec6d0f2ae16551d600db3261072c8c99f4c1f","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
			"900:1": `{"id":900,"run_attempt":1,"head_sha":"9f4ec6d0f2ae16551d600db3261072c8c99f4c1f","run_started_at":"2026-12-22T09:00:00Z","conclusion":"success"}`,
			"900:2": `{"id":900,"run_attempt":2,"head_sha":"9f4ec6d0f2ae16551d600db3261072c8c99f4c1f","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
		},
		artifacts: map[string]string{
			"900": `{"artifacts":[
				{"id":90,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T09:30:00Z"},
				{"id":91,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T10:30:00Z"}
			]}`,
		},
		downloads: map[string]fakeDownload{
			"90": {pngs: 1},
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable || selection.Run == nil ||
		selection.Run.RunID != int64(900) || selection.Run.Attempt != 1 || selection.PNGCount != 1 {
		t.Fatalf("selection = %+v run = %+v", selection, selection.Run)
	}
	joinedCalls := strings.Join(fake.calls, "\n")
	if !strings.Contains(joinedCalls, "actions/runs/900/attempts/1") ||
		!strings.Contains(joinedCalls, "actions/runs/900/attempts/2") ||
		!strings.Contains(joinedCalls, "actions/artifacts/90/zip") ||
		strings.Contains(joinedCalls, "actions/artifacts/91/zip") {
		t.Fatalf("historical attempt window was not enforced: %s", joinedCalls)
	}
}

func TestSelectBaselineRejectsMismatchedAttemptMetadata(t *testing.T) {
	tests := []struct {
		name       string
		fake       *fakeGh
		wantReason string
		wantLabel  string
	}{
		{
			name: "metadata API failure",
			fake: &fakeGh{
				runs:       map[string]string{"nightly-e2e.yml": `[{"databaseId":910,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/910"}]`},
				runnerFail: map[string]error{"api:repos/org/repo/actions/runs/910": errors.New("api failed")},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "malformed run list",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `not-json`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "malformed attempt metadata",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":911,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/911"}]`},
				attempts: map[string]string{"911": `not-json`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "metadata run id mismatch",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":912,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/912"}]`},
				attempts: map[string]string{"912": `{"id":999,"run_attempt":1,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T03:00:00Z"}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "listed attempt exceeds latest",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":913,"attempt":3,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/913"}]`},
				attempts: map[string]string{"913": `{"id":913,"run_attempt":2,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T03:00:00Z"}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "attempt metadata mismatch",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":914,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/914"}]`},
				attempts: map[string]string{
					"914":   `{"id":914,"run_attempt":3,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T04:00:00Z"}`,
					"914:2": `{"id":914,"run_attempt":9,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T03:00:00Z"}`,
				},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "head sha mismatch",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":915,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"7e240de74fb1ed08fa08d38063f6a6a91462a815","url":"https://example.test/915"}]`},
				attempts: map[string]string{"915": `{"id":915,"run_attempt":1,"head_sha":"5cb138284d431abd6a053a56625ec088bfb88912","run_started_at":"2026-12-22T03:00:00Z"}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "missing attempt start",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":916,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/916"}]`},
				attempts: map[string]string{"916": `{"id":916,"run_attempt":1,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":""}`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "next attempt query failure",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":917,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/917"}]`},
				attempts: map[string]string{
					"917":   `{"id":917,"run_attempt":2,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T04:00:00Z"}`,
					"917:1": `{"id":917,"run_attempt":1,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T03:00:00Z"}`,
				},
				runnerFail: map[string]error{"api:repos/org/repo/actions/runs/917/attempts/2": errors.New("next attempt query failed")},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "next attempt metadata mismatch",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":918,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/918"}]`},
				attempts: map[string]string{
					"918":   `{"id":918,"run_attempt":2,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T04:00:00Z"}`,
					"918:1": `{"id":918,"run_attempt":1,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T03:00:00Z"}`,
					"918:2": `{"id":918,"run_attempt":9,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T04:00:00Z"}`,
				},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "next attempt starts before current attempt",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":919,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/919"}]`},
				attempts: map[string]string{
					"919":   `{"id":919,"run_attempt":2,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T04:00:00Z"}`,
					"919:1": `{"id":919,"run_attempt":1,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T03:00:00Z"}`,
					"919:2": `{"id":919,"run_attempt":2,"head_sha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","run_started_at":"2026-12-22T02:00:00Z"}`,
				},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "malformed artifact list",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":920,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/920"}]`},
				artifacts: map[string]string{"920": `not-json`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "artifact missing timestamp",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":921,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/921"}]`},
				artifacts: map[string]string{"921": `{"artifacts":[{"id":21,"name":"web-screenshots","expired":false}]}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "artifact invalid timestamp",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":922,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/922"}]`},
				artifacts: map[string]string{"922": `{"artifacts":[{"id":22,"name":"web-screenshots","expired":false,"created_at":"not-a-time"}]}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "artifact missing id",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":923,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/923"}]`},
				artifacts: map[string]string{"923": `{"artifacts":[{"id":0,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			selection, err := SelectBaseline(context.Background(), BaselineOptions{
				Workflows:    []string{"nightly-e2e.yml"},
				Destination:  filepath.Join(t.TempDir(), "baseline"),
				Repository:   "org/repo",
				ExcludeRunID: 999,
				Runner:       test.fake.runner,
			})
			if err != nil {
				t.Fatal(err)
			}
			if selection.Status != BaselineStatusUnavailable || selection.Reason != test.wantReason ||
				selection.Label != test.wantLabel || selection.Run != nil {
				t.Fatalf("selection = %+v", selection)
			}
		})
	}
}

func TestSelectBaselineArtifactDispositions(t *testing.T) {
	start := mustParseTime(t, "2026-12-22T10:00:00Z")
	end := mustParseTime(t, "2026-12-22T11:00:00Z")
	window := runattempt.Window{Start: start, End: &end}
	if artifact, outcome := selectBaselineArtifact([]ghArtifact{
		{ID: 1, Name: "other", CreatedAt: "2026-12-22T10:30:00Z"},
	}, "web-screenshots", window, "nightly-e2e.yml"); outcome != baselineOutcomeMissing || artifact.ID != 0 {
		t.Fatalf("missing = %+v %q", artifact, outcome)
	}
	if _, outcome := selectBaselineArtifact(nil, "web-screenshots", window, "ci.yml"); outcome != baselineOutcomeSkipped {
		t.Fatalf("ci skip outcome = %q", outcome)
	}
	if _, outcome := selectBaselineArtifact([]ghArtifact{
		{ID: 2, Name: "web-screenshots", CreatedAt: "2026-12-22T11:00:00Z"},
	}, "web-screenshots", window, "nightly-e2e.yml"); outcome != baselineOutcomeIncompatible {
		t.Fatalf("window-end artifact outcome = %q", outcome)
	}
	if _, outcome := selectBaselineArtifact([]ghArtifact{
		{ID: 3, Name: "web-screenshots", CreatedAt: "2026-12-22T10:30:00Z", Expired: true},
	}, "web-screenshots", window, "nightly-e2e.yml"); outcome != baselineOutcomeExpired {
		t.Fatalf("expired outcome = %q", outcome)
	}
}

func mustParseTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func ptrTime(value time.Time) *time.Time {
	return &value
}

func TestSelectBaselineSkipsCurrentRunAndFallsBackPastBadArtifacts(t *testing.T) {
	root := t.TempDir()
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": `[
				{"databaseId":400,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T12:00:00Z","headSha":"405ab5d2b930fe3725b3cb1ace051f9fd3d6d7af","url":"https://example.test/runs/400"},
				{"databaseId":399,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T11:00:00Z","headSha":"ad87109bfff0765f4dd8cf4943b04d16a4070fea","url":"https://example.test/runs/399"},
				{"databaseId":398,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T10:00:00Z","headSha":"162e7fc82ca16830375f1f6c57f5b1d5443e0f07","url":"https://example.test/runs/398"},
				{"databaseId":397,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"c8d9277c9f41f151c88d02acfc1aea4e6c4a02e1","url":"https://example.test/runs/397"},
				{"databaseId":396,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T08:00:00Z","headSha":"a1ce829a6e4fb826d301d8571c127c518175f6e2","url":"https://example.test/runs/396"},
				{"databaseId":395,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T07:00:00Z","headSha":"bec262808ffd307630f5d167bb7aaf470eabbe6b","url":"https://example.test/runs/395"}
			]`,
		},
		artifacts: map[string]string{
			"400": `{"artifacts":[{"id":1,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T12:01:00Z"}]}`,
			"399": `{"artifacts":[{"id":2,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T11:01:00Z"}]}`,
			"398": `{"artifacts":[{"id":3,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T10:01:00Z"}]}`,
			"397": `{"artifacts":[{"id":4,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T09:01:00Z"}]}`,
			"396": `{"artifacts":[{"id":6,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T08:01:00Z"}]}`,
			"395": `{"artifacts":[{"id":5,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T07:01:00Z"}]}`,
		},
		downloads: map[string]fakeDownload{
			"2": {pngs: 2, topLevelOnly: true},
			"3": {err: errors.New("download failed")},
			"4": {pngs: 1, truncated: true},
			"6": {pngs: 1, corruptData: true},
			"5": {pngs: 1},
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"nightly-e2e.yml"},
		Destination:  filepath.Join(root, "baseline"),
		Repository:   "org/repo",
		ExcludeRunID: 400,
		Runner:       fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable || selection.Run == nil ||
		selection.Run.Commit != "bec262808ffd307630f5d167bb7aaf470eabbe6b" || selection.PNGCount != 1 {
		t.Fatalf("selection = %+v run = %+v", selection, selection.Run)
	}
}

func TestSelectBaselineDistinguishesFirstRunMissingAndUnavailable(t *testing.T) {
	tests := []struct {
		name       string
		fake       *fakeGh
		wantStatus string
		wantReason string
		wantLabel  string
		wantRunID  int64
		wantPNG    int
	}{
		{
			name:       "no prior successful run is first run",
			fake:       &fakeGh{runs: map[string]string{"nightly-e2e.yml": `[]`}},
			wantStatus: BaselineStatusAwaiting,
			wantReason: BaselineReasonNoBaseline,
			wantLabel:  baselineAwaitingLabel,
		},
		{
			name: "successful run without screenshot artifact is unavailable",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":10,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/10"}]`,
				},
				artifacts: map[string]string{
					"10": `{"artifacts":[{"id":1,"name":"playwright-report-web","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonMissing,
			wantLabel:  baselineUnavailableLabel,
		},
		{
			name: "expired screenshot artifact is unavailable",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":11,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"e9d71f5ee7c92d6dc9e92ffdad17b8bd49418f98","url":"https://example.test/11"}]`,
				},
				artifacts: map[string]string{
					"11": `{"artifacts":[{"id":2,"name":"web-screenshots","expired":true,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonExpired,
			wantLabel:  baselineUnavailableLabel,
		},
		{
			name: "corrupt screenshot artifact is unavailable",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":14,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"58e6b3a414a1e090dfc6029add0f3555ccba127f","url":"https://example.test/14"}]`,
				},
				artifacts: map[string]string{
					"14": `{"artifacts":[{"id":5,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
				downloads: map[string]fakeDownload{"5": {pngs: 1, corruptData: true}},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "truncated screenshot artifact is unavailable",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":15,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"4a0a19218e082a343a1b17e5333409af9d98f0f5","url":"https://example.test/15"}]`,
				},
				artifacts: map[string]string{
					"15": `{"artifacts":[{"id":6,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
				downloads: map[string]fakeDownload{"6": {pngs: 1, truncated: true}},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "artifact from previous attempt is incompatible",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":16,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"54fd1711209fb1c0781092374132c66e79e2241b","url":"https://example.test/16"}]`,
				},
				attempts: map[string]string{
					"16": `{"id":16,"run_attempt":2,"head_sha":"54fd1711209fb1c0781092374132c66e79e2241b","run_started_at":"2026-12-22T04:00:00Z","conclusion":"success"}`,
				},
				artifacts: map[string]string{
					"16": `{"artifacts":[{"id":7,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:30:00Z"}]}`,
				},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "ambiguous duplicate artifacts are incompatible",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":17,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"27d5482eebd075de44389774fce28c69f45c8a75","url":"https://example.test/17"}]`,
				},
				artifacts: map[string]string{
					"17": `{"artifacts":[
						{"id":8,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"},
						{"id":9,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:02:00Z"}
					]}`,
				},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "download failure is unavailable",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":12,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"84a516841ba77a5b4648de2cd0dfcb30ea46dbb4","url":"https://example.test/12"}]`,
				},
				artifacts: map[string]string{
					"12": `{"artifacts":[{"id":3,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
				downloads: map[string]fakeDownload{"3": {err: errors.New("network")}},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonDownloadFailed,
			wantLabel:  baselineDownloadFailedLabel,
		},
		{
			name: "artifact without valid screenshot paths is unavailable",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":13,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"3c363836cf4e16666669a25da280a1865c2d2874","url":"https://example.test/13"}]`,
				},
				artifacts: map[string]string{
					"13": `{"artifacts":[{"id":4,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
				downloads: map[string]fakeDownload{"4": {pngs: 1, topLevelOnly: true}},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonEmpty,
			wantLabel:  baselineEmptyLabel,
		},
		{
			name: "corrupt archive is incompatible",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":30,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/30"}]`,
				},
				artifacts: map[string]string{
					"30": `{"total_count":1,"artifacts":[{"id":30,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
				downloads: map[string]fakeDownload{"30": {rawArchive: []byte("not-a-zip")}},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "symlink archive is incompatible",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":31,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/31"}]`,
				},
				artifacts: map[string]string{
					"31": `{"total_count":1,"artifacts":[{"id":31,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
				downloads: map[string]fakeDownload{"31": {pngs: 1, symlink: true}},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "oversized PNG is incompatible",
			fake: &fakeGh{
				runs: map[string]string{
					"nightly-e2e.yml": `[{"databaseId":32,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"86f7e437faa5a7fce15d1ddcb9eaeaea377667b8","url":"https://example.test/32"}]`,
				},
				artifacts: map[string]string{
					"32": `{"total_count":1,"artifacts":[{"id":32,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
				},
				downloads: map[string]fakeDownload{"32": {pngs: 1, oversized: true}},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "query failure is unavailable",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `ERR`},
			},
			wantStatus: BaselineStatusUnavailable,
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			selection, err := SelectBaseline(context.Background(), BaselineOptions{
				Workflows:    []string{"nightly-e2e.yml"},
				Destination:  filepath.Join(t.TempDir(), "baseline"),
				Repository:   "org/repo",
				ExcludeRunID: 999,
				Runner:       test.fake.runner,
			})
			if err != nil {
				t.Fatal(err)
			}
			if selection.Status != test.wantStatus || selection.Reason != test.wantReason ||
				selection.Label != test.wantLabel {
				t.Fatalf("selection = %+v", selection)
			}
			if selection.Run != nil {
				t.Fatalf("selection should not invent run provenance: %+v", selection.Run)
			}
			if selection.PNGCount != test.wantPNG {
				t.Fatalf("png count = %d, want %d", selection.PNGCount, test.wantPNG)
			}
			if test.wantReason == BaselineReasonIncompatible &&
				strings.Contains(selection.Label, "missing or expired") {
				t.Fatalf("incompatible label must not claim missing or expired: %q", selection.Label)
			}
		})
	}
}

func TestSelectBaselineIgnoresFailedRunsAndValidatesOptions(t *testing.T) {
	root := t.TempDir()
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": `[
				{"databaseId":20,"conclusion":"failure","createdAt":"2026-12-22T03:00:00Z","headSha":"4a0a19218e082a343a1b17e5333409af9d98f0f5","url":"https://example.test/20"},
				{"databaseId":21,"conclusion":"cancelled","createdAt":"2026-12-22T04:00:00Z","headSha":"84a516841ba77a5b4648de2cd0dfcb30ea46dbb4","url":"https://example.test/21"}
			]`,
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(root, "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAwaiting {
		t.Fatalf("selection = %+v", selection)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("should not query artifacts for failed runs: %v", fake.calls)
	}

	badOptions := []BaselineOptions{
		{Workflows: nil, Destination: filepath.Join(root, "x"), Repository: "org/repo", Runner: fake.runner},
		{Workflows: []string{"nightly-e2e.yml"}, Destination: "", Repository: "org/repo", Runner: fake.runner},
		{Workflows: []string{"nightly-e2e.yml"}, Destination: filepath.Join(root, "x"), Repository: "", Runner: fake.runner},
	}
	for _, opts := range badOptions {
		if _, err := SelectBaseline(context.Background(), opts); err == nil {
			t.Fatalf("expected validation error for %+v", opts)
		}
	}
}

func TestSelectBaselineIgnoresMainCiRunsWithoutScreenshotArtifacts(t *testing.T) {
	fake := &fakeGh{
		runs: map[string]string{
			"ci.yml": `[{"databaseId":500,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"b4f3eb37b5e9c0b0f023e424d0bf275a7b175d69","url":"https://example.test/500"}]`,
		},
		artifacts: map[string]string{
			"500": `{"artifacts":[{"id":1,"name":"playwright-report-web","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml", "ci.yml"},
		Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAwaiting || selection.Reason != BaselineReasonNoBaseline {
		t.Fatalf("selection = %+v", selection)
	}
}

func TestGhCommandRunnerUsesResolvedGhAndPreservesErrors(t *testing.T) {
	binDir := t.TempDir()
	ghPath := filepath.Join(binDir, "gh")
	script := "#!/bin/sh\nif [ \"$1\" = \"fail\" ]; then echo boom >&2; exit 2; fi\nprintf '{\"ok\":true}'\n"
	if err := os.WriteFile(ghPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+"/usr/bin:/bin")
	output, err := GhCommandRunner(context.Background(), "api", "test")
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != `{"ok":true}` {
		t.Fatalf("output = %q", output)
	}
	if _, err := GhCommandRunner(context.Background(), "fail"); err == nil ||
		!strings.Contains(err.Error(), "boom") {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := GhCommandRunner(context.Background(), "api"); err == nil {
		t.Fatal("expected missing gh error")
	}
}

func TestWriteBaselineSelection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "baseline.json")
	selection := BaselineSelection{
		Status: BaselineStatusAvailable,
		Label:  "nightly-e2e.yml run #10",
		Reason: BaselineReasonAvailable,
		Run:    &RunProvenance{RunID: 10, Attempt: 2, Commit: "abc1234"},
	}
	if err := WriteBaselineSelection(path, selection); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"status": "available"`, `"runId": 10`, `"attempt": 2`, `"commit": "abc1234"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("baseline JSON missing %q: %s", want, text)
		}
	}
}

func TestCountValidScreenshotsRejectsCorruptAndNonRegularArtifacts(t *testing.T) {
	root := t.TempDir()
	valid := filepath.Join(root, "app", "desktop", "home.png")
	if err := os.MkdirAll(filepath.Dir(valid), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTinyPNG(valid); err != nil {
		t.Fatal(err)
	}
	count, err := countValidScreenshots(root)
	if err != nil || count != 1 {
		t.Fatalf("count = %d err = %v", count, err)
	}

	link := filepath.Join(root, "app", "desktop", "link.png")
	if err := os.Symlink(valid, link); err != nil {
		t.Fatal(err)
	}
	if _, err := countValidScreenshots(root); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected non-regular file error, got %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}

	corruptHeader := filepath.Join(root, "app", "desktop", "corrupt.png")
	if err := os.WriteFile(corruptHeader, []byte("not-a-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := countValidScreenshots(root); err == nil || !strings.Contains(err.Error(), "not a valid PNG") {
		t.Fatalf("expected invalid header error, got %v", err)
	}
	if err := os.Remove(corruptHeader); err != nil {
		t.Fatal(err)
	}

	corruptBody, err := corruptPNGData()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(corruptBody)); err != nil {
		t.Fatalf("fixture must have a valid PNG header: %v", err)
	}
	corruptValidHeader := filepath.Join(root, "app", "desktop", "corrupt-body.png")
	if err := os.WriteFile(corruptValidHeader, corruptBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := countValidScreenshots(root); err == nil || !strings.Contains(err.Error(), "not a valid PNG") {
		t.Fatalf("expected corrupt PNG body error, got %v", err)
	}
	if err := os.Remove(corruptValidHeader); err != nil {
		t.Fatal(err)
	}

	truncatedBody, err := truncatedPNGData()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(truncatedBody)); err != nil {
		t.Fatalf("truncated fixture must have a valid PNG header: %v", err)
	}
	truncated := filepath.Join(root, "app", "desktop", "truncated.png")
	if err := os.WriteFile(truncated, truncatedBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := countValidScreenshots(root); err == nil || !strings.Contains(err.Error(), "not a valid PNG") {
		t.Fatalf("expected truncated PNG error, got %v", err)
	}
	if err := os.Remove(truncated); err != nil {
		t.Fatal(err)
	}

	oversizedBody, err := oversizedPNGData()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(oversizedBody)); err != nil {
		t.Fatalf("oversized fixture must have a valid PNG header: %v", err)
	}
	oversized := filepath.Join(root, "app", "desktop", "oversized.png")
	if err := os.WriteFile(oversized, oversizedBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := countValidScreenshots(root); err == nil || !strings.Contains(err.Error(), "exceed limits") {
		t.Fatalf("expected oversized dimension error, got %v", err)
	}
	if err := os.Remove(oversized); err != nil {
		t.Fatal(err)
	}

	pixelBody, err := oversizedPixelPNGData()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(pixelBody)); err != nil {
		t.Fatalf("pixel-limit fixture must have a valid PNG header: %v", err)
	}
	pixelLimit := filepath.Join(root, "app", "desktop", "too-many-pixels.png")
	if err := os.WriteFile(pixelLimit, pixelBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := countValidScreenshots(root); err == nil || !strings.Contains(err.Error(), "exceed limits") {
		t.Fatalf("expected pixel limit error, got %v", err)
	}
	if err := os.Remove(pixelLimit); err != nil {
		t.Fatal(err)
	}
	if err := validatePNGDimensions(0, 0); err == nil {
		t.Fatal("expected invalid dimensions error")
	}
	if err := validatePNGDimensions(100, 100); err != nil {
		t.Fatalf("valid dimensions rejected: %v", err)
	}
}

func TestSelectBaselineRevalidatesAttemptMetadataAfterEnumeration(t *testing.T) {
	const sha = "86f7e437faa5a7fce15d1ddcb9eaeaea377667b8"
	attemptTwo := fmt.Sprintf(`{"id":950,"run_attempt":2,"head_sha":"%s","status":"completed","conclusion":"success","run_started_at":"2026-12-22T10:00:00Z"}`, sha)
	attemptThree := fmt.Sprintf(`{"id":950,"run_attempt":3,"head_sha":"%s","status":"completed","conclusion":"success","run_started_at":"2026-12-22T11:00:00Z"}`, sha)
	t.Run("falls back after concurrent rerun", func(t *testing.T) {
		changed := false
		fake := &fakeGh{
			runs: map[string]string{
				"nightly-e2e.yml": fmt.Sprintf(`[
					{"databaseId":950,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"%s","url":"https://example.test/950"},
					{"databaseId":949,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T08:00:00Z","headSha":"%s","url":"https://example.test/949"}
				]`, sha, sha),
			},
			attempts: map[string]string{"950": attemptTwo, "950:2": attemptTwo},
			artifacts: map[string]string{
				"950": fmt.Sprintf(`{"total_count":1,"artifacts":[{"id":95,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T10:30:00Z"}]}`),
				"949": fmt.Sprintf(`{"total_count":1,"artifacts":[{"id":94,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T08:30:00Z"}]}`),
			},
			downloads: map[string]fakeDownload{"94": {pngs: 1}},
		}
		fake.onArtifacts = func() {
			if !changed {
				changed = true
				fake.attempts["950"] = attemptThree
				fake.attempts["950:3"] = attemptThree
			}
		}
		selection, err := SelectBaseline(context.Background(), BaselineOptions{
			Workflows:   []string{"nightly-e2e.yml"},
			Destination: filepath.Join(t.TempDir(), "baseline"),
			Repository:  "org/repo",
			Runner:      fake.runner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if selection.Status != BaselineStatusAvailable || selection.Run == nil ||
			selection.Run.RunID != int64(949) || selection.Run.Attempt != 1 || selection.PNGCount != 1 {
			t.Fatalf("selection = %+v run = %+v", selection, selection.Run)
		}
		joinedCalls := strings.Join(fake.calls, "\n")
		if strings.Contains(joinedCalls, "actions/artifacts/95/zip") ||
			!strings.Contains(joinedCalls, "actions/runs/950/attempts/3") {
			t.Fatalf("expected revalidation to reject concurrent rerun artifact: %s", joinedCalls)
		}
	})

	t.Run("concurrent rerun without fallback is query failure", func(t *testing.T) {
		changed := false
		fake := &fakeGh{
			runs: map[string]string{
				"nightly-e2e.yml": fmt.Sprintf(`[{"databaseId":950,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"%s","url":"https://example.test/950"}]`, sha),
			},
			attempts: map[string]string{"950": attemptTwo, "950:2": attemptTwo},
			artifacts: map[string]string{
				"950": `{"total_count":1,"artifacts":[{"id":95,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T10:30:00Z"}]}`,
			},
		}
		fake.onArtifacts = func() {
			if !changed {
				changed = true
				fake.attempts["950"] = attemptThree
				fake.attempts["950:3"] = attemptThree
			}
		}
		selection, err := SelectBaseline(context.Background(), BaselineOptions{
			Workflows:   []string{"nightly-e2e.yml"},
			Destination: filepath.Join(t.TempDir(), "baseline"),
			Repository:  "org/repo",
			Runner:      fake.runner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonQueryFailed ||
			selection.Label != baselineQueryFailedLabel {
			t.Fatalf("selection = %+v", selection)
		}
	})
}

func TestSelectBaselineRejectsFailedAndIncompleteAttemptMetadata(t *testing.T) {
	const sha = "86f7e437faa5a7fce15d1ddcb9eaeaea377667b8"
	t.Run("failed attempt falls back", func(t *testing.T) {
		fake := &fakeGh{
			runs: map[string]string{
				"nightly-e2e.yml": fmt.Sprintf(`[
					{"databaseId":970,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"%s","url":"https://example.test/970"},
					{"databaseId":969,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T08:00:00Z","headSha":"%s","url":"https://example.test/969"}
				]`, sha, sha),
			},
			attempts: map[string]string{
				"970": fmt.Sprintf(`{"id":970,"run_attempt":1,"head_sha":"%s","status":"completed","conclusion":"failure","run_started_at":"2026-12-22T09:00:00Z"}`, sha),
			},
			artifacts: map[string]string{
				"969": `{"total_count":1,"artifacts":[{"id":96,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T08:30:00Z"}]}`,
			},
			downloads: map[string]fakeDownload{"96": {pngs: 1}},
		}
		selection, err := SelectBaseline(context.Background(), BaselineOptions{
			Workflows:   []string{"nightly-e2e.yml"},
			Destination: filepath.Join(t.TempDir(), "baseline"),
			Repository:  "org/repo",
			Runner:      fake.runner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if selection.Status != BaselineStatusAvailable || selection.Run == nil ||
			selection.Run.RunID != int64(969) || selection.Run.Attempt != 1 {
			t.Fatalf("selection = %+v", selection)
		}
	})
	t.Run("incomplete attempt is unavailable", func(t *testing.T) {
		fake := &fakeGh{
			runs: map[string]string{
				"nightly-e2e.yml": fmt.Sprintf(`[{"databaseId":971,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"%s","url":"https://example.test/971"}]`, sha),
			},
			attempts: map[string]string{
				"971": fmt.Sprintf(`{"id":971,"run_attempt":1,"head_sha":"%s","status":"in_progress","conclusion":"","run_started_at":"2026-12-22T09:00:00Z"}`, sha),
			},
		}
		selection, err := SelectBaseline(context.Background(), BaselineOptions{
			Workflows:   []string{"nightly-e2e.yml"},
			Destination: filepath.Join(t.TempDir(), "baseline"),
			Repository:  "org/repo",
			Runner:      fake.runner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonQueryFailed {
			t.Fatalf("selection = %+v", selection)
		}
	})
	t.Run("missing status and repository are rejected", func(t *testing.T) {
		for _, body := range []string{
			fmt.Sprintf(`{"id":972,"run_attempt":1,"head_sha":"%s","conclusion":"success","run_started_at":"2026-12-22T09:00:00Z","repository":{"full_name":"org/repo"}}`, sha),
			fmt.Sprintf(`{"id":973,"run_attempt":1,"head_sha":"%s","status":"completed","conclusion":"success","run_started_at":"2026-12-22T09:00:00Z"}`, sha),
		} {
			runID := strings.SplitN(body, ",", 2)[0]
			runID = strings.TrimPrefix(runID, `{"id":`)
			fake := &fakeGh{
				rawAttempts: true,
				runs: map[string]string{
					"nightly-e2e.yml": fmt.Sprintf(`[{"databaseId":%s,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"%s","url":"https://example.test/%s"}]`, runID, sha, runID),
				},
				attempts: map[string]string{runID: body},
			}
			selection, err := SelectBaseline(context.Background(), BaselineOptions{
				Workflows:   []string{"nightly-e2e.yml"},
				Destination: filepath.Join(t.TempDir(), "baseline"),
				Repository:  "org/repo",
				Runner:      fake.runner,
			})
			if err != nil {
				t.Fatal(err)
			}
			if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonQueryFailed {
				t.Fatalf("selection = %+v", selection)
			}
		}
	})
}

func TestSelectBaselineRejectsAmbiguousAttemptBoundary(t *testing.T) {
	const sha = "86f7e437faa5a7fce15d1ddcb9eaeaea377667b8"
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": fmt.Sprintf(`[{"databaseId":960,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T10:00:00Z","headSha":"%s","url":"https://example.test/960"}]`, sha),
		},
		attempts: map[string]string{
			"960":   fmt.Sprintf(`{"id":960,"run_attempt":2,"head_sha":"%s","status":"completed","conclusion":"success","run_started_at":"2026-12-22T10:00:00Z"}`, sha),
			"960:1": fmt.Sprintf(`{"id":960,"run_attempt":1,"head_sha":"%s","status":"completed","conclusion":"success","run_started_at":"2026-12-22T10:00:00Z"}`, sha),
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonQueryFailed {
		t.Fatalf("selection = %+v", selection)
	}
}

func artifactsPageJSON(t *testing.T, total int, artifacts []map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"total_count": total, "artifacts": artifacts})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSelectBaselinePaginatesArtifactsWithNameFilter(t *testing.T) {
	const sha = "86f7e437faa5a7fce15d1ddcb9eaeaea377667b8"
	pageOne := make([]map[string]any, 0, 100)
	for index := range 100 {
		pageOne = append(pageOne, map[string]any{
			"id": index + 1, "name": "other-artifact", "expired": false, "created_at": "2026-12-22T03:01:00Z",
		})
	}
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": fmt.Sprintf(`[{"databaseId":980,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"%s","url":"https://example.test/980"}]`, sha),
		},
		artifactPages: map[string]string{
			"980:1": artifactsPageJSON(t, 101, pageOne),
			"980:2": artifactsPageJSON(t, 101, []map[string]any{{
				"id": 101, "name": "web-screenshots", "expired": false, "created_at": "2026-12-22T03:02:00Z",
			}}),
		},
		downloads: map[string]fakeDownload{"101": {pngs: 1}},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable || selection.Run == nil || selection.Run.RunID != int64(980) {
		t.Fatalf("selection = %+v", selection)
	}
	joinedCalls := strings.Join(fake.calls, "\n")
	if !strings.Contains(joinedCalls, "name=web-screenshots") || !strings.Contains(joinedCalls, "page=2") {
		t.Fatalf("expected paginated name-filtered enumeration: %s", joinedCalls)
	}
}

func TestSelectBaselineTreatsIncompleteOrDuplicateEnumerationAsQueryFailure(t *testing.T) {
	const sha = "86f7e437faa5a7fce15d1ddcb9eaeaea377667b8"
	t.Run("incomplete pagination", func(t *testing.T) {
		pageOne := make([]map[string]any, 0, 100)
		for index := range 100 {
			pageOne = append(pageOne, map[string]any{
				"id": index + 1, "name": "other-artifact", "expired": false, "created_at": "2026-12-22T03:01:00Z",
			})
		}
		fake := &fakeGh{
			runs: map[string]string{
				"nightly-e2e.yml": fmt.Sprintf(`[{"databaseId":981,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"%s","url":"https://example.test/981"}]`, sha),
			},
			artifactPages: map[string]string{
				"981:1": artifactsPageJSON(t, 150, pageOne),
				"981:2": artifactsPageJSON(t, 150, nil),
			},
		}
		selection, err := SelectBaseline(context.Background(), BaselineOptions{
			Workflows:   []string{"nightly-e2e.yml"},
			Destination: filepath.Join(t.TempDir(), "baseline"),
			Repository:  "org/repo",
			Runner:      fake.runner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonQueryFailed {
			t.Fatalf("selection = %+v", selection)
		}
	})
	t.Run("duplicate artifact ids", func(t *testing.T) {
		duplicate := `{"id":5,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}`
		fake := &fakeGh{
			runs: map[string]string{
				"nightly-e2e.yml": fmt.Sprintf(`[{"databaseId":982,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"%s","url":"https://example.test/982"}]`, sha),
			},
			artifacts: map[string]string{"982": `{"total_count":2,"artifacts":[` + duplicate + `,` + duplicate + `]}`},
		}
		selection, err := SelectBaseline(context.Background(), BaselineOptions{
			Workflows:   []string{"nightly-e2e.yml"},
			Destination: filepath.Join(t.TempDir(), "baseline"),
			Repository:  "org/repo",
			Runner:      fake.runner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonQueryFailed {
			t.Fatalf("selection = %+v", selection)
		}
	})
}

func TestSelectBaselinePropagatesLocalFilesystemFailure(t *testing.T) {
	root := t.TempDir()
	blockingFile := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := &fakeGh{runs: map[string]string{"nightly-e2e.yml": `[]`}}
	_, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(blockingFile, "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err == nil || !errors.Is(err, artifacterr.ErrFilesystem) {
		t.Fatalf("expected local filesystem error, got %v", err)
	}
}

func TestSelectBaselineFallsBackPastOversizedPNG(t *testing.T) {
	const sha = "86f7e437faa5a7fce15d1ddcb9eaeaea377667b8"
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": fmt.Sprintf(`[
				{"databaseId":985,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"%s","url":"https://example.test/985"},
				{"databaseId":984,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T08:00:00Z","headSha":"%s","url":"https://example.test/984"}
			]`, sha, sha),
		},
		artifacts: map[string]string{
			"985": `{"total_count":1,"artifacts":[{"id":85,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T09:01:00Z"}]}`,
			"984": `{"total_count":1,"artifacts":[{"id":84,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T08:01:00Z"}]}`,
		},
		downloads: map[string]fakeDownload{
			"85": {pngs: 1, oversized: true},
			"84": {pngs: 1},
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:   []string{"nightly-e2e.yml"},
		Destination: filepath.Join(t.TempDir(), "baseline"),
		Repository:  "org/repo",
		Runner:      fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable || selection.Run == nil || selection.Run.RunID != int64(984) {
		t.Fatalf("selection = %+v", selection)
	}
}

func TestSelectBaselineEstablishesFirstCaptureForNextRun(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "baseline")
	firstRun := &fakeGh{
		runs: map[string]string{
			"ci.yml": `[{"databaseId":500,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"258dd2101650cc5f235b9fd11fa91c6327025685","url":"https://example.test/500"}]`,
		},
	}
	first, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"ci.yml"},
		Destination:  destination,
		Repository:   "org/repo",
		ExcludeRunID: 500,
		Runner:       firstRun.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != BaselineStatusAwaiting || first.Reason != BaselineReasonNoBaseline || first.Run != nil {
		t.Fatalf("first selection = %+v", first)
	}

	secondRun := &fakeGh{
		runs: map[string]string{
			"ci.yml": `[
				{"databaseId":501,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T04:00:00Z","headSha":"d549cf514b25c49d41ccdd2279233c86242d13cb","url":"https://example.test/501"},
				{"databaseId":500,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"258dd2101650cc5f235b9fd11fa91c6327025685","url":"https://example.test/500"}
			]`,
		},
		artifacts: map[string]string{
			"501": `{"artifacts":[{"id":11,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T04:01:00Z"}]}`,
			"500": `{"artifacts":[{"id":10,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
		},
		downloads: map[string]fakeDownload{
			"10": {pngs: 1},
		},
	}
	second, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"ci.yml"},
		Destination:  destination,
		Repository:   "org/repo",
		ExcludeRunID: 501,
		Runner:       secondRun.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != BaselineStatusAvailable || second.Run == nil ||
		second.Run.RunID != int64(500) || second.Run.Commit != "258dd2101650cc5f235b9fd11fa91c6327025685" ||
		second.Run.Attempt != 1 || second.PNGCount != 1 {
		t.Fatalf("second selection = %+v run = %+v", second, second.Run)
	}
}

func TestSelectBaselineRetainsLegacyWorkflowFallback(t *testing.T) {
	root := t.TempDir()
	fake := &fakeGh{
		runs: map[string]string{
			"nightly-e2e.yml": `[]`,
			"nightly-web-screenshots.yml": `[
				{"databaseId":320,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"2f4006681d12f7f36a039b2efa61d5f9ce459833","url":"https://example.test/runs/320"}
			]`,
		},
		artifacts: map[string]string{
			"320": `{"artifacts":[{"id":1,"name":"web-screenshots","expired":false,"created_at":"2026-12-22T03:01:00Z"}]}`,
		},
		downloads: map[string]fakeDownload{
			"1": {pngs: 2},
		},
	}
	selection, err := SelectBaseline(context.Background(), BaselineOptions{
		Workflows:    []string{"nightly-e2e.yml", "nightly-web-screenshots.yml", "ci.yml"},
		ArtifactName: "web-screenshots",
		Destination:  filepath.Join(root, "baseline"),
		Repository:   "org/repo",
		Runner:       fake.runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Status != BaselineStatusAvailable || selection.Workflow != "nightly-web-screenshots.yml" {
		t.Fatalf("selection = %+v", selection)
	}
	if selection.Label != "nightly-web-screenshots.yml run #320" {
		t.Fatalf("label = %q", selection.Label)
	}
	if !strings.Contains(strings.Join(fake.calls, "\n"), "run list --repo org/repo --workflow nightly-e2e.yml") {
		t.Fatalf("expected new workflow to be queried: %v", fake.calls)
	}
}
