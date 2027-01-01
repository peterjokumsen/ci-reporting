package citest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PackagingMetadata describes one prebuilt sonar-local platform artifact.
type PackagingMetadata struct {
	SchemaVersion    int    `json:"schemaVersion"`
	HeadSHA          string `json:"headSha"`
	RunID            string `json:"runId"`
	RunAttempt       string `json:"runAttempt"`
	Tag              string `json:"tag"`
	Platform         string `json:"platform"`
	IncludesCiReport bool   `json:"includesCiReport"`
}

// PackagingInputs is the aggregate manifest written for tests/scripts that
// reuse verified prebuilt release packaging artifacts.
type PackagingInputs struct {
	SchemaVersion    int      `json:"schemaVersion"`
	Tag              string   `json:"tag"`
	HeadSHA          string   `json:"headSha"`
	RunID            string   `json:"runId"`
	RunAttempt       string   `json:"runAttempt"`
	Platforms        []string `json:"platforms"`
	IncludesCiReport bool     `json:"includesCiReport"`
}

// PreparePackagingOptions configures validation and staging of prebuilt
// platform packaging artifacts.
type PreparePackagingOptions struct {
	InputDir   string
	OutputDir  string
	Tag        string
	HeadSHA    string
	RunID      string
	RunAttempt string
}

