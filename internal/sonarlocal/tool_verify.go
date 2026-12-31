package sonarlocal

import (
	"archive/zip"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const maxScannerArchiveEntries = 10000

type scannerArchiveIndex struct {
	files map[string]*zip.File
	dirs  map[string]bool
}

func scannerArchiveEntryPath(entry *zip.File) (string, error) {
	raw := entry.Name
	mode := entry.Mode()
	if mode&os.ModeSymlink != 0 || (!mode.IsRegular() && !mode.IsDir()) {
		return "", fmt.Errorf("scanner archive contains unsupported entry %q", raw)
	}
	name := raw
	if entry.FileInfo().IsDir() {
		name = strings.TrimSuffix(name, "/")
	}
	if name == "" || strings.ContainsRune(name, '\x00') || strings.Contains(name, "\\") ||
		strings.HasPrefix(name, "/") || hasParentSegment(name) {
		return "", fmt.Errorf("scanner archive contains unsafe path %q", raw)
	}
	cleaned := path.Clean(name)
	if cleaned != name || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("scanner archive contains unsafe path %q", raw)
	}
	return cleaned, nil
}

func indexScannerArchive(reader *zip.Reader) (scannerArchiveIndex, error) {
	if len(reader.File) == 0 || len(reader.File) > maxScannerArchiveEntries {
		return scannerArchiveIndex{}, errors.New("scanner archive has an invalid number of entries")
	}
	index := scannerArchiveIndex{files: map[string]*zip.File{}, dirs: map[string]bool{}}
	var total uint64
	for _, entry := range reader.File {
		name, err := scannerArchiveEntryPath(entry)
		if err != nil {
			return scannerArchiveIndex{}, err
		}
		total += entry.UncompressedSize64
		if total > maxScannerUncompressedBytes {
			return scannerArchiveIndex{}, errors.New("scanner archive exceeds uncompressed size limit")
		}
		if entry.FileInfo().IsDir() {
			if _, exists := index.files[name]; exists || index.dirs[name] {
				return scannerArchiveIndex{}, fmt.Errorf("scanner archive contains duplicate or conflicting path %q", name)
			}
			index.dirs[name] = true
			continue
		}
		if _, exists := index.files[name]; exists || index.dirs[name] {
			return scannerArchiveIndex{}, fmt.Errorf("scanner archive contains duplicate or conflicting path %q", name)
		}
		index.files[name] = entry
	}
	if err := completeScannerArchiveDirectories(&index); err != nil {
		return scannerArchiveIndex{}, err
	}
	return index, nil
}

func completeScannerArchiveDirectories(index *scannerArchiveIndex) error {
	names := make([]string, 0, len(index.files)+len(index.dirs))
	for name := range index.files {
		names = append(names, name)
	}
	for name := range index.dirs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for parent := path.Dir(name); parent != "." && parent != "/" && parent != ""; parent = path.Dir(parent) {
			if _, conflict := index.files[parent]; conflict {
				return fmt.Errorf("scanner archive path %q conflicts with file %q", name, parent)
			}
			index.dirs[parent] = true
		}
	}
	return nil
}

func openVerifiedScannerArchive(fsRoot *repoFS, layout scannerCacheLayout, expectedDigest string) (*os.File, int64, scannerArchiveIndex, error) {
	archiveInfo, cleanArchive, err := fsRoot.lstat("cached scanner archive", layout.archiveRelative)
	if err != nil {
		return nil, 0, scannerArchiveIndex{}, err
	}
	if !archiveInfo.Mode().IsRegular() {
		return nil, 0, scannerArchiveIndex{}, errors.New("cached scanner archive is not a regular file")
	}
	archive, err := fsRoot.root.Open(cleanArchive)
	if err != nil {
		return nil, 0, scannerArchiveIndex{}, fmt.Errorf("open cached scanner archive: %w", err)
	}
	success := false
	defer func() {
		if !success {
			_ = archive.Close()
		}
	}()
	matches, err := readerMatchesSHA256(archive, expectedDigest)
	if err != nil {
		return nil, 0, scannerArchiveIndex{}, err
	}
	if !matches {
		return nil, 0, scannerArchiveIndex{}, errors.New("cached scanner archive does not match pinned SHA-256")
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return nil, 0, scannerArchiveIndex{}, fmt.Errorf("rewind cached scanner archive: %w", err)
	}
	reader, err := zip.NewReader(archive, archiveInfo.Size())
	if err != nil {
		return nil, 0, scannerArchiveIndex{}, fmt.Errorf("open cached scanner archive: %w", err)
	}
	index, err := indexScannerArchive(reader)
	if err != nil {
		return nil, 0, scannerArchiveIndex{}, fmt.Errorf("index cached scanner archive: %w", err)
	}
	if err := validateScannerArchiveIndex(index, layout); err != nil {
		return nil, 0, scannerArchiveIndex{}, err
	}
	success = true
	return archive, archiveInfo.Size(), index, nil
}

