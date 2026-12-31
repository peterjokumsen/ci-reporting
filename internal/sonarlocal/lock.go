package sonarlocal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrTargetLocked classifies a concurrent submission using the same isolated target.
var ErrTargetLocked = errors.New("isolated target is already locked by another local submission")

// TargetLocker serializes local submissions for one isolated target across processes.
type TargetLocker interface {
	Lock(ctx context.Context, repoRoot, target string) (func() error, error)
}

// FileTargetLock uses an exclusive nonblocking OS file lock under the ignored
// repository cache directory.
type FileTargetLock struct{}

// Lock acquires the exclusive target lock or fails closed when it is held.
func (FileTargetLock) Lock(ctx context.Context, repoRoot, target string) (func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if repoRoot == "" || target == "" {
		return nil, errors.New("repository root and target are required for target locking")
	}
	fsRoot, err := openRepoFS(repoRoot)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fsRoot.Close() }()
	lockDirRelative := ".cache/sonar-local/locks"
	if err := fsRoot.mkdirAll("target lock directory", lockDirRelative); err != nil {
		return nil, fmt.Errorf("create target lock directory: %w", err)
	}
	sum := sha256.Sum256([]byte(target))
	lockRelative := filepath.Join(filepath.FromSlash(lockDirRelative), hex.EncodeToString(sum[:])+".lock")
	cleanLock, err := fsRoot.validateNoSymlinks("target lock", lockRelative, true)
	if err != nil {
		return nil, err
	}
	file, err := fsRoot.root.OpenFile(cleanLock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open target lock: %w", err)
	}
	if err := lockFileExclusive(file); err != nil {
		_ = file.Close()
		if errors.Is(err, ErrTargetLocked) {
			return nil, err
		}
		return nil, fmt.Errorf("lock isolated target: %w", err)
	}
	released := false
	release := func() error {
		if released {
			return nil
		}
		released = true
		unlockErr := unlockFile(file)
		closeErr := file.Close()
		if unlockErr != nil {
			return unlockErr
		}
		return closeErr
	}
	return release, nil
}
