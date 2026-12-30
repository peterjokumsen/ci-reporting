package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const checksumSuffix = ".sha256"

const (
	maxArchiveEntries    = 10000
	maxArchiveEntryBytes = int64(128 << 20)
	maxArchiveTotalBytes = int64(256 << 20)
)

type archiveLimits struct {
	maxEntries    int
	maxEntryBytes int64
	maxTotalBytes int64
}

var defaultArchiveLimits = archiveLimits{
	maxEntries:    maxArchiveEntries,
	maxEntryBytes: maxArchiveEntryBytes,
	maxTotalBytes: maxArchiveTotalBytes,
}

var checksumDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func assetNames(tag string) []string {
	viewer := viewerArchiveName(tag)
	cli := cliArchiveName(tag)
	return []string{viewer, viewer + checksumSuffix, cli, cli + checksumSuffix}
}

func assetSet(tag string) map[string]struct{} {
	names := assetNames(tag)
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}
	return set
}

func viewerArchiveName(tag string) string { return "ci-report-viewer-" + tag + ".tar.gz" }
func cliArchiveName(tag string) string {
	return "ci-report-cli-" + tag + "-linux-amd64.tar.gz"
}

// LoadAndVerifyLocalAssets reads the four required staged assets and verifies
// checksums, archive contents, viewer metadata and executable CLI version
// before any remote mutation is attempted.
func LoadAndVerifyLocalAssets(ctx context.Context, tag, dir string) (map[string][]byte, error) {
	if err := validateTag(tag); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read staged release assets in %s: %w", dir, err)
	}
	expected := assetSet(tag)
	for _, entry := range entries {
		if entry.IsDir() {
			return nil, fmt.Errorf("unexpected directory in staged release assets: %s", entry.Name())
		}
		if _, ok := expected[entry.Name()]; !ok {
			return nil, fmt.Errorf("unexpected file in staged release assets: %s", entry.Name())
		}
	}
	files := make(map[string][]byte, len(expected))
	for name := range expected {
		assetPath := filepath.Join(dir, name)
		info, err := os.Lstat(assetPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read staged release asset %s: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("staged release asset %s is not a regular non-symlink file", name)
		}
		data, err := os.ReadFile(assetPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read staged release asset %s: %w", name, err)
		}
		files[name] = data
	}
	if err := verifyAssetSet(ctx, tag, files); err != nil {
		return nil, err
	}
	return files, nil
}

func verifyAssetSet(ctx context.Context, tag string, files map[string][]byte) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	expected := assetSet(tag)
	for name := range files {
		if _, ok := expected[name]; !ok {
			return fmt.Errorf("unexpected release asset %s", name)
		}
	}
	for _, name := range assetNames(tag) {
		if _, ok := files[name]; !ok {
			return fmt.Errorf("missing release asset %s", name)
		}
	}
	verifyChecksum := func(archive string) error {
		digest, err := parseChecksumFile(files[archive+checksumSuffix], archive)
		if err != nil {
			return fmt.Errorf("invalid checksum file for %s: %w", archive, err)
		}
		actual := sha256Hex(files[archive])
		if digest != actual {
			return fmt.Errorf("checksum mismatch for %s: checksum file declares %s, archive is %s", archive, digest, actual)
		}
		return nil
	}
	viewer := viewerArchiveName(tag)
	if err := verifyChecksum(viewer); err != nil {
		return err
	}
	cli := cliArchiveName(tag)
	if err := verifyChecksum(cli); err != nil {
		return err
	}
	if err := verifyViewerArchive(tag, files[viewer]); err != nil {
		return fmt.Errorf("viewer archive %s is invalid: %w", viewer, err)
	}
	if err := verifyCLIArchive(ctx, tag, files[cli]); err != nil {
		return fmt.Errorf("CLI archive %s is invalid: %w", cli, err)
	}
	return nil
}

