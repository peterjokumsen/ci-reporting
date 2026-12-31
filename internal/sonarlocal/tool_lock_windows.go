//go:build windows

package sonarlocal

import (
	"errors"
	"os"
)

func lockScannerCacheFile(file *os.File) error {
	if _, err := file.Stat(); err != nil {
		return err
	}
	return nil
}

func unlockScannerCacheFile(file *os.File) error {
	if file == nil {
		return errors.New("nil scanner cache lock file")
	}
	return nil
}
