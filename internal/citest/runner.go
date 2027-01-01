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
	FailedPackages   []string         `json:"failedPackages,omitempty"`
	Errors           []string         `json:"errors,omitempty"`
}

type packageRunResult struct {
	pkg         string
	tests       []string
	profilePath string
	jsonData    []byte
	commandErr  error
	err         error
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

	byPackage := map[string][]string{}
	for _, assignment := range assignments {
		byPackage[assignment.Package] = append(byPackage[assignment.Package], assignment.Test)
	}
	packages := make([]string, 0, len(byPackage))
	for pkg := range byPackage {
		packages = append(packages, pkg)
	}
	sort.Strings(packages)

	var results []packageRunResult
	var errorsList []string
	coverageLane, coverageShard := partition.CoverageOnlyLaneShard()
	includeCoverageOnly := options.Lane == coverageLane && options.Shard == coverageShard
	if includeCoverageOnly {
		for _, pkg := range partition.CoverageOnlyPackages {
			profilePath := filepath.Join(tempDir, "coverage-only-"+regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(pkg, "_")+".out")
			commandErr, err := runCoverageOnlyPackage(options, pkg, profilePath)
			result := packageRunResult{pkg: pkg, profilePath: profilePath, commandErr: commandErr, err: err}
			if err != nil {
				errorsList = append(errorsList, err.Error())
			}
			results = append(results, result)
		}
	}
	for index, pkg := range packages {
		tests := append([]string(nil), byPackage[pkg]...)
		sort.Strings(tests)
		safeName := fmt.Sprintf("pkg-%02d-%s", index, regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(pkg, "_"))
		profilePath := filepath.Join(tempDir, safeName+".cover.out")
		jsonPath := filepath.Join(tempDir, safeName+".json")
		result := packageRunResult{pkg: pkg, tests: tests, profilePath: profilePath}
		result.commandErr, result.jsonData, result.err = runPackageTests(options, pkg, tests, profilePath, jsonPath)
		if result.err != nil {
			errorsList = append(errorsList, result.err.Error())
		}
		results = append(results, result)
	}

	completeCoverage := true
	var profilePaths []string
	var streams [][]byte
	var failedPackages []string
	streamResults := 0
	for _, result := range results {
		if result.commandErr != nil || result.err != nil {
			failedPackages = append(failedPackages, result.pkg)
			if result.err != nil {
				failedPackages[len(failedPackages)-1] += ": " + result.err.Error()
			} else {
				failedPackages[len(failedPackages)-1] += ": " + result.commandErr.Error()
			}
		}
		profileExists := false
		if _, statErr := os.Lstat(result.profilePath); statErr == nil {
			profileExists = true
			profileData, readErr := readRegularFile(result.profilePath)
			if readErr != nil {
				errorsList = append(errorsList, fmt.Sprintf("%s coverage: %v", result.pkg, readErr))
				completeCoverage = false
			} else if _, parseErr := ParseCoverageProfile(profileData); parseErr != nil {
				errorsList = append(errorsList, fmt.Sprintf("%s coverage: %v", result.pkg, parseErr))
				completeCoverage = false
			} else {
				profilePaths = append(profilePaths, result.profilePath)
			}
		} else {
			errorsList = append(errorsList, fmt.Sprintf("%s did not produce coverage output", result.pkg))
			completeCoverage = false
		}
		_ = profileExists
		if len(result.tests) == 0 {
			continue
		}
		streamResults++
		if len(result.jsonData) > 0 {
			streams = append(streams, result.jsonData)
		} else {
			errorsList = append(errorsList, fmt.Sprintf("%s did not produce go test JSON output", result.pkg))
			completeCoverage = false
		}
	}

	if completeCoverage && len(profilePaths) == len(results) {
		merged, mergeErr := MergeCoverageFiles(profilePaths)
		if mergeErr != nil {
			errorsList = append(errorsList, fmt.Sprintf("merge shard coverage: %v", mergeErr))
			completeCoverage = false
		} else if err := WriteCoverageProfile(filepath.Join(options.OutputDir, "coverage.out"), merged); err != nil {
			return fmt.Errorf("write shard coverage: %w", err)
		}
	} else {
		completeCoverage = false
	}

	var mergedJSON []byte
	if len(streams) == streamResults {
		mergedJSON, err = MergeGoTestJSONStreams(streams)
		if err != nil {
			errorsList = append(errorsList, fmt.Sprintf("merge shard go test JSON: %v", err))
		}
	}
	if len(mergedJSON) > 0 {
		if err := writeFileAtomic(filepath.Join(options.OutputDir, "go-test.json"), mergedJSON); err != nil {
			return fmt.Errorf("write shard go test JSON: %w", err)
		}
	}

	status := "passed"
	if len(failedPackages) > 0 || len(errorsList) > 0 || !completeCoverage || len(mergedJSON) == 0 {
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
		CoverageOnly:     coverageOnlyPackages(partition, includeCoverageOnly),
		Status:           status,
		CompleteCoverage: completeCoverage,
		FailedPackages:   failedPackages,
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
		return fmt.Errorf("shard %s/%s failed: %s", options.Lane, options.Shard, strings.Join(append(failedPackages, errorsList...), "; "))
	}
	return nil
}

