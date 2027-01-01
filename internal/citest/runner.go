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
	SchemaVersion    int              `json:"schemaVersion"`
	Lane             string           `json:"lane"`
	Shard            string           `json:"shard"`
	HeadSHA          string           `json:"headSha"`
	RunID            string           `json:"runId"`
	RunAttempt       string           `json:"runAttempt"`
	Assignments      []TestAssignment `json:"assignments"`
	CoverageOnly     []string         `json:"coverageOnlyPackages,omitempty"`
	Status           string           `json:"status"`
	CompleteCoverage bool             `json:"completeCoverage"`
	Errors           []string         `json:"errors,omitempty"`
}

// RunShard executes exactly the tests assigned to one lane shard.
func RunShard(options RunOptions) error {
	if options.RepoRoot == "" {
		options.RepoRoot = "."
	}
	if options.GoCommand == "" {
		options.GoCommand = "go"
	}
	if options.OutputDir == "" {
		return errors.New("output directory is required")
	}
	if options.HeadSHA == "" || options.RunID == "" || options.RunAttempt == "" {
		return errors.New("head sha, run id and run attempt are required")
	}
	partition, err := LoadPartition()
	if err != nil {
		return err
	}
	assignments := partition.AssignmentsFor(options.Lane, options.Shard)
	if len(assignments) == 0 {
		return fmt.Errorf("lane %q shard %q has no assigned tests", options.Lane, options.Shard)
	}
	if entries, err := os.ReadDir(options.OutputDir); err == nil {
		if len(entries) > 0 {
			return fmt.Errorf("output directory %s must be empty", options.OutputDir)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect output directory: %w", err)
	}
	if err := os.MkdirAll(options.OutputDir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	tempDir, err := os.MkdirTemp("", "ci-test-shard-*")
	if err != nil {
		return fmt.Errorf("create shard temp directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	packages := packageSet(assignments)
	coverageLane, coverageShard := partition.CoverageOnlyLaneShard()
	includeCoverageOnly := options.Lane == coverageLane && options.Shard == coverageShard
	coverageOnly := coverageOnlyPackages(partition, includeCoverageOnly)
	for _, pkg := range coverageOnly {
		if !packages[pkg] {
			packages[pkg] = true
		}
	}
	packageList := make([]string, 0, len(packages))
	for pkg := range packages {
		packageList = append(packageList, pkg)
	}
	sort.Strings(packageList)

	quoted := make([]string, len(assignments))
	for index, assignment := range assignments {
		quoted[index] = regexp.QuoteMeta(assignment.Test)
	}
	sort.Strings(quoted)
	filter := "^(" + strings.Join(quoted, "|") + ")$"
	profilePath := filepath.Join(tempDir, "coverage.out")
	jsonPath := filepath.Join(tempDir, "go-test.json")
	packageArgs := make([]string, len(packageList))
	for index, pkg := range packageList {
		packageArgs[index] = "./" + strings.TrimPrefix(filepath.ToSlash(pkg), "./")
	}
	args := []string{
		"test", "-json", "-count=1", "-covermode=atomic",
		"-coverprofile=" + profilePath,
		"-run", filter,
	}
	args = append(args, packageArgs...)
	command := exec.Command(options.GoCommand, args...)
	command.Dir = options.RepoRoot
	jsonFile, err := os.Create(jsonPath)
	if err != nil {
		return fmt.Errorf("create JSON output: %w", err)
	}
	var stderr bytes.Buffer
	command.Stdout = jsonFile
	command.Stderr = &stderr
	command.Env = os.Environ()
	commandErr := command.Run()
	if stderr.Len() > 0 {
		_, _ = os.Stderr.Write(stderr.Bytes())
	}
	if closeErr := jsonFile.Close(); closeErr != nil && commandErr == nil {
		commandErr = closeErr
	}
	jsonData, readErr := os.ReadFile(jsonPath)
	if readErr != nil {
		jsonData = nil
	}

	var errorsList []string
	completeCoverage := true
	var coverageData []byte
	if data, readErr := readRegularFile(profilePath); readErr != nil {
		errorsList = append(errorsList, fmt.Sprintf("shard did not produce complete coverage: %v", readErr))
		completeCoverage = false
	} else if _, parseErr := ParseCoverageProfile(data); parseErr != nil {
		errorsList = append(errorsList, fmt.Sprintf("invalid shard coverage: %v", parseErr))
		completeCoverage = false
	} else {
		coverageData = data
	}

	jsonValid := false
	if readErr != nil || len(jsonData) == 0 {
		errorsList = append(errorsList, "shard did not produce go test JSON output")
		completeCoverage = false
	} else if _, validateErr := ValidateShardJSON(jsonData, assignments); validateErr != nil {
		errorsList = append(errorsList, fmt.Sprintf("shard JSON validation failed: %v", validateErr))
		completeCoverage = false
	} else {
		jsonValid = true
	}
	if commandErr != nil {
		errorsList = append(errorsList, fmt.Sprintf("go test exited with error: %v", commandErr))
	}
	if completeCoverage && len(coverageData) > 0 {
		if err := WriteCoverageProfile(filepath.Join(options.OutputDir, "coverage.out"), coverageData); err != nil {
			return fmt.Errorf("write shard coverage: %w", err)
		}
	}
	if len(jsonData) > 0 {
		if err := writeFileAtomic(filepath.Join(options.OutputDir, "go-test.json"), jsonData); err != nil {
			return fmt.Errorf("write shard go test JSON: %w", err)
		}
	}
	if !jsonValid && len(jsonData) == 0 {
		completeCoverage = false
	}

	status := "passed"
	if len(errorsList) > 0 || !completeCoverage || commandErr != nil {
		status = "failed"
	}
	sort.Strings(errorsList)
	metadata := ShardMetadata{
		SchemaVersion:    1,
		Lane:             options.Lane,
		Shard:            options.Shard,
		HeadSHA:          options.HeadSHA,
		RunID:            options.RunID,
		RunAttempt:       options.RunAttempt,
		Assignments:      assignments,
		CoverageOnly:     coverageOnly,
		Status:           status,
		CompleteCoverage: completeCoverage,
		Errors:           errorsList,
	}
	metadataBytes, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(options.OutputDir, "metadata.json"), append(metadataBytes, '\n')); err != nil {
		return fmt.Errorf("write shard metadata: %w", err)
	}
	if status != "passed" {
		return fmt.Errorf("shard %s/%s failed: %s", options.Lane, options.Shard, strings.Join(errorsList, "; "))
	}
	return nil
}

func packageSet(assignments []TestAssignment) map[string]bool {
	result := map[string]bool{}
	for _, assignment := range assignments {
		result[assignment.Package] = true
	}
	return result
}

func coverageOnlyPackages(partition *Partition, include bool) []string {
	if !include {
		return nil
	}
	result := append([]string(nil), partition.CoverageOnlyPackages...)
	sort.Strings(result)
	return result
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// MergeOptions configures shard evidence aggregation.
type MergeOptions struct {
	InputDir     string
	CoveragePath string
	JSONPath     string
	HeadSHA      string
	RunID        string
	RunAttempt   string
}

// MergeShards validates every expected shard artifact and writes canonical
// coverage and go test JSON outputs only when the complete set is valid.
func MergeShards(options MergeOptions) error {
	if options.InputDir == "" || options.CoveragePath == "" || options.JSONPath == "" {
		return errors.New("input dir, coverage path and JSON path are required")
	}
	if options.HeadSHA == "" || options.RunID == "" || options.RunAttempt == "" {
		return errors.New("expected head sha, run id and run attempt are required")
	}
	partition, err := LoadPartition()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(options.InputDir)
	if err != nil {
		return fmt.Errorf("read shard input directory: %w", err)
	}
	expectedKeys := partition.ShardKeys()
	expectedSet := map[ShardKey]bool{}
	for _, key := range expectedKeys {
		expectedSet[key] = true
	}
	shardDirs := map[ShardKey]string{}
	var problems []string
	for _, entry := range entries {
		path := filepath.Join(options.InputDir, entry.Name())
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			problems = append(problems, fmt.Sprintf("unexpected non-directory shard input %s", entry.Name()))
			continue
		}
		metadata, err := readShardMetadata(filepath.Join(path, "metadata.json"))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s metadata: %v", entry.Name(), err))
			continue
		}
		key := ShardKey{metadata.Lane, metadata.Shard}
		if !expectedSet[key] {
			problems = append(problems, fmt.Sprintf("%s references unexpected shard %s/%s", entry.Name(), metadata.Lane, metadata.Shard))
			continue
		}
		if _, exists := shardDirs[key]; exists {
			problems = append(problems, fmt.Sprintf("duplicate shard artifact %s/%s", metadata.Lane, metadata.Shard))
			continue
		}
		if metadata.HeadSHA != options.HeadSHA || metadata.RunID != options.RunID || metadata.RunAttempt != options.RunAttempt {
			problems = append(problems, fmt.Sprintf("%s provenance mismatch: got sha=%s run=%s attempt=%s", entry.Name(), metadata.HeadSHA, metadata.RunID, metadata.RunAttempt))
			continue
		}
		expectedAssignments := partition.AssignmentsFor(metadata.Lane, metadata.Shard)
		if !sameAssignments(metadata.Assignments, expectedAssignments) {
			problems = append(problems, fmt.Sprintf("%s assignments do not match the partition manifest", entry.Name()))
			continue
		}
		coverageLane, coverageShard := partition.CoverageOnlyLaneShard()
		var expectedCoverageOnly []string
		if metadata.Lane == coverageLane && metadata.Shard == coverageShard {
			expectedCoverageOnly = partition.CoverageOnlyPackages
		}
		if !sameStrings(metadata.CoverageOnly, expectedCoverageOnly) {
			problems = append(problems, fmt.Sprintf("%s coverage-only package ownership does not match the partition manifest", entry.Name()))
			continue
		}
		if !metadata.CompleteCoverage {
			problems = append(problems, fmt.Sprintf("%s has incomplete coverage (status=%s)", entry.Name(), metadata.Status))
			continue
		}
		shardDirs[key] = path
	}
	for _, key := range expectedKeys {
		if _, ok := shardDirs[key]; !ok {
			problems = append(problems, fmt.Sprintf("missing shard artifact %s/%s", key.Lane, key.Shard))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("invalid shard artifacts: %s", strings.Join(problems, "; "))
	}

	var profiles [][]byte
	var streams [][]byte
	seenTests := map[string]bool{}
	for _, key := range expectedKeys {
		dir := shardDirs[key]
		coverageData, err := readRegularFile(filepath.Join(dir, "coverage.out"))
		if err != nil {
			return fmt.Errorf("read %s/%s coverage: %w", key.Lane, key.Shard, err)
		}
		if _, err := ParseCoverageProfile(coverageData); err != nil {
			return fmt.Errorf("validate %s/%s coverage: %w", key.Lane, key.Shard, err)
		}
		profiles = append(profiles, coverageData)
		jsonData, err := readRegularFile(filepath.Join(dir, "go-test.json"))
		if err != nil {
			return fmt.Errorf("read %s/%s go test JSON: %w", key.Lane, key.Shard, err)
		}
		assignments := partition.AssignmentsFor(key.Lane, key.Shard)
		result, err := ValidateShardJSON(jsonData, assignments)
		if err != nil {
			return fmt.Errorf("validate %s/%s go test JSON: %w", key.Lane, key.Shard, err)
		}
		for termKey := range result.Terminal {
			if seenTests[termKey] {
				return fmt.Errorf("duplicate test result across shards: %s", strings.ReplaceAll(termKey, "\x00", "/"))
			}
			seenTests[termKey] = true
		}
		streams = append(streams, jsonData)
	}
	if len(seenTests) != len(partition.Assignments) {
		return fmt.Errorf("merged test results = %d, want %d", len(seenTests), len(partition.Assignments))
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

func readShardMetadata(path string) (ShardMetadata, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return ShardMetadata{}, err
	}
	var metadata ShardMetadata
	if err := validateStrictJSON(data, &metadata); err != nil {
		return ShardMetadata{}, err
	}
	if metadata.SchemaVersion != 1 {
		return ShardMetadata{}, fmt.Errorf("unsupported schemaVersion %d", metadata.SchemaVersion)
	}
	if !lanePattern.MatchString(metadata.Lane) || !shardPattern.MatchString(metadata.Shard) {
		return ShardMetadata{}, fmt.Errorf("invalid lane/shard %q/%q", metadata.Lane, metadata.Shard)
	}
	return metadata, nil
}

func sameStrings(a, b []string) bool {
	aSorted := append([]string(nil), a...)
	bSorted := append([]string(nil), b...)
	sort.Strings(aSorted)
	sort.Strings(bSorted)
	if len(aSorted) != len(bSorted) {
		return false
	}
	for index := range aSorted {
		if aSorted[index] != bSorted[index] {
			return false
		}
	}
	return true
}

func sameAssignments(a, b []TestAssignment) bool {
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
