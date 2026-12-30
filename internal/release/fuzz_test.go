package release

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func FuzzArchiveScriptExtractTarGz(f *testing.F) {
	f.Add([]byte("not-a-tar"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		root := t.TempDir()
		archive := filepath.Join(root, "fuzz.tar.gz")
		if err := os.WriteFile(archive, data, 0o644); err != nil {
			t.Fatal(err)
		}
		// Malformed or unsafe archive input must fail closed without panicking
		// or escaping the destination directory.
		_, _ = runArchiveScript(context.Background(), "extract-tar-gz", archive, filepath.Join(root, "out"), "fuzz")
	})
}
