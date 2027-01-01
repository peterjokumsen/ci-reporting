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
	"strconv"
	"strings"
)

const (
	checksumSuffix      = ".sha256"
	ciReportBinary      = "ci-report"
	linuxAMD64Platform  = "linux-amd64"
	packagingInputsFile = "packaging-inputs.json"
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

// PackagingInputs is the aggregate manifest staged for tests/scripts.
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
	InputDir        string
	SelectionPath   string
	OutputDir       string
	Tag             string
	ExpectedRunID   string
	ExpectedHeadSHA string
}

// PreparePackagingInputs validates the selected five-platform artifact set
// against authoritative producer metadata and stages it for tests.
func PreparePackagingInputs(options PreparePackagingOptions) error {
	if err := validatePreparePackagingOptions(options); err != nil {
		return err
	}
	selection, err := LoadSelection(options.SelectionPath)
	if err != nil {
		return err
	}
	selected, err := validatePackagingSelection(selection, options)
	if err != nil {
		return err
	}
	dirs, err := mapPackagingDirectories(options.InputDir, selected)
	if err != nil {
		return err
	}
	for _, platform := range SonarLocalPlatforms {
		if err := validatePlatformFiles(dirs[platform], selected[platform], selection, options); err != nil {
			return err
		}
	}
	if err := prepareOutputDir(options.OutputDir); err != nil {
		return err
	}
	for _, platform := range SonarLocalPlatforms {
		archiveName := packagingArchiveName(options.Tag, platform)
		if err := stagePlatformFiles(dirs[platform], options.OutputDir, platform, archiveName); err != nil {
			return err
		}
	}
	return writePackagingManifest(options.OutputDir, selection, options.Tag)
}

func validatePreparePackagingOptions(options PreparePackagingOptions) error {
	if options.InputDir == "" || options.SelectionPath == "" || options.OutputDir == "" || options.Tag == "" {
		return errors.New("input dir, selection path, output dir and tag are required")
	}
	if options.ExpectedRunID == "" || options.ExpectedHeadSHA == "" {
		return errors.New("expected run id and head sha are required")
	}
	return nil
}

func mapPackagingDirectories(inputDir string, selected map[string]SelectionArtifact) (map[string]string, error) {
	expectedByName := map[string]string{}
	for platform, artifact := range selected {
		expectedByName[artifact.Name] = platform
	}
	entries, err := os.ReadDir(inputDir)
	if err != nil {
		return nil, fmt.Errorf("read packaging artifact input directory: %w", err)
	}
	dirs := map[string]string{}
	for _, entry := range entries {
		platform, ok := expectedByName[entry.Name()]
		if !ok || !entry.IsDir() {
			return nil, fmt.Errorf("unexpected packaging artifact directory %q", entry.Name())
		}
		dir := filepath.Join(inputDir, entry.Name())
		info, err := os.Lstat(dir)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unsafe packaging artifact directory %q", entry.Name())
		}
		if _, exists := dirs[platform]; exists {
			return nil, fmt.Errorf("duplicate packaging platform %q", platform)
		}
		dirs[platform] = dir
	}
	if len(dirs) != len(selected) {
		return nil, errors.New("downloaded packaging artifacts are missing or extra")
	}
	return dirs, nil
}

func validatePlatformFiles(dir string, selected SelectionArtifact, selection *Selection, options PreparePackagingOptions) error {
	metadata, err := readPackagingMetadata(filepath.Join(dir, "metadata.json"))
	if err != nil {
		return fmt.Errorf("packaging %s metadata: %w", selected.Platform, err)
	}
	if err := validatePackagingMetadata(metadata, selected, selection, options.Tag); err != nil {
		return fmt.Errorf("packaging %s metadata: %w", selected.Platform, err)
	}
	archiveName := packagingArchiveName(options.Tag, selected.Platform)
	if err := validatePackagingEntries(dir, selected.Platform, archiveName); err != nil {
		return fmt.Errorf("packaging %s: %w", selected.Platform, err)
	}
	if err := validatePackagingChecksum(dir, archiveName); err != nil {
		return fmt.Errorf("packaging %s %s: %w", selected.Platform, archiveName, err)
	}
	return nil
}

