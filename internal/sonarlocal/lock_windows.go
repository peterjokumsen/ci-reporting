//go:build windows

package sonarlocal

import (
	"errors"
	"os"
)

func lockFileExclusive(file *os.File) error {
	// Windows builds use a best-effort marker; CI and local submissions run on Unix.
	if _, err := file.Stat(); err != nil {
		return err
	}
	return nil
}

func unlockFile(file *os.File) error {
	if file == nil {
		return errors.New("nil lock file")
	}
	return nil
}
