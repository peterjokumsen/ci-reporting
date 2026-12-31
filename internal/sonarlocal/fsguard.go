package sonarlocal

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// repoFS confines file operations to one canonical repository root. os.Root
// prevents escapes from the root even when path components change during an
// operation; the explicit component walk additionally rejects any symbolic
// link in a repository-managed input/output path.
type repoFS struct {
	root     *os.Root
	rootPath string
}

func openRepoFS(repoRoot string) (*repoFS, error) {
	if strings.TrimSpace(repoRoot) == "" {
		return nil, errors.New("repository root is required")
	}
	absolute, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root symlinks: %w", err)
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return nil, fmt.Errorf("inspect repository root: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("repository root is not a directory")
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, fmt.Errorf("open repository root: %w", err)
	}
	return &repoFS{root: root, rootPath: canonical}, nil
}

func (r *repoFS) Close() error {
	return r.root.Close()
}

func cleanRepoRelativePath(name, relative string) (string, error) {
	if strings.ContainsRune(relative, '\x00') {
		return "", fmt.Errorf("%s contains a NUL character", name)
	}
	if err := validateRelativePath(name, relative); err != nil {
		return "", err
	}
	return filepath.Clean(filepath.FromSlash(relative)), nil
}

// validateNoSymlinks walks every existing component, rejecting symbolic links
// and non-directory parents. Missing components are accepted only when
// allowMissing is true, which is used before creating output directories.
func (r *repoFS) validateNoSymlinks(name, relative string, allowMissing bool) (string, error) {
	clean, err := cleanRepoRelativePath(name, relative)
	if err != nil {
		return "", err
	}
	if clean == "." {
		return clean, nil
	}
	segments := strings.Split(filepath.ToSlash(clean), "/")
	for index := range segments {
		current := strings.Join(segments[:index+1], "/")
		info, statErr := r.root.Lstat(filepath.FromSlash(current))
		if statErr != nil {
			return handleComponentStatError(name, relative, clean, current, allowMissing, statErr)
		}
		if err := validateComponentType(name, relative, current, index == len(segments)-1, info); err != nil {
			return "", err
		}
	}
	return clean, nil
}

func handleComponentStatError(name, relative, clean, current string, allowMissing bool, statErr error) (string, error) {
	if errors.Is(statErr, fs.ErrNotExist) {
		if allowMissing {
			return clean, nil
		}
		return "", fmt.Errorf("%s %q is unavailable: %w", name, relative, statErr)
	}
	return "", fmt.Errorf("inspect %s %q component %q: %w", name, relative, current, statErr)
}

func validateComponentType(name, relative, current string, final bool, info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s %q contains symbolic link component %q", name, relative, current)
	}
	if !final && !info.IsDir() {
		return fmt.Errorf("%s %q has non-directory parent %q", name, relative, current)
	}
	return nil
}

func (r *repoFS) lstat(name, relative string) (os.FileInfo, string, error) {
	clean, err := r.validateNoSymlinks(name, relative, false)
	if err != nil {
		return nil, "", err
	}
	info, err := r.root.Lstat(clean)
	if err != nil {
		return nil, "", err
	}
	return info, clean, nil
}

func (r *repoFS) lstatFinalAllowSymlink(name, relative string) (os.FileInfo, string, error) {
	clean, err := cleanRepoRelativePath(name, relative)
	if err != nil {
		return nil, "", err
	}
	if clean == "." {
		return nil, "", fmt.Errorf("%s %q is not a snapshot entry", name, relative)
	}
	parent := filepath.Dir(clean)
	if parent != "." {
		if _, err := r.validateNoSymlinks(name+" parent", filepath.ToSlash(parent), false); err != nil {
			return nil, "", err
		}
	}
	info, err := r.root.Lstat(clean)
	if err != nil {
		return nil, "", err
	}
	return info, clean, nil
}

func (r *repoFS) readRegularFile(name, relative string) ([]byte, error) {
	info, clean, err := r.lstat(name, relative)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s %q is not a regular file", name, relative)
	}
	data, err := r.root.ReadFile(clean)
	if err != nil {
		return nil, fmt.Errorf("read %s %q: %w", name, relative, err)
	}
	return data, nil
}

func (r *repoFS) removeRegularFile(name, relative string) (bool, error) {
	clean, err := r.validateNoSymlinks(name, relative, true)
	if err != nil {
		return false, err
	}
	if clean == "." {
		return false, fmt.Errorf("%s %q is not a regular file", name, relative)
	}
	info, err := r.root.Lstat(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("inspect %s %q: %w", name, relative, err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s %q is not a regular file", name, relative)
	}
	tracked, err := gitTrackedFile(r.rootPath, relative)
	if err != nil {
		return false, fmt.Errorf("check tracked status for %s %q: %w", name, relative, err)
	}
	if tracked {
		return false, fmt.Errorf("%s %q is tracked by Git and will not be removed", name, relative)
	}
	if err := r.root.Remove(clean); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("remove %s %q: %w", name, relative, err)
	}
	return true, nil
}

func (r *repoFS) mkdirAll(name, relative string) error {
	clean, err := r.validateNoSymlinks(name, relative, true)
	if err != nil {
		return err
	}
	if clean == "." {
		return nil
	}
	if err := r.root.MkdirAll(clean, 0o755); err != nil {
		return fmt.Errorf("create %s %q: %w", name, relative, err)
	}
	return nil
}

