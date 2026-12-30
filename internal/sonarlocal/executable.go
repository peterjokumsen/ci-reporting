package sonarlocal

import (
	"fmt"
	"os/exec"
	"path/filepath"
)

// resolveCommand resolves a required tool once to an absolute executable path
// so subprocess invocation does not trust relative PATH entries.
func resolveCommand(name string) (string, error) {
	resolved, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("required tool %q is unavailable: %w", name, err)
	}
	if !filepath.IsAbs(resolved) {
		return "", fmt.Errorf("required tool %q resolved to a non-absolute path %q", name, resolved)
	}
	return resolved, nil
}