func validateScannerArchiveIndex(index scannerArchiveIndex, layout scannerCacheLayout) error {
	binaryKey := path.Join(layout.distribution, "bin", layout.binaryName)
	if _, ok := index.files[binaryKey]; !ok {
		return fmt.Errorf("cached scanner archive is missing %s", binaryKey)
	}
	if _, conflict := index.files[scannerCacheArchiveName]; conflict {
		return errors.New("cached scanner archive conflicts with cache archive path")
	}
	return nil
}

func verifyScannerCacheLayout(fsRoot *repoFS, layout scannerCacheLayout, expectedDigest string) error {
	archive, _, index, err := openVerifiedScannerArchive(fsRoot, layout, expectedDigest)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()
	return verifyScannerCacheTree(fsRoot, layout, index)
}

func verifyScannerCacheTree(fsRoot *repoFS, layout scannerCacheLayout, index scannerArchiveIndex) error {
	rootPath, err := fsRoot.resolveExisting(scannerCacheResource, layout.rootRelative)
	if err != nil {
		return err
	}
	verifier := scannerCacheTreeVerifier{
		fsRoot:    fsRoot,
		layout:    layout,
		index:     index,
		rootPath:  rootPath,
		seenFiles: map[string]bool{},
		seenDirs:  map[string]bool{},
	}
	if err := filepath.WalkDir(rootPath, verifier.verifyEntry); err != nil {
		return err
	}
	return verifier.verifyComplete()
}

type scannerCacheTreeVerifier struct {
	fsRoot    *repoFS
	layout    scannerCacheLayout
	index     scannerArchiveIndex
	rootPath  string
	seenFiles map[string]bool
	seenDirs  map[string]bool
}

func (v *scannerCacheTreeVerifier) verifyEntry(current string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}
	if current == v.rootPath {
		return nil
	}
	relative, err := filepath.Rel(v.rootPath, current)
	if err != nil {
		return err
	}
	relative = filepath.ToSlash(relative)
	if entry.Type()&os.ModeSymlink != 0 {
		return fmt.Errorf("cached scanner path %q is a symbolic link", relative)
	}
	if entry.IsDir() {
		return v.verifyDirectory(relative)
	}
	if !entry.Type().IsRegular() {
		return fmt.Errorf("cached scanner path %q has unsupported file type", relative)
	}
	return v.verifyFile(relative, entry)
}

func (v *scannerCacheTreeVerifier) verifyDirectory(relative string) error {
	if !v.index.dirs[relative] {
		return fmt.Errorf("cached scanner cache contains unexpected directory %q", relative)
	}
	v.seenDirs[relative] = true
	return nil
}

func (v *scannerCacheTreeVerifier) verifyFile(relative string, entry fs.DirEntry) error {
	if relative == scannerCacheArchiveName {
		v.seenFiles[relative] = true
		return nil
	}
	zipEntry, ok := v.index.files[relative]
	if !ok {
		return fmt.Errorf("cached scanner cache contains unexpected file %q", relative)
	}
	if err := verifyCachedScannerFile(v.fsRoot, v.layout, relative, zipEntry, entry); err != nil {
		return err
	}
	v.seenFiles[relative] = true
	return nil
}

func (v *scannerCacheTreeVerifier) verifyComplete() error {
	if !v.seenFiles[scannerCacheArchiveName] {
		return errors.New("cached scanner archive is missing")
	}
	for name := range v.index.files {
		if !v.seenFiles[name] {
			return fmt.Errorf("cached scanner file %q is missing", name)
		}
	}
	for name := range v.index.dirs {
		if !v.seenDirs[name] {
			return fmt.Errorf("cached scanner directory %q is missing", name)
		}
	}
	return nil
}

