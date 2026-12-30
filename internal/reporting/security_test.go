package reporting

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadArtifactZipSupportsByteRunnerFallback(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, err := writer.Create("report-config.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	opts := CollectOptions{
		Repository: "acme/widgets",
		Config:     &Config{MaxArtifactBytes: 4096},
		Runner: func(context.Context, ...string) ([]byte, error) {
			return archive.Bytes(), nil
		},
	}
	destination := filepath.Join(t.TempDir(), "artifact")
	if err := downloadArtifactZip(context.Background(), opts, 42, destination); err != nil {
		t.Fatalf("downloadArtifactZip fallback failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, "report-config.json")); err != nil {
		t.Fatal(err)
	}
}

func TestRedactSecretsAlsoRemovesSignedQueryParameters(t *testing.T) {
	redacted := redactSecrets("failed https://example.test/a?signature=secret&token=abc ghp_1234567890")
	if strings.Contains(redacted, "signature=secret") || strings.Contains(redacted, "ghp_1234567890") {
		t.Fatalf("secret leaked: %s", redacted)
	}
}
