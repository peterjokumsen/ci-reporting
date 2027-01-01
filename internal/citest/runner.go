package citest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// RunOptions configures one lane shard execution.
type RunOptions struct {
	RepoRoot   string
	Lane       string
	Shard      string
	OutputDir  string
	HeadSHA    string
	RunID      string
	RunAttempt string
	GoCommand  string
}

// ShardMetadata is uploaded with every shard coverage/test artifact.
type ShardMetadata struct {
	SchemaVersion    int          `json:"schemaVersion"`
	Lane             string       `json:"lane"`
	Shard            string       `json:"shard"`
	HeadSHA          string       `json:"headSha"`
	RunID            string       `json:"runId"`
	RunAttempt       string       `json:"runAttempt"`
	Assignments      []Assignment `json:"assignments"`
	CoverageOnly     []string     `json:"coverageOnlyPackages,omitempty"`
	Status           string       `json:"status"`
	CompleteCoverage bool         `json:"completeCoverage"`
	Errors           []string     `json:"errors,omitempty"`
}

// RunShard executes exactly the tests assigned to one lane shard.
func RunShard(options RunOptions) error {
	if err := validateRunOptions(options); err != nil {
		return err
	}
	options = defaultRunOptions(options)
	plan, err := LoadPlan(options.RepoRoot)
	if err != nil {
		return err
	}
	assignments := plan.AssignmentsFor(options.Lane, options.Shard)
	if len(assignments) == 0 {
		return fmt.Errorf("lane %q shard %q has no assigned tests", options.Lane, options.Shard)
	}
	if err := prepareOutputDir(options.OutputDir); err != nil {
		return err
	}
	coverageOnly := shardCoverageOnly(options, plan)
	packages := shardPackages(assignments, coverageOnly)
	tempDir, err := os.MkdirTemp("", "ci-test-shard-*")
	if err != nil {
		return fmt.Errorf("create shard temp directory: %w", err)
	}
	defer os.RemoveAll(tempDir)
	result := runShardTests(options, assignments, packages, tempDir)
	metadata, err := writeShardResult(options, assignments, coverageOnly, result)
	if err != nil {
		return err
	}
	if metadata.Status != "passed" {
		return fmt.Errorf("shard %s/%s failed: %s", options.Lane, options.Shard, strings.Join(metadata.Errors, "; "))
	}
	return nil
}

func validateRunOptions(options RunOptions) error {
	if options.OutputDir == "" {
		return errors.New("output directory is required")
	}
	if options.HeadSHA == "" || options.RunID == "" || options.RunAttempt == "" {
		return errors.New("head sha, run id and run attempt are required")
	}
	return nil
}

func defaultRunOptions(options RunOptions) RunOptions {
	if options.RepoRoot == "" {
		options.RepoRoot = "."
	}
	if options.GoCommand == "" {
		options.GoCommand = "go"
	}
	return options
}