// PreparePackagingInputs validates the complete five-platform artifact set
// against exact commit/run provenance and stages verified files for tests.
func PreparePackagingInputs(options PreparePackagingOptions) error {
	if options.InputDir == "" || options.OutputDir == "" || options.Tag == "" {
		return errors.New("input dir, output dir and tag are required")
	}
	if options.HeadSHA == "" || options.RunID == "" || options.RunAttempt == "" {
		return errors.New("head sha, run id and run attempt are required")
	}
	expectedPlatforms := map[string]bool{}
	for _, platform := range SonarLocalPlatforms {
		expectedPlatforms[platform] = true
	}
	entries, err := os.ReadDir(options.InputDir)
	if err != nil {
		return fmt.Errorf("read packaging artifact input directory: %w", err)
	}
	stagedPlatform := map[string]string{}
	var problems []string
	for _, entry := range entries {
		dir := filepath.Join(options.InputDir, entry.Name())
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			problems = append(problems, fmt.Sprintf("unexpected non-directory packaging input %s", entry.Name()))
			continue
		}
		metadataData, err := readRegularFile(filepath.Join(dir, "metadata.json"))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s metadata: %v", entry.Name(), err))
			continue
		}
		var metadata PackagingMetadata
		if err := validateStrictJSON(metadataData, &metadata); err != nil {
			problems = append(problems, fmt.Sprintf("%s metadata: %v", entry.Name(), err))
			continue
		}
		if err := validatePackagingMetadata(metadata, options); err != nil {
			problems = append(problems, fmt.Sprintf("%s metadata: %v", entry.Name(), err))
			continue
		}
		if !expectedPlatforms[metadata.Platform] {
			problems = append(problems, fmt.Sprintf("%s has unsupported platform %q", entry.Name(), metadata.Platform))
			continue
		}
		if _, exists := stagedPlatform[metadata.Platform]; exists {
			problems = append(problems, fmt.Sprintf("duplicate packaging platform %s", metadata.Platform))
			continue
		}
		archiveName := "sonar-local-" + options.Tag + "-" + metadata.Platform + ".tar.gz"
		expectedFiles := map[string]bool{
			"metadata.json":         true,
			archiveName:             true,
			archiveName + ".sha256": true,
		}
		if metadata.Platform == "linux-amd64" {
			if !metadata.IncludesCiReport {
				problems = append(problems, "linux-amd64 must include the versioned ci-report binary")
				continue
			}
			expectedFiles["ci-report"] = true
		} else if metadata.IncludesCiReport {
			problems = append(problems, fmt.Sprintf("%s must not include ci-report", metadata.Platform))
			continue
		}
		children, err := os.ReadDir(dir)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s entries: %v", entry.Name(), err))
			continue
		}
		for _, child := range children {
			if !expectedFiles[child.Name()] || child.Type()&os.ModeSymlink != 0 || child.IsDir() {
				problems = append(problems, fmt.Sprintf("%s has unexpected entry %s", entry.Name(), child.Name()))
			}
		}
		if err := validatePackagingChecksum(dir, archiveName); err != nil {
			problems = append(problems, fmt.Sprintf("%s %s: %v", entry.Name(), archiveName, err))
			continue
		}
		if metadata.Platform == "linux-amd64" {
			info, err := os.Lstat(filepath.Join(dir, "ci-report"))
			if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 || info.Size() == 0 {
				problems = append(problems, "linux-amd64 ci-report must be a non-empty executable regular file")
				continue
			}
		}
		stagedPlatform[metadata.Platform] = dir
	}
	for _, platform := range SonarLocalPlatforms {
		if _, ok := stagedPlatform[platform]; !ok {
			problems = append(problems, fmt.Sprintf("missing packaging platform %s", platform))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("invalid packaging inputs: %s", strings.Join(problems, "; "))
	}
	if entries, err := os.ReadDir(options.OutputDir); err == nil {
		if len(entries) > 0 {
			return fmt.Errorf("packaging output directory %s must be empty", options.OutputDir)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect packaging output directory: %w", err)
	}
	if err := os.MkdirAll(options.OutputDir, 0o755); err != nil {
		return fmt.Errorf("create packaging output directory: %w", err)
	}
	for _, platform := range SonarLocalPlatforms {
		dir := stagedPlatform[platform]
		archiveName := "sonar-local-" + options.Tag + "-" + platform + ".tar.gz"
		names := []string{archiveName, archiveName + ".sha256"}
		if platform == "linux-amd64" {
			names = append(names, "ci-report")
		}
		for _, name := range names {
			data, err := readRegularFile(filepath.Join(dir, name))
			if err != nil {
				return fmt.Errorf("read verified packaging file %s/%s: %w", platform, name, err)
			}
			mode := os.FileMode(0o644)
			if name == "ci-report" {
				mode = 0o755
			}
			if err := os.WriteFile(filepath.Join(options.OutputDir, name), data, mode); err != nil {
				return fmt.Errorf("stage packaging file %s/%s: %w", platform, name, err)
			}
		}
	}
	manifest := PackagingInputs{
		SchemaVersion:    1,
		Tag:              options.Tag,
		HeadSHA:          options.HeadSHA,
		RunID:            options.RunID,
		RunAttempt:       options.RunAttempt,
		Platforms:        append([]string(nil), SonarLocalPlatforms...),
		IncludesCiReport: true,
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(options.OutputDir, "packaging-inputs.json"), append(data, '\n')); err != nil {
		return fmt.Errorf("write packaging inputs manifest: %w", err)
	}
	return nil
}

func validatePackagingMetadata(metadata PackagingMetadata, options PreparePackagingOptions) error {
	if metadata.SchemaVersion != 1 {
		return fmt.Errorf("unsupported schemaVersion %d", metadata.SchemaVersion)
	}
	if metadata.HeadSHA != options.HeadSHA {
		return fmt.Errorf("headSha %q does not match expected %q", metadata.HeadSHA, options.HeadSHA)
	}
	if metadata.RunID != options.RunID {
		return fmt.Errorf("runId %q does not match expected %q", metadata.RunID, options.RunID)
	}
	if metadata.RunAttempt != options.RunAttempt {
		return fmt.Errorf("runAttempt %q does not match expected %q", metadata.RunAttempt, options.RunAttempt)
	}
	if metadata.Tag != options.Tag {
		return fmt.Errorf("tag %q does not match expected %q", metadata.Tag, options.Tag)
	}
	return nil
}

func validatePackagingChecksum(dir, archiveName string) error {
	archiveData, err := readRegularFile(filepath.Join(dir, archiveName))
	if err != nil {
		return err
	}
	checksumData, err := readRegularFile(filepath.Join(dir, archiveName+".sha256"))
	if err != nil {
		return err
	}
	line := strings.TrimSuffix(strings.ReplaceAll(string(checksumData), "\r\n", "\n"), "\n")
	if strings.Contains(line, "\n") {
		return errors.New("checksum file must contain exactly one line")
	}
	fields := strings.Fields(line)
	if len(fields) != 2 {
		return errors.New("checksum file must contain '<sha256>  <filename>'")
	}
	if fields[1] != archiveName {
		return fmt.Errorf("checksum references %q, expected %q", fields[1], archiveName)
	}
	digest := sha256.Sum256(archiveData)
	if fields[0] != hex.EncodeToString(digest[:]) {
		return errors.New("checksum digest does not match archive")
	}
	return nil
}
