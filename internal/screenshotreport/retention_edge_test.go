package screenshotreport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tinyStateFixture(t *testing.T, root string) (*visualState, *retainedProject, stateAsset) {
	t.Helper()
	entry := Entry{
		Platform: PlatformWeb,
		App:      "alpha",
		Device:   "desktop",
		State:    "ready",
		Status:   StatusUnchanged,
		Images:   Images{Current: "images/current/alpha/desktop/ready.png"},
	}
	writePNG(t, filepath.Join(root, filepath.FromSlash(entry.Images.Current)), testWhite)
	assets, err := assetsForEntries(root, []Entry{entry})
	if err != nil {
		t.Fatal(err)
	}
	state := &visualState{
		SchemaVersion: VisualStateSchema,
		UpdatedAt:     "2026-12-28T10:00:00Z",
		SourceRun:     &RunProvenance{RunID: 100, Attempt: 1, Commit: strings.Repeat("a", 40), Branch: "main"},
		Projects: []retainedProject{{
			App:        "alpha",
			UpdatedAt:  "2026-12-28T10:00:00Z",
			CapturedAt: "2026-12-28T09:59:00Z",
			Run:        &RunProvenance{RunID: 100, Attempt: 1, Commit: strings.Repeat("a", 40), Branch: "main"},
			Baseline: &Baseline{
				Label: "ci.yml run #90", Workflow: "ci.yml", ArtifactName: "shots", ArtifactID: 9,
				Run: &RunProvenance{RunID: 90, Attempt: 1, Commit: strings.Repeat("b", 40), Branch: "main"},
			},
			Entries: []Entry{entry},
			Expected: []ExpectedScenario{{
				Platform: PlatformWeb, App: "alpha", Device: "desktop", State: "ready", Theme: "light",
			}},
			Assets: assets,
		}},
	}
	return state, &state.Projects[0], assets[0]
}

func TestRetentionOptionValidationCoverage(t *testing.T) {
	maxProjects, maxAge, retire, err := retentionOptions(AssembleOptions{})
	if err != nil || maxProjects != DefaultMaxProjects || maxAge != DefaultMaxAgeDays || len(retire) != 0 {
		t.Fatalf("defaults = %d %d %v err=%v", maxProjects, maxAge, retire, err)
	}
	_, _, retire, err = retentionOptions(AssembleOptions{RetireProjects: []string{"beta", "alpha", "beta", " alpha "}})
	if err != nil || strings.Join(retire, ",") != "alpha,beta" {
		t.Fatalf("retire normalization = %v err=%v", retire, err)
	}
	for _, opts := range []AssembleOptions{
		{MaxRetainedProjects: -1},
		{MaxRetainedProjects: 1001},
		{MaxRetainedAgeDays: -1},
		{MaxRetainedAgeDays: 3651},
		{RetireProjects: []string{""}},
		{RetireProjects: []string{"../bad"}},
		{RetireProjects: []string{"bad/app"}},
	} {
		if _, _, _, err := retentionOptions(opts); err == nil {
			t.Errorf("expected option validation error for %+v", opts)
		}
	}
}