func prepareOutputDir(path string) error {
	entries, err := os.ReadDir(path)
	if err == nil && len(entries) > 0 {
		return fmt.Errorf("output directory %s must be empty", path)
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("inspect output directory: %w", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	return nil
}

func shardCoverageOnly(options RunOptions, plan *Plan) []string {
	lane, shard := plan.CoverageOnlyLaneShard()
	if options.Lane != lane || options.Shard != shard {
		return nil
	}
	return plan.CoverageOnlyPackages()
}

func shardPackages(assignments []Assignment, coverageOnly []string) []string {
	set := map[string]bool{}
	for _, assignment := range assignments {
		set[assignment.Package] = true
	}
	for _, pkg := range coverageOnly {
		set[pkg] = true
	}
	packages := make([]string, 0, len(set))
	for pkg := range set {
		packages = append(packages, pkg)
	}
	sort.Strings(packages)
	return packages
}

type shardRunResult struct {
	coverage         []byte
	jsonData         []byte
	completeCoverage bool
	errors           []string
}

func runShardTests(options RunOptions, assignments []Assignment, packages []string, tempDir string) shardRunResult {
	profilePath := filepath.Join(tempDir, coverageOutFile)
	jsonPath := filepath.Join(tempDir, testResultsFile)
	commandErr := executeGoTest(options, assignments, packages, profilePath, jsonPath)
	result := shardRunResult{}
	if commandErr != nil {
		result.errors = append(result.errors, fmt.Sprintf("go test exited with error: %v", commandErr))
	}
	result.coverage, result.jsonData = readShardOutputs(profilePath, jsonPath, &result)
	result.completeCoverage = validateShardOutputs(assignments, &result)
	return result
}

func executeGoTest(options RunOptions, assignments []Assignment, packages []string, profilePath, jsonPath string) error {
	filter := assignmentFilter(assignments)
	args := []string{"test", "-json", "-count=1", "-covermode=atomic", "-coverprofile=" + profilePath, "-run", filter}
	for _, pkg := range packages {
		args = append(args, "./"+strings.TrimPrefix(filepath.ToSlash(pkg), "./"))
	}
	command := exec.Command(options.GoCommand, args...)
	command.Dir = options.RepoRoot
	command.Env = os.Environ()
	jsonFile, err := os.Create(jsonPath)
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	command.Stdout = jsonFile
	command.Stderr = &stderr
	commandErr := command.Run()
	if stderr.Len() > 0 {
		_, _ = os.Stderr.Write(stderr.Bytes())
	}
	if closeErr := jsonFile.Close(); closeErr != nil && commandErr == nil {
		commandErr = closeErr
	}
	return commandErr
}

func assignmentFilter(assignments []Assignment) string {
	quoted := make([]string, len(assignments))
	for index, assignment := range assignments {
		quoted[index] = regexp.QuoteMeta(assignment.Test)
	}
	sort.Strings(quoted)
	return "^(" + strings.Join(quoted, "|") + ")$"
}

func readShardOutputs(profilePath, jsonPath string, result *shardRunResult) ([]byte, []byte) {
	coverage, err := readRegularFile(profilePath)
	if err != nil {
		result.errors = append(result.errors, fmt.Sprintf("shard did not produce complete coverage: %v", err))
		coverage = nil
	}
	jsonData, err := os.ReadFile(jsonPath)
	if err != nil {
		result.errors = append(result.errors, "shard did not produce go test JSON output")
		jsonData = nil
	}
	return coverage, jsonData
}

func validateShardOutputs(assignments []Assignment, result *shardRunResult) bool {
	coverageOK := false
	if len(result.coverage) > 0 {
		if _, err := ParseCoverageProfile(result.coverage); err != nil {
			result.errors = append(result.errors, fmt.Sprintf("invalid shard coverage: %v", err))
		} else {
			coverageOK = true
		}
	}
	jsonOK := false
	if len(result.jsonData) > 0 {
		if _, err := ValidateShardJSON(result.jsonData, assignments); err != nil {
			result.errors = append(result.errors, fmt.Sprintf("shard JSON validation failed: %v", err))
		} else {
			jsonOK = true
		}
	}
	if len(result.jsonData) == 0 {
		result.errors = append(result.errors, "shard did not produce go test JSON output")
	}
	return coverageOK && jsonOK
}

func writeShardResult(options RunOptions, assignments []Assignment, coverageOnly []string, result shardRunResult) (ShardMetadata, error) {
	if result.completeCoverage {
		if err := WriteCoverageProfile(filepath.Join(options.OutputDir, coverageOutFile), result.coverage); err != nil {
			return ShardMetadata{}, fmt.Errorf("write shard coverage: %w", err)
		}
	}
	if len(result.jsonData) > 0 {
		if err := writeFileAtomic(filepath.Join(options.OutputDir, testResultsFile), result.jsonData); err != nil {
			return ShardMetadata{}, fmt.Errorf("write shard go test JSON: %w", err)
		}
	}
	status := "passed"
	if len(result.errors) > 0 || !result.completeCoverage {
		status = "failed"
	}
	sort.Strings(result.errors)
	metadata := ShardMetadata{
		SchemaVersion: 1, Lane: options.Lane, Shard: options.Shard,
		HeadSHA: options.HeadSHA, RunID: options.RunID, RunAttempt: options.RunAttempt,
		Assignments: assignments, CoverageOnly: coverageOnly,
		Status: status, CompleteCoverage: result.completeCoverage, Errors: result.errors,
	}
	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return metadata, err
	}
	if err := writeFileAtomic(filepath.Join(options.OutputDir, metadataFile), append(data, '\n')); err != nil {
		return metadata, fmt.Errorf("write shard metadata: %w", err)
	}
	return metadata, nil
}

// MergeOptions configures shard evidence aggregation.
type MergeOptions struct {
	RepoRoot        string
	InputDir        string
	SelectionPath   string
	CoveragePath    string
	JSONPath        string
	ExpectedRunID   string
	ExpectedHeadSHA string
}

// MergeShards validates every selected shard artifact and writes canonical
// coverage and go test JSON outputs only when the complete set is valid.
func MergeShards(options MergeOptions) error {
	if err := validateMergeOptions(options); err != nil {
		return err
	}
	if options.RepoRoot == "" {
		options.RepoRoot = "."
	}
	plan, err := LoadPlan(options.RepoRoot)
	if err != nil {
		return err
	}
	selection, err := LoadSelection(options.SelectionPath)
	if err != nil {
		return err
	}
	selected, err := validateShardSelection(selection, options, plan)
	if err != nil {
		return err
	}
	dirs, err := mapShardDirectories(options.InputDir, selected)
	if err != nil {
		return err
	}
	profiles, streams, err := collectShardEvidence(plan, selection, selected, dirs)
	if err != nil {
		return err
	}
	mergedCoverage, err := MergeCoverageProfiles(profiles)
	if err != nil {
		return fmt.Errorf("merge coverage profiles: %w", err)
	}
	mergedJSON, err := MergeGoTestJSONStreams(streams)
	if err != nil {
		return fmt.Errorf("merge go test JSON streams: %w", err)
	}
	if err := WriteCoverageProfile(options.CoveragePath, mergedCoverage); err != nil {
		return fmt.Errorf("write merged coverage: %w", err)
	}
	if err := writeFileAtomic(options.JSONPath, mergedJSON); err != nil {
		return fmt.Errorf("write merged go test JSON: %w", err)
	}
	return nil
}

func validateMergeOptions(options MergeOptions) error {
	if options.InputDir == "" || options.SelectionPath == "" || options.CoveragePath == "" || options.JSONPath == "" {
		return errors.New("input dir, selection path, coverage path and JSON path are required")
	}
	if options.ExpectedRunID == "" || options.ExpectedHeadSHA == "" {
		return errors.New("expected run id and head sha are required")
	}
	return nil
}

func mapShardDirectories(inputDir string, selected map[ShardKey]SelectionArtifact) (map[ShardKey]string, error) {
	expectedByName := map[string]ShardKey{}
	for key, artifact := range selected {
		expectedByName[artifact.Name] = key
	}
	entries, err := os.ReadDir(inputDir)
	if err != nil {
		return nil, fmt.Errorf("read shard input directory: %w", err)
	}
	dirs := map[ShardKey]string{}
	for _, entry := range entries {
		key, ok := expectedByName[entry.Name()]
		if !ok || !entry.IsDir() {
			return nil, fmt.Errorf("unexpected shard artifact directory %q", entry.Name())
		}
		info, err := os.Lstat(filepath.Join(inputDir, entry.Name()))
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unsafe shard artifact directory %q", entry.Name())
		}
		if _, exists := dirs[key]; exists {
			return nil, fmt.Errorf("duplicate shard artifact directory %q", entry.Name())
		}
		dirs[key] = filepath.Join(inputDir, entry.Name())
	}
	if len(dirs) != len(selected) {
		return nil, errors.New("downloaded shard artifacts are missing or extra")
	}
	return dirs, nil
}

