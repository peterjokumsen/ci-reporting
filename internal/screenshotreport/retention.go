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

	baselineUnavailablePrefix = "unavailable "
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
	maxProjects, err := retentionBound(opts.MaxRetainedProjects, DefaultMaxProjects, 1, 1000, "max retained projects must be between 1 and 1000")
	if err != nil {
		return 0, 0, nil, err
	}
	maxAgeDays, err := retentionBound(opts.MaxRetainedAgeDays, DefaultMaxAgeDays, 1, 3650, "max retained age days must be between 1 and 3650")
	if err != nil {
		return 0, 0, nil, err
	}
	if err := validateSnapshotUnavailableReason(opts.SnapshotUnavailableReason); err != nil {
		return 0, 0, nil, err
	}
	retire, err := normalizeRetiredProjects(opts.RetireProjects)
	if err != nil {
		return 0, 0, nil, err
	}
	return maxProjects, maxAgeDays, retire, nil
}

func validateSnapshotUnavailableReason(value string) error {
	reason := strings.TrimSpace(value)
	if reason == "" {
		return nil
	}
	if len(reason) > 128 {
		return errors.New("snapshot unavailable reason must be at most 128 characters")
	}
	for _, char := range reason {
		if !validSnapshotReasonChar(char) {
			return fmt.Errorf("snapshot unavailable reason contains unsupported character %q", char)
		}
	}
	return nil
}

