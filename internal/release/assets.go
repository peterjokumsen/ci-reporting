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
	"sort"
	"strings"
	"time"
)

const (
	checksumSuffix       = ".sha256"
	sha256DigestPrefix   = "sha256:"
	sha256DigestHexChars = 64
)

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

// LoadAndVerifyLocalAssets reads the four required staged assets and performs
// passive checksum, archive, metadata and structure verification without
// executing downloaded binaries. Execution verification is isolated separately
// by VerifyLocalCLIExecution.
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
	tempDir, err := os.MkdirTemp("", "ci-release-assets-*")
	if err != nil {
		return fmt.Errorf("create release asset verification directory: %w", err)
	}
	defer os.RemoveAll(tempDir)
	for _, name := range assetNames(tag) {
		if err := os.WriteFile(filepath.Join(tempDir, name), files[name], 0o644); err != nil {
			return fmt.Errorf("stage release asset %s for verification: %w", name, err)
		}
	}
	return verifyAssetFilesWithScript(ctx, tag, tempDir)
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

type verifiedRemoteAsset struct {
	ID     int64
	SHA256 string
}

type verifiedRemoteAssets map[string]verifiedRemoteAsset

func verifyRemoteAssets(ctx context.Context, client *Client, release *Release, tag string, local map[string][]byte, out io.Writer) (verifiedRemoteAssets, error) {
	if release == nil || release.ID <= 0 {
		return nil, errors.New("remote release identity is missing")
	}
	exact, err := requireExactRemoteAssets(tag, release.Assets)
	if err != nil {
		return nil, err
	}
	files, verified, err := downloadRemoteAssetFiles(ctx, client, tag, exact)
	if err != nil {
		return nil, err
	}
	if err := verifyAssetSet(ctx, tag, files); err != nil {
		return nil, err
	}
	if err := compareRemoteAssetsToLocal(tag, files, verified, local); err != nil {
		return nil, err
	}
	logVerifiedRemoteAssets(out, tag, files)
	return verified, nil
}

func downloadRemoteAssetFiles(ctx context.Context, client *Client, tag string, exact map[string]Asset) (map[string][]byte, verifiedRemoteAssets, error) {
	files := make(map[string][]byte, len(exact))
	verified := make(verifiedRemoteAssets, len(exact))
	for _, name := range assetNames(tag) {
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

func compareRemoteAssetsToLocal(tag string, files map[string][]byte, verified verifiedRemoteAssets, local map[string][]byte) error {
	if local == nil {
		return nil
	}
	for _, name := range assetNames(tag) {
		if !bytes.Equal(files[name], local[name]) {
			return fmt.Errorf("remote asset %s (ID %d) does not match the verified staged asset", name, verified[name].ID)
		}
	}
	return nil
}

func logVerifiedRemoteAssets(out io.Writer, tag string, files map[string][]byte) {
	if out == nil {
		return
	}
	for _, name := range assetNames(tag) {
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