func collectShardEvidence(plan *Plan, selection *Selection, selected map[ShardKey]SelectionArtifact, dirs map[ShardKey]string) ([][]byte, [][]byte, error) {
	var profiles [][]byte
	var streams [][]byte
	seenTests := map[string]bool{}
	for _, key := range plan.ShardKeys() {
		artifact := selected[key]
		dir := dirs[key]
		metadata, err := readAndValidateShardMetadata(dir, artifact, selection, plan)
		if err != nil {
			return nil, nil, fmt.Errorf("shard %s/%s metadata: %w", key.Lane, key.Shard, err)
		}
		coverageData, streamData, err := readShardFiles(dir)
		if err != nil {
			return nil, nil, fmt.Errorf("shard %s/%s: %w", key.Lane, key.Shard, err)
		}
		if err := validateShardJSONForPlan(streamData, metadata, plan, seenTests); err != nil {
			return nil, nil, fmt.Errorf("shard %s/%s JSON: %w", key.Lane, key.Shard, err)
		}
		profiles = append(profiles, coverageData)
		streams = append(streams, streamData)
	}
	if len(seenTests) != plan.AssignmentCount() {
		return nil, nil, fmt.Errorf("merged test results = %d, want %d", len(seenTests), plan.AssignmentCount())
	}
	return profiles, streams, nil
}