func verifyCachedScannerFile(fsRoot *repoFS, layout scannerCacheLayout, relative string, zipEntry *zip.File, entry fs.DirEntry) error {
	info, clean, err := fsRoot.lstat("cached scanner file", filepath.Join(layout.rootRelative, filepath.FromSlash(relative)))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("cached scanner file %q is not a regular file", relative)
	}
	if uint64(info.Size()) != zipEntry.UncompressedSize64 {
		return fmt.Errorf("cached scanner file %q size does not match pinned distribution", relative)
	}
	expectedDigest, expectedSize, err := hashZipEntry(zipEntry)
	if err != nil {
		return fmt.Errorf("read pinned scanner archive entry %q: %w", relative, err)
	}
	actualFile, err := fsRoot.root.Open(clean)
	if err != nil {
		return fmt.Errorf("open cached scanner file %q: %w", relative, err)
	}
	actualDigest, actualSize, digestErr := hashStreamSHA256(actualFile, maxScannerUncompressedBytes)
	closeErr := actualFile.Close()
	if digestErr != nil {
		return fmt.Errorf("read cached scanner file %q: %w", relative, digestErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close cached scanner file %q: %w", relative, closeErr)
	}
	if expectedSize != actualSize || expectedSize != int64(zipEntry.UncompressedSize64) ||
		subtle.ConstantTimeCompare([]byte(expectedDigest), []byte(actualDigest)) != 1 {
		return fmt.Errorf("cached scanner file %q does not match pinned distribution", relative)
	}
	return verifyCachedScannerFileMode(relative, zipEntry, info, layout)
}

func hashZipEntry(entry *zip.File) (string, int64, error) {
	reader, err := entry.Open()
	if err != nil {
		return "", 0, err
	}
	digest, size, hashErr := hashStreamSHA256(reader, maxScannerUncompressedBytes)
	closeErr := reader.Close()
	if hashErr != nil {
		return "", 0, hashErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}
	return digest, size, nil
}

func hashStreamSHA256(reader io.Reader, limit int64) (string, int64, error) {
	digest := sha256.New()
	written, err := io.Copy(digest, io.LimitReader(reader, limit+1))
	if err != nil {
		return "", 0, err
	}
	if written > limit {
		return "", 0, errors.New("scanner cache content exceeds size limit")
	}
	return hex.EncodeToString(digest.Sum(nil)), written, nil
}

func readerMatchesSHA256(reader io.Reader, expected string) (bool, error) {
	actual, _, err := hashStreamSHA256(reader, maxScannerDownloadBytes)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1, nil
}

func verifyCachedScannerFileMode(relative string, zipEntry *zip.File, info os.FileInfo, layout scannerCacheLayout) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	actualExecutable := info.Mode().Perm()&0o111 != 0
	expectedExecutable := zipEntry.Mode().Perm()&0o111 != 0
	if relative == path.Join(layout.distribution, "bin", layout.binaryName) {
		expectedExecutable = true
	}
	if actualExecutable != expectedExecutable {
		return fmt.Errorf("cached scanner file %q permissions do not match pinned distribution", relative)
	}
	return nil
}

type managedScannerCache struct {
	files map[string]bool
	dirs  map[string]bool
}

func (m *managedScannerCache) verifyEntry(relative string, entry fs.DirEntry, index scannerArchiveIndex) error {
	if entry.Type()&os.ModeSymlink != 0 {
		return fmt.Errorf("scanner cache path %q is a symbolic link; refusing ambiguous cleanup", relative)
	}
	if entry.IsDir() {
		if !index.dirs[relative] {
			return fmt.Errorf("scanner cache contains unexpected directory %q; refusing ambiguous cleanup", relative)
		}
		m.dirs[relative] = true
		return nil
	}
	if !entry.Type().IsRegular() {
		return fmt.Errorf("scanner cache path %q has unsupported file type; refusing ambiguous cleanup", relative)
	}
	if relative != scannerCacheArchiveName {
		if _, ok := index.files[relative]; !ok {
			return fmt.Errorf("scanner cache contains unexpected file %q; refusing ambiguous cleanup", relative)
		}
	}
	m.files[relative] = true
	return nil
}