func (r *repoFS) removeAll(name, relative string) error {
	clean, err := r.validateNoSymlinks(name, relative, true)
	if err != nil {
		return err
	}
	if clean == "." {
		return fmt.Errorf("%s %q must not remove the repository root", name, relative)
	}
	if err := r.root.RemoveAll(clean); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s %q: %w", name, relative, err)
	}
	return nil
}

func (r *repoFS) writeAtomic(name, relative string, data []byte, perm os.FileMode) error {
	if err := validateSafeRepositoryPath(name, relative); err != nil {
		return err
	}
	clean, err := r.validateNoSymlinks(name, relative, true)
	if err != nil {
		return err
	}
	if clean == "." {
		return fmt.Errorf("%s %q must name a file", name, relative)
	}
	if err := r.validateOutputTarget(name, relative, clean); err != nil {
		return err
	}
	directory := filepath.Dir(clean)
	if directory != "." {
		if err := r.mkdirAll(name+" directory", filepath.ToSlash(directory)); err != nil {
			return err
		}
	}
	tempRelative, err := r.createOutputTemp(name, directory, data, perm)
	if err != nil {
		return err
	}
	if err := r.root.Rename(tempRelative, clean); err != nil {
		_ = r.root.Remove(tempRelative)
		return fmt.Errorf("replace %s %q: %w", name, relative, err)
	}
	return nil
}

func (r *repoFS) validateOutputTarget(name, relative, clean string) error {
	existing, statErr := r.root.Lstat(clean)
	if errors.Is(statErr, fs.ErrNotExist) {
		return nil
	}
	if statErr != nil {
		return fmt.Errorf("inspect %s %q: %w", name, relative, statErr)
	}
	if !existing.Mode().IsRegular() {
		return fmt.Errorf("%s %q exists and is not a regular file", name, relative)
	}
	tracked, err := gitTrackedFile(r.rootPath, relative)
	if err != nil {
		return fmt.Errorf("check tracked status for %s %q: %w", name, relative, err)
	}
	if tracked {
		return fmt.Errorf("%s %q is tracked by Git and will not be overwritten", name, relative)
	}
	return nil
}

func (r *repoFS) createOutputTemp(name, directory string, data []byte, perm os.FileMode) (string, error) {
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate temporary %s name: %w", name, err)
	}
	tempRelative := filepath.Join(directory, ".sonar-local-tmp-"+hex.EncodeToString(random[:]))
	file, err := r.root.OpenFile(tempRelative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create temporary %s: %w", name, err)
	}
	if err := writeAndCloseTemp(file, data, perm); err != nil {
		_ = r.root.Remove(tempRelative)
		return "", fmt.Errorf("%s temporary file: %w", name, err)
	}
	return tempRelative, nil
}

func writeAndCloseTemp(file *os.File, data []byte, perm os.FileMode) error {
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Chmod(perm); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func (r *repoFS) removeAll(name, relative string) error {
	clean, err := r.validateNoSymlinks(name, relative, true)
	if err != nil {
		return err
	}
	if clean == "." {
		return fmt.Errorf("%s %q must not remove the repository root", name, relative)
	}
	if err := r.root.RemoveAll(clean); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s %q: %w", name, relative, err)
	}
	return nil
}

func (r *repoFS) resolveExisting(name, relative string) (string, error) {
	clean, err := r.validateNoSymlinks(name, relative, false)
	if err != nil {
		return "", err
	}
	if clean == "." {
		return r.rootPath, nil
	}
	return filepath.Join(r.rootPath, clean), nil
}

// ReadRepositoryFile safely reads a regular repository-relative file without
// following symbolic links or escaping the canonical repository root.
func ReadRepositoryFile(repoRoot, relative string) ([]byte, error) {
	fsRoot, err := openRepoFS(repoRoot)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fsRoot.Close() }()
	return fsRoot.readRegularFile("repository file", relative)
}

// WriteRepositoryFileAtomic safely writes a repository-relative result/output
// file using a temporary file in the same directory and an atomic rename.
func WriteRepositoryFileAtomic(repoRoot, relative string, data []byte, perm os.FileMode) error {
	fsRoot, err := openRepoFS(repoRoot)
	if err != nil {
		return err
	}
	defer func() { _ = fsRoot.Close() }()
	return fsRoot.writeAtomic("repository output", relative, data, perm)
}

// gitTrackedOutput returns Git's NUL-delimited tracked-file listing for relative.
// Non-Git directories have no tracked files; Git failures fail closed.
func gitTrackedOutput(rootPath, relative string) (string, error) {
	if _, err := os.Lstat(filepath.Join(rootPath, ".git")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	gitPath, err := resolveCommand("git")
	if err != nil {
		return "", err
	}
	command := exec.Command(gitPath, "-C", rootPath, "ls-files", "-z", "--", filepath.ToSlash(relative))
	command.Env = nonSecretEnvironment()
	var stdout, stderr strings.Builder
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("git ls-files failed: %s", message)
	}
	return stdout.String(), nil
}

// gitTrackedFile reports whether relative, or any tracked file below it when
// relative is a directory, is tracked in the repository at root.
func gitTrackedFile(rootPath, relative string) (bool, error) {
	output, err := gitTrackedOutput(rootPath, relative)
	if err != nil {
		return false, err
	}
	return output != "", nil
}
