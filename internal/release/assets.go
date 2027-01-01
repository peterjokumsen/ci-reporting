package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	checksumSuffix       = ".sha256"
	sha256DigestPrefix   = "sha256:"
	sha256DigestHexChars = 64

	// Historical source commits through v0.8.0 shipped standalone sonar-local
	// assets and contain this marker; future commits publish four assets.
	standaloneSourceMarkerPath = "scripts/package-sonar-local.sh"
)

// AssetContract identifies the expected immutable release asset set selected
// from verified source provenance at the resolved release commit.
type AssetContract string

const (
	AssetContractLegacy     AssetContract = "legacy"
	AssetContractStandalone AssetContract = "standalone"
)

func (c AssetContract) validate() error {
	switch c {
	case AssetContractLegacy, AssetContractStandalone:
		return nil
	default:
		return fmt.Errorf("unsupported release asset contract %q", c)
	}
}

var sonarLocalPlatforms = []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64"}

func legacyAssetNames(tag string) []string {
	viewer := viewerArchiveName(tag)
	cli := cliArchiveName(tag)
	return []string{viewer, viewer + checksumSuffix, cli, cli + checksumSuffix}
}

func assetNamesForContract(tag string, contract AssetContract) []string {
	names := legacyAssetNames(tag)
	if contract != AssetContractStandalone {
		return names
	}
	for _, platform := range sonarLocalPlatforms {
		archive := sonarLocalArchiveName(tag, platform)
		names = append(names, archive, archive+checksumSuffix)
	}
	return names
}

func assetNames(tag string) []string {
	return assetNamesForContract(tag, AssetContractStandalone)
}

func assetSetForContract(tag string, contract AssetContract) map[string]struct{} {
	names := assetNamesForContract(tag, contract)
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
func sonarLocalArchiveName(tag, platform string) string {
	return "sonar-local-" + tag + "-" + platform + ".tar.gz"
}

func detectLocalAssetContract(tag string, names map[string]struct{}) (AssetContract, error) {
	legacyNames := assetNamesForContract(tag, AssetContractLegacy)
	standaloneNames := assetNamesForContract(tag, AssetContractStandalone)
	allowed := assetSetForContract(tag, AssetContractStandalone)
	if unexpected, ok := firstUnexpectedName(names, allowed); ok {
		return "", fmt.Errorf("unexpected file in staged release assets: %s", unexpected)
	}
	if exactNameSet(names, legacyNames) {
		return AssetContractLegacy, nil
	}
	if exactNameSet(names, standaloneNames) {
		return AssetContractStandalone, nil
	}
	expected := legacyNames
	if hasSonarLocalAssetName(names) {
		expected = standaloneNames
	}
	for _, name := range expected {
		if _, ok := names[name]; !ok {
			return "", fmt.Errorf("missing release asset %s", name)
		}
	}
	return "", errors.New("staged release assets do not match a complete release asset set")
}

func firstUnexpectedName(names, allowed map[string]struct{}) (string, bool) {
	for name := range names {
		if _, ok := allowed[name]; !ok {
			return name, true
		}
	}
	return "", false
}

func exactNameSet(names map[string]struct{}, expected []string) bool {
	if len(names) != len(expected) {
		return false
	}
	for _, name := range expected {
		if _, ok := names[name]; !ok {
			return false
		}
	}
	return true
}

func hasSonarLocalAssetName(names map[string]struct{}) bool {
	for name := range names {
		if strings.HasPrefix(name, "sonar-local-") {
			return true
		}
	}
	return false
}

// LoadAndVerifyLocalAssets reads a complete staged legacy or standalone asset
// set and performs passive checksum, archive, metadata and structure
// verification without executing downloaded binaries.
func LoadAndVerifyLocalAssets(ctx context.Context, tag, dir string) (map[string][]byte, error) {
	files, _, err := loadLocalAssets(ctx, tag, dir)
	return files, err
}

func loadLocalAssets(ctx context.Context, tag, dir string) (map[string][]byte, AssetContract, error) {
	if err := validateTag(tag); err != nil {
		return nil, "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read staged release assets in %s: %w", dir, err)
	}
	names := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			return nil, "", fmt.Errorf("unexpected directory in staged release assets: %s", entry.Name())
		}
		names[entry.Name()] = struct{}{}
	}
	contract, err := detectLocalAssetContract(tag, names)
	if err != nil {
		return nil, "", err
	}
	files, err := loadLocalAssetsForContract(tag, dir, contract)
	if err != nil {
		return nil, "", err
	}
	if err := verifyAssetSetForContract(ctx, tag, contract, files); err != nil {
		return nil, "", err
	}
	return files, contract, nil
}

