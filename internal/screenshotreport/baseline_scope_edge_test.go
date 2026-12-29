package screenshotreport

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScopedBaselineHelperBranches(t *testing.T) {
	for name, testCase := range map[string]struct {
		value any
		want  int64
		ok    bool
	}{
		"int":        {int(42), 42, true},
		"int64":      {int64(43), 43, true},
		"float64":    {float64(44), 44, true},
		"string":     {"45", 45, true},
		"bad string": {"not-a-number", 0, false},
		"bool":       {true, 0, false},
		"nil":        {nil, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := runIDInt64(testCase.value)
			if ok != testCase.ok || got != testCase.want {
				t.Fatalf("runIDInt64(%#v) = %d,%v want %d,%v", testCase.value, got, ok, testCase.want, testCase.ok)
			}
		})
	}

	singleOutcome := func(value baselineOutcomes) map[string]*baselineOutcomes {
		return map[string]*baselineOutcomes{"project": &value}
	}
	unavailable := []struct {
		name       string
		outcomes   map[string]*baselineOutcomes
		wantReason string
	}{
		{"query failed", singleOutcome(baselineOutcomes{queryFailed: true}), BaselineReasonQueryFailed},
		{"expired", singleOutcome(baselineOutcomes{expired: true}), BaselineReasonExpired},
		{"missing", singleOutcome(baselineOutcomes{missing: true}), BaselineReasonMissing},
		{"incompatible", singleOutcome(baselineOutcomes{incompatible: true}), BaselineReasonIncompatible},
		{"download failed", singleOutcome(baselineOutcomes{downloadFailed: true}), BaselineReasonDownloadFailed},
		{"empty", singleOutcome(baselineOutcomes{empty: true}), BaselineReasonEmpty},
		{"awaiting", singleOutcome(baselineOutcomes{}), ""},
	}
	for _, testCase := range unavailable {
		reason, _ := aggregateProjectUnavailable(testCase.outcomes)
		if reason != testCase.wantReason {
			t.Errorf("%s: reason=%q want %q", testCase.name, reason, testCase.wantReason)
		}
	}
	selection := (&baselineOutcomes{}).projectSelection("alpha", "/tmp/baseline")
	if selection.Status != BaselineStatusAwaiting || selection.App != "alpha" {
		t.Fatalf("awaiting project selection = %+v", selection)
	}
	unavailableSelection := (&baselineOutcomes{expired: true}).projectSelection("beta", "/tmp/baseline")
	if unavailableSelection.Status != BaselineStatusUnavailable || unavailableSelection.Reason != BaselineReasonExpired {
		t.Fatalf("unavailable project selection = %+v", unavailableSelection)
	}

	first := firstSelectedRun(map[string]ProjectBaseline{
		"alpha": {App: "alpha", Run: &RunProvenance{RunID: 200}},
		"beta":  {App: "beta", Run: &RunProvenance{RunID: int64(100)}},
		"gamma": {App: "gamma", Run: &RunProvenance{RunID: "150"}},
		"delta": {App: "delta"},
	})
	if first != 100 {
		t.Fatalf("firstSelectedRun = %d want 100", first)
	}
	if firstSelectedRun(map[string]ProjectBaseline{"none": {App: "none"}}) != 0 {
		t.Fatal("expected zero when no selected run id")
	}

	root := t.TempDir()
	if err := copyScreenshotFiles(root, filepath.Join(root, "out"), []string{"../escape.png"}); err == nil {
		t.Fatal("unsafe baseline screenshot path should fail")
	}
}

