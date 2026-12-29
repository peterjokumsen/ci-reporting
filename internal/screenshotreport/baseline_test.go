package screenshotreport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fakeDownload struct {
	pngs         int
	topLevelOnly bool
	corrupt      bool
	corruptData  bool
	truncated    bool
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

type fakeGh struct {
	runs       map[string]string
	artifacts  map[string]string
	attempts   map[string]string
	downloads  map[string]fakeDownload
	calls      []string
	runnerFail map[string]error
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
		return []byte(body), nil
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
				"conclusion":     run.Conclusion,
			})
		}
	}
	return nil, fmt.Errorf("unexpected run metadata request %q", key)
}

func (fake *fakeGh) downloadZip(artifactID string) ([]byte, error) {
	download, ok := fake.downloads[artifactID]
	if !ok {
		return nil, fmt.Errorf("unexpected artifact download %s", artifactID)
	}
	if download.err != nil {
		return nil, download.err
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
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
		case download.corrupt:
			data = []byte("not-a-png")
		default:
			data, err = encodeTinyPNG()
		}
		if err != nil {
			return nil, err
		}
		entry, err := writer.Create(filepath.ToSlash(path))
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
				{"databaseId":100,"attempt":2,"conclusion":"success","createdAt":"2026-12-21T18:00:00Z","headSha":"nightly-sha","url":"https://example.test/runs/100"},
				{"databaseId":101,"attempt":1,"conclusion":"success","createdAt":"2026-12-20T18:00:00Z","headSha":"older-sha","url":"https://example.test/runs/101"}
			]`,
			"ci.yml": `[
				{"databaseId":201,"conclusion":"failure","createdAt":"2026-12-22T11:00:00Z","headSha":"failed-sha","url":"https://example.test/runs/201"},
				{"databaseId":200,"conclusion":"success","createdAt":"2026-12-22T10:00:00Z","headSha":"expired-sha","url":"https://example.test/runs/200"}
			]`,
			"ignored.yml": `[
				{"databaseId":900,"conclusion":"success","createdAt":"2026-12-22T12:00:00Z","headSha":"other-sha","url":"https://example.test/runs/900"}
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
	if selection.Run == nil || selection.Run.Commit != "nightly-sha" ||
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
				{"databaseId":700,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"sha-700","url":"https://example.test/runs/700"}
			]`,
		},
		attempts: map[string]string{
			"700": `{"id":700,"run_attempt":2,"head_sha":"sha-700","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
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
				{"databaseId":800,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"rerun-sha","url":"https://example.test/runs/800"},
				{"databaseId":799,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T08:00:00Z","headSha":"older-sha","url":"https://example.test/runs/799"}
			]`,
		},
		attempts: map[string]string{
			"800": `{"id":800,"run_attempt":2,"head_sha":"rerun-sha","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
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
		selection.Run.Commit != "older-sha" || selection.PNGCount != 1 {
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
				{"databaseId":900,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"shared-sha","url":"https://example.test/runs/900"}
			]`,
		},
		attempts: map[string]string{
			"900":   `{"id":900,"run_attempt":2,"head_sha":"shared-sha","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
			"900:1": `{"id":900,"run_attempt":1,"head_sha":"shared-sha","run_started_at":"2026-12-22T09:00:00Z","conclusion":"success"}`,
			"900:2": `{"id":900,"run_attempt":2,"head_sha":"shared-sha","run_started_at":"2026-12-22T10:00:00Z","conclusion":"success"}`,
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
				runs:       map[string]string{"nightly-e2e.yml": `[{"databaseId":910,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/910"}]`},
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
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":911,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/911"}]`},
				attempts: map[string]string{"911": `not-json`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "metadata run id mismatch",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":912,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/912"}]`},
				attempts: map[string]string{"912": `{"id":999,"run_attempt":1,"head_sha":"a","run_started_at":"2026-12-22T03:00:00Z"}`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "listed attempt exceeds latest",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":913,"attempt":3,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/913"}]`},
				attempts: map[string]string{"913": `{"id":913,"run_attempt":2,"head_sha":"a","run_started_at":"2026-12-22T03:00:00Z"}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "attempt metadata mismatch",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":914,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/914"}]`},
				attempts: map[string]string{
					"914":   `{"id":914,"run_attempt":3,"head_sha":"a","run_started_at":"2026-12-22T04:00:00Z"}`,
					"914:2": `{"id":914,"run_attempt":9,"head_sha":"a","run_started_at":"2026-12-22T03:00:00Z"}`,
				},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "head sha mismatch",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":915,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"aaa","url":"https://example.test/915"}]`},
				attempts: map[string]string{"915": `{"id":915,"run_attempt":1,"head_sha":"bbb","run_started_at":"2026-12-22T03:00:00Z"}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "missing attempt start",
			fake: &fakeGh{
				runs:     map[string]string{"nightly-e2e.yml": `[{"databaseId":916,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/916"}]`},
				attempts: map[string]string{"916": `{"id":916,"run_attempt":1,"head_sha":"a","run_started_at":""}`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "next attempt query failure",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":917,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/917"}]`},
				attempts: map[string]string{
					"917":   `{"id":917,"run_attempt":2,"head_sha":"a","run_started_at":"2026-12-22T04:00:00Z"}`,
					"917:1": `{"id":917,"run_attempt":1,"head_sha":"a","run_started_at":"2026-12-22T03:00:00Z"}`,
				},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "next attempt metadata mismatch",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":918,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/918"}]`},
				attempts: map[string]string{
					"918":   `{"id":918,"run_attempt":2,"head_sha":"a","run_started_at":"2026-12-22T04:00:00Z"}`,
					"918:1": `{"id":918,"run_attempt":1,"head_sha":"a","run_started_at":"2026-12-22T03:00:00Z"}`,
					"918:2": `{"id":918,"run_attempt":9,"head_sha":"a","run_started_at":"2026-12-22T04:00:00Z"}`,
				},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "next attempt starts before current attempt",
			fake: &fakeGh{
				runs: map[string]string{"nightly-e2e.yml": `[{"databaseId":919,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/919"}]`},
				attempts: map[string]string{
					"919":   `{"id":919,"run_attempt":2,"head_sha":"a","run_started_at":"2026-12-22T04:00:00Z"}`,
					"919:1": `{"id":919,"run_attempt":1,"head_sha":"a","run_started_at":"2026-12-22T03:00:00Z"}`,
					"919:2": `{"id":919,"run_attempt":2,"head_sha":"a","run_started_at":"2026-12-22T02:00:00Z"}`,
				},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "malformed artifact list",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":920,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/920"}]`},
				artifacts: map[string]string{"920": `not-json`},
			},
			wantReason: BaselineReasonQueryFailed,
			wantLabel:  baselineQueryFailedLabel,
		},
		{
			name: "artifact missing timestamp",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":921,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/921"}]`},
				artifacts: map[string]string{"921": `{"artifacts":[{"id":21,"name":"web-screenshots","expired":false}]}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "artifact invalid timestamp",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":922,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/922"}]`},
				artifacts: map[string]string{"922": `{"artifacts":[{"id":22,"name":"web-screenshots","expired":false,"created_at":"not-a-time"}]}`},
			},
			wantReason: BaselineReasonIncompatible,
			wantLabel:  baselineIncompatibleLabel,
		},
		{
			name: "artifact missing id",
			fake: &fakeGh{
				runs:      map[string]string{"nightly-e2e.yml": `[{"databaseId":923,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/923"}]`},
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
	window := attemptWindow{start: mustParseTime(t, "2026-12-22T10:00:00Z"), end: ptrTime(mustParseTime(t, "2026-12-22T11:00:00Z"))}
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
				{"databaseId":400,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T12:00:00Z","headSha":"current","url":"https://example.test/runs/400"},
				{"databaseId":399,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T11:00:00Z","headSha":"empty","url":"https://example.test/runs/399"},
				{"databaseId":398,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T10:00:00Z","headSha":"download-fail","url":"https://example.test/runs/398"},
				{"databaseId":397,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T09:00:00Z","headSha":"truncated","url":"https://example.test/runs/397"},
				{"databaseId":396,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T08:00:00Z","headSha":"corrupt","url":"https://example.test/runs/396"},
				{"databaseId":395,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T07:00:00Z","headSha":"valid","url":"https://example.test/runs/395"}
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
		selection.Run.Commit != "valid" || selection.PNGCount != 1 {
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
					"nightly-e2e.yml": `[{"databaseId":10,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"a","url":"https://example.test/10"}]`,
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
					"nightly-e2e.yml": `[{"databaseId":11,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"b","url":"https://example.test/11"}]`,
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
					"nightly-e2e.yml": `[{"databaseId":14,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"e","url":"https://example.test/14"}]`,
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
					"nightly-e2e.yml": `[{"databaseId":15,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"f","url":"https://example.test/15"}]`,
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
					"nightly-e2e.yml": `[{"databaseId":16,"attempt":2,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"g","url":"https://example.test/16"}]`,
				},
				attempts: map[string]string{
					"16": `{"id":16,"run_attempt":2,"head_sha":"g","run_started_at":"2026-12-22T04:00:00Z","conclusion":"success"}`,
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
					"nightly-e2e.yml": `[{"databaseId":17,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"h","url":"https://example.test/17"}]`,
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
					"nightly-e2e.yml": `[{"databaseId":12,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"c","url":"https://example.test/12"}]`,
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
					"nightly-e2e.yml": `[{"databaseId":13,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"d","url":"https://example.test/13"}]`,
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
				{"databaseId":20,"conclusion":"failure","createdAt":"2026-12-22T03:00:00Z","headSha":"f","url":"https://example.test/20"},
				{"databaseId":21,"conclusion":"cancelled","createdAt":"2026-12-22T04:00:00Z","headSha":"c","url":"https://example.test/21"}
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
			"ci.yml": `[{"databaseId":500,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"main-sha","url":"https://example.test/500"}]`,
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
}

func TestSelectBaselineEstablishesFirstCaptureForNextRun(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "baseline")
	firstRun := &fakeGh{
		runs: map[string]string{
			"ci.yml": `[{"databaseId":500,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"first-sha","url":"https://example.test/500"}]`,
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
				{"databaseId":501,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T04:00:00Z","headSha":"second-sha","url":"https://example.test/501"},
				{"databaseId":500,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"first-sha","url":"https://example.test/500"}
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
		second.Run.RunID != int64(500) || second.Run.Commit != "first-sha" ||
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
				{"databaseId":320,"attempt":1,"conclusion":"success","createdAt":"2026-12-22T03:00:00Z","headSha":"legacy-sha","url":"https://example.test/runs/320"}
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
