package screenshotreport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeViewerVersion(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ViewerVersionFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckViewerCompatibility(t *testing.T) {
	root := t.TempDir()
	if err := CheckViewerCompatibility(root, "v0.1.0"); err != nil {
		t.Fatalf("missing version metadata should be allowed: %v", err)
	}

	writeViewerVersion(t, root, `{"version":"v0.1.0","manifestSchemaVersion":1}`)
	if err := CheckViewerCompatibility(root, "v0.1.0"); err != nil {
		t.Fatalf("matching viewer rejected: %v", err)
	}
	if err := CheckViewerCompatibility(root, "dev"); err != nil {
		t.Fatalf("development CLI should be schema-compatible: %v", err)
	}
	if err := CheckViewerCompatibility(root, "v0.2.0"); err != nil {
		t.Fatalf("same major version should be compatible: %v", err)
	}

	cases := map[string]struct {
		content string
		cli     string
		want    string
	}{
		"schema-mismatch": {
			content: `{"version":"v0.1.0","manifestSchemaVersion":2}`,
			cli:     "v0.1.0",
			want:    "schema version",
		},
		"major-mismatch": {
			content: `{"version":"v1.0.0","manifestSchemaVersion":1}`,
			cli:     "v0.1.0",
			want:    "major version",
		},
		"empty-version": {
			content: `{"version":" ","manifestSchemaVersion":1}`,
			cli:     "v0.1.0",
			want:    "must not be empty",
		},
		"invalid-version-format": {
			content: `{"version":"0.1.0","manifestSchemaVersion":1}`,
			cli:     "v0.1.0",
			want:    "exact semantic release tag",
		},
		"malformed": {
			content: `not json`,
			cli:     "v0.1.0",
			want:    "invalid viewer version metadata",
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeViewerVersion(t, dir, test.content)
			err := CheckViewerCompatibility(dir, test.cli)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("CheckViewerCompatibility() error = %v, want containing %q", err, test.want)
			}
		})
	}

	t.Run("symlink-rejected", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "version.json")
		if err := os.WriteFile(target, []byte(`{"version":"v0.1.0","manifestSchemaVersion":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, ViewerVersionFileName)); err != nil {
			t.Fatal(err)
		}
		if err := CheckViewerCompatibility(dir, "v0.1.0"); err == nil {
			t.Fatal("symlink version metadata should be rejected")
		}
	})
}

func TestBuildWebReportRejectsIncompatibleViewerMetadata(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	writePNG(t, filepath.Join(current, "consumer-app", "desktop", "ready.png"), testWhite)
	appDir := filepath.Join(root, "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "index.html"), []byte("viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeViewerVersion(t, appDir, `{"version":"v0.1.0","manifestSchemaVersion":99}`)
	if _, err := BuildWebReport(BuildOptions{
		Current: current,
		AppDir:  appDir,
		Output:  filepath.Join(root, "report"),
	}); err == nil || !strings.Contains(err.Error(), "schema version") {
		t.Fatalf("BuildWebReport() error = %v, want schema compatibility failure", err)
	}
}
