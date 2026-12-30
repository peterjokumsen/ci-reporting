package screenshotreport

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadArtifactSupportsByteRunnerFallback(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, err := writer.Create("file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	opts := BaselineOptions{
		Repository: "acme/widgets",
		Runner: func(context.Context, ...string) ([]byte, error) {
			return archive.Bytes(), nil
		},
	}
	destination := filepath.Join(t.TempDir(), "artifact")
	if err := downloadArtifact(context.Background(), opts, 42, destination); err != nil {
		t.Fatalf("downloadArtifact fallback failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, "file.txt")); err != nil {
		t.Fatal(err)
	}
}
