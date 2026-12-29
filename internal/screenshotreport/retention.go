package screenshotreport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxVisualStateBytes = 16 * 1024 * 1024

	retentionReasonCaptureSkipped    = "current-capture-skipped"
	retentionReasonCaptureFailed     = "current-capture-failed"
	retentionReasonCapturePartial    = "current-capture-partial"
	retentionReasonCaptureUnknown    = "current-capture-unknown"
	retentionReasonNotAffected       = "current-capture-not-affected"
	retentionReasonAffectedMissing   = "affected-project-not-captured"
	retentionReasonInvalidEvidence   = "invalid-current-evidence"
	retentionReasonEmptyCapture      = "empty-capture"
	retentionReasonNewerEvidence     = "newer-evidence-retained"
	retentionReasonProjectNotCapture = "project-not-captured"
	retentionReasonExplicitRetire    = "explicit-retirement"
	retentionReasonExistingState     = "retained-projects"
)

type stateAsset struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type retainedProject struct {
	App        string             `json:"app"`
	UpdatedAt  string             `json:"updatedAt"`
	CapturedAt string             `json:"capturedAt,omitempty"`
	Run        *RunProvenance     `json:"run,omitempty"`
	Baseline   *Baseline          `json:"baseline,omitempty"`
	Entries    []Entry            `json:"entries"`
	Expected   []ExpectedScenario `json:"expected,omitempty"`
	Assets     []stateAsset       `json:"assets"`
}

type retiredVisualProject struct {
	App       string         `json:"app"`
	RetiredAt string         `json:"retiredAt"`
	Reason    string         `json:"reason,omitempty"`
	Run       *RunProvenance `json:"run,omitempty"`
}

type visualState struct {
	SchemaVersion   int                    `json:"schemaVersion"`
	UpdatedAt       string                 `json:"updatedAt"`
	SourceRun       *RunProvenance         `json:"sourceRun,omitempty"`
	Projects        []retainedProject      `json:"projects"`
	RetiredProjects []retiredVisualProject `json:"retiredProjects,omitempty"`
}

type publicationOrder struct {
	runID   int64
	attempt int
}

type projectCandidate struct {
	app           string
	capture       ProjectCaptureInfo
	baseline      *Baseline
	run           *RunProvenance
	entries       []Entry
	expected      []ExpectedScenario
	assets        []stateAsset
	valid         bool
	invalidReason string
}

type mergedProject struct {
	app       string
	capture   ProjectCaptureInfo
	evidence  *ProjectEvidence
	baseline  *Baseline
	state     *retainedProject
	refreshed bool
}

