package screenshotreport

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/peterjokumsen/ci-reporting/internal/version"
)

var viewerVersionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.-]+)?$`)

// ViewerVersionFileName is included in packaged viewer release assets.
const ViewerVersionFileName = "version.json"

// ViewerVersionInfo describes the released viewer compatibility contract.
type ViewerVersionInfo struct {
	Version               string `json:"version"`
	ManifestSchemaVersion int    `json:"manifestSchemaVersion"`
}

// CheckViewerCompatibility verifies a packaged viewer's version metadata when
// present. Local development builds without version.json remain supported.
func CheckViewerCompatibility(appDir, cliVersion string) error {
	path := filepath.Join(appDir, ViewerVersionFileName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read viewer version metadata: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("viewer version.json must be a regular non-symlink file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read viewer version metadata: %w", err)
	}
	var metadata ViewerVersionInfo
	if err := json.Unmarshal(data, &metadata); err != nil {
		return fmt.Errorf("invalid viewer version metadata: %w", err)
	}
	metadata.Version = strings.TrimSpace(metadata.Version)
	if metadata.Version == "" {
		return errors.New("viewer version.json version must not be empty")
	}
	if !viewerVersionPattern.MatchString(metadata.Version) {
		return errors.New("viewer version.json version must be an exact semantic release tag such as v0.5.0")
	}
	if metadata.ManifestSchemaVersion != SchemaVersion {
		return fmt.Errorf(
			"viewer manifest schema version %d is incompatible with CLI schema version %d",
			metadata.ManifestSchemaVersion,
			SchemaVersion,
		)
	}
	cliMajor, cliOK := version.Major(cliVersion)
	viewerMajor, viewerOK := version.Major(metadata.Version)
	if cliOK && viewerOK && cliMajor != viewerMajor {
		return fmt.Errorf(
			"viewer major version %s is incompatible with CLI major version %s",
			viewerMajor,
			cliMajor,
		)
	}
	return nil
}