func inspectManagedScannerCache(fsRoot *repoFS, layout scannerCacheLayout, index scannerArchiveIndex) (managedScannerCache, error) {
	rootPath, err := fsRoot.resolveExisting(scannerCacheResource, layout.rootRelative)
	if err != nil {
		return managedScannerCache{}, err
	}
	inventory := managedScannerCache{files: map[string]bool{}, dirs: map[string]bool{}}
	err = filepath.WalkDir(rootPath, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == rootPath {
			return nil
		}
		relative, err := filepath.Rel(rootPath, current)
		if err != nil {
			return err
		}
		return inventory.verifyEntry(filepath.ToSlash(relative), entry, index)
	})
	if err != nil {
		return managedScannerCache{}, err
	}
	return inventory, nil
}

func removeScannerCacheRoot(fsRoot *repoFS, layout scannerCacheLayout, expectedDigest string) error {
	info, _, err := fsRoot.lstat(scannerCacheResource, layout.rootRelative)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("scanner cache path is not a safe managed directory; refusing cleanup")
	}
	archive, _, index, err := openVerifiedScannerArchive(fsRoot, layout, expectedDigest)
	if err != nil {
		return fmt.Errorf("scanner cache is not verifiably managed; refusing cleanup: %w", err)
	}
	_ = archive.Close()
	tracked, err := gitTrackedFile(fsRoot.rootPath, layout.rootRelative)
	if err != nil {
		return fmt.Errorf("check tracked scanner cache contents: %w", err)
	}
	if tracked {
		return errors.New("scanner cache contains Git-tracked files; refusing cleanup")
	}
	inventory, err := inspectManagedScannerCache(fsRoot, layout, index)
	if err != nil {
		return err
	}
	return removeManagedScannerCache(fsRoot, layout, inventory)
}

func managedCachePath(layout scannerCacheLayout, relative string) (string, error) {
	return cleanRepoRelativePath(scannerCacheResource, filepath.ToSlash(filepath.Join(layout.rootRelative, filepath.FromSlash(relative))))
}

func removeManagedScannerCache(fsRoot *repoFS, layout scannerCacheLayout, inventory managedScannerCache) error {
	paths := make([]string, 0, len(inventory.files))
	for relative := range inventory.files {
		if relative != scannerCacheArchiveName {
			paths = append(paths, relative)
		}
	}
	sort.Strings(paths)
	for _, relative := range paths {
		if err := removeManagedCacheFile(fsRoot, layout, relative); err != nil {
			return err
		}
	}
	dirs := make([]string, 0, len(inventory.dirs))
	for relative := range inventory.dirs {
		dirs = append(dirs, relative)
	}
	sort.Slice(dirs, func(i, j int) bool {
		leftDepth, rightDepth := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/")
		if leftDepth != rightDepth {
			return leftDepth > rightDepth
		}
		return dirs[i] > dirs[j]
	})
	for _, relative := range dirs {
		if err := removeManagedCacheDir(fsRoot, layout, relative); err != nil {
			return err
		}
	}
	if inventory.files[scannerCacheArchiveName] {
		if err := removeManagedCacheFile(fsRoot, layout, scannerCacheArchiveName); err != nil {
			return err
		}
	}
	cleanRoot, err := cleanRepoRelativePath(scannerCacheResource, layout.rootRelative)
	if err != nil {
		return err
	}
	if err := fsRoot.root.Remove(cleanRoot); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove empty scanner cache root: %w", err)
	}
	return nil
}

func removeManagedCacheFile(fsRoot *repoFS, layout scannerCacheLayout, relative string) error {
	clean, err := managedCachePath(layout, relative)
	if err != nil {
		return err
	}
	info, err := fsRoot.root.Lstat(clean)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect scanner cache file %q: %w", relative, err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("scanner cache path %q changed during cleanup", relative)
	}
	if err := fsRoot.root.Remove(clean); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove scanner cache file %q: %w", relative, err)
	}
	return nil
}

func removeManagedCacheDir(fsRoot *repoFS, layout scannerCacheLayout, relative string) error {
	clean, err := managedCachePath(layout, relative)
	if err != nil {
		return err
	}
	info, err := fsRoot.root.Lstat(clean)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect scanner cache directory %q: %w", relative, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("scanner cache path %q changed during cleanup", relative)
	}
	if err := fsRoot.root.Remove(clean); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove scanner cache directory %q: %w", relative, err)
	}
	return nil
}