func readPackagingMetadata(path string) (PackagingMetadata, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return PackagingMetadata{}, err
	}
	var metadata PackagingMetadata
	if err := validateStrictJSON(data, &metadata); err != nil {
		return metadata, err
	}
	return metadata, nil
}

func packagingArchiveName(tag, platform string) string {
	return "sonar-local-" + tag + "-" + platform + ".tar.gz"
}

func validatePackagingEntries(dir, platform, archiveName string) error {
	expected := map[string]bool{
		"metadata.json":              true,
		archiveName:                  true,
		archiveName + checksumSuffix: true,
	}
	if platform == linuxAMD64Platform {
		expected[ciReportBinary] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !expected[entry.Name()] || entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
			return fmt.Errorf("unexpected entry %q", entry.Name())
		}
	}
	for name := range expected {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing or unsafe entry %q", name)
		}
	}
	return nil
}

func validatePackagingMetadata(metadata PackagingMetadata, selected SelectionArtifact, selection *Selection, tag string) error {
	if metadata.SchemaVersion != 1 {
		return fmt.Errorf("unsupported schemaVersion %d", metadata.SchemaVersion)
	}
	if metadata.HeadSHA != selection.HeadSHA || metadata.RunID != selection.RunID {
		return errors.New("head SHA or run id does not match selection")
	}
	if metadata.RunAttempt != strconv.Itoa(selected.ProducerAttempt) {
		return fmt.Errorf("run attempt %q does not match selected producer attempt %d", metadata.RunAttempt, selected.ProducerAttempt)
	}
	if metadata.Tag != tag || metadata.Platform != selected.Platform {
		return errors.New("tag or platform does not match selection")
	}
	if metadata.IncludesCiReport != (selected.Platform == linuxAMD64Platform) {
		return errors.New("includesCiReport does not match platform")
	}
	return nil
}

func validatePackagingChecksum(dir, archiveName string) error {
	archiveData, err := readRegularFile(filepath.Join(dir, archiveName))
	if err != nil {
		return err
	}
	checksumData, err := readRegularFile(filepath.Join(dir, archiveName+checksumSuffix))
	if err != nil {
		return err
	}
	line := strings.TrimSuffix(strings.ReplaceAll(string(checksumData), "\r\n", "\n"), "\n")
	if strings.Contains(line, "\n") {
		return errors.New("checksum file must contain exactly one line")
	}
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[1] != archiveName {
		return errors.New("checksum must reference the archive name")
	}
	digest := sha256.Sum256(archiveData)
	if fields[0] != hex.EncodeToString(digest[:]) {
		return errors.New("checksum digest does not match archive")
	}
	if archiveName == "" {
		return errors.New("empty archive name")
	}
	return nil
}

func stagePlatformFiles(dir, outputDir, platform, archiveName string) error {
	names := []string{archiveName, archiveName + checksumSuffix}
	if platform == linuxAMD64Platform {
		names = append(names, ciReportBinary)
	}
	for _, name := range names {
		data, err := readRegularFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read verified packaging file %s: %w", name, err)
		}
		if name == ciReportBinary && len(data) == 0 {
			return errors.New("linux-amd64 ci-report must be non-empty")
		}
		mode := os.FileMode(0o644)
		if name == ciReportBinary {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(outputDir, name), data, mode); err != nil {
			return fmt.Errorf("stage packaging file %s: %w", name, err)
		}
	}
	return nil
}

func writePackagingManifest(outputDir string, selection *Selection, tag string) error {
	manifest := PackagingInputs{
		SchemaVersion:    1,
		Tag:              tag,
		HeadSHA:          selection.HeadSHA,
		RunID:            selection.RunID,
		RunAttempt:       strconv.Itoa(selection.RunAttempt),
		Platforms:        append([]string(nil), SonarLocalPlatforms...),
		IncludesCiReport: true,
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(outputDir, packagingInputsFile), append(data, '\n')); err != nil {
		return fmt.Errorf("write packaging inputs manifest: %w", err)
	}
	sort.Strings(manifest.Platforms)
	return nil
}