func validSnapshotReasonChar(char rune) bool {
	return (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
		(char >= '0' && char <= '9') || char == '.' || char == '_' || char == '-' || char == ':'
}

func retentionBound(value, fallback, minimum, maximum int, message string) (int, error) {
	if value == 0 {
		value = fallback
	}
	if value < minimum || value > maximum {
		return 0, errors.New(message)
	}
	return value, nil
}

func normalizeRetiredProjects(values []string) ([]string, error) {
	seen := map[string]bool{}
	retire := make([]string, 0, len(values))
	for _, app := range values {
		app = strings.TrimSpace(app)
		if app == "" || strings.ContainsAny(app, `/\`) || app == "." || app == ".." {
			return nil, fmt.Errorf("retire project identity is invalid: %q", app)
		}
		if !seen[app] {
			seen[app] = true
			retire = append(retire, app)
		}
	}
	sort.Strings(retire)
	return retire, nil
}

type visualRetentionRun struct {
	opts             AssembleOptions
	stagingDir       string
	previousTarget   string
	current          Manifest
	hasManifest      bool
	dashboard        *dashboardMeta
	now              time.Time
	nowRFC           string
	maxProjects      int
	maxAgeDays       int
	incomingRun      *RunProvenance
	dashboardDoc     map[string]any
	previousState    *visualState
	previousFound    bool
	stateInvalid     bool
	previousProjects map[string]*retainedProject
	previousRetired  map[string]retiredVisualProject
	newRetired       map[string]RetiredProject
	candidates       map[string]*projectCandidate
	globalStatus     string
	globalScope      string
	affected         map[string]bool
	affectedKnown    bool
	merged           map[string]*mergedProject
}

func applyVisualRetention(
	opts AssembleOptions,
	stagingDir, previousTarget string,
	currentManifest Manifest,
	hasManifest bool,
	dashboard *dashboardMeta,
) (Manifest, bool, error) {
	run, err := newVisualRetentionRun(opts, stagingDir, previousTarget, currentManifest, hasManifest, dashboard)
	if err != nil {
		return Manifest{}, false, err
	}
	run.seedPreviousProjects()
	run.mergeCandidates()
	run.applyRetiredFilter()
	expired := run.expireProjects()
	pruned := run.pruneProjects()
	active, err := run.copyAssets()
	if err != nil {
		return Manifest{}, false, err
	}
	manifest, state, err := buildMergedManifestAndState(mergedManifestInput{
		current: run.current, hasManifest: run.hasManifest, active: active,
		previousState: run.previousState, previousRetired: run.previousRetired,
		newRetired: run.newRetired, expired: expired, pruned: pruned,
		incomingRun: run.incomingRun, globalStatus: run.globalStatus,
		globalScope: run.globalScope, maxProjects: run.maxProjects,
		maxAgeDays: run.maxAgeDays, nowRFC: run.nowRFC, dashboard: run.dashboard,
	})
	if err != nil {
		return Manifest{}, false, err
	}
	if run.stateInvalid || (strings.TrimSpace(opts.SnapshotUnavailableReason) != "" && !run.previousFound) {
		if manifest.Retention == nil {
			manifest.Retention = &RetentionInfo{MaxProjects: run.maxProjects, MaxAgeDays: run.maxAgeDays}
		}
		manifest.Retention.Status = RetentionStatusUnavailable
		if run.stateInvalid {
			manifest.Retention.Reason = RetentionReasonInvalidState
		} else {
			manifest.Retention.Reason = strings.TrimSpace(opts.SnapshotUnavailableReason)
		}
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

func newVisualRetentionRun(
	opts AssembleOptions,
	stagingDir, previousTarget string,
	currentManifest Manifest,
	hasManifest bool,
	dashboard *dashboardMeta,
) (*visualRetentionRun, error) {
	maxProjects, maxAgeDays, retire, err := retentionOptions(opts)
	if err != nil {
		return nil, err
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
	previousState, previousFound, stateInvalid := retainedStateOrFresh(previousTarget, nowRFC)
	candidates, globalStatus, globalScope, affected, affectedKnown, err := extractCurrentCandidates(
		stagingDir, current, hasManifest, dashboardDoc,
	)
	if err != nil {
		return nil, err
	}
	run := &visualRetentionRun{
		opts: opts, stagingDir: stagingDir, previousTarget: previousTarget,
		current: current, hasManifest: hasManifest, dashboard: dashboard,
		now: now, nowRFC: nowRFC, maxProjects: maxProjects, maxAgeDays: maxAgeDays,
		incomingRun: runProvenanceFromDashboardMeta(dashboard), dashboardDoc: dashboardDoc,
		previousState: previousState, previousFound: previousFound, stateInvalid: stateInvalid,
		previousProjects: mapPreviousProjects(previousState),
		previousRetired:  mapPreviousRetired(previousState),
		newRetired:       map[string]RetiredProject{},
		candidates:       candidates, globalStatus: globalStatus, globalScope: globalScope,
		affected: affected, affectedKnown: affectedKnown,
		merged: map[string]*mergedProject{},
	}
	run.applyExplicitRetirements(retire)
	return run, nil
}

func retainedStateOrFresh(previousTarget, nowRFC string) (*visualState, bool, bool) {
	state, found, err := loadPreviousVisualState(previousTarget)
	if err != nil {
		return &visualState{SchemaVersion: VisualStateSchema, UpdatedAt: nowRFC, Projects: []retainedProject{}}, false, true
	}
	if !found {
		return &visualState{SchemaVersion: VisualStateSchema, UpdatedAt: nowRFC, Projects: []retainedProject{}}, false, false
	}
	return state, true, false
}

func mapPreviousProjects(state *visualState) map[string]*retainedProject {
	projects := map[string]*retainedProject{}
	for index := range state.Projects {
		project := &state.Projects[index]
		projects[project.App] = project
	}
	return projects
}

func mapPreviousRetired(state *visualState) map[string]retiredVisualProject {
	retired := map[string]retiredVisualProject{}
	for _, project := range state.RetiredProjects {
		retired[project.App] = project
	}
	return retired
}

func (run *visualRetentionRun) applyExplicitRetirements(retire []string) {
	for _, app := range retire {
		record := retiredVisualProject{
			App: app, RetiredAt: run.nowRFC, Reason: retentionReasonExplicitRetire, Run: run.incomingRun,
		}
		run.previousRetired[app] = record
		delete(run.previousProjects, app)
		delete(run.candidates, app)
		run.newRetired[app] = RetiredProject{App: app, RetiredAt: run.nowRFC, Reason: retentionReasonExplicitRetire}
	}
}

func (run *visualRetentionRun) seedPreviousProjects() {
	for app, previous := range run.previousProjects {
		if _, retired := run.previousRetired[app]; retired {
			continue
		}
		capture := retainedCapture(captureForMissingProject(
			app, run.globalStatus, run.globalScope, run.affected, run.affectedKnown,
		))
		run.merged[app] = &mergedProject{
			app: app, capture: capture,
			evidence: &ProjectEvidence{Run: cloneRunProvenance(previous.Run), Retained: true, Reason: capture.Reason},
			baseline: cloneBaseline(previous.Baseline), state: previous,
		}
	}
}

func (run *visualRetentionRun) mergeCandidates() {
	for app, candidate := range run.candidates {
		run.mergeCandidate(app, candidate)
	}
}

func (run *visualRetentionRun) mergeCandidate(app string, candidate *projectCandidate) {
	if retiredRecord, retired := run.previousRetired[app]; retired {
		if !candidate.valid || !orderAfter(candidate.run, retiredRecord.Run) {
			return
		}
		delete(run.previousRetired, app)
	}
	previous := run.previousProjects[app]
	if candidate.valid {
		run.mergeValidCandidate(app, candidate, previous)
		return
	}
	capture := candidate.capture
	if candidate.invalidReason != "" {
		capture = normalizeInvalidProjectCapture(capture, candidate.invalidReason)
	}
	if previous != nil {
		run.merged[app] = &mergedProject{
			app: app, capture: capture,
			evidence: &ProjectEvidence{
				Run: cloneRunProvenance(previous.Run), Retained: true, Reason: retentionReasonForCapture(capture),
			},
			baseline: cloneBaseline(previous.Baseline), state: previous,
		}
		return
	}
	if capture.Status != "" {
		run.merged[app] = &mergedProject{
			app: app, capture: capture, evidence: nil, baseline: cloneBaseline(candidate.baseline),
		}
	}
}

func (run *visualRetentionRun) mergeValidCandidate(app string, candidate *projectCandidate, previous *retainedProject) {
	if previous != nil && orderBefore(candidate.run, previous.Run) {
		run.merged[app] = &mergedProject{
			app: app, capture: candidate.capture,
			evidence: &ProjectEvidence{
				Run: cloneRunProvenance(previous.Run), Retained: true, Reason: retentionReasonNewerEvidence,
			},
			baseline: cloneBaseline(previous.Baseline), state: previous,
		}
		return
	}
	run.merged[app] = &mergedProject{
		app: app, capture: candidate.capture,
		evidence: &ProjectEvidence{
			Run: cloneRunProvenance(candidate.run), Retained: false, Refreshed: "captured",
		},
		baseline:  cloneBaseline(candidate.baseline),
		state:     retainedStateFromCandidate(app, candidate, run.nowRFC),
		refreshed: true,
	}
}

func retainedStateFromCandidate(app string, candidate *projectCandidate, nowRFC string) *retainedProject {
	return &retainedProject{
		App: app, UpdatedAt: nowRFC,
		CapturedAt: capturedAtForCandidate(candidate, nowRFC),
		Run:        cloneRunProvenance(candidate.run),
		Baseline:   cloneBaseline(candidate.baseline),
		Entries:    cloneEntries(candidate.entries),
		Expected:   append([]ExpectedScenario(nil), candidate.expected...),
		Assets:     append([]stateAsset(nil), candidate.assets...),
	}
}

func (run *visualRetentionRun) applyRetiredFilter() {
	for app := range run.previousRetired {
		delete(run.merged, app)
	}
}

func (run *visualRetentionRun) expireProjects() map[string]bool {
	expired := map[string]bool{}
	cutoff := run.now.Add(-time.Duration(run.maxAgeDays) * 24 * time.Hour)
	for app, project := range run.merged {
		if projectExpired(project, cutoff) {
			expired[app] = true
			delete(run.merged, app)
		}
	}
	return expired
}

func projectExpired(project *mergedProject, cutoff time.Time) bool {
	if project.state == nil {
		return false
	}
	when, ok := evidenceTimestamp(project.state)
	return ok && when.Before(cutoff)
}

func (run *visualRetentionRun) pruneProjects() map[string]bool {
	pruned := map[string]bool{}
	if len(run.merged) <= run.maxProjects {
		return pruned
	}
	ordered := sortedMergedProjects(run.merged)
	for _, project := range ordered[run.maxProjects:] {
		pruned[project.app] = true
		delete(run.merged, project.app)
	}
	return pruned
}

func sortedMergedProjects(merged map[string]*mergedProject) []*mergedProject {
	ordered := make([]*mergedProject, 0, len(merged))
	for _, project := range merged {
		ordered = append(ordered, project)
	}
	sort.Slice(ordered, func(i, j int) bool {
		return mergedProjectNewer(ordered[i], ordered[j])
	})
	return ordered
}

func mergedProjectNewer(left, right *mergedProject) bool {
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
}

func activeMergedProjects(merged map[string]*mergedProject) []*mergedProject {
	active := make([]*mergedProject, 0, len(merged))
	for _, project := range merged {
		active = append(active, project)
	}
	sort.Slice(active, func(i, j int) bool { return active[i].app < active[j].app })
	return active
}

func (run *visualRetentionRun) copyAssets() ([]*mergedProject, error) {
	active := activeMergedProjects(run.merged)
	protectedAssets := map[string]string{}
	for _, project := range active {
		collectProtectedAssets(project, protectedAssets)
	}
	for _, project := range active {
		if err := run.copyProjectAssets(project, protectedAssets); err != nil {
			return nil, err
		}
	}
	return active, nil
}

func collectProtectedAssets(project *mergedProject, protected map[string]string) {
	if !project.refreshed || project.state == nil {
		return
	}
	for _, asset := range project.state.Assets {
		protected[asset.Path] = asset.SHA256
	}
}

func (run *visualRetentionRun) copyProjectAssets(project *mergedProject, protected map[string]string) error {
	if project.refreshed || project.state == nil {
		return nil
	}
	for _, asset := range project.state.Assets {
		if err := copyRetainedAsset(run.previousTarget, run.stagingDir, asset, protected); err != nil {
			return err
		}
		protected[asset.Path] = asset.SHA256
	}
	return nil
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

type validationProblems struct {
	problems []string
}

func (validator *validationProblems) add(format string, args ...any) {
	validator.problems = append(validator.problems, fmt.Sprintf(format, args...))
}

func (validator *validationProblems) err() error {
	if len(validator.problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(validator.problems, "; "))
}

func validateVisualState(state *visualState, root string) error {
	validator := &validationProblems{}
	validateVisualStateMetadata(state, validator.add)
	seenApps := map[string]bool{}
	for index := range state.Projects {
		validateRetainedProject(state, root, index, seenApps, validator.add)
	}
	validateRetiredProjects(state.RetiredProjects, validator.add)
	return validator.err()
}

func validateVisualStateMetadata(state *visualState, add func(string, ...any)) {
	if state.SchemaVersion != VisualStateSchema {
		add("visual-state schemaVersion must be %d", VisualStateSchema)
	}
	if _, err := time.Parse(time.RFC3339, state.UpdatedAt); err != nil {
		add("visual-state updatedAt must be an RFC3339 timestamp")
	}
	validateRunProvenance("visual-state.sourceRun", state.SourceRun, add)
}

func validVisualApp(app string) bool {
	return strings.TrimSpace(app) != "" && !strings.ContainsAny(app, `/\`)
}

func validateRetainedProject(
	state *visualState,
	root string,
	index int,
	seenApps map[string]bool,
	add func(string, ...any),
) {
	project := &state.Projects[index]
	prefix := fmt.Sprintf("visual-state.projects[%d]", index)
	if !validVisualApp(project.App) {
		add("%s.app is invalid", prefix)
		return
	}
	if seenApps[project.App] {
		add("%s duplicates app %s", prefix, project.App)
	}
	seenApps[project.App] = true
	validateRetainedProjectFields(project, prefix, add)
	validateRetainedProjectEntries(project, state.UpdatedAt, prefix, add)
	validateRetainedProjectExpected(project, prefix, add)
	if err := validateStateAssets(root, project, add, prefix); err != nil {
		add("%s assets: %v", prefix, err)
	}
}

func validateRetainedProjectFields(project *retainedProject, prefix string, add func(string, ...any)) {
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
}

func validateRetainedProjectEntries(project *retainedProject, updatedAt, prefix string, add func(string, ...any)) {
	manifest := Manifest{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   updatedAt,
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
}

func validateRetainedProjectExpected(project *retainedProject, prefix string, add func(string, ...any)) {
	validateExpectedScenarios(project.Expected, add)
	for _, scenario := range project.Expected {
		if scenario.App != project.App {
			add("%s expected scenario app %s does not match project", prefix, scenario.App)
		}
	}
}

func validateRetiredProjects(retiredProjects []retiredVisualProject, add func(string, ...any)) {
	seenRetired := map[string]bool{}
	for index, retired := range retiredProjects {
		prefix := fmt.Sprintf("visual-state.retiredProjects[%d]", index)
		if !validVisualApp(retired.App) {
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
}

func validateStateAssets(root string, project *retainedProject, add func(string, ...any), prefix string) error {
	assetByPath := validateAssetDeclarations(project.Assets, prefix, add)
	referenced := validateAssetReferences(project.Entries, assetByPath, prefix, add)
	validateAssetFiles(root, assetByPath, referenced, prefix, add)
	return nil
}

func validateAssetDeclarations(assets []stateAsset, prefix string, add func(string, ...any)) map[string]stateAsset {
	assetByPath := map[string]stateAsset{}
	for index, asset := range assets {
		if !safeRelativePath(asset.Path) {
			add("%s.assets[%d].path is unsafe: %s", prefix, index, asset.Path)
			continue
		}
		validateAssetMetadata(asset, index, prefix, add)
		if _, exists := assetByPath[asset.Path]; exists {
			add("%s.assets duplicates %s", prefix, asset.Path)
		}
		assetByPath[asset.Path] = asset
	}
	return assetByPath
}

func validateAssetMetadata(asset stateAsset, index int, prefix string, add func(string, ...any)) {
	if asset.SHA256 == "" || len(asset.SHA256) != 64 {
		add("%s.assets[%d].sha256 is invalid", prefix, index)
	}
	if asset.Size < 0 {
		add("%s.assets[%d].size is invalid", prefix, index)
	}
}

func validateAssetReferences(entries []Entry, assetByPath map[string]stateAsset, prefix string, add func(string, ...any)) map[string]bool {
	referenced := map[string]bool{}
	for _, entry := range entries {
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
	return referenced
}

func validateAssetFiles(
	root string,
	assetByPath map[string]stateAsset,
	referenced map[string]bool,
	prefix string,
	add func(string, ...any),
) {
	for path, asset := range assetByPath {
		if !referenced[path] {
			add("%s.assets contains unreferenced asset %s", prefix, path)
		}
		validateAssetFile(root, path, asset, prefix, add)
	}
}

func validateAssetFile(root, path string, asset stateAsset, prefix string, add func(string, ...any)) {
	fullPath := filepath.Join(root, filepath.FromSlash(path))
	info, err := os.Lstat(fullPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		add("%s.asset is not a regular non-symlink file: %s", prefix, path)
		return
	}
	sum, size, err := hashFile(fullPath)
	if err != nil {
		add("%s.asset cannot be read: %s", prefix, path)
		return
	}
	if sum != asset.SHA256 || size != asset.Size {
		add("%s.asset checksum mismatch: %s", prefix, path)
	}
	if strings.HasSuffix(strings.ToLower(path), ".png") {
		if err := validateScreenshotPNG(fullPath, path); err != nil {
			add("%s.asset is not a valid PNG: %s", prefix, path)
		}
	}
}

func loadLegacyVisualState(previousTarget string) (*visualState, bool, error) {
	manifest, found, err := loadLegacyManifest(previousTarget)
	if err != nil || !found {
		return nil, found, err
	}
	state := &visualState{
		SchemaVersion: VisualStateSchema,
		UpdatedAt:     manifest.GeneratedAt,
		SourceRun:     legacySourceRun(previousTarget, manifest),
		Projects:      []retainedProject{},
	}
	if len(manifest.Entries) == 0 {
		return state, true, nil
	}
	index := indexManifestProjects(manifest)
	for app, entries := range index.entriesByApp {
		project, err := legacyRetainedProject(previousTarget, app, entries, manifest, index, state.SourceRun)
		if err != nil {
			return nil, false, fmt.Errorf("legacy snapshot asset validation for %s: %w", app, err)
		}
		state.Projects = append(state.Projects, *project)
	}
	sort.Slice(state.Projects, func(i, j int) bool { return state.Projects[i].App < state.Projects[j].App })
	return state, true, nil
}

func loadLegacyManifest(previousTarget string) (Manifest, bool, error) {
	manifestPath := filepath.Join(previousTarget, ManifestFileName)
	if _, err := os.Lstat(manifestPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Manifest{}, false, nil
		}
		return Manifest{}, false, err
	}
	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		return Manifest{}, false, err
	}
	return manifest, true, nil
}

func legacySourceRun(previousTarget string, manifest Manifest) *RunProvenance {
	sourceRun := cloneRunProvenance(manifest.Current)
	if sourceRun == nil && manifest.Capture != nil {
		sourceRun = cloneRunProvenance(manifest.Capture.Run)
	}
	if sourceRun == nil {
		if meta, found, metaErr := loadDashboardMeta(previousTarget); metaErr == nil && found {
			sourceRun = runProvenanceFromDashboardMeta(meta)
		}
	}
	return sourceRun
}

func legacyRetainedProject(
	previousTarget, app string,
	entries []Entry,
	manifest Manifest,
	index manifestCurrentIndex,
	sourceRun *RunProvenance,
) (*retainedProject, error) {
	project := retainedProject{
		App:        app,
		UpdatedAt:  manifest.GeneratedAt,
		CapturedAt: manifest.GeneratedAt,
		Entries:    cloneEntries(entries),
		Expected:   append([]ExpectedScenario(nil), index.expectedByApp[app]...),
	}
	if projectVisual, ok := index.projectByApp[app]; ok {
		applyLegacyProjectVisual(&project, projectVisual)
	}
	resolveLegacyProjectRun(&project, manifest, sourceRun)
	resolveLegacyProjectBaseline(&project, manifest, app)
	assets, err := assetsForEntries(previousTarget, entries)
	if err != nil {
		return nil, err
	}
	project.Assets = assets
	return &project, nil
}

func applyLegacyProjectVisual(project *retainedProject, visual ProjectVisual) {
	if visual.Evidence != nil {
		project.Run = cloneRunProvenance(visual.Evidence.Run)
	}
	if project.Run == nil {
		project.Run = cloneRunProvenance(visual.Capture.Run)
	}
	project.Baseline = cloneBaseline(visual.Baseline)
	if project.Run != nil && project.Run.CapturedAt != "" {
		project.CapturedAt = project.Run.CapturedAt
	}
}

func resolveLegacyProjectRun(project *retainedProject, manifest Manifest, sourceRun *RunProvenance) {
	if project.Run != nil {
		return
	}
	if current := cloneRunProvenance(manifest.Current); current != nil {
		project.Run = current
		return
	}
	if manifest.Capture != nil {
		project.Run = cloneRunProvenance(manifest.Capture.Run)
	}
	if project.Run == nil {
		project.Run = cloneRunProvenance(sourceRun)
	}
}

func resolveLegacyProjectBaseline(project *retainedProject, manifest Manifest, app string) {
	if project.Baseline == nil {
		project.Baseline = baselineForApp(manifest, app)
	}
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

type manifestCurrentIndex struct {
	projectByApp  map[string]ProjectVisual
	entriesByApp  map[string][]Entry
	expectedByApp map[string][]ExpectedScenario
}

func indexManifestProjects(manifest Manifest) manifestCurrentIndex {
	index := manifestCurrentIndex{
		projectByApp:  map[string]ProjectVisual{},
		entriesByApp:  map[string][]Entry{},
		expectedByApp: map[string][]ExpectedScenario{},
	}
	for _, project := range manifest.Projects {
		index.projectByApp[project.App] = project
	}
	for _, entry := range manifest.Entries {
		index.entriesByApp[entry.App] = append(index.entriesByApp[entry.App], entry)
	}
	for _, scenario := range manifest.Expected {
		index.expectedByApp[scenario.App] = append(index.expectedByApp[scenario.App], scenario)
	}
	return index
}

func extractCurrentCandidates(
	stagingDir string,
	manifest Manifest,
	hasManifest bool,
	dashboardDoc map[string]any,
) (map[string]*projectCandidate, string, string, map[string]bool, bool, error) {
	globalStatus, globalScope, globalComplete := currentCandidateCaptureState(manifest, hasManifest, dashboardDoc)
	affected, affectedKnown := affectedProjectsFromDashboard(dashboardDoc)
	candidates := map[string]*projectCandidate{}
	if !hasManifest {
		return candidates, globalStatus, globalScope, affected, affectedKnown, nil
	}
	index := indexManifestProjects(manifest)
	for app := range candidateApps(index) {
		candidates[app] = newProjectCandidate(
			stagingDir, app, manifest, index, globalStatus, globalScope, globalComplete,
		)
	}
	return candidates, globalStatus, globalScope, affected, affectedKnown, nil
}

func currentCandidateCaptureState(
	manifest Manifest,
	hasManifest bool,
	dashboardDoc map[string]any,
) (string, string, *bool) {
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
		return globalStatus, globalScope, globalComplete
	}
	if visual := dashboardVisualMap(dashboardDoc); visual != nil {
		globalStatus, globalScope, globalComplete = dashboardCaptureState(visual, globalStatus, globalScope, globalComplete)
	}
	return globalStatus, globalScope, globalComplete
}

func dashboardCaptureState(
	visual map[string]any,
	status, scope string,
	complete *bool,
) (string, string, *bool) {
	capture, ok := visual["capture"].(map[string]any)
	if !ok {
		return status, scope, complete
	}
	if value, ok := capture["status"].(string); ok && value != "" {
		status = value
	}
	if value, ok := capture["scope"].(string); ok && value != "" {
		scope = value
	}
	if value, ok := capture["complete"].(bool); ok {
		complete = &value
	}
	return status, scope, complete
}

func candidateApps(index manifestCurrentIndex) map[string]bool {
	apps := map[string]bool{}
	for app := range index.projectByApp {
		apps[app] = true
	}
	for app := range index.entriesByApp {
		apps[app] = true
	}
	return apps
}

func newProjectCandidate(
	stagingDir, app string,
	manifest Manifest,
	index manifestCurrentIndex,
	globalStatus, globalScope string,
	globalComplete *bool,
) *projectCandidate {
	project := &projectCandidate{
		app:      app,
		entries:  cloneEntries(index.entriesByApp[app]),
		expected: append([]ExpectedScenario(nil), index.expectedByApp[app]...),
	}
	if projectVisual, ok := index.projectByApp[app]; ok {
		project.capture = projectVisual.Capture
		project.baseline = cloneBaseline(projectVisual.Baseline)
		if projectVisual.Evidence != nil {
			project.run = cloneRunProvenance(projectVisual.Evidence.Run)
		}
	}
	normalizeCandidateCapture(project, manifest, globalStatus, globalScope, globalComplete)
	normalizeCandidateProvenance(project, manifest, app)
	populateCandidateEvidence(stagingDir, project, globalStatus)
	return project
}

func normalizeCandidateCapture(
	project *projectCandidate,
	manifest Manifest,
	globalStatus, globalScope string,
	globalComplete *bool,
) {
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
}

func normalizeCandidateProvenance(project *projectCandidate, manifest Manifest, app string) {
	if project.run == nil {
		project.run = cloneRunProvenance(manifest.Current)
	}
	if project.run == nil {
		project.run = cloneRunProvenance(project.capture.Run)
	}
	if project.baseline == nil {
		project.baseline = baselineForApp(manifest, app)
	}
}

func populateCandidateEvidence(stagingDir string, project *projectCandidate, globalStatus string) {
	if candidateIsValid(project, globalStatus) {
		assets, err := assetsForEntries(stagingDir, project.entries)
		if err != nil {
			project.valid = false
			project.invalidReason = retentionReasonInvalidEvidence
			return
		}
		project.assets = assets
		project.valid = true
		project.invalidReason = ""
		return
	}
	project.valid = false
	project.invalidReason = invalidCandidateReason(project, globalStatus)
}

func candidateIsValid(project *projectCandidate, globalStatus string) bool {
	return globalStatus != CaptureStatusFailed &&
		project.capture.Status == CaptureStatusSucceeded &&
		(project.capture.Complete == nil || *project.capture.Complete) &&
		len(project.entries) > 0
}

func invalidCandidateReason(project *projectCandidate, globalStatus string) string {
	if reason := candidateStatusReason(project.capture.Status); reason != "" {
		return reason
	}
	if globalStatus == CaptureStatusFailed {
		return retentionReasonCaptureFailed
	}
	if len(project.entries) == 0 && project.capture.Status == CaptureStatusSucceeded {
		return retentionReasonEmptyCapture
	}
	if project.capture.Status == CaptureStatusSucceeded &&
		project.capture.Complete != nil && !*project.capture.Complete {
		return retentionReasonCapturePartial
	}
	return retentionReasonCaptureUnknown
}

func candidateStatusReason(status string) string {
	switch status {
	case CaptureStatusFailed:
		return retentionReasonCaptureFailed
	case CaptureStatusPartial:
		return retentionReasonCapturePartial
	case CaptureStatusNotRun:
		return retentionReasonCaptureSkipped
	case CaptureStatusNotAffected:
		return retentionReasonNotAffected
	case CaptureStatusUnknown:
		return retentionReasonCaptureUnknown
	default:
		return ""
	}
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
	case affectedKnown && !affected[app], status == CaptureStatusNotAffected:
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
	switch capture.Status {
	case CaptureStatusFailed:
		return normalizeEndedInvalidCapture(capture, invalidReason, retentionReasonCaptureFailed)
	case CaptureStatusPartial:
		return normalizeEndedInvalidCapture(capture, invalidReason, retentionReasonCapturePartial)
	case CaptureStatusNotRun:
		return normalizeEndedInvalidCapture(capture, invalidReason, retentionReasonCaptureSkipped)
	case CaptureStatusNotAffected:
		return normalizeEndedInvalidCapture(capture, invalidReason, retentionReasonNotAffected)
	case CaptureStatusUnknown:
		return normalizeUnknownInvalidCapture(capture, invalidReason)
	case CaptureStatusSucceeded:
		return normalizeSucceededInvalidCapture(capture, invalidReason)
	default:
		capture = normalizeUnknownInvalidCapture(capture, invalidReason)
		capture.Status = CaptureStatusUnknown
		return capture
	}
}

func normalizeEndedInvalidCapture(capture ProjectCaptureInfo, invalidReason, fallbackReason string) ProjectCaptureInfo {
	if capture.Reason == "" {
		capture.Reason = nonEmptyValue(invalidReason, fallbackReason)
	}
	capture.Complete = boolPtr(false)
	return capture
}

func normalizeUnknownInvalidCapture(capture ProjectCaptureInfo, invalidReason string) ProjectCaptureInfo {
	if capture.Reason == "" {
		capture.Reason = nonEmptyValue(invalidReason, retentionReasonCaptureUnknown)
	}
	return capture
}

func normalizeSucceededInvalidCapture(capture ProjectCaptureInfo, invalidReason string) ProjectCaptureInfo {
	if capture.Complete != nil && !*capture.Complete {
		capture.Status = CaptureStatusPartial
		capture.Reason = nonEmptyValue(invalidReason, retentionReasonCapturePartial)
		capture.Complete = boolPtr(false)
		return capture
	}
	capture.Status = CaptureStatusFailed
	capture.Reason = nonEmptyValue(invalidReason, retentionReasonInvalidEvidence)
	capture.Complete = boolPtr(false)
	return capture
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

type mergedManifestInput struct {
	current         Manifest
	hasManifest     bool
	active          []*mergedProject
	previousState   *visualState
	previousRetired map[string]retiredVisualProject
	newRetired      map[string]RetiredProject
	expired, pruned map[string]bool
	incomingRun     *RunProvenance
	globalStatus    string
	globalScope     string
	maxProjects     int
	maxAgeDays      int
	nowRFC          string
	dashboard       *dashboardMeta
}

func buildMergedManifestAndState(input mergedManifestInput) (Manifest, *visualState, error) {
	manifest := initializeMergedManifest(input.current, input.hasManifest, input.nowRFC)
	projectBaselines, retainedProjects := appendMergedProjects(&manifest, input.active)
	sort.Slice(manifest.Entries, func(i, j int) bool {
		return entryLess(manifest.Entries[i], manifest.Entries[j])
	})
	sort.Slice(manifest.Projects, func(i, j int) bool { return manifest.Projects[i].App < manifest.Projects[j].App })
	sort.Strings(retainedProjects)
	manifest.Summary = SummaryForEntries(manifest.Entries)
	applyMergedManifestDefaults(&manifest, input)
	manifest.Baseline = mergeTopLevelBaseline(manifest, input.active, projectBaselines)
	manifest.Expected = mergeManifestExpected(input.current.Expected, input.active, input.previousRetired)
	retiredList := retiredProjectList(input.newRetired)
	expiredList := mapKeys(input.expired)
	prunedList := mapKeys(input.pruned)
	manifest.Retention = buildRetentionInfo(input, retainedProjects, retiredList, expiredList, prunedList)
	return manifest, buildVisualState(input, manifest), nil
}

func initializeMergedManifest(current Manifest, hasManifest bool, nowRFC string) Manifest {
	manifest := Manifest{SchemaVersion: SchemaVersion, GeneratedAt: nowRFC}
	if hasManifest {
		manifest = current
	}
	if manifest.GeneratedAt == "" {
		manifest.GeneratedAt = nowRFC
	}
	manifest.SchemaVersion = SchemaVersion
	manifest.Entries = []Entry{}
	manifest.Projects = []ProjectVisual{}
	manifest.Expected = nil
	return manifest
}

func appendMergedProjects(manifest *Manifest, active []*mergedProject) ([]*Baseline, []string) {
	projectBaselines := make([]*Baseline, 0, len(active))
	retainedProjects := []string{}
	for _, project := range active {
		if project.state != nil {
			manifest.Entries = append(manifest.Entries, cloneEntries(project.state.Entries)...)
		}
		manifest.Projects = append(manifest.Projects, ProjectVisual{
			App: project.app, Capture: project.capture, Evidence: project.evidence,
			Baseline: cloneBaseline(project.baseline),
		})
		projectBaselines = append(projectBaselines, cloneBaseline(project.baseline))
		if project.state != nil && project.evidence != nil && project.evidence.Retained {
			retainedProjects = append(retainedProjects, project.app)
		}
	}
	return projectBaselines, retainedProjects
}

func applyMergedManifestDefaults(manifest *Manifest, input mergedManifestInput) {
	if manifest.Current == nil {
		manifest.Current = cloneRunProvenance(input.incomingRun)
	}
	if manifest.Current == nil {
		manifest.Current = runProvenanceFromDashboardMeta(input.dashboard)
	}
	if manifest.Capture == nil {
		manifest.Capture = &CaptureInfo{Status: input.globalStatus, Scope: input.globalScope, Complete: boolPtr(false)}
	}
}

func mergeManifestExpected(
	currentExpected []ExpectedScenario,
	active []*mergedProject,
	previousRetired map[string]retiredVisualProject,
) []ExpectedScenario {
	seen := map[string]bool{}
	merged := make([]ExpectedScenario, 0)
	retiredApps := map[string]bool{}
	for app := range previousRetired {
		retiredApps[app] = true
	}
	for _, scenario := range currentExpected {
		if retiredApps[scenario.App] {
			continue
		}
		merged = appendUniqueExpectedScenario(merged, seen, scenario)
	}
	for _, project := range active {
		if project.state == nil {
			continue
		}
		for _, scenario := range project.state.Expected {
			merged = appendUniqueExpectedScenario(merged, seen, scenario)
		}
	}
	return merged
}

func appendUniqueExpectedScenario(
	merged []ExpectedScenario,
	seen map[string]bool,
	scenario ExpectedScenario,
) []ExpectedScenario {
	key := expectedScenarioKey(scenario)
	if seen[key] {
		return merged
	}
	seen[key] = true
	return append(merged, scenario)
}

func retiredProjectList(newRetired map[string]RetiredProject) []RetiredProject {
	list := make([]RetiredProject, 0, len(newRetired))
	for _, retired := range newRetired {
		list = append(list, retired)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].App < list[j].App })
	return list
}

func buildRetentionInfo(
	input mergedManifestInput,
	retainedProjects []string,
	retiredList []RetiredProject,
	expiredList, prunedList []string,
) *RetentionInfo {
	status := RetentionStatusNone
	reason := RetentionReasonFirstRun
	if len(retainedProjects) > 0 || len(retiredList) > 0 || len(expiredList) > 0 || len(prunedList) > 0 {
		status = RetentionStatusApplied
		reason = retentionReasonExistingState
	}
	var snapshotRun *RunProvenance
	if input.previousState != nil {
		snapshotRun = cloneRunProvenance(input.previousState.SourceRun)
	}
	if snapshotRun == nil && input.hasManifest {
		snapshotRun = cloneRunProvenance(input.current.Current)
	}
	return &RetentionInfo{
		Status:           status,
		Reason:           reason,
		RetainedProjects: retainedProjects,
		RetiredProjects:  retiredList,
		ExpiredProjects:  expiredList,
		PrunedProjects:   prunedList,
		MaxProjects:      input.maxProjects,
		MaxAgeDays:       input.maxAgeDays,
		SnapshotRun:      snapshotRun,
	}
}

func buildVisualState(input mergedManifestInput, manifest Manifest) *visualState {
	state := &visualState{
		SchemaVersion:   VisualStateSchema,
		UpdatedAt:       input.nowRFC,
		SourceRun:       cloneRunProvenance(input.incomingRun),
		Projects:        make([]retainedProject, 0, len(input.active)),
		RetiredProjects: make([]retiredVisualProject, 0, len(input.previousRetired)),
	}
	if state.SourceRun == nil {
		state.SourceRun = cloneRunProvenance(manifest.Current)
	}
	for _, project := range input.active {
		if project.state != nil {
			state.Projects = append(state.Projects, *cloneRetainedProject(project.state))
		}
	}
	sort.Slice(state.Projects, func(i, j int) bool { return state.Projects[i].App < state.Projects[j].App })
	for _, retired := range input.previousRetired {
		state.RetiredProjects = append(state.RetiredProjects, retired)
	}
	sort.Slice(state.RetiredProjects, func(i, j int) bool { return state.RetiredProjects[i].App < state.RetiredProjects[j].App })
	return state
}

func mergeTopLevelBaseline(manifest Manifest, active []*mergedProject, baselines []*Baseline) *Baseline {
	if len(active) == 0 {
		return stripBaselineProjects(manifest.Baseline)
	}
	if first, allSame := sharedTopLevelBaseline(baselines); allSame && first != nil {
		return stripBaselineProjects(first)
	}
	projects := make([]ProjectBaseline, 0, len(active))
	for _, project := range active {
		projects = append(projects, projectBaselineEntry(project))
	}
	return &Baseline{Label: baselineScopedMixedLabel, Reason: "mixed-baselines", Projects: projects}
}

func sharedTopLevelBaseline(baselines []*Baseline) (*Baseline, bool) {
	var first *Baseline
	for _, baseline := range baselines {
		if baseline == nil {
			return nil, false
		}
		if first == nil {
			first = baseline
			continue
		}
		if baselineIdentity(first) != baselineIdentity(baseline) {
			return nil, false
		}
	}
	return first, true
}

func projectBaselineEntry(project *mergedProject) ProjectBaseline {
	if project.baseline == nil {
		return ProjectBaseline{
			App: project.app, Status: BaselineStatusUnavailable,
			Label: "unavailable (baseline provenance unavailable)", Reason: BaselineReasonNoBaseline,
		}
	}
	baseline := project.baseline
	status := baselineStatusForProjectLabel(baseline.Label)
	item := ProjectBaseline{
		App: project.app, Status: status, Label: baseline.Label, Reason: baseline.Reason,
		Workflow: baseline.Workflow, ArtifactName: baseline.ArtifactName,
		ArtifactID: baseline.ArtifactID, Run: cloneRunProvenance(baseline.Run),
	}
	if status == BaselineStatusAvailable {
		item.Reason = ""
	}
	return item
}

func baselineStatusForProjectLabel(label string) string {
	trimmed := strings.TrimSpace(label)
	switch {
	case strings.HasPrefix(trimmed, "none "):
		return BaselineStatusAwaiting
	case label == "" || strings.HasPrefix(trimmed, baselineUnavailablePrefix):
		return BaselineStatusUnavailable
	default:
		return BaselineStatusAvailable
	}
}

func baselineIdentity(baseline *Baseline) string {
	if baseline == nil {
		return ""
	}
	runID := any(nil)
	attempt := 0
	commit := ""
	if baseline.Run != nil {
		runID = baseline.Run.RunID
		attempt = baseline.Run.Attempt
		commit = baseline.Run.Commit
	}
	reason := baseline.Reason
	if strings.HasPrefix(strings.TrimSpace(baseline.Label), baselineUnavailablePrefix) &&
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
	counts := map[string]any{
		"changed": manifest.Summary.Changed, "new": manifest.Summary.New,
		"removed": manifest.Summary.Removed, "unchanged": manifest.Summary.Unchanged,
	}
	if manifest.Summary.NotCompared > 0 {
		counts["notCompared"] = manifest.Summary.NotCompared
	}
	visual["counts"] = counts
	if comparison, ok := visual["comparison"].(map[string]any); ok {
		comparison["counts"] = counts
	}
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
	case label == "" || strings.HasPrefix(label, baselineUnavailablePrefix):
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