func coverageOnlyPackages(partition *Partition, include bool) []string {
	if !include {
		return nil
	}
	result := append([]string(nil), partition.CoverageOnlyPackages...)
	sort.Strings(result)
	return result
}

func runCoverageOnlyPackage(options RunOptions, pkg, profilePath string) (error, error) {
	packageArgument := "./" + strings.TrimPrefix(filepath.ToSlash(pkg), "./")
	command := exec.Command(options.GoCommand, "test", "-count=1", "-covermode=atomic", "-run", "^$", "-coverprofile="+profilePath, packageArgument)
	command.Dir = options.RepoRoot
	command.Env = os.Environ()
	var stderr bytes.Buffer
	command.Stderr = &stderr
	commandErr := command.Run()
	if stderr.Len() > 0 {
		_, _ = os.Stderr.Write(stderr.Bytes())
	}
	if commandErr != nil {
		return commandErr, fmt.Errorf("%s coverage-only instrumentation failed: %w", pkg, commandErr)
	}
	if _, err := os.Lstat(profilePath); err != nil {
		return commandErr, fmt.Errorf("%s did not produce coverage-only output", pkg)
	}
	return commandErr, nil
}

func runPackageTests(options RunOptions, pkg string, tests []string, profilePath, jsonPath string) (error, []byte, error) {
	quoted := make([]string, len(tests))
	for index, name := range tests {
		quoted[index] = regexp.QuoteMeta(name)
	}
	filter := "^(" + strings.Join(quoted, "|") + ")$"
	packageArgument := "./" + strings.TrimPrefix(filepath.ToSlash(pkg), "./")
	args := []string{
		"test", "-json", "-count=1", "-covermode=atomic",
		"-coverprofile=" + profilePath,
		"-run", filter,
		packageArgument,
	}
	command := exec.Command(options.GoCommand, args...)
	command.Dir = options.RepoRoot
	jsonFile, err := os.Create(jsonPath)
	if err != nil {
		return nil, nil, fmt.Errorf("create JSON output: %w", err)
	}
	defer jsonFile.Close()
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
		return commandErr, nil, fmt.Errorf("read JSON output: %w", readErr)
	}
	if _, err := ValidateGoTestJSONStream(jsonData); err != nil {
		return commandErr, jsonData, fmt.Errorf("invalid go test JSON output: %w", err)
	}
	expected := make([]TestAssignment, 0, len(tests))
	for _, test := range tests {
		expected = append(expected, TestAssignment{Package: pkg, Test: test})
	}
	if _, err := ValidateShardJSON(jsonData, expected); err != nil {
		return commandErr, jsonData, fmt.Errorf("partition validation failed: %w", err)
	}
	return commandErr, jsonData, nil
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
		expectedCoverageOnly := metadata.Lane == coverageLane && metadata.Shard == coverageShard
		if expectedCoverageOnly != (len(metadata.CoverageOnly) == len(partition.CoverageOnlyPackages)) || (expectedCoverageOnly && !sameStrings(metadata.CoverageOnly, partition.CoverageOnlyPackages)) {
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
