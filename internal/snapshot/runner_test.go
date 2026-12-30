package snapshot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGHRunnerDefaultInvocationAndFailure(t *testing.T) {
	binDir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = \"fail\" ]; then echo boom >&2; exit 2; fi\nprintf '{\"ok\":true}'\n"
	if err := os.WriteFile(filepath.Join(binDir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+"/usr/bin:/bin")
	output, err := ghRunner(context.Background(), "api", "test")
	if err != nil || string(output) != `{"ok":true}` {
		t.Fatalf("output=%q err=%v", output, err)
	}
	if _, err := ghRunner(context.Background(), "fail"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error = %v", err)
	}
}