func sha256Hex(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func parseChecksumFile(data []byte, assetName string) (string, error) {
	content := strings.TrimSpace(string(data))
	if content == "" {
		return "", errors.New("checksum file is empty")
	}
	lines := strings.Split(content, "\n")
	if len(lines) != 1 {
		return "", fmt.Errorf("expected exactly one checksum line, found %d", len(lines))
	}
	fields := strings.Fields(lines[0])
	if len(fields) != 2 {
		return "", fmt.Errorf("expected '<sha256>  <filename>', found %d fields", len(fields))
	}
	digest := fields[0]
	if !checksumDigestPattern.MatchString(digest) {
		return "", fmt.Errorf("invalid SHA-256 digest %q", digest)
	}
	filename := strings.TrimPrefix(fields[1], "*")
	if filename != assetName {
		return "", fmt.Errorf("checksum references %q, expected %q", filename, assetName)
	}
	return digest, nil
}

type archiveEntry struct {
	Data []byte
	Mode fs.FileMode
	Type byte
}

func readTarGzArchive(data []byte) (map[string]archiveEntry, error) {
	return readTarGzArchiveWithLimits(data, defaultArchiveLimits)
}

func readTarGzArchiveWithLimits(data []byte, limits archiveLimits) (map[string]archiveEntry, error) {
	limits = archiveLimitsWithDefaults(limits)
	gzipReader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("opening gzip stream: %w", err)
	}
	defer gzipReader.Close()
	tarReader := tar.NewReader(gzipReader)
	state := &archiveState{
		limits:  limits,
		entries: map[string]archiveEntry{},
		seen:    map[string]struct{}{},
	}
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			return state.entries, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading tar entry: %w", err)
		}
		if err := state.addEntry(header, tarReader); err != nil {
			return nil, err
		}
	}
}

func archiveLimitsWithDefaults(limits archiveLimits) archiveLimits {
	if limits.maxEntries <= 0 {
		limits.maxEntries = maxArchiveEntries
	}
	if limits.maxEntryBytes <= 0 {
		limits.maxEntryBytes = maxArchiveEntryBytes
	}
	if limits.maxTotalBytes <= 0 {
		limits.maxTotalBytes = maxArchiveTotalBytes
	}
	return limits
}

type archiveState struct {
	limits  archiveLimits
	entries map[string]archiveEntry
	seen    map[string]struct{}
	total   int64
	count   int
}

func (s *archiveState) addEntry(header *tar.Header, reader io.Reader) error {
	s.count++
	if s.count > s.limits.maxEntries {
		return fmt.Errorf("archive exceeds %d entries", s.limits.maxEntries)
	}
	clean, err := cleanArchiveName(header.Name)
	if err != nil {
		return err
	}
	if clean == "." {
		return nil
	}
	if _, exists := s.seen[clean]; exists {
		return fmt.Errorf("duplicate archive entry %s", clean)
	}
	s.seen[clean] = struct{}{}
	switch header.Typeflag {
	case tar.TypeDir:
		return nil
	case tar.TypeReg, tar.TypeRegA:
		return s.addRegularEntry(header, clean, reader)
	default:
		return fmt.Errorf("unsupported archive entry type %d for %s", header.Typeflag, clean)
	}
}

func (s *archiveState) addRegularEntry(header *tar.Header, clean string, reader io.Reader) error {
	if header.Size < 0 {
		return fmt.Errorf("archive entry %s has invalid size", clean)
	}
	if header.Size > s.limits.maxEntryBytes {
		return fmt.Errorf("archive entry %s exceeds %d bytes", clean, s.limits.maxEntryBytes)
	}
	remaining := s.limits.maxTotalBytes - s.total
	if header.Size > remaining {
		return fmt.Errorf("archive exceeds %d bytes total", s.limits.maxTotalBytes)
	}
	limit := min(s.limits.maxEntryBytes, remaining)
	content, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return fmt.Errorf("reading archive entry %s: %w", clean, err)
	}
	if int64(len(content)) > limit {
		return fmt.Errorf("archive entry %s exceeds extraction limit", clean)
	}
	if int64(len(content)) != header.Size {
		return fmt.Errorf("archive entry %s is truncated or exceeds declared size", clean)
	}
	s.total += int64(len(content))
	s.entries[clean] = archiveEntry{Data: content, Mode: header.FileInfo().Mode(), Type: header.Typeflag}
	return nil
}

func cleanArchiveName(name string) (string, error) {
	if strings.TrimSpace(name) == "" || strings.ContainsRune(name, '\x00') || strings.ContainsRune(name, '\\') {
		return "", fmt.Errorf("unsafe archive entry name %q", name)
	}
	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("absolute archive entry path is not allowed: %q", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." {
			return "", fmt.Errorf("path traversal in archive entry %q", name)
		}
	}
	return path.Clean(name), nil
}