func TestVisualStateValidationCoverage(t *testing.T) {
	root := t.TempDir()
	state, project, _ := tinyStateFixture(t, root)
	if err := validateVisualState(state, root); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}
	clones := []func(*visualState){
		func(s *visualState) { s.SchemaVersion = 2 },
		func(s *visualState) { s.UpdatedAt = "bad" },
		func(s *visualState) { s.SourceRun.RunURL = "ftp://bad" },
		func(s *visualState) { s.Projects[0].App = "" },
		func(s *visualState) { s.Projects[0].App = "../bad" },
		func(s *visualState) { s.Projects = append(s.Projects, s.Projects[0]) },
		func(s *visualState) { s.Projects[0].UpdatedAt = "bad" },
		func(s *visualState) { s.Projects[0].CapturedAt = "bad" },
		func(s *visualState) { s.Projects[0].Run.RunURL = "ftp://bad" },
		func(s *visualState) { s.Projects[0].Baseline.Label = "" },
		func(s *visualState) { s.Projects[0].Entries = nil },
		func(s *visualState) { s.Projects[0].Entries[0].App = "other" },
		func(s *visualState) { s.Projects[0].Expected[0].App = "other" },
		func(s *visualState) {
			s.Projects[0].Expected = append(s.Projects[0].Expected, s.Projects[0].Expected[0])
		},
		func(s *visualState) { s.Projects[0].Assets = append(s.Projects[0].Assets, s.Projects[0].Assets[0]) },
		func(s *visualState) { s.Projects[0].Assets[0].Path = "../bad.png" },
		func(s *visualState) { s.Projects[0].Assets[0].SHA256 = "short" },
		func(s *visualState) { s.Projects[0].Assets[0].Size = -1 },
		func(s *visualState) { s.Projects[0].Assets = nil },
		func(s *visualState) {
			s.Projects[0].Assets = append(s.Projects[0].Assets, stateAsset{Path: "extra.png", SHA256: strings.Repeat("a", 64), Size: 1})
		},
		func(s *visualState) { s.RetiredProjects = []retiredVisualProject{{App: "", RetiredAt: "bad"}} },
		func(s *visualState) {
			s.RetiredProjects = []retiredVisualProject{{App: "old", RetiredAt: "2026-12-29T00:00:00Z"}, {App: "old", RetiredAt: "2026-12-29T00:00:00Z"}}
		},
		func(s *visualState) { s.RetiredProjects = []retiredVisualProject{{App: "old", RetiredAt: "bad"}} },
		func(s *visualState) {
			s.RetiredProjects = []retiredVisualProject{{App: "old", RetiredAt: "2026-12-29T00:00:00Z", Run: &RunProvenance{RunURL: "ftp://bad"}}}
		},
	}
	for index, mutate := range clones {
		copyState := &visualState{
			SchemaVersion:   state.SchemaVersion,
			UpdatedAt:       state.UpdatedAt,
			SourceRun:       cloneRunProvenance(state.SourceRun),
			Projects:        []retainedProject{*cloneRetainedProject(project)},
			RetiredProjects: append([]retiredVisualProject(nil), state.RetiredProjects...),
		}
		mutate(copyState)
		if err := validateVisualState(copyState, root); err == nil {
			t.Errorf("case %d should fail validation", index)
		}
	}
	// Asset integrity failures are caught.
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(project.Assets[0].Path))); err != nil {
		t.Fatal(err)
	}
	if err := validateVisualState(state, root); err == nil {
		t.Fatal("missing state asset should fail validation")
	}
	writePNG(t, filepath.Join(root, filepath.FromSlash(project.Assets[0].Path)), testBlack)
	if err := validateVisualState(state, root); err == nil {
		t.Fatal("checksum mismatch should fail validation")
	}
}