func loadLocalAssetsForContract(tag, dir string, contract AssetContract) (map[string][]byte, error) {
	if err := validateTag(tag); err != nil {
		return nil, err
	}
	if err := contract.validate(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read staged release assets in %s: %w", dir, err)
	}
	expected := assetSetForContract(tag, contract)
	for _, entry := range entries {
		if entry.IsDir() {
			return nil, fmt.Errorf("unexpected directory in staged release assets: %s", entry.Name())
		}
		if _, ok := expected[entry.Name()]; !ok {
			return nil, fmt.Errorf("unexpected file in staged release assets: %s", entry.Name())
		}
	}
	for name := range expected {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return nil, fmt.Errorf("failed to read staged release asset %s: %w", name, err)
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
	return files, nil
}

func verifyAssetSet(ctx context.Context, tag string, files map[string][]byte) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	names := make(map[string]struct{}, len(files))
	for name := range files {
		names[name] = struct{}{}
	}
	contract, err := detectLocalAssetContract(tag, names)
	if err != nil {
		message := err.Error()
		if strings.HasPrefix(message, "unexpected file in staged release assets: ") {
			return fmt.Errorf("unexpected release asset %s", strings.TrimPrefix(message, "unexpected file in staged release assets: "))
		}
		if strings.HasPrefix(message, "missing release asset") || strings.HasPrefix(message, "unexpected release asset") {
			return err
		}
		return errors.New("unexpected release asset")
	}
	return verifyAssetSetForContract(ctx, tag, contract, files)
}

var verifyAssetArchiveSet = verifyAssetFilesWithScript

func verifyAssetSetForContract(ctx context.Context, tag string, contract AssetContract, files map[string][]byte) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	if err := contract.validate(); err != nil {
		return err
	}
	expected := assetSetForContract(tag, contract)
	for name := range files {
		if _, ok := expected[name]; !ok {
			return fmt.Errorf("unexpected release asset %s", name)
		}
	}
	for _, name := range assetNamesForContract(tag, contract) {
		if _, ok := files[name]; !ok {
			return fmt.Errorf("missing release asset %s", name)
		}
	}
	tempDir, err := os.MkdirTemp("", "ci-release-assets-*")
	if err != nil {
		return fmt.Errorf("create release asset verification directory: %w", err)
	}
	defer os.RemoveAll(tempDir)
	for _, name := range assetNamesForContract(tag, contract) {
		if err := os.WriteFile(filepath.Join(tempDir, name), files[name], 0o644); err != nil {
			return fmt.Errorf("stage release asset %s for verification: %w", name, err)
		}
	}
	return verifyAssetArchiveSet(ctx, tag, contract, tempDir)
}