func verifyViewerArchive(tag string, data []byte) error {
	entries, err := readTarGzArchive(data)
	if err != nil {
		return err
	}
	index, ok := entries["index.html"]
	if !ok {
		return errors.New("archive is missing index.html")
	}
	if len(index.Data) == 0 {
		return errors.New("archive has an empty index.html")
	}
	metadataEntry, ok := entries["version.json"]
	if !ok {
		return errors.New("archive is missing version.json")
	}
	var metadata struct {
		Version               string `json:"version"`
		ManifestSchemaVersion int    `json:"manifestSchemaVersion"`
	}
	if err := json.Unmarshal(metadataEntry.Data, &metadata); err != nil {
		return fmt.Errorf("version.json is not valid JSON: %w", err)
	}
	if metadata.Version != tag {
		return fmt.Errorf("version.json version %q does not match release tag %s", metadata.Version, tag)
	}
	if metadata.ManifestSchemaVersion != 1 {
		return fmt.Errorf("version.json manifestSchemaVersion is %d, expected 1", metadata.ManifestSchemaVersion)
	}
	return nil
}

func verifyCLIArchive(ctx context.Context, tag string, data []byte) error {
	entries, err := readTarGzArchive(data)
	if err != nil {
		return err
	}
	if len(entries) != 1 {
		return fmt.Errorf("CLI archive must contain only ci-report (found %d file entries)", len(entries))
	}
	binary, ok := entries["ci-report"]
	if !ok {
		return errors.New("archive is missing ci-report executable")
	}
	if binary.Mode.Perm()&0o111 == 0 {
		return errors.New("ci-report entry is not executable")
	}
	tempDir, err := os.MkdirTemp("", "ci-release-verify-*")
	if err != nil {
		return fmt.Errorf("creating temporary verification directory: %w", err)
	}
	defer os.RemoveAll(tempDir)
	binaryPath := filepath.Join(tempDir, "ci-report")
	if err := os.WriteFile(binaryPath, binary.Data, 0o700); err != nil {
		return fmt.Errorf("writing temporary ci-report executable: %w", err)
	}
	execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(execCtx, binaryPath, "version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("executing ci-report version failed: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	got := strings.TrimSpace(string(output))
	want := "ci-report " + tag
	if got != want {
		return fmt.Errorf("ci-report version printed %q, expected %q", got, want)
	}
	return nil
}

func groupRemoteAssets(tag string, assets []Asset) (map[string][]Asset, error) {
	expected := assetSet(tag)
	grouped := make(map[string][]Asset, len(expected))
	for _, asset := range assets {
		if asset.ID <= 0 {
			return nil, fmt.Errorf("remote asset %q has invalid ID %d", asset.Name, asset.ID)
		}
		if _, ok := expected[asset.Name]; !ok {
			return nil, fmt.Errorf("remote release has unexpected asset %q", asset.Name)
		}
		grouped[asset.Name] = append(grouped[asset.Name], asset)
	}
	return grouped, nil
}

func requireExactRemoteAssets(tag string, assets []Asset) (map[string]Asset, error) {
	grouped, err := groupRemoteAssets(tag, assets)
	if err != nil {
		return nil, err
	}
	exact := make(map[string]Asset, len(assetNames(tag)))
	for _, name := range assetNames(tag) {
		group := grouped[name]
		switch len(group) {
		case 0:
			return nil, fmt.Errorf("remote release is missing required asset %s", name)
		case 1:
			exact[name] = group[0]
		default:
			ids := make([]string, 0, len(group))
			for _, asset := range group {
				ids = append(ids, fmt.Sprintf("%d", asset.ID))
			}
			return nil, fmt.Errorf("remote release has duplicate asset %s (IDs %s)", name, strings.Join(ids, ", "))
		}
	}
	return exact, nil
}

func verifyRemoteAssets(ctx context.Context, client *Client, release *Release, tag string, out io.Writer) error {
	exact, err := requireExactRemoteAssets(tag, release.Assets)
	if err != nil {
		return err
	}
	files := make(map[string][]byte, len(exact))
	for _, name := range assetNames(tag) {
		asset := exact[name]
		if asset.State != "" && asset.State != "uploaded" {
			return fmt.Errorf("remote asset %s has state %q, expected uploaded", name, asset.State)
		}
		data, err := client.DownloadAsset(ctx, asset.ID)
		if err != nil {
			return fmt.Errorf("failed to download remote asset %s: %w", name, err)
		}
		if asset.Size > 0 && int64(len(data)) != asset.Size {
			return fmt.Errorf("remote asset %s is incomplete: API reports %d bytes, download returned %d", name, asset.Size, len(data))
		}
		files[name] = data
	}
	if err := verifyAssetSet(ctx, tag, files); err != nil {
		return err
	}
	if out != nil {
		for _, name := range assetNames(tag) {
			fmt.Fprintf(out, "Verified remote asset %s (sha256 %s)\n", name, sha256Hex(files[name]))
		}
	}
	return nil
}