func retentionOptions(opts AssembleOptions) (int, int, []string, error) {
	maxProjects := opts.MaxRetainedProjects
	if maxProjects == 0 {
		maxProjects = DefaultMaxProjects
	}
	maxAgeDays := opts.MaxRetainedAgeDays
	if maxAgeDays == 0 {
		maxAgeDays = DefaultMaxAgeDays
	}
	if maxProjects < 1 || maxProjects > 1000 {
		return 0, 0, nil, errors.New("max retained projects must be between 1 and 1000")
	}
	if maxAgeDays < 1 || maxAgeDays > 3650 {
		return 0, 0, nil, errors.New("max retained age days must be between 1 and 3650")
	}
	seen := map[string]bool{}
	retire := make([]string, 0, len(opts.RetireProjects))
	for _, app := range opts.RetireProjects {
		app = strings.TrimSpace(app)
		if app == "" || strings.ContainsAny(app, `/\`) || app == "." || app == ".." {
			return 0, 0, nil, fmt.Errorf("retire project identity is invalid: %q", app)
		}
		if !seen[app] {
			seen[app] = true
			retire = append(retire, app)
		}
	}
	sort.Strings(retire)
	return maxProjects, maxAgeDays, retire, nil
}

func applyVisualRetention(
	opts AssembleOptions,
	stagingDir, previousTarget string,
	currentManifest Manifest,
	hasManifest bool,
	dashboard *dashboardMeta,
) (Manifest, bool, error) {
	maxProjects, maxAgeDays, retire, err := retentionOptions(opts)
	if err != nil {
		return Manifest{}, false, err
	}
	now := opts.UpdatedAt
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	nowRFC := now.Format(time.RFC3339)
	current := currentManifest
	if !hasManifest {
		current = Manifest{SchemaVersion: SchemaVersion}
	}

	dashboardDoc, _ := readDashboardDocument(filepath.Join(stagingDir, DashboardFileName))
	incomingOrder, hasIncomingOrder := orderFromDashboardMeta(dashboard)
	if !hasIncomingOrder {
		incomingOrder, hasIncomingOrder = orderFromProvenance(current.Current)
	}
	incomingRun := runProvenanceFromDashboardMeta(dashboard)

	previousState, previousFound, stateErr := loadPreviousVisualState(previousTarget)
	stateInvalid := stateErr != nil
	if stateInvalid || !previousFound {
		// Invalid historical state is discarded (fail closed for retained evidence),
		// but valid current evidence is still persisted into a fresh state below.
		previousState = &visualState{SchemaVersion: VisualStateSchema, UpdatedAt: nowRFC, Projects: []retainedProject{}}
		previousFound = false
	}

	candidates, globalStatus, globalScope, affected, affectedKnown, err := extractCurrentCandidates(
		stagingDir, current, hasManifest, dashboardDoc,
	)
	if err != nil {
		return Manifest{}, false, err
	}

	previousProjects := map[string]*retainedProject{}
	if previousState != nil {
		for index := range previousState.Projects {
			project := &previousState.Projects[index]
			previousProjects[project.App] = project
		}
	}

	previousRetired := map[string]retiredVisualProject{}
	if previousState != nil {
		for _, retired := range previousState.RetiredProjects {
			previousRetired[retired.App] = retired
		}
	}

	newRetired := map[string]RetiredProject{}
	for _, app := range retire {
		record := retiredVisualProject{
			App: app, RetiredAt: nowRFC, Reason: retentionReasonExplicitRetire, Run: incomingRun,
		}
		previousRetired[app] = record
		delete(previousProjects, app)
		delete(candidates, app)
		newRetired[app] = RetiredProject{App: app, RetiredAt: nowRFC, Reason: retentionReasonExplicitRetire}
	}

	merged := map[string]*mergedProject{}
	// Seed previous projects first; current candidates either refresh or retain.
	for app, previous := range previousProjects {
		if _, retired := previousRetired[app]; retired {
			continue
		}
		capture := retainedCapture(captureForMissingProject(app, globalStatus, globalScope, affected, affectedKnown))
		evidence := &ProjectEvidence{
			Run:      cloneRunProvenance(previous.Run),
			Retained: true,
			Reason:   capture.Reason,
		}
		merged[app] = &mergedProject{
			app: app, capture: capture, evidence: evidence,
			baseline: cloneBaseline(previous.Baseline), state: previous,
		}
	}

	for app, candidate := range candidates {
		if _, retired := previousRetired[app]; retired {
			retiredRecord := previousRetired[app]
			// A genuinely newer capture after retirement activates the project again.
			if !candidate.valid || !orderAfter(candidate.run, retiredRecord.Run) {
				continue
			}
			delete(previousRetired, app)
		}
		previous := previousProjects[app]
		if candidate.valid {
			if previous != nil && orderBefore(candidate.run, previous.Run) {
				capture := candidate.capture
				merged[app] = &mergedProject{
					app: app, capture: capture,
					evidence: &ProjectEvidence{
						Run: cloneRunProvenance(previous.Run), Retained: true, Reason: retentionReasonNewerEvidence,
					},
					baseline: cloneBaseline(previous.Baseline), state: previous,
				}
				continue
			}
			stateProject := &retainedProject{
				App:        app,
				UpdatedAt:  nowRFC,
				CapturedAt: capturedAtForCandidate(candidate, nowRFC),
				Run:        cloneRunProvenance(candidate.run),
				Baseline:   cloneBaseline(candidate.baseline),
				Entries:    cloneEntries(candidate.entries),
				Expected:   append([]ExpectedScenario(nil), candidate.expected...),
				Assets:     append([]stateAsset(nil), candidate.assets...),
			}
			merged[app] = &mergedProject{
				app: app, capture: candidate.capture,
				evidence: &ProjectEvidence{
					Run: cloneRunProvenance(candidate.run), Retained: false, Refreshed: "captured",
				},
				baseline: cloneBaseline(candidate.baseline), state: stateProject, refreshed: true,
			}
			continue
		}
		capture := candidate.capture
		if candidate.invalidReason != "" {
			capture = normalizeInvalidProjectCapture(capture, candidate.invalidReason)
		}
		if previous != nil {
			merged[app] = &mergedProject{
				app: app, capture: capture,
				evidence: &ProjectEvidence{
					Run:      cloneRunProvenance(previous.Run),
					Retained: true,
					Reason:   retentionReasonForCapture(capture),
				},
				baseline: cloneBaseline(previous.Baseline), state: previous,
			}
		} else if capture.Status != "" {
			merged[app] = &mergedProject{
				app: app, capture: capture,
				evidence: nil, baseline: cloneBaseline(candidate.baseline),
			}
		}
	}

	// Apply explicit retirement records after building active projects.
	for app := range previousRetired {
		delete(merged, app)
	}

	// Expire inactive/retained evidence older than the bounded retention age.
	expired := map[string]bool{}
	cutoff := now.Add(-time.Duration(maxAgeDays) * 24 * time.Hour)
	for app, project := range merged {
		if project.state == nil {
			continue
		}
		when, ok := evidenceTimestamp(project.state)
		if !ok || !when.Before(cutoff) {
			continue
		}
		expired[app] = true
		delete(merged, app)
	}

	// Bound the number of retained/displayed projects deterministically.
	pruned := map[string]bool{}
	if len(merged) > maxProjects {
		ordered := make([]*mergedProject, 0, len(merged))
		for _, project := range merged {
			ordered = append(ordered, project)
		}
		sort.Slice(ordered, func(i, j int) bool {
			left, right := ordered[i], ordered[j]
			leftOrder, leftOK := orderFromProvenance(left.stateRun())
			rightOrder, rightOK := orderFromProvenance(right.stateRun())
			if leftOK && rightOK {
				if cmp := comparePublicationOrder(leftOrder, rightOrder); cmp != 0 {
					return cmp > 0
				}
			} else if leftOK != rightOK {
				return leftOK
			}
			leftTime, _ := evidenceTimestamp(left.state)
			rightTime, _ := evidenceTimestamp(right.state)
			if !leftTime.Equal(rightTime) {
				return leftTime.After(rightTime)
			}
			return left.app < right.app
		})
		for _, project := range ordered[maxProjects:] {
			pruned[project.app] = true
			delete(merged, project.app)
		}
	}

	// Copy retained assets into the new report staging directory and reject path
	// collisions before writing the manifest/state.
	active := make([]*mergedProject, 0, len(merged))
	for _, project := range merged {
		active = append(active, project)
	}
	sort.Slice(active, func(i, j int) bool { return active[i].app < active[j].app })
	protectedAssets := map[string]string{}
	for _, project := range active {
		if !project.refreshed || project.state == nil {
			continue
		}
		for _, asset := range project.state.Assets {
			protectedAssets[asset.Path] = asset.SHA256
		}
	}
	for _, project := range active {
		if project.refreshed || project.state == nil {
			continue
		}
		for _, asset := range project.state.Assets {
			if err := copyRetainedAsset(previousTarget, stagingDir, asset, protectedAssets); err != nil {
				return Manifest{}, false, err
			}
			protectedAssets[asset.Path] = asset.SHA256
		}
	}

	manifest, state, err := buildMergedManifestAndState(
		current, hasManifest, active, previousState, previousRetired, newRetired,
		expired, pruned, incomingRun, incomingOrder, globalStatus, globalScope,
		maxProjects, maxAgeDays, now, nowRFC, dashboard,
	)
	if err != nil {
		return Manifest{}, false, err
	}
	if stateInvalid {
		if manifest.Retention == nil {
			manifest.Retention = &RetentionInfo{MaxProjects: maxProjects, MaxAgeDays: maxAgeDays}
		}
		manifest.Retention.Status = RetentionStatusUnavailable
		manifest.Retention.Reason = RetentionReasonInvalidState
	}
	if err := cleanupUnreferencedImages(stagingDir, manifest); err != nil {
		return Manifest{}, false, err
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, false, fmt.Errorf("merged visual manifest is invalid: %w", err)
	}
	if err := writeManifest(filepath.Join(stagingDir, ManifestFileName), manifest); err != nil {
		return Manifest{}, false, err
	}
	if err := updateDashboardVisualRetention(filepath.Join(stagingDir, DashboardFileName), manifest); err != nil {
		return Manifest{}, false, err
	}
	if err := writeVisualState(filepath.Join(stagingDir, VisualStateFileName), state); err != nil {
		return Manifest{}, false, err
	}
	return manifest, true, nil
}

func (project *mergedProject) stateRun() *RunProvenance {
	if project.state != nil {
		return project.state.Run
	}
	if project.evidence != nil {
		return project.evidence.Run
	}
	return nil
}

func mergeWithoutRetention(current Manifest, hasManifest bool, retention *RetentionInfo) Manifest {
	if !hasManifest {
		current = Manifest{
			SchemaVersion: SchemaVersion,
			GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
			Entries:       []Entry{},
		}
	}
	current.SchemaVersion = SchemaVersion
	current.Retention = retention
	if current.Entries == nil {
		current.Entries = []Entry{}
	}
	current.Summary = SummaryForEntries(current.Entries)
	return current
}

func loadPreviousVisualState(previousTarget string) (*visualState, bool, error) {
	if strings.TrimSpace(previousTarget) == "" {
		return nil, false, nil
	}
	statePath := filepath.Join(previousTarget, VisualStateFileName)
	info, err := os.Lstat(statePath)
	if errors.Is(err, os.ErrNotExist) {
		// Backward compatibility: derive state from a pre-retention manifest.
		legacy, legacyInfo, err := loadLegacyVisualState(previousTarget)
		if err != nil {
			return nil, false, err
		}
		if legacyInfo {
			return legacy, true, nil
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("inspect visual state: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxVisualStateBytes {
		return nil, false, errors.New("visual state must be a bounded regular non-symlink file")
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		return nil, false, err
	}
	var state visualState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, false, fmt.Errorf("parse visual state: %w", err)
	}
	if err := validateVisualState(&state, previousTarget); err != nil {
		return nil, false, err
	}
	return &state, true, nil
}

func validateVisualState(state *visualState, root string) error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if state.SchemaVersion != VisualStateSchema {
		add("visual-state schemaVersion must be %d", VisualStateSchema)
	}
	if _, err := time.Parse(time.RFC3339, state.UpdatedAt); err != nil {
		add("visual-state updatedAt must be an RFC3339 timestamp")
	}
	validateRunProvenance("visual-state.sourceRun", state.SourceRun, add)
	seenApps := map[string]bool{}
	for index := range state.Projects {
		project := &state.Projects[index]
		prefix := fmt.Sprintf("visual-state.projects[%d]", index)
		if strings.TrimSpace(project.App) == "" || strings.ContainsAny(project.App, `/\`) {
			add("%s.app is invalid", prefix)
			continue
		}
		if seenApps[project.App] {
			add("%s duplicates app %s", prefix, project.App)
		}
		seenApps[project.App] = true
		if _, err := time.Parse(time.RFC3339, project.UpdatedAt); err != nil {
			add("%s.updatedAt must be an RFC3339 timestamp", prefix)
		}
		if project.CapturedAt != "" {
			if _, err := time.Parse(time.RFC3339, project.CapturedAt); err != nil {
				add("%s.capturedAt must be an RFC3339 timestamp", prefix)
			}
		}
		validateRunProvenance(prefix+".run", project.Run, add)
		validateBaselineShape(prefix+".baseline", project.Baseline, add)
		if project.Entries == nil {
			add("%s.entries must be an array", prefix)
		}
		manifest := Manifest{
			SchemaVersion: SchemaVersion,
			GeneratedAt:   state.UpdatedAt,
			Entries:       project.Entries,
			Summary:       SummaryForEntries(project.Entries),
		}
		for _, problem := range manifestProblems(manifest) {
			add("%s: %s", prefix, problem)
		}
		for _, entry := range project.Entries {
			if entry.App != project.App {
				add("%s entry app %s does not match project", prefix, entry.App)
			}
		}
		validateExpectedScenarios(project.Expected, add)
		for _, scenario := range project.Expected {
			if scenario.App != project.App {
				add("%s expected scenario app %s does not match project", prefix, scenario.App)
			}
		}
		if err := validateStateAssets(root, project, add, prefix); err != nil {
			add("%s assets: %v", prefix, err)
		}
	}
	seenRetired := map[string]bool{}
	for index, retired := range state.RetiredProjects {
		prefix := fmt.Sprintf("visual-state.retiredProjects[%d]", index)
		if strings.TrimSpace(retired.App) == "" || strings.ContainsAny(retired.App, `/\`) {
			add("%s.app is invalid", prefix)
		}
		if seenRetired[retired.App] {
			add("%s duplicates app %s", prefix, retired.App)
		}
		seenRetired[retired.App] = true
		if _, err := time.Parse(time.RFC3339, retired.RetiredAt); err != nil {
			add("%s.retiredAt must be an RFC3339 timestamp", prefix)
		}
		validateRunProvenance(prefix+".run", retired.Run, add)
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func validateStateAssets(root string, project *retainedProject, add func(string, ...any), prefix string) error {
	assetByPath := map[string]stateAsset{}
	for index, asset := range project.Assets {
		if !safeRelativePath(asset.Path) {
			add("%s.assets[%d].path is unsafe: %s", prefix, index, asset.Path)
			continue
		}
		if asset.SHA256 == "" || len(asset.SHA256) != 64 {
			add("%s.assets[%d].sha256 is invalid", prefix, index)
		}
		if asset.Size < 0 {
			add("%s.assets[%d].size is invalid", prefix, index)
		}
		if _, exists := assetByPath[asset.Path]; exists {
			add("%s.assets duplicates %s", prefix, asset.Path)
		}
		assetByPath[asset.Path] = asset
	}
	referenced := map[string]bool{}
	for _, entry := range project.Entries {
		for _, field := range []string{entry.Images.Current, entry.Images.Previous, entry.Images.Diff} {
			if field == "" {
				continue
			}
			referenced[field] = true
			if _, exists := assetByPath[field]; !exists {
				add("%s.entries references unchecked asset %s", prefix, field)
			}
		}
	}
	for path := range assetByPath {
		if !referenced[path] {
			add("%s.assets contains unreferenced asset %s", prefix, path)
		}
		fullPath := filepath.Join(root, filepath.FromSlash(path))
		info, err := os.Lstat(fullPath)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			add("%s.asset is not a regular non-symlink file: %s", prefix, path)
			continue
		}
		sum, size, err := hashFile(fullPath)
		if err != nil {
			add("%s.asset cannot be read: %s", prefix, path)
			continue
		}
		asset := assetByPath[path]
		if sum != asset.SHA256 || size != asset.Size {
			add("%s.asset checksum mismatch: %s", prefix, path)
		}
		if strings.HasSuffix(strings.ToLower(path), ".png") {
			if err := validateScreenshotPNG(fullPath, path); err != nil {
				add("%s.asset is not a valid PNG: %s", prefix, path)
			}
		}
	}
	return nil
}

func loadLegacyVisualState(previousTarget string) (*visualState, bool, error) {
	manifestPath := filepath.Join(previousTarget, ManifestFileName)
	if _, err := os.Lstat(manifestPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		return nil, false, err
	}
	sourceRun := cloneRunProvenance(manifest.Current)
	if sourceRun == nil && manifest.Capture != nil {
		sourceRun = cloneRunProvenance(manifest.Capture.Run)
	}
	if sourceRun == nil {
		if meta, found, metaErr := loadDashboardMeta(previousTarget); metaErr == nil && found {
			sourceRun = runProvenanceFromDashboardMeta(meta)
		}
	}
	state := &visualState{
		SchemaVersion: VisualStateSchema,
		UpdatedAt:     manifest.GeneratedAt,
		SourceRun:     sourceRun,
		Projects:      []retainedProject{},
	}
	if len(manifest.Entries) == 0 {
		return state, true, nil
	}
	projectByApp := map[string]ProjectVisual{}
	for _, project := range manifest.Projects {
		projectByApp[project.App] = project
	}
	entriesByApp := map[string][]Entry{}
	for _, entry := range manifest.Entries {
		entriesByApp[entry.App] = append(entriesByApp[entry.App], entry)
	}
	expectedByApp := map[string][]ExpectedScenario{}
	for _, scenario := range manifest.Expected {
		expectedByApp[scenario.App] = append(expectedByApp[scenario.App], scenario)
	}
	for app, entries := range entriesByApp {
		project := retainedProject{
			App:        app,
			UpdatedAt:  manifest.GeneratedAt,
			CapturedAt: manifest.GeneratedAt,
			Entries:    cloneEntries(entries),
			Expected:   append([]ExpectedScenario(nil), expectedByApp[app]...),
		}
		if projectVisual, ok := projectByApp[app]; ok {
			if projectVisual.Evidence != nil {
				project.Run = cloneRunProvenance(projectVisual.Evidence.Run)
			}
			if project.Run == nil {
				project.Run = cloneRunProvenance(projectVisual.Capture.Run)
			}
			project.Baseline = cloneBaseline(projectVisual.Baseline)
			if project.Run != nil && project.Run.CapturedAt != "" {
				project.CapturedAt = project.Run.CapturedAt
			}
		}
		if project.Run == nil {
			project.Run = cloneRunProvenance(manifest.Current)
		}
		if project.Run == nil && manifest.Capture != nil {
			project.Run = cloneRunProvenance(manifest.Capture.Run)
		}
		if project.Run == nil {
			project.Run = cloneRunProvenance(state.SourceRun)
		}
		if project.Baseline == nil {
			project.Baseline = baselineForApp(manifest, app)
		}
		assets, err := assetsForEntries(previousTarget, entries)
		if err != nil {
			return nil, false, fmt.Errorf("legacy snapshot asset validation for %s: %w", app, err)
		}
		project.Assets = assets
		state.Projects = append(state.Projects, project)
	}
	sort.Slice(state.Projects, func(i, j int) bool { return state.Projects[i].App < state.Projects[j].App })
	return state, true, nil
}

func assetsForEntries(root string, entries []Entry) ([]stateAsset, error) {
	paths := map[string]bool{}
	for _, entry := range entries {
		for _, path := range []string{entry.Images.Current, entry.Images.Previous, entry.Images.Diff} {
			if path != "" {
				paths[path] = true
			}
		}
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	assets := make([]stateAsset, 0, len(ordered))
	for _, path := range ordered {
		if !safeRelativePath(path) {
			return nil, fmt.Errorf("unsafe asset path %q", path)
		}
		fullPath := filepath.Join(root, filepath.FromSlash(path))
		info, err := os.Lstat(fullPath)
		if err != nil {
			return nil, fmt.Errorf("inspect asset %s: %w", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("asset %s is not a regular non-symlink file", path)
		}
		sum, size, err := hashFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("hash asset %s: %w", path, err)
		}
		if strings.HasSuffix(strings.ToLower(path), ".png") {
			if err := validateScreenshotPNG(fullPath, path); err != nil {
				return nil, err
			}
		}
		assets = append(assets, stateAsset{Path: path, SHA256: sum, Size: size})
	}
	return assets, nil
}

func extractCurrentCandidates(
	stagingDir string,
	manifest Manifest,
	hasManifest bool,
	dashboardDoc map[string]any,
) (map[string]*projectCandidate, string, string, map[string]bool, bool, error) {
	globalStatus := CaptureStatusUnknown
	globalScope := "unknown"
	var globalComplete *bool
	if hasManifest && manifest.Capture != nil {
		if manifest.Capture.Status != "" {
			globalStatus = manifest.Capture.Status
		}
		if manifest.Capture.Scope != "" {
			globalScope = manifest.Capture.Scope
		}
		globalComplete = manifest.Capture.Complete
	} else if visual := dashboardVisualMap(dashboardDoc); visual != nil {
		if capture, ok := visual["capture"].(map[string]any); ok {
			if status, ok := capture["status"].(string); ok && status != "" {
				globalStatus = status
			}
			if scope, ok := capture["scope"].(string); ok && scope != "" {
				globalScope = scope
			}
			if complete, ok := capture["complete"].(bool); ok {
				globalComplete = &complete
			}
		}
	}
	affected, affectedKnown := affectedProjectsFromDashboard(dashboardDoc)
	candidates := map[string]*projectCandidate{}
	if !hasManifest {
		return candidates, globalStatus, globalScope, affected, affectedKnown, nil
	}
	projectByApp := map[string]ProjectVisual{}
	for _, project := range manifest.Projects {
		projectByApp[project.App] = project
	}
	entriesByApp := map[string][]Entry{}
	for _, entry := range manifest.Entries {
		entriesByApp[entry.App] = append(entriesByApp[entry.App], entry)
	}
	expectedByApp := map[string][]ExpectedScenario{}
	for _, scenario := range manifest.Expected {
		expectedByApp[scenario.App] = append(expectedByApp[scenario.App], scenario)
	}
	apps := map[string]bool{}
	for app := range projectByApp {
		apps[app] = true
	}
	for app := range entriesByApp {
		apps[app] = true
	}
	for app := range apps {
		project := &projectCandidate{
			app:      app,
			entries:  cloneEntries(entriesByApp[app]),
			expected: append([]ExpectedScenario(nil), expectedByApp[app]...),
		}
		if projectVisual, ok := projectByApp[app]; ok {
			project.capture = projectVisual.Capture
			project.baseline = cloneBaseline(projectVisual.Baseline)
			if projectVisual.Evidence != nil {
				project.run = cloneRunProvenance(projectVisual.Evidence.Run)
			}
		}
		if project.capture.Status == "" {
			status := globalStatus
			if manifest.Capture == nil && len(project.entries) > 0 {
				status = CaptureStatusSucceeded
			}
			project.capture = ProjectCaptureInfo{
				Status:   status,
				Scope:    globalScope,
				Complete: globalComplete,
				Run:      cloneRunProvenance(manifest.Current),
			}
		}
		if project.capture.Run == nil {
			project.capture.Run = cloneRunProvenance(manifest.Current)
		}
		if project.run == nil {
			project.run = cloneRunProvenance(manifest.Current)
		}
		if project.run == nil {
			project.run = cloneRunProvenance(project.capture.Run)
		}
		if project.baseline == nil {
			project.baseline = baselineForApp(manifest, app)
		}
		if project.run == nil && len(project.entries) > 0 {
			// Legacy capture provenance is still projected from manifest current/capture.
			project.run = cloneRunProvenance(manifest.Current)
		}
		candidateValid := globalStatus != CaptureStatusFailed &&
			project.capture.Status == CaptureStatusSucceeded &&
			(project.capture.Complete == nil || *project.capture.Complete) &&
			len(project.entries) > 0
		if candidateValid {
			assets, err := assetsForEntries(stagingDir, project.entries)
			if err != nil {
				project.valid = false
				project.invalidReason = retentionReasonInvalidEvidence
				candidates[app] = project
				continue
			}
			project.assets = assets
			project.valid = true
			project.invalidReason = ""
		} else {
			project.valid = false
			switch {
			case project.capture.Status == CaptureStatusFailed:
				project.invalidReason = retentionReasonCaptureFailed
			case project.capture.Status == CaptureStatusPartial:
				project.invalidReason = retentionReasonCapturePartial
			case project.capture.Status == CaptureStatusNotRun:
				project.invalidReason = retentionReasonCaptureSkipped
			case project.capture.Status == CaptureStatusNotAffected:
				project.invalidReason = retentionReasonNotAffected
			case project.capture.Status == CaptureStatusUnknown:
				project.invalidReason = retentionReasonCaptureUnknown
			case globalStatus == CaptureStatusFailed:
				project.invalidReason = retentionReasonCaptureFailed
			case len(project.entries) == 0 && project.capture.Status == CaptureStatusSucceeded:
				project.invalidReason = retentionReasonEmptyCapture
			case project.capture.Status == CaptureStatusSucceeded && project.capture.Complete != nil && !*project.capture.Complete:
				project.invalidReason = retentionReasonCapturePartial
			default:
				project.invalidReason = retentionReasonCaptureUnknown
			}
		}
		candidates[app] = project
	}
	return candidates, globalStatus, globalScope, affected, affectedKnown, nil
}

func captureForMissingProject(
	app, globalStatus, globalScope string,
	affected map[string]bool,
	affectedKnown bool,
) ProjectCaptureInfo {
	reason := ""
	status := globalStatus
	var complete *bool = boolPtr(false)
	switch {
	case affectedKnown && !affected[app]:
		status = CaptureStatusNotAffected
		reason = retentionReasonNotAffected
	case affectedKnown && affected[app] && status == CaptureStatusSucceeded:
		// Explicitly affected project missing from an otherwise successful capture
		// is an incomplete capture, not an unaffected project.
		status = CaptureStatusPartial
		reason = retentionReasonAffectedMissing
	case status == CaptureStatusSucceeded:
		// Without an explicit affected-project set, absence cannot prove the
		// project was unaffected; retain evidence and report unknown capture.
		status = CaptureStatusUnknown
		complete = nil
		reason = retentionReasonProjectNotCapture
	case status == CaptureStatusNotRun:
		reason = retentionReasonCaptureSkipped
	case status == CaptureStatusFailed:
		reason = retentionReasonCaptureFailed
	case status == CaptureStatusPartial:
		reason = retentionReasonCapturePartial
	case status == CaptureStatusNotAffected:
		status = CaptureStatusNotAffected
		reason = retentionReasonNotAffected
	default:
		status = CaptureStatusUnknown
		complete = nil
		reason = retentionReasonCaptureUnknown
	}
	return ProjectCaptureInfo{
		Status: status, Scope: globalScope, Complete: complete, Reason: reason,
	}
}

// normalizeInvalidProjectCapture preserves skipped, failed, partial, unknown
// and not-affected classifications distinctly while recording successful
// captures with invalid or incomplete evidence as partial or failed.
func normalizeInvalidProjectCapture(capture ProjectCaptureInfo, invalidReason string) ProjectCaptureInfo {
	result := capture
	switch result.Status {
	case CaptureStatusFailed:
		if result.Reason == "" {
			result.Reason = nonEmptyValue(invalidReason, retentionReasonCaptureFailed)
		}
		result.Complete = boolPtr(false)
	case CaptureStatusPartial:
		if result.Reason == "" {
			result.Reason = nonEmptyValue(invalidReason, retentionReasonCapturePartial)
		}
		result.Complete = boolPtr(false)
	case CaptureStatusNotRun:
		if result.Reason == "" {
			result.Reason = nonEmptyValue(invalidReason, retentionReasonCaptureSkipped)
		}
		result.Complete = boolPtr(false)
	case CaptureStatusNotAffected:
		if result.Reason == "" {
			result.Reason = nonEmptyValue(invalidReason, retentionReasonNotAffected)
		}
		result.Complete = boolPtr(false)
	case CaptureStatusUnknown:
		if result.Reason == "" {
			result.Reason = nonEmptyValue(invalidReason, retentionReasonCaptureUnknown)
		}
	case CaptureStatusSucceeded:
		if result.Complete != nil && !*result.Complete {
			result.Status = CaptureStatusPartial
			result.Reason = nonEmptyValue(invalidReason, retentionReasonCapturePartial)
			result.Complete = boolPtr(false)
		} else {
			// A capture that claimed success but produced invalid/empty evidence is
			// an operational failure with an explicit diagnostic.
			result.Status = CaptureStatusFailed
			result.Reason = nonEmptyValue(invalidReason, retentionReasonInvalidEvidence)
			result.Complete = boolPtr(false)
		}
	default:
		result.Status = CaptureStatusUnknown
		if result.Reason == "" {
			result.Reason = nonEmptyValue(invalidReason, retentionReasonCaptureUnknown)
		}
	}
	return result
}

func retainedCapture(capture ProjectCaptureInfo) ProjectCaptureInfo {
	if capture.Reason == "" {
		capture.Reason = retentionReasonForCapture(capture)
	}
	return capture
}

func retentionReasonForCapture(capture ProjectCaptureInfo) string {
	if capture.Reason != "" {
		return capture.Reason
	}
	switch capture.Status {
	case CaptureStatusNotAffected:
		return retentionReasonNotAffected
	case CaptureStatusNotRun:
		return retentionReasonCaptureSkipped
	case CaptureStatusFailed:
		return retentionReasonCaptureFailed
	case CaptureStatusPartial:
		return retentionReasonCapturePartial
	default:
		return retentionReasonCaptureUnknown
	}
}

func buildMergedManifestAndState(
	current Manifest,
	hasManifest bool,
	active []*mergedProject,
	previousState *visualState,
	previousRetired map[string]retiredVisualProject,
	newRetired map[string]RetiredProject,
	expired, pruned map[string]bool,
	incomingRun *RunProvenance,
	incomingOrder publicationOrder,
	globalStatus, globalScope string,
	maxProjects, maxAgeDays int,
	now time.Time,
	nowRFC string,
	dashboard *dashboardMeta,
) (Manifest, *visualState, error) {
	manifest := Manifest{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   nowRFC,
	}
	if hasManifest {
		manifest = current
	}
	if manifest.GeneratedAt == "" {
		manifest.GeneratedAt = nowRFC
	}
	manifest.SchemaVersion = SchemaVersion
	manifest.Entries = []Entry{}
	manifest.Projects = make([]ProjectVisual, 0, len(active))
	manifest.Expected = nil
	projectBaselines := make([]*Baseline, 0, len(active))
	retainedProjects := []string{}
	for _, project := range active {
		if project.state == nil {
			manifest.Projects = append(manifest.Projects, ProjectVisual{
				App: project.app, Capture: project.capture, Evidence: project.evidence,
				Baseline: cloneBaseline(project.baseline),
			})
			projectBaselines = append(projectBaselines, cloneBaseline(project.baseline))
			continue
		}
		manifest.Entries = append(manifest.Entries, cloneEntries(project.state.Entries)...)
		projectVisual := ProjectVisual{
			App: project.app, Capture: project.capture, Evidence: project.evidence,
			Baseline: cloneBaseline(project.baseline),
		}
		manifest.Projects = append(manifest.Projects, projectVisual)
		projectBaselines = append(projectBaselines, cloneBaseline(project.baseline))
		if project.evidence != nil && project.evidence.Retained {
			retainedProjects = append(retainedProjects, project.app)
		}
	}
	sort.Slice(manifest.Entries, func(i, j int) bool {
		return entryLess(manifest.Entries[i], manifest.Entries[j])
	})
	sort.Slice(manifest.Projects, func(i, j int) bool { return manifest.Projects[i].App < manifest.Projects[j].App })
	sort.Strings(retainedProjects)
	manifest.Summary = SummaryForEntries(manifest.Entries)

	if manifest.Current == nil {
		manifest.Current = cloneRunProvenance(incomingRun)
	}
	if manifest.Current == nil {
		manifest.Current = runProvenanceFromDashboardMeta(dashboard)
	}
	if manifest.Capture == nil {
		manifest.Capture = &CaptureInfo{Status: globalStatus, Scope: globalScope, Complete: boolPtr(false)}
	}
	manifest.Baseline = mergeTopLevelBaseline(manifest, active, projectBaselines)

	expectedSeen := map[string]bool{}
	mergedExpected := make([]ExpectedScenario, 0)
	retiredApps := map[string]bool{}
	for app := range previousRetired {
		retiredApps[app] = true
	}
	for _, scenario := range current.Expected {
		if retiredApps[scenario.App] {
			continue
		}
		key := expectedScenarioKey(scenario)
		if expectedSeen[key] {
			continue
		}
		expectedSeen[key] = true
		mergedExpected = append(mergedExpected, scenario)
	}
	for _, project := range active {
		if project.state == nil {
			continue
		}
		for _, scenario := range project.state.Expected {
			key := expectedScenarioKey(scenario)
			if expectedSeen[key] {
				continue
			}
			expectedSeen[key] = true
			mergedExpected = append(mergedExpected, scenario)
		}
	}
	manifest.Expected = mergedExpected

	retiredList := make([]RetiredProject, 0, len(newRetired))
	for _, retired := range newRetired {
		retiredList = append(retiredList, retired)
	}
	sort.Slice(retiredList, func(i, j int) bool { return retiredList[i].App < retiredList[j].App })
	expiredList := mapKeys(expired)
	prunedList := mapKeys(pruned)
	retentionStatus := RetentionStatusNone
	retentionReason := RetentionReasonFirstRun
	if len(retainedProjects) > 0 || len(retiredList) > 0 || len(expiredList) > 0 || len(prunedList) > 0 {
		retentionStatus = RetentionStatusApplied
		retentionReason = retentionReasonExistingState
	}
	var snapshotRun *RunProvenance
	if previousState != nil {
		snapshotRun = cloneRunProvenance(previousState.SourceRun)
	}
	if snapshotRun == nil && hasManifest {
		snapshotRun = cloneRunProvenance(current.Current)
	}
	manifest.Retention = &RetentionInfo{
		Status:           retentionStatus,
		Reason:           retentionReason,
		RetainedProjects: retainedProjects,
		RetiredProjects:  retiredList,
		ExpiredProjects:  expiredList,
		PrunedProjects:   prunedList,
		MaxProjects:      maxProjects,
		MaxAgeDays:       maxAgeDays,
		SnapshotRun:      snapshotRun,
	}

	state := &visualState{
		SchemaVersion:   VisualStateSchema,
		UpdatedAt:       nowRFC,
		SourceRun:       cloneRunProvenance(incomingRun),
		Projects:        make([]retainedProject, 0, len(active)),
		RetiredProjects: make([]retiredVisualProject, 0, len(previousRetired)),
	}
	if state.SourceRun == nil {
		state.SourceRun = cloneRunProvenance(manifest.Current)
	}
	for _, project := range active {
		if project.state != nil {
			state.Projects = append(state.Projects, *cloneRetainedProject(project.state))
		}
	}
	sort.Slice(state.Projects, func(i, j int) bool { return state.Projects[i].App < state.Projects[j].App })
	for _, retired := range previousRetired {
		state.RetiredProjects = append(state.RetiredProjects, retired)
	}
	sort.Slice(state.RetiredProjects, func(i, j int) bool { return state.RetiredProjects[i].App < state.RetiredProjects[j].App })
	return manifest, state, nil
}

func mergeTopLevelBaseline(manifest Manifest, active []*mergedProject, baselines []*Baseline) *Baseline {
	if len(active) == 0 {
		if manifest.Baseline != nil {
			return stripBaselineProjects(manifest.Baseline)
		}
		return manifest.Baseline
	}
	allSame := true
	var first *Baseline
	for _, baseline := range baselines {
		if baseline == nil {
			allSame = false
			break
		}
		if first == nil {
			first = baseline
			continue
		}
		if baselineIdentity(first) != baselineIdentity(baseline) {
			allSame = false
			break
		}
	}
	if allSame && first != nil {
		return stripBaselineProjects(first)
	}
	projects := make([]ProjectBaseline, 0, len(active))
	for _, project := range active {
		baseline := project.baseline
		status := BaselineStatusUnavailable
		label := "unavailable (baseline provenance unavailable)"
		reason := BaselineReasonNoBaseline
		item := ProjectBaseline{App: project.app, Status: status, Label: label, Reason: reason}
		if baseline != nil {
			label = baseline.Label
			reason = baseline.Reason
			switch {
			case strings.HasPrefix(strings.TrimSpace(label), "none "):
				status = BaselineStatusAwaiting
			case label == "" || strings.HasPrefix(strings.TrimSpace(label), "unavailable "):
				status = BaselineStatusUnavailable
			default:
				status = BaselineStatusAvailable
			}
			item = ProjectBaseline{
				App: project.app, Status: status, Label: label, Reason: reason,
				Workflow: baseline.Workflow, ArtifactName: baseline.ArtifactName,
				ArtifactID: baseline.ArtifactID, Run: cloneRunProvenance(baseline.Run),
			}
			if status == BaselineStatusAvailable {
				item.Reason = ""
			}
		}
		projects = append(projects, item)
	}
	return &Baseline{Label: baselineScopedMixedLabel, Reason: "mixed-baselines", Projects: projects}
}

func baselineIdentity(baseline *Baseline) string {
	if baseline == nil {
		return ""
	}
	run := baseline.Run
	runID := any(nil)
	attempt := 0
	commit := ""
	if run != nil {
		runID = run.RunID
		attempt = run.Attempt
		commit = run.Commit
	}
	reason := baseline.Reason
	if strings.HasPrefix(strings.TrimSpace(baseline.Label), "unavailable ") &&
		strings.Contains(strings.ToLower(baseline.Label), "unavailable") {
		// Unavailable baselines are equivalent only when their reason/label match.
	} else if reason == BaselineReasonAvailable {
		reason = ""
	}
	return fmt.Sprintf("%s|%s|%s|%d|%v|%d|%s", baseline.Label, reason, baseline.Workflow, baseline.ArtifactID, runID, attempt, commit)
}

func baselineForApp(manifest Manifest, app string) *Baseline {
	if manifest.Baseline == nil {
		return nil
	}
	for _, project := range manifest.Baseline.Projects {
		if project.App != app {
			continue
		}
		baseline := &Baseline{
			Label: project.Label, Reason: project.Reason,
			Workflow: project.Workflow, ArtifactName: project.ArtifactName,
			ArtifactID: project.ArtifactID, Run: cloneRunProvenance(project.Run),
		}
		if project.Status == BaselineStatusAvailable {
			baseline.Reason = ""
		}
		return baseline
	}
	return stripBaselineProjects(manifest.Baseline)
}

func stripBaselineProjects(baseline *Baseline) *Baseline {
	if baseline == nil {
		return nil
	}
	cloned := *baseline
	cloned.Projects = nil
	cloned.Run = cloneRunProvenance(baseline.Run)
	return &cloned
}

func cloneRetainedProject(project *retainedProject) *retainedProject {
	if project == nil {
		return nil
	}
	cloned := *project
	cloned.Run = cloneRunProvenance(project.Run)
	cloned.Baseline = cloneBaseline(project.Baseline)
	cloned.Entries = cloneEntries(project.Entries)
	cloned.Expected = append([]ExpectedScenario(nil), project.Expected...)
	cloned.Assets = append([]stateAsset(nil), project.Assets...)
	return &cloned
}

func cloneBaseline(baseline *Baseline) *Baseline {
	if baseline == nil {
		return nil
	}
	cloned := *baseline
	cloned.Run = cloneRunProvenance(baseline.Run)
	if baseline.Projects != nil {
		cloned.Projects = make([]ProjectBaseline, 0, len(baseline.Projects))
		for _, project := range baseline.Projects {
			item := project
			item.Run = cloneRunProvenance(project.Run)
			cloned.Projects = append(cloned.Projects, item)
		}
	}
	return &cloned
}

func cloneRunProvenance(run *RunProvenance) *RunProvenance {
	if run == nil {
		return nil
	}
	cloned := *run
	return &cloned
}

func cloneEntries(entries []Entry) []Entry {
	if entries == nil {
		return nil
	}
	return append([]Entry(nil), entries...)
}

func capturedAtForCandidate(candidate *projectCandidate, fallback string) string {
	if candidate.run != nil && candidate.run.CapturedAt != "" {
		return candidate.run.CapturedAt
	}
	if candidate.capture.Run != nil && candidate.capture.Run.CapturedAt != "" {
		return candidate.capture.Run.CapturedAt
	}
	return fallback
}

func evidenceTimestamp(project *retainedProject) (time.Time, bool) {
	if project == nil {
		return time.Time{}, false
	}
	candidates := []string{project.CapturedAt, project.UpdatedAt}
	if project.Run != nil {
		candidates = append([]string{project.Run.CapturedAt}, candidates...)
	}
	for _, value := range candidates {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339, value); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func copyRetainedAsset(previousTarget, stagingDir string, asset stateAsset, protectedAssets map[string]string) error {
	if !safeRelativePath(asset.Path) {
		return fmt.Errorf("unsafe retained asset path: %s", asset.Path)
	}
	if hash, exists := protectedAssets[asset.Path]; exists && hash != asset.SHA256 {
		return fmt.Errorf("retained asset path collision: %s", asset.Path)
	}
	source := filepath.Join(previousTarget, filepath.FromSlash(asset.Path))
	target := filepath.Join(stagingDir, filepath.FromSlash(asset.Path))
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("retained asset target is not a regular file: %s", asset.Path)
		}
		sum, size, err := hashFile(target)
		if err != nil {
			return err
		}
		if sum == asset.SHA256 && size == asset.Size {
			return nil
		}
		if _, protected := protectedAssets[asset.Path]; protected {
			return fmt.Errorf("retained asset path collision: %s", asset.Path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	sum, size, err := hashFile(source)
	if err != nil {
		return fmt.Errorf("read retained asset %s: %w", asset.Path, err)
	}
	if sum != asset.SHA256 || size != asset.Size {
		return fmt.Errorf("retained asset checksum changed: %s", asset.Path)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return copyFile(source, target)
}

func cleanupUnreferencedImages(stagingDir string, manifest Manifest) error {
	referenced := map[string]bool{}
	for _, entry := range manifest.Entries {
		for _, asset := range []string{entry.Images.Current, entry.Images.Previous, entry.Images.Diff} {
			if asset != "" {
				referenced[asset] = true
			}
		}
	}
	imagesRoot := filepath.Join(stagingDir, "images")
	if _, err := os.Stat(imagesRoot); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(imagesRoot, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(stagingDir, fullPath)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if referenced[relSlash] {
			return nil
		}
		return os.Remove(fullPath)
	})
}

func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

func writeVisualState(path string, state *visualState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func expectedScenarioKey(scenario ExpectedScenario) string {
	return scenario.Platform + "/" + scenario.App + "/" + scenario.Device + "/" + scenario.State + "/" + scenario.Theme
}

func entryLess(a, b Entry) bool {
	if a.Platform != b.Platform {
		return a.Platform < b.Platform
	}
	if a.App != b.App {
		return a.App < b.App
	}
	if a.Device != b.Device {
		return a.Device < b.Device
	}
	return a.State < b.State
}

func mapKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func orderFromProvenance(run *RunProvenance) (publicationOrder, bool) {
	if run == nil {
		return publicationOrder{}, false
	}
	runID, ok := runIDInt64(run.RunID)
	if !ok || runID <= 0 {
		return publicationOrder{}, false
	}
	return publicationOrder{runID: runID, attempt: run.Attempt}, true
}

func orderFromDashboardMeta(meta *dashboardMeta) (publicationOrder, bool) {
	if meta == nil || meta.RunID <= 0 {
		return publicationOrder{}, false
	}
	return publicationOrder{runID: meta.RunID, attempt: meta.RunAttempt}, true
}

func orderBefore(incoming, existing *RunProvenance) bool {
	incomingOrder, incomingOK := orderFromProvenance(incoming)
	existingOrder, existingOK := orderFromProvenance(existing)
	if !incomingOK || !existingOK {
		return false
	}
	return comparePublicationOrder(incomingOrder, existingOrder) < 0
}

func orderAfter(incoming, retired *RunProvenance) bool {
	incomingOrder, incomingOK := orderFromProvenance(incoming)
	retiredOrder, retiredOK := orderFromProvenance(retired)
	if !incomingOK {
		return false
	}
	if !retiredOK {
		return true
	}
	return comparePublicationOrder(incomingOrder, retiredOrder) > 0
}

func comparePublicationOrder(left, right publicationOrder) int {
	if left.runID != right.runID {
		if left.runID < right.runID {
			return -1
		}
		return 1
	}
	leftAttempt := left.attempt
	if leftAttempt <= 0 {
		leftAttempt = 1
	}
	rightAttempt := right.attempt
	if rightAttempt <= 0 {
		rightAttempt = 1
	}
	if leftAttempt == rightAttempt {
		return 0
	}
	if leftAttempt < rightAttempt {
		return -1
	}
	return 1
}

func runProvenanceFromDashboardMeta(meta *dashboardMeta) *RunProvenance {
	if meta == nil || meta.RunID <= 0 {
		return nil
	}
	return &RunProvenance{
		RunID:   meta.RunID,
		Attempt: meta.RunAttempt,
		RunURL:  meta.RunURL,
		Commit:  meta.CandidateSha,
		Branch:  meta.CandidateRef,
		Status:  normalizeSnapshotStatus(meta.Conclusion, meta.Status),
	}
}

func normalizeSnapshotStatus(conclusion, status string) string {
	value := strings.ToLower(strings.TrimSpace(conclusion))
	if value == "" {
		value = strings.ToLower(strings.TrimSpace(status))
	}
	switch value {
	case "success", "succeeded":
		return CaptureStatusSucceeded
	case "failure", "failed", "timed_out", "startup_failure", "error":
		return CaptureStatusFailed
	case "skipped", "neutral", "cancelled", "cancelled_failure":
		return CaptureStatusNotRun
	case "partial":
		return CaptureStatusPartial
	case "not-affected":
		return CaptureStatusNotAffected
	default:
		return CaptureStatusUnknown
	}
}

func readDashboardDocument(path string) (map[string]any, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, false
	}
	return document, true
}

func dashboardVisualMap(document map[string]any) map[string]any {
	if document == nil {
		return nil
	}
	visual, _ := document["visual"].(map[string]any)
	return visual
}

func affectedProjectsFromDashboard(document map[string]any) (map[string]bool, bool) {
	if document == nil {
		return nil, false
	}
	scope, ok := document["scope"].(map[string]any)
	if !ok {
		return nil, false
	}
	mode, _ := scope["mode"].(string)
	if mode != "affected" {
		return nil, false
	}
	affected := map[string]bool{}
	known := false
	for _, sideName := range []string{"cumulative", "incremental"} {
		side, _ := scope[sideName].(map[string]any)
		if side == nil {
			continue
		}
		if sideKnown, _ := side["affectedProjectsKnown"].(bool); sideKnown {
			known = true
		}
		projects, _ := side["affectedProjects"].([]any)
		for _, value := range projects {
			if project, ok := value.(string); ok && strings.TrimSpace(project) != "" {
				affected[project] = true
				known = true
			}
		}
	}
	if !known {
		return nil, false
	}
	return affected, true
}

func updateDashboardVisualRetention(path string, manifest Manifest) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	document, ok := readDashboardDocument(path)
	if !ok {
		return errors.New("dashboard.json cannot be parsed while recording visual retention")
	}
	visual, ok := document["visual"].(map[string]any)
	if !ok {
		return errors.New("dashboard.json visual section is missing")
	}
	projects := make([]any, 0, len(manifest.Projects))
	for _, project := range manifest.Projects {
		item := map[string]any{
			"app": project.App,
			"capture": map[string]any{
				"app":        project.App,
				"status":     project.Capture.Status,
				"scope":      project.Capture.Scope,
				"complete":   project.Capture.Complete,
				"reason":     nullableString(project.Capture.Reason),
				"provenance": dashboardProvenance(project.Capture.Run),
			},
		}
		if project.Evidence != nil {
			item["evidence"] = map[string]any{
				"retained":   project.Evidence.Retained,
				"reason":     nullableString(project.Evidence.Reason),
				"refreshed":  nullableString(project.Evidence.Refreshed),
				"provenance": dashboardProvenance(project.Evidence.Run),
			}
		} else {
			item["evidence"] = nil
		}
		if project.Baseline != nil {
			status, reason := dashboardBaselineStatus(project.Baseline)
			item["baseline"] = map[string]any{
				"status":     status,
				"label":      project.Baseline.Label,
				"reason":     nullableString(reason),
				"provenance": dashboardProvenance(project.Baseline.Run),
			}
		} else {
			item["baseline"] = nil
		}
		projects = append(projects, item)
	}
	visual["projects"] = projects
	visual["retention"] = dashboardRetention(manifest.Retention)
	document["visual"] = visual
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func nullableString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func dashboardBaselineStatus(baseline *Baseline) (string, string) {
	if baseline == nil {
		return "unavailable", "baseline provenance unavailable"
	}
	label := strings.TrimSpace(baseline.Label)
	switch {
	case strings.HasPrefix(label, "none "):
		return "awaiting", nonEmptyValue(baseline.Reason, "no prior compatible baseline")
	case label == "" || strings.HasPrefix(label, "unavailable "):
		return "unavailable", nonEmptyValue(baseline.Reason, "baseline unavailable")
	default:
		return "valid", ""
	}
}

func dashboardRetention(retention *RetentionInfo) any {
	if retention == nil {
		return nil
	}
	retired := make([]any, 0, len(retention.RetiredProjects))
	for _, project := range retention.RetiredProjects {
		retired = append(retired, map[string]any{
			"app": project.App, "retiredAt": project.RetiredAt, "reason": nullableString(project.Reason),
		})
	}
	value := map[string]any{
		"status":             retention.Status,
		"reason":             nullableString(retention.Reason),
		"retainedProjects":   append([]string{}, retention.RetainedProjects...),
		"retiredProjects":    retired,
		"expiredProjects":    append([]string{}, retention.ExpiredProjects...),
		"prunedProjects":     append([]string{}, retention.PrunedProjects...),
		"maxProjects":        nil,
		"maxAgeDays":         nil,
		"snapshotProvenance": dashboardProvenance(retention.SnapshotRun),
	}
	if retention.MaxProjects > 0 {
		value["maxProjects"] = retention.MaxProjects
	}
	if retention.MaxAgeDays > 0 {
		value["maxAgeDays"] = retention.MaxAgeDays
	}
	return value
}

func dashboardProvenance(run *RunProvenance) any {
	if run == nil {
		return nil
	}
	var runID any
	if parsed, ok := runIDInt64(run.RunID); ok {
		runID = parsed
	}
	var attempt any
	if run.Attempt > 0 {
		attempt = run.Attempt
	}
	var pullRequest any
	if run.PullRequest > 0 {
		pullRequest = run.PullRequest
	}
	return map[string]any{
		"runId":       runID,
		"attempt":     attempt,
		"runUrl":      run.RunURL,
		"commit":      run.Commit,
		"branch":      run.Branch,
		"pullRequest": pullRequest,
		"capturedAt":  nullableString(run.CapturedAt),
		"status":      nullableString(run.Status),
		"scope":       nullableString(run.Scope),
	}
}

func existingTargetOrder(targetDir string) (publicationOrder, bool) {
	if strings.TrimSpace(targetDir) == "" {
		return publicationOrder{}, false
	}
	metaPath := filepath.Join(targetDir, MetaFileName)
	if data, err := os.ReadFile(metaPath); err == nil {
		var meta ReportMeta
		if json.Unmarshal(data, &meta) == nil && meta.RunID > 0 {
			return publicationOrder{runID: meta.RunID, attempt: meta.RunAttempt}, true
		}
	}
	document, ok := readDashboardDocument(filepath.Join(targetDir, DashboardFileName))
	if !ok {
		return publicationOrder{}, false
	}
	run, _ := document["run"].(map[string]any)
	if run == nil {
		return publicationOrder{}, false
	}
	runID, ok := numericInt64(run["id"])
	if !ok || runID <= 0 {
		return publicationOrder{}, false
	}
	attempt := 0
	if value, ok := numericInt64(run["attempt"]); ok && value > 0 {
		attempt = int(value)
	}
	return publicationOrder{runID: runID, attempt: attempt}, true
}

func numericInt64(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		if typed >= 0 && typed == float64(int64(typed)) {
			return int64(typed), true
		}
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case json.Number:
		parsed, err := typed.Int64()
		return parsed, err == nil
	}
	return 0, false
}

func boolPtr(value bool) *bool {
	return &value
}

func nonEmptyValue(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