func sha256Hex(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// VerifyLocalCLIExecution extracts the staged CLI archive through the shared
// hardened verifier and runs its version check in an isolated, credential-free
// temporary environment.
func VerifyLocalCLIExecution(ctx context.Context, tag, dir string) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	archivePath := filepath.Join(dir, cliArchiveName(tag))
	info, err := os.Lstat(archivePath)
	if err != nil {
		return fmt.Errorf("read staged CLI archive for execution test: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("staged CLI archive is not a regular non-symlink file")
	}
	tempDir, err := os.MkdirTemp("", "ci-release-cli-exec-*")
	if err != nil {
		return fmt.Errorf("create isolated CLI verification directory: %w", err)
	}
	defer os.RemoveAll(tempDir)
	if out, err := runArchiveScript(ctx, "extract-cli", tag, dir, tempDir); err != nil {
		return fmt.Errorf("CLI archive %s is invalid: %v (%s)", cliArchiveName(tag), err, strings.TrimSpace(string(out)))
	}
	return runIsolatedCLIVersion(ctx, tag, filepath.Join(tempDir, "ci-report"), tempDir)
}

func runIsolatedCLIVersion(ctx context.Context, tag, binaryPath, workDir string) error {
	execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := exec.CommandContext(execCtx, binaryPath, "version")
	command.Dir = workDir
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + workDir, "TMPDIR=" + workDir, "LC_ALL=C"}
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("executing ci-report version failed: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	got := strings.TrimSpace(string(output))
	want := "ci-report " + tag
	if got != want {
		return fmt.Errorf("ci-release version printed %q, expected %q", got, want)
	}
	return nil
}

// VerifyLocalSonarLocalExecution extracts the host standalone sonar-local
// archive through the shared hardened verifier and runs isolated version/help
// checks without inherited credentials.
func VerifyLocalSonarLocalExecution(ctx context.Context, tag, dir string) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	platform, binaryName, err := localSonarLocalPlatform()
	if err != nil {
		return err
	}
	archivePath := filepath.Join(dir, sonarLocalArchiveName(tag, platform))
	info, err := os.Lstat(archivePath)
	if err != nil {
		return fmt.Errorf("read staged sonar-local archive for execution test: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("staged sonar-local archive is not a regular non-symlink file")
	}
	tempDir, err := os.MkdirTemp("", "ci-release-sonar-local-exec-*")
	if err != nil {
		return fmt.Errorf("create isolated sonar-local verification directory: %w", err)
	}
	defer os.RemoveAll(tempDir)
	if out, err := runArchiveScript(ctx, "extract-sonar-local", tag, dir, tempDir, platform); err != nil {
		return fmt.Errorf("sonar-local archive %s is invalid: %v (%s)", sonarLocalArchiveName(tag, platform), err, strings.TrimSpace(string(out)))
	}
	binaryPath := filepath.Join(tempDir, binaryName)
	if err := runIsolatedSonarLocalCheck(ctx, tag, binaryPath, tempDir); err != nil {
		return err
	}
	return nil
}

func localSonarLocalPlatform() (string, string, error) {
	return sonarLocalPlatformFor(runtime.GOOS, runtime.GOARCH)
}

func sonarLocalPlatformFor(goos, goarch string) (string, string, error) {
	binary := "sonar-local"
	if goos == "windows" {
		binary = "sonar-local.exe"
	}
	switch goos + "/" + goarch {
	case "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64":
		return goos + "-" + goarch, binary, nil
	default:
		return "", "", fmt.Errorf("unsupported sonar-local host platform %s/%s", goos, goarch)
	}
}

func runIsolatedSonarLocalCheck(ctx context.Context, tag, binaryPath, workDir string) error {
	execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + workDir, "TMPDIR=" + workDir, "LC_ALL=C"}
	command := exec.CommandContext(execCtx, binaryPath, "--version")
	command.Dir = workDir
	command.Env = env
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("executing sonar-local --version failed: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	got := strings.TrimSpace(string(output))
	want := "sonar-local " + tag
	if got != want {
		return fmt.Errorf("sonar-local --version printed %q, expected %q", got, want)
	}
	help := exec.CommandContext(execCtx, binaryPath, "--help")
	help.Dir = workDir
	help.Env = env
	helpOutput, helpErr := help.CombinedOutput()
	if helpErr != nil {
		return fmt.Errorf("executing sonar-local --help failed: %w (%s)", helpErr, strings.TrimSpace(string(helpOutput)))
	}
	if !strings.Contains(string(helpOutput), "Usage: sonar-local") {
		return fmt.Errorf("sonar-local --help output is missing usage")
	}
	return nil
}

func groupRemoteAssets(tag string, contract AssetContract, assets []Asset) (map[string][]Asset, error) {
	if err := contract.validate(); err != nil {
		return nil, err
	}
	expected := assetSetForContract(tag, contract)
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

func requireExactRemoteAssets(tag string, contract AssetContract, assets []Asset) (map[string]Asset, error) {
	if err := contract.validate(); err != nil {
		return nil, err
	}
	grouped, err := groupRemoteAssets(tag, contract, assets)
	if err != nil {
		return nil, err
	}
	names := assetNamesForContract(tag, contract)
	exact := make(map[string]Asset, len(names))
	for _, name := range names {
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

type verifiedRemoteAsset struct {
	ID     int64
	SHA256 string
}

type verifiedRemoteAssets map[string]verifiedRemoteAsset

func verifyRemoteAssets(ctx context.Context, client *Client, release *Release, tag string, contract AssetContract, local map[string][]byte, out io.Writer) (verifiedRemoteAssets, error) {
	if release == nil || release.ID <= 0 {
		return nil, errors.New("remote release identity is missing")
	}
	if err := contract.validate(); err != nil {
		return nil, err
	}
	exact, err := requireExactRemoteAssets(tag, contract, release.Assets)
	if err != nil {
		return nil, err
	}
	files, verified, err := downloadRemoteAssetFiles(ctx, client, tag, contract, exact)
	if err != nil {
		return nil, err
	}
	if err := verifyAssetSetForContract(ctx, tag, contract, files); err != nil {
		return nil, err
	}
	if err := compareRemoteAssetsToLocal(tag, contract, files, verified, local); err != nil {
		return nil, err
	}
	logVerifiedRemoteAssets(out, tag, contract, files)
	return verified, nil
}

func downloadRemoteAssetFiles(ctx context.Context, client *Client, tag string, contract AssetContract, exact map[string]Asset) (map[string][]byte, verifiedRemoteAssets, error) {
	files := make(map[string][]byte, len(exact))
	verified := make(verifiedRemoteAssets, len(exact))
	for _, name := range assetNamesForContract(tag, contract) {
		asset := exact[name]
		if err := validateRemoteAssetMetadata(name, asset); err != nil {
			return nil, nil, err
		}
		data, err := downloadAndVerifyRemoteAsset(ctx, client, name, asset)
		if err != nil {
			return nil, nil, err
		}
		files[name] = data
		verified[name] = verifiedRemoteAsset{ID: asset.ID, SHA256: sha256Hex(data)}
	}
	return files, verified, nil
}

func validateRemoteAssetMetadata(name string, asset Asset) error {
	if asset.State != "uploaded" {
		return fmt.Errorf("remote asset %s has state %q, expected uploaded", name, asset.State)
	}
	if asset.Size <= 0 {
		return fmt.Errorf("remote asset %s has invalid size %d", name, asset.Size)
	}
	if !validRemoteAssetDigest(asset.Digest) {
		return fmt.Errorf("remote asset %s has invalid digest %q", name, asset.Digest)
	}
	return nil
}

func validRemoteAssetDigest(digest string) bool {
	if digest == "" {
		return true
	}
	if !strings.HasPrefix(digest, sha256DigestPrefix) || len(digest) != len(sha256DigestPrefix)+sha256DigestHexChars {
		return false
	}
	if digest != strings.ToLower(digest) {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(digest, sha256DigestPrefix))
	return err == nil
}

func downloadAndVerifyRemoteAsset(ctx context.Context, client *Client, name string, asset Asset) ([]byte, error) {
	data, err := client.DownloadAsset(ctx, asset.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to download remote asset %s: %w", name, err)
	}
	if int64(len(data)) != asset.Size {
		return nil, fmt.Errorf("remote asset %s is incomplete: API reports %d bytes, download returned %d", name, asset.Size, len(data))
	}
	if asset.Digest != "" && sha256DigestPrefix+sha256Hex(data) != asset.Digest {
		return nil, fmt.Errorf("remote asset %s content digest does not match GitHub metadata", name)
	}
	return data, nil
}

func compareRemoteAssetsToLocal(tag string, contract AssetContract, files map[string][]byte, verified verifiedRemoteAssets, local map[string][]byte) error {
	if local == nil {
		return nil
	}
	for _, name := range assetNamesForContract(tag, contract) {
		if !bytes.Equal(files[name], local[name]) {
			return fmt.Errorf("remote asset %s (ID %d) does not match the verified staged asset", name, verified[name].ID)
		}
	}
	return nil
}

func logVerifiedRemoteAssets(out io.Writer, tag string, contract AssetContract, files map[string][]byte) {
	if out == nil {
		return
	}
	for _, name := range assetNamesForContract(tag, contract) {
		fmt.Fprintf(out, "Verified remote asset %s (sha256 %s)\n", name, sha256Hex(files[name]))
	}
}

func verifyRemoteAssetSnapshot(expected, actual verifiedRemoteAssets) error {
	for _, name := range assetNamesForSnapshot(expected, actual) {
		expectedAsset, okExpected := expected[name]
		actualAsset, okActual := actual[name]
		if !okExpected || !okActual {
			return fmt.Errorf("remote asset %s identity is missing during final revalidation", name)
		}
		if expectedAsset.ID != actualAsset.ID {
			return fmt.Errorf("remote asset %s changed identity from ID %d to ID %d before final publication", name, expectedAsset.ID, actualAsset.ID)
		}
		if expectedAsset.SHA256 != actualAsset.SHA256 {
			return fmt.Errorf("remote asset %s changed content before final publication", name)
		}
	}
	return nil
}

func assetNamesForSnapshot(expected, actual verifiedRemoteAssets) []string {
	seen := map[string]struct{}{}
	for name := range expected {
		seen[name] = struct{}{}
	}
	for name := range actual {
		seen[name] = struct{}{}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