func TestScopedBaselineFailureOutcomes(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveBaselineScope(BaselineOptions{Projects: []string{"../escape"}}); err == nil {
		t.Fatal("invalid project scope should fail")
	}
	if _, _, err := resolveBaselineScope(BaselineOptions{Projects: []string{""}}); err == nil {
		t.Fatal("empty project scope should fail")
	}
	projectScope, projects, err := resolveBaselineScope(BaselineOptions{
		Projects: []string{"beta", "alpha", "beta"},
		Current:  filepath.Join(root, "missing-current"),
	})
	if err != nil || !projectScope || strings.Join(projects, ",") != "alpha,beta" {
		t.Fatalf("unique project scope = %v %v err=%v", projectScope, projects, err)
	}
	fileScope, fileProjects, err := resolveBaselineScope(BaselineOptions{Current: filepath.Join(root, "file")})
	if err != nil || !fileScope || len(fileProjects) != 0 {
		t.Fatalf("file current scope = %v %v err=%v", fileScope, fileProjects, err)
	}

	// Artifact listing failure is recorded and aggregated as query-failed.
	fake := &fakeGh{
		runs: map[string]string{"ci.yml": `[{"databaseId":200,"attempt":1,"conclusion":"success","createdAt":"2026-12-28T10:00:00Z","headSha":"` + strings.Repeat("b", 40) + `","url":"https://github.com/org/repo/actions/runs/200"}]`},
		attempts: map[string]string{
			"200:1": `{"id":200,"run_attempt":1,"head_sha":"` + strings.Repeat("b", 40) + `","status":"completed","conclusion":"success","run_started_at":"2026-12-28T10:00:00Z"}`,
		},
		runnerFail: map[string]error{
			"api:repos/org/repo/actions/runs/200/artifacts": context.DeadlineExceeded,
		},
	}
	selection, _ := scopedBaseline(t, fake, "", []string{"alpha"})
	if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonQueryFailed {
		t.Fatalf("artifact query failure selection = %+v", selection)
	}

	// Artifact without valid screenshots is empty.
	empty := projectBaselineFixture(t)
	empty.downloads["20"] = fakeDownload{files: map[string][]byte{"readme.txt": []byte("x")}}
	empty.downloads["10"] = fakeDownload{files: map[string][]byte{"readme.txt": []byte("x")}}
	selection, _ = scopedBaseline(t, empty, "", []string{"alpha"})
	if selection.Status != BaselineStatusUnavailable || selection.Reason != BaselineReasonEmpty {
		t.Fatalf("empty artifact selection = %+v", selection)
	}

	// Artifact missing the requested project is awaiting, never an unrelated fallback.
	missing := projectBaselineFixture(t)
	missing.downloads["20"] = fakeDownload{files: map[string][]byte{"alpha/desktop/ready.png": mustTinyPNG(t)}}
	missing.downloads["10"] = fakeDownload{files: map[string][]byte{"alpha/desktop/ready.png": mustTinyPNG(t)}}
	selection, _ = scopedBaseline(t, missing, "", []string{"beta"})
	if selection.Status != BaselineStatusAwaiting || selection.Projects[0].Reason != BaselineReasonNoBaseline {
		t.Fatalf("project-missing selection = %+v", selection)
	}

	// Incompatible attempt provenance marks the candidate incompatible and falls back.
	incompatible := projectBaselineFixture(t)
	incompatible.attempts = map[string]string{
		"200:1": `{"id":200,"run_attempt":1,"head_sha":"` + strings.Repeat("c", 40) + `","status":"completed","conclusion":"success","run_started_at":"2026-12-28T10:00:00Z"}`,
	}
	incompatible.rawAttempts = true
	selection, _ = scopedBaseline(t, incompatible, "", []string{"alpha"})
	if selection.Status != BaselineStatusAvailable || selection.Projects[0].Run.RunID != int64(100) {
		t.Fatalf("attempt mismatch fallback = %+v", selection)
	}

	// Incompatible PNG data is classified as incompatible and falls back.
	corrupt := projectBaselineFixture(t)
	badData, err := corruptPNGData()
	if err != nil {
		t.Fatal(err)
	}
	corrupt.downloads["20"] = fakeDownload{files: map[string][]byte{"alpha/desktop/ready.png": badData}}
	selection, _ = scopedBaseline(t, corrupt, "", []string{"alpha"})
	if selection.Status != BaselineStatusAvailable || selection.Projects[0].Run.RunID != int64(100) {
		t.Fatalf("corrupt png fallback = %+v", selection)
	}

	// Explicit current screenshot scope ignores malformed paths and derives apps.
	current := filepath.Join(root, "current")
	writePNG(t, filepath.Join(current, "alpha", "desktop", "ready.png"), testWhite)
	if err := os.WriteFile(filepath.Join(current, "flat.png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	scoped, derived, err := resolveBaselineScope(BaselineOptions{Current: current})
	if err != nil || !scoped || len(derived) != 1 || derived[0] != "alpha" {
		t.Fatalf("derived current scope = %v %v err=%v", scoped, derived, err)
	}
}
