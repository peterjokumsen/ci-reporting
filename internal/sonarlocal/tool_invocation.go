package sonarlocal

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func createInvocationScanner(fsRoot *repoFS, cacheLayout scannerCacheLayout, version, expectedDigest string) (scannerCacheLayout, error) {
	if err := fsRoot.mkdirAll(scannerInvocationResource, scannerInvocationDirectory); err != nil {
		return scannerCacheLayout{}, err
	}
	parent, err := fsRoot.resolveExisting(scannerInvocationResource, scannerInvocationDirectory)
	if err != nil {
		return scannerCacheLayout{}, err
	}
	dir, err := os.MkdirTemp(parent, "scanner-"+version+"-")
	if err != nil {
		return scannerCacheLayout{}, fmt.Errorf("create scanner invocation directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()
	invocationRelative, err := filepath.Rel(fsRoot.rootPath, dir)
	if err != nil {
		return scannerCacheLayout{}, fmt.Errorf("resolve scanner invocation directory: %w", err)
	}
	invocationLayout := cacheLayout.withRoot(filepath.ToSlash(invocationRelative))
	if err := populateInvocationScanner(fsRoot, cacheLayout, invocationLayout, expectedDigest); err != nil {
		return scannerCacheLayout{}, err
	}
	cleanup = false
	return invocationLayout, nil
}

func populateInvocationScanner(fsRoot *repoFS, cacheLayout, invocationLayout scannerCacheLayout, expectedDigest string) error {
	archive, size, _, err := openVerifiedScannerArchive(fsRoot, cacheLayout, expectedDigest)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()
	reader, err := zip.NewReader(archive, size)
	if err != nil {
		return fmt.Errorf("open pinned scanner archive for invocation: %w", err)
	}
	invocationDir, err := fsRoot.resolveExisting(scannerInvocationResource, invocationLayout.rootRelative)
	if err != nil {
		return err
	}
	if err := extractScannerArchive(reader, invocationDir); err != nil {
		return fmt.Errorf("extract invocation scanner: %w", err)
	}
	if err := writeInvocationArchive(fsRoot, archive, invocationLayout); err != nil {
		return err
	}
	if err := prepareExtractedScanner(filepath.Join(invocationDir, invocationLayout.distribution, "bin", invocationLayout.binaryName), invocationLayout); err != nil {
		return err
	}
	if err := verifyScannerCacheLayout(fsRoot, invocationLayout, expectedDigest); err != nil {
		return fmt.Errorf("verify invocation scanner copy: %w", err)
	}
	return nil
}

func writeInvocationArchive(fsRoot *repoFS, archive *os.File, layout scannerCacheLayout) error {
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind pinned scanner archive: %w", err)
	}
	clean, err := cleanRepoRelativePath("invocation scanner archive", layout.archiveRelative)
	if err != nil {
		return err
	}
	target, err := fsRoot.root.OpenFile(clean, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("create invocation scanner archive: %w", err)
	}
	written, copyErr := io.Copy(target, io.LimitReader(archive, maxScannerDownloadBytes+1))
	closeErr := target.Close()
	if copyErr != nil {
		return fmt.Errorf("copy invocation scanner archive: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close invocation scanner archive: %w", closeErr)
	}
	if written > maxScannerDownloadBytes {
		return fmt.Errorf("invocation scanner archive exceeds %d byte limit", maxScannerDownloadBytes)
	}
	return nil
}

func newScannerToolRelease(fsRoot *repoFS, invocationRelative string, lockRelease func() error) func() error {
	released := false
	return func() error {
		if released {
			return nil
		}
		released = true
		var errs []error
		if err := fsRoot.removeAll(scannerInvocationResource, invocationRelative); err != nil {
			errs = append(errs, err)
		}
		if err := lockRelease(); err != nil {
			errs = append(errs, err)
		}
		if err := fsRoot.Close(); err != nil {
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	}
}