func TestLoadPreviousVisualStateBranches(t *testing.T) {
	if state, found, err := loadPreviousVisualState(""); err != nil || found || state != nil {
		t.Fatalf("empty previous target = %+v %v %v", state, found, err)
	}
	root := t.TempDir()
	empty := filepath.Join(root, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, found, err := loadPreviousVisualState(empty); err != nil || found {
		t.Fatalf("no previous state = %v %v", found, err)
	}
	stateRoot := filepath.Join(root, "state-root")
	if err := os.MkdirAll(stateRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	state, _, _ := tinyStateFixture(t, stateRoot)
	data, _ := json.Marshal(state)
	if err := os.WriteFile(filepath.Join(stateRoot, VisualStateFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, found, err := loadPreviousVisualState(stateRoot)
	if err != nil || !found || loaded == nil || len(loaded.Projects) != 1 {
		t.Fatalf("valid state load = %+v %v %v", loaded, found, err)
	}
	if err := os.WriteFile(filepath.Join(stateRoot, VisualStateFileName), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadPreviousVisualState(stateRoot); err == nil {
		t.Fatal("invalid state JSON should fail")
	}
	symlinkRoot := filepath.Join(root, "symlink-root")
	if err := os.MkdirAll(symlinkRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(stateRoot, VisualStateFileName), filepath.Join(symlinkRoot, VisualStateFileName)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadPreviousVisualState(symlinkRoot); err == nil {
		t.Fatal("symlink state should fail")
	}
}

func TestLegacyVisualStateBranches(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	if state, found, err := loadLegacyVisualState(missing); err != nil || found || state != nil {
		t.Fatalf("missing legacy manifest = %+v %v %v", state, found, err)
	}
	invalid := filepath.Join(root, "invalid")
	if err := os.MkdirAll(invalid, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(invalid, ManifestFileName), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadLegacyVisualState(invalid); err == nil {
		t.Fatal("invalid legacy manifest should fail")
	}

	// Empty legacy manifest with a dashboard meta derives source run provenance.
	emptyRoot := filepath.Join(root, "empty-legacy")
	if err := os.MkdirAll(emptyRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   "2026-12-28T10:00:00Z",
		Entries:       []Entry{},
		Summary:       Summary{},
	}
	if err := writeManifest(filepath.Join(emptyRoot, ManifestFileName), manifest); err != nil {
		t.Fatal(err)
	}
	writeDashboardReport(t, emptyRoot, dashboardDocument("title", strings.Repeat("a", 40), "success", "success"))
	legacy, found, err := loadLegacyVisualState(emptyRoot)
	if err != nil || !found || legacy.SourceRun == nil || !numericIDEquals(legacy.SourceRun.RunID, 100) {
		t.Fatalf("empty legacy state = %+v %v %v", legacy, found, err)
	}

	// Legacy manifest with entries and project metadata uses project evidence run and baseline.
	entryRoot := filepath.Join(root, "entry-legacy")
	if err := os.MkdirAll(entryRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	entry := Entry{
		Platform: PlatformWeb, App: "alpha", Device: "desktop", State: "ready", Status: StatusUnchanged,
		Images: Images{Current: "images/current/alpha/desktop/ready.png"},
	}
	writePNG(t, filepath.Join(entryRoot, filepath.FromSlash(entry.Images.Current)), testWhite)
	legacyManifest := Manifest{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   "2026-12-28T10:00:00Z",
		Entries:       []Entry{entry},
		Summary:       SummaryForEntries([]Entry{entry}),
		Projects: []ProjectVisual{{
			App: "alpha",
			Capture: ProjectCaptureInfo{
				Status: CaptureStatusSucceeded, Scope: "affected",
				Run: &RunProvenance{RunID: 101, Attempt: 1, Commit: strings.Repeat("b", 40), Branch: "main"},
			},
			Evidence: &ProjectEvidence{
				Run: &RunProvenance{RunID: 100, Attempt: 2, Commit: strings.Repeat("a", 40), Branch: "main"},
			},
		}},
	}
	if err := writeManifest(filepath.Join(entryRoot, ManifestFileName), legacyManifest); err != nil {
		t.Fatal(err)
	}
	legacy, found, err = loadLegacyVisualState(entryRoot)
	if err != nil || !found || len(legacy.Projects) != 1 || !numericIDEquals(legacy.Projects[0].Run.RunID, 100) {
		t.Fatalf("entry legacy state = %+v %v %v", legacy, found, err)
	}
	if legacy.SourceRun != nil {
		t.Fatalf("legacy source run should stay nil without current/capture metadata: %+v", legacy.SourceRun)
	}

	// Legacy manifest with missing asset fails closed.
	missingAssetRoot := filepath.Join(root, "missing-asset")
	if err := os.MkdirAll(missingAssetRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeManifest(filepath.Join(missingAssetRoot, ManifestFileName), Manifest{
		SchemaVersion: 1, GeneratedAt: "2026-12-28T10:00:00Z",
		Entries: []Entry{entry}, Summary: SummaryForEntries([]Entry{entry}),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadLegacyVisualState(missingAssetRoot); err == nil {
		t.Fatal("legacy missing asset should fail")
	}
}

func TestRetentionDashboardAndHelperCoverage(t *testing.T) {
	for input, want := range map[string]string{
		"success": "succeeded", "succeeded": "succeeded",
		"failure": "failed", "timed_out": "failed",
		"skipped": "not-run", "cancelled": "not-run",
		"partial": "partial", "not-affected": "not-affected", "else": "unknown",
	} {
		if got := normalizeSnapshotStatus(input, ""); got != want {
			t.Errorf("normalizeSnapshotStatus(%q)=%q want %q", input, got, want)
		}
	}
	if got := normalizeSnapshotStatus("", "failure"); got != CaptureStatusFailed {
		t.Fatalf("fallback status = %q", got)
	}
	if runProvenanceFromDashboardMeta(nil) != nil || runProvenanceFromDashboardMeta(&dashboardMeta{}) != nil {
		t.Fatal("empty dashboard meta should return nil provenance")
	}
	run := runProvenanceFromDashboardMeta(&dashboardMeta{RunID: 7, RunAttempt: 2, RunURL: "https://x.test/runs/7", CandidateSha: "abc", CandidateRef: "main"})
	if run == nil || run.RunID != int64(7) || run.Status != CaptureStatusUnknown {
		t.Fatalf("dashboard provenance = %+v", run)
	}
	if dashboardVisualMap(nil) != nil || dashboardVisualMap(map[string]any{"visual": "bad"}) != nil {
		t.Fatal("invalid dashboard visual map should be nil")
	}
	for name, testCase := range map[string]struct {
		value any
		want  int64
		ok    bool
	}{
		"float": {float64(8), 8, true},
		"int":   {int(9), 9, true},
		"int64": {int64(10), 10, true},
		"json":  {json.Number("11"), 11, true},
		"bad":   {"x", 0, false},
	} {
		got, ok := numericInt64(testCase.value)
		if got != testCase.want || ok != testCase.ok {
			t.Errorf("numericInt64 %s = %d %v", name, got, ok)
		}
	}

	root := t.TempDir()
	// existingTargetOrder falls back to dashboard.json when meta.json is absent.
	target := filepath.Join(root, "target")
	writeDashboardReport(t, target, dashboardDocument("title", strings.Repeat("a", 40), "success", "success"))
	order, ok := existingTargetOrder(target)
	if !ok || order.runID != 100 || order.attempt != 2 {
		t.Fatalf("dashboard fallback order = %+v %v", order, ok)
	}
	data, _ := json.Marshal(map[string]any{
		"kind": "nightly", "updatedAt": "2026-12-28T10:00:00Z", "runId": 200, "runAttempt": 3,
	})
	if err := os.WriteFile(filepath.Join(target, MetaFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	order, ok = existingTargetOrder(target)
	if !ok || order.runID != 200 || order.attempt != 3 {
		t.Fatalf("meta order = %+v %v", order, ok)
	}
	if _, ok := existingTargetOrder(""); ok {
		t.Fatal("empty target should not produce order")
	}
	if _, ok := existingTargetOrder(filepath.Join(root, "missing")); ok {
		t.Fatal("missing target should not produce order")
	}

	// affectedProjectsFromDashboard branches.
	if _, ok := affectedProjectsFromDashboard(nil); ok {
		t.Fatal("nil dashboard should not have affected projects")
	}
	if _, ok := affectedProjectsFromDashboard(map[string]any{"scope": map[string]any{"mode": "full"}}); ok {
		t.Fatal("full scope should not have affected projects")
	}
	affected, known := affectedProjectsFromDashboard(map[string]any{
		"scope": map[string]any{
			"mode": "affected",
			"cumulative": map[string]any{
				"affectedProjectsKnown": true,
				"affectedProjects":      []any{"alpha", "", 4},
			},
		},
	})
	if !known || !affected["alpha"] || affected[""] {
		t.Fatalf("affected parsing = %+v %v", affected, known)
	}
	if _, known := affectedProjectsFromDashboard(map[string]any{
		"scope": map[string]any{"mode": "affected", "cumulative": map[string]any{"affectedProjectsKnown": false}},
	}); known {
		t.Fatal("unknown affected projects should not be marked known")
	}

	// dashboardBaselineStatus / dashboardRetention / dashboardProvenance branches.
	if status, reason := dashboardBaselineStatus(nil); status != "unavailable" || reason == "" {
		t.Fatalf("nil baseline status = %q %q", status, reason)
	}
	if status, _ := dashboardBaselineStatus(&Baseline{Label: "none (first run)"}); status != "awaiting" {
		t.Fatalf("awaiting baseline status = %q", status)
	}
	if status, _ := dashboardBaselineStatus(&Baseline{Label: "unavailable (missing)", Reason: "artifact-missing"}); status != "unavailable" {
		t.Fatalf("unavailable baseline status = %q", status)
	}
	if status, reason := dashboardBaselineStatus(&Baseline{Label: "ci run #1"}); status != "valid" || reason != "" {
		t.Fatalf("valid baseline status = %q %q", status, reason)
	}
	if dashboardRetention(nil) != nil {
		t.Fatal("nil retention should map nil")
	}
	provenance := dashboardProvenance(&RunProvenance{
		RunID: "12", Attempt: 2, RunURL: "https://x.test/runs/12", Commit: "abc", Branch: "main",
		PullRequest: 4, CapturedAt: "2026-12-28T10:00:00Z", Status: "succeeded", Scope: "affected",
	})
	if provenance == nil {
		t.Fatal("non-nil provenance expected")
	}

	// updateDashboardVisualRetention handles missing/invalid documents and project branches.
	dashboardPath := filepath.Join(root, "dashboard.json")
	if err := updateDashboardVisualRetention(dashboardPath, Manifest{}); err != nil {
		t.Fatalf("missing dashboard should be ignored: %v", err)
	}
	if err := os.WriteFile(dashboardPath, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := updateDashboardVisualRetention(dashboardPath, Manifest{}); err == nil {
		t.Fatal("invalid dashboard should fail")
	}
	data, _ = json.Marshal(map[string]any{"visual": "bad"})
	if err := os.WriteFile(dashboardPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := updateDashboardVisualRetention(dashboardPath, Manifest{}); err == nil {
		t.Fatal("missing visual object should fail")
	}
	writeDashboardReport(t, root, dashboardDocument("title", strings.Repeat("a", 40), "success", "success"))
	manifest := Manifest{
		SchemaVersion: 1, GeneratedAt: "2026-12-28T10:00:00Z",
		Projects: []ProjectVisual{
			{App: "alpha", Capture: ProjectCaptureInfo{Status: "not-affected", Scope: "full", Reason: "not-affected"}},
			{App: "beta", Capture: ProjectCaptureInfo{Status: "failed", Complete: boolPtr(false)},
				Evidence: &ProjectEvidence{Run: &RunProvenance{RunID: 9, Attempt: 1, Commit: "abc", Branch: "main"}, Retained: true, Reason: "failed"},
				Baseline: &Baseline{Label: "none (no baseline)", Reason: "no-prior-baseline"}},
			{App: "gamma", Capture: ProjectCaptureInfo{Status: "succeeded"}, Baseline: &Baseline{Label: "unavailable (expired)", Reason: "artifact-expired"}},
			{App: "delta", Capture: ProjectCaptureInfo{Status: "succeeded"}, Baseline: &Baseline{Label: "ci run #1"}},
		},
		Retention: &RetentionInfo{
			Status: "applied", Reason: "retained-projects", RetainedProjects: []string{"alpha"},
			RetiredProjects: []RetiredProject{{App: "old", RetiredAt: "2026-12-29T00:00:00Z"}},
			MaxProjects:     50, MaxAgeDays: 30,
		},
	}
	if err := updateDashboardVisualRetention(dashboardPath, manifest); err != nil {
		t.Fatal(err)
	}
	if err := updateDashboardVisualRetention(dashboardPath, Manifest{Retention: &RetentionInfo{Status: "none"}}); err != nil {
		t.Fatal(err)
	}

	// Helper ordering/cloning/baseline branches.
	if _, ok := orderFromProvenance(nil); ok {
		t.Fatal("nil provenance order should be empty")
	}
	if _, ok := orderFromProvenance(&RunProvenance{RunID: "bad"}); ok {
		t.Fatal("invalid run id should not produce order")
	}
	if !orderBefore(&RunProvenance{RunID: 1, Attempt: 1}, &RunProvenance{RunID: 2, Attempt: 1}) {
		t.Fatal("older run should be before")
	}
	if orderBefore(&RunProvenance{RunID: 2, Attempt: 1}, &RunProvenance{RunID: 1, Attempt: 1}) {
		t.Fatal("newer run should not be before")
	}
	if orderBefore(&RunProvenance{RunID: "bad"}, &RunProvenance{RunID: 1}) ||
		orderBefore(&RunProvenance{RunID: 1}, &RunProvenance{RunID: "bad"}) {
		t.Fatal("invalid provenance order should not compare")
	}
	if !orderAfter(&RunProvenance{RunID: 3}, &RunProvenance{RunID: 2}) ||
		!orderAfter(&RunProvenance{RunID: 1}, nil) ||
		orderAfter(nil, &RunProvenance{RunID: 1}) ||
		orderAfter(&RunProvenance{RunID: 1}, &RunProvenance{RunID: 1}) {
		t.Fatal("orderAfter branches")
	}
	if comparePublicationOrder(publicationOrder{runID: 1}, publicationOrder{runID: 2}) >= 0 ||
		comparePublicationOrder(publicationOrder{runID: 2}, publicationOrder{runID: 1}) <= 0 ||
		comparePublicationOrder(publicationOrder{runID: 1, attempt: 1}, publicationOrder{runID: 1, attempt: 2}) >= 0 ||
		comparePublicationOrder(publicationOrder{runID: 1, attempt: 2}, publicationOrder{runID: 1, attempt: 1}) <= 0 ||
		comparePublicationOrder(publicationOrder{runID: 1, attempt: 2}, publicationOrder{runID: 1, attempt: 2}) != 0 {
		t.Fatal("publication order comparisons")
	}
	if stripBaselineProjects(nil) != nil {
		t.Fatal("nil baseline strip")
	}
	withProjects := &Baseline{Label: "mixed", Projects: []ProjectBaseline{{App: "alpha", Status: "available", Label: "run"}}}
	stripped := stripBaselineProjects(withProjects)
	if stripped == nil || stripped.Projects != nil || len(withProjects.Projects) != 1 {
		t.Fatal("strip baseline should copy without mutating input")
	}
	cloned := cloneBaseline(withProjects)
	if cloned == nil || len(cloned.Projects) != 1 || cloned == withProjects {
		t.Fatal("clone baseline projects")
	}
	if cloneBaseline(nil) != nil {
		t.Fatal("clone nil baseline")
	}
	if cloneEntries(nil) != nil || len(cloneEntries([]Entry{{App: "a"}})) != 1 {
		t.Fatal("clone entries branches")
	}
	if cloneRetainedProject(nil) != nil {
		t.Fatal("clone nil retained project")
	}
	if baselineForApp(Manifest{}, "alpha") != nil {
		t.Fatal("missing baseline should return nil")
	}
	manifestWithBaseline := Manifest{
		Baseline: &Baseline{Label: "top", Projects: []ProjectBaseline{
			{App: "alpha", Status: "available", Label: "alpha base", Run: &RunProvenance{RunID: 1}},
			{App: "beta", Status: "awaiting-baseline", Label: "none"},
		}},
	}
	if projectBaseline := baselineForApp(manifestWithBaseline, "alpha"); projectBaseline == nil || projectBaseline.Label != "alpha base" || projectBaseline.Reason != "" {
		t.Fatalf("matching project baseline = %+v", projectBaseline)
	}
	if projectBaseline := baselineForApp(manifestWithBaseline, "beta"); projectBaseline == nil || projectBaseline.Label != "none" {
		t.Fatalf("awaiting project baseline = %+v", projectBaseline)
	}
	if projectBaseline := baselineForApp(manifestWithBaseline, "gamma"); projectBaseline == nil || projectBaseline.Label != "top" || projectBaseline.Projects != nil {
		t.Fatalf("fallback baseline = %+v", projectBaseline)
	}
	if entryLess(Entry{Platform: "web", App: "b"}, Entry{Platform: "web", App: "a"}) ||
		!entryLess(Entry{Platform: "web", App: "a"}, Entry{Platform: "web", App: "b"}) ||
		!entryLess(Entry{Platform: "mobile"}, Entry{Platform: "web"}) ||
		!entryLess(Entry{Platform: "web", App: "a", Device: "a"}, Entry{Platform: "web", App: "a", Device: "b"}) ||
		!entryLess(Entry{Platform: "web", App: "a", Device: "a", State: "a"}, Entry{Platform: "web", App: "a", Device: "a", State: "b"}) {
		t.Fatal("entryLess ordering branches")
	}
	if len(mapKeys(map[string]bool{"b": true, "a": true})) != 2 {
		t.Fatal("mapKeys")
	}
	_ = candidateForTest()
	if mergeWithoutRetention(Manifest{}, false, &RetentionInfo{Status: "none"}).Retention == nil {
		t.Fatal("mergeWithoutRetention should attach retention")
	}
}

func candidateForTest() *projectCandidate {
	run := &RunProvenance{RunID: nil}
	candidate := &projectCandidate{run: nil, capture: ProjectCaptureInfo{Run: run}}
	if capturedAtForCandidate(candidate, "fallback") != "fallback" {
		panic("unexpected capture fallback")
	}
	candidate.run = &RunProvenance{CapturedAt: "2026-12-28T00:00:00Z"}
	if capturedAtForCandidate(candidate, "fallback") != "2026-12-28T00:00:00Z" {
		panic("unexpected capture time")
	}
	if _, ok := evidenceTimestamp(nil); ok {
		panic("unexpected")
	}
	project := &retainedProject{}
	if _, ok := evidenceTimestamp(project); ok {
		panic("unexpected")
	}
	project.UpdatedAt = "bad"
	if _, ok := evidenceTimestamp(project); ok {
		panic("unexpected")
	}
	project.Run = &RunProvenance{CapturedAt: "2026-12-28T00:00:00Z"}
	if at, ok := evidenceTimestamp(project); !ok || at.IsZero() {
		panic("unexpected")
	}
	_ = (&mergedProject{}).stateRun()
	_ = (&mergedProject{evidence: &ProjectEvidence{Run: run}}).stateRun()
	_ = (&mergedProject{state: &retainedProject{Run: run}}).stateRun()
	return candidate
}

func TestRetainedAssetCopyCleanupAndCollisionBranches(t *testing.T) {
	root := t.TempDir()
	previous := filepath.Join(root, "previous")
	staging := filepath.Join(root, "staging")
	assetPath := "images/current/alpha/desktop/ready.png"
	writePNG(t, filepath.Join(previous, filepath.FromSlash(assetPath)), testWhite)
	sum, size, err := hashFile(filepath.Join(previous, filepath.FromSlash(assetPath)))
	if err != nil {
		t.Fatal(err)
	}
	asset := stateAsset{Path: assetPath, SHA256: sum, Size: size}
	if err := os.MkdirAll(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	// Existing unprotected target can be overwritten.
	writePNG(t, filepath.Join(staging, filepath.FromSlash(assetPath)), testBlack)
	if err := copyRetainedAsset(previous, staging, asset, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	// Matching existing target is a no-op.
	if err := copyRetainedAsset(previous, staging, asset, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	// Protected path with different hash is a collision.
	if err := copyRetainedAsset(previous, staging, asset, map[string]string{assetPath: strings.Repeat("0", 64)}); err == nil {
		t.Fatal("expected protected path collision")
	}
	if err := copyRetainedAsset(previous, staging, stateAsset{Path: "../bad.png", SHA256: sum, Size: size}, nil); err == nil {
		t.Fatal("unsafe retained path should fail")
	}
	if err := copyRetainedAsset(previous, staging, stateAsset{Path: "images/current/missing.png", SHA256: sum, Size: size}, nil); err == nil {
		t.Fatal("missing retained source should fail")
	}
	// Symlink target is rejected.
	if err := os.MkdirAll(filepath.Join(staging, "images", "current", "link"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(previous, filepath.FromSlash(assetPath)), filepath.Join(staging, "images", "current", "link", "ready.png")); err != nil {
		t.Fatal(err)
	}
	if err := copyRetainedAsset(previous, staging, stateAsset{Path: "images/current/link/ready.png", SHA256: sum, Size: size}, nil); err == nil {
		t.Fatal("symlink target should be rejected")
	}

	// cleanupUnreferencedImages handles missing images directory and removes unreferenced files.
	if err := cleanupUnreferencedImages(filepath.Join(root, "no-images"), Manifest{}); err != nil {
		t.Fatal(err)
	}
	cleanupRoot := filepath.Join(root, "cleanup")
	writePNG(t, filepath.Join(cleanupRoot, filepath.FromSlash(assetPath)), testWhite)
	writePNG(t, filepath.Join(cleanupRoot, "images", "current", "unused.png"), testWhite)
	if err := cleanupUnreferencedImages(cleanupRoot, Manifest{Entries: []Entry{{Images: Images{Current: assetPath}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cleanupRoot, "images", "current", "unused.png")); !os.IsNotExist(err) {
		t.Fatal("unused image should be removed")
	}
}

func TestApplyRetentionInvalidStateWithoutDashboardAndStateRun(t *testing.T) {
	root := t.TempDir()
	reportDir := filepath.Join(root, "report")
	writeRetentionReport(t, reportDir, retentionReportFixture{
		runID: 800, attempt: 1, sha: strings.Repeat("a", 40),
		captureStatus: "not-run", captureScope: "unknown", captureComplete: false,
	})
	if err := os.Remove(filepath.Join(reportDir, DashboardFileName)); err != nil {
		t.Fatal(err)
	}
	previousTarget := filepath.Join(root, "previous")
	if err := os.MkdirAll(previousTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(previousTarget, VisualStateFileName), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(root, "staging")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(reportDir, staging); err != nil {
		t.Fatal(err)
	}
	manifest, hasManifest, dashboard, err := loadAssembleReport(reportDir)
	if err != nil {
		t.Fatal(err)
	}
	merged, mergedHasManifest, err := applyVisualRetention(AssembleOptions{
		UpdatedAt: RetentionTestUpdatedAt(800), RetainVisual: true,
	}, staging, previousTarget, manifest, hasManifest, dashboard)
	if err != nil || !mergedHasManifest || merged.Retention == nil || merged.Retention.Status != RetentionStatusUnavailable {
		t.Fatalf("invalid state fallback = %+v %v %v", merged, mergedHasManifest, err)
	}
	// mergeTopLevelBaseline with no active projects preserves current baseline without project list.
	if top := mergeTopLevelBaseline(Manifest{Baseline: &Baseline{Label: "mixed", Projects: []ProjectBaseline{{App: "x"}}}}, nil, nil); top == nil || top.Projects != nil {
		t.Fatalf("empty active baseline = %+v", top)
	}
	if top := mergeTopLevelBaseline(Manifest{}, nil, nil); top != nil {
		t.Fatalf("nil baseline expected, got %+v", top)
	}
	active := []*mergedProject{
		{app: "alpha", baseline: &Baseline{Label: "ci run #1", Run: &RunProvenance{RunID: 1}}},
		{app: "beta", baseline: nil},
		{app: "gamma", baseline: &Baseline{Label: "none (no baseline)", Reason: "no-prior-baseline"}},
	}
	mixed := mergeTopLevelBaseline(Manifest{}, active, []*Baseline{active[0].baseline, nil, active[2].baseline})
	if mixed == nil || mixed.Label != baselineScopedMixedLabel || mixed.Run != nil || len(mixed.Projects) != 3 {
		t.Fatalf("mixed baseline = %+v", mixed)
	}
	if mixed.Projects[1].Status != BaselineStatusUnavailable || mixed.Projects[2].Status != BaselineStatusAwaiting {
		t.Fatalf("mixed baseline projects = %+v", mixed.Projects)
	}
	same := mergeTopLevelBaseline(Manifest{}, active[:1], []*Baseline{{Label: "same", Run: &RunProvenance{RunID: 5}}})
	if same == nil || same.Label != "same" || same.Run == nil {
		t.Fatalf("same baseline = %+v", same)
	}
	// State freshness ordering and timestamps.
	if !orderAfter(&RunProvenance{RunID: 10, Attempt: 2}, nil) ||
		orderAfter(nil, &RunProvenance{RunID: 1}) ||
		orderAfter(&RunProvenance{RunID: 10, Attempt: 1}, &RunProvenance{RunID: 10, Attempt: 2}) {
		t.Fatal("orderAfter edge cases")
	}
	runID := int64(4)
	if _, ok := orderFromProvenance(&RunProvenance{RunID: runID, Attempt: 1}); !ok {
		t.Fatal("int64 run id should be accepted")
	}
	_ = time.Now
}