func readAndValidateShardMetadata(dir string, selected SelectionArtifact, selection *Selection, plan *Plan) (ShardMetadata, error) {
	metadata, err := readShardMetadata(filepath.Join(dir, metadataFile))
	if err != nil {
		return metadata, err
	}
	if err := validateShardMetadataProvenance(metadata, selected, selection, plan); err != nil {
		return metadata, err
	}
	return metadata, nil
}

func readShardMetadata(path string) (ShardMetadata, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return ShardMetadata{}, err
	}
	var metadata ShardMetadata
	if err := validateStrictJSON(data, &metadata); err != nil {
		return metadata, err
	}
	if metadata.SchemaVersion != 1 || metadata.Lane == "" || metadata.Shard == "" {
		return metadata, errors.New("unsupported or invalid shard metadata")
	}
	return metadata, nil
}

func validateShardMetadataProvenance(metadata ShardMetadata, selected SelectionArtifact, selection *Selection, plan *Plan) error {
	if metadata.HeadSHA != selection.HeadSHA || metadata.RunID != selection.RunID {
		return errors.New("shard run/head provenance does not match selection")
	}
	if metadata.RunAttempt != strconv.Itoa(selected.ProducerAttempt) {
		return fmt.Errorf("run attempt %q does not match selected producer attempt %d", metadata.RunAttempt, selected.ProducerAttempt)
	}
	expectedAssignments := plan.AssignmentsFor(metadata.Lane, metadata.Shard)
	if !sameAssignments(metadata.Assignments, expectedAssignments) {
		return errors.New("assignments do not match discovered plan")
	}
	lane, shard := plan.CoverageOnlyLaneShard()
	var expectedCoverageOnly []string
	if metadata.Lane == lane && metadata.Shard == shard {
		expectedCoverageOnly = plan.CoverageOnlyPackages()
	}
	if !sameStrings(metadata.CoverageOnly, expectedCoverageOnly) {
		return errors.New("coverage-only package ownership does not match discovered plan")
	}
	if !metadata.CompleteCoverage {
		return fmt.Errorf("incomplete coverage (status=%s)", metadata.Status)
	}
	return nil
}

func readShardFiles(dir string) ([]byte, []byte, error) {
	coverageData, err := readRegularFile(filepath.Join(dir, coverageOutFile))
	if err != nil {
		return nil, nil, fmt.Errorf("read coverage: %w", err)
	}
	if _, err := ParseCoverageProfile(coverageData); err != nil {
		return nil, nil, fmt.Errorf("validate coverage: %w", err)
	}
	streamData, err := readRegularFile(filepath.Join(dir, testResultsFile))
	if err != nil {
		return nil, nil, fmt.Errorf("read go test JSON: %w", err)
	}
	return coverageData, streamData, nil
}

func validateShardJSONForPlan(streamData []byte, metadata ShardMetadata, plan *Plan, seenTests map[string]bool) error {
	result, err := ValidateShardJSON(streamData, metadata.Assignments)
	if err != nil {
		return err
	}
	for key := range result.Terminal {
		if seenTests[key] {
			return fmt.Errorf("duplicate test result across shards: %s", strings.ReplaceAll(key, "\x00", "/"))
		}
		seenTests[key] = true
	}
	return nil
}

func sameStrings(a, b []string) bool {
	left := append([]string(nil), a...)
	right := append([]string(nil), b...)
	sort.Strings(left)
	sort.Strings(right)
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func sameAssignments(a, b []Assignment) bool {
	sortAssignments(a)
	sortAssignments(b)
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}
