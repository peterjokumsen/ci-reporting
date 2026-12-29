package artifactzip

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/peterjokumsen/ci-reporting/internal/artifact"
)

type zipTestEntry struct {
	name    string
	content string
	mode    os.FileMode
}

func buildTestZip(t *testing.T, entries []zipTestEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		header.SetMode(mode)
		file, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestDownloadExtractsExactArtifactAndDirectories(t *testing.T) {
	archive := buildTestZip(t, []zipTestEntry{
		{name: "nested/", mode: os.ModeDir | 0o755},
		{name: "nested/file.txt", content: "hello"},
	})
	destination := filepath.Join(t.TempDir(), "artifact")
	var called string
	err := Download(context.Background(), func(ctx context.Context, args ...string) ([]byte, error) {
		called = strings.Join(args, " ")
		return archive, nil
	}, "acme/widgets", 42, destination, 0)
	if err != nil {
		t.Fatal(err)
	}
	if called != "api repos/acme/widgets/actions/artifacts/42/zip" {
		t.Fatalf("unexpected runner call: %s", called)
	}
	data, err := os.ReadFile(filepath.Join(destination, "nested", "file.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("extracted content = %q", data)
	}
}

func TestDownloadRejectsInvalidAndUntrustedArchives(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "artifact")
	t.Run("runner failure", func(t *testing.T) {
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return nil, errors.New("network")
		}, "acme/widgets", 42, destination, 1024)
		if !errors.Is(err, artifact.ErrDownload) || !strings.Contains(err.Error(), "network") {
			t.Fatalf("expected download error, got %v", err)
		}
	})
	t.Run("invalid archive", func(t *testing.T) {
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return []byte("not-a-zip"), nil
		}, "acme/widgets", 42, destination, 1024)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "open artifact archive") {
			t.Fatalf("expected incompatible archive error, got %v", err)
		}
	})
	for _, name := range []string{"../escape.txt", "/absolute.txt", `dir\file.txt`, "a/../b.txt"} {
		t.Run("unsafe path "+name, func(t *testing.T) {
			archive := buildTestZip(t, []zipTestEntry{{name: name, content: "x"}})
			err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
				return archive, nil
			}, "acme/widgets", 42, destination, 1024)
			if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "unsafe path") {
				t.Fatalf("expected incompatible unsafe path error, got %v", err)
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		archive := buildTestZip(t, []zipTestEntry{{name: "link.txt", content: "/etc/hostname", mode: os.ModeSymlink | 0o777}})
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, destination, 1024)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("expected incompatible symlink error, got %v", err)
		}
	})
	t.Run("non-regular", func(t *testing.T) {
		archive := buildTestZip(t, []zipTestEntry{{name: "pipe", content: "x", mode: os.ModeNamedPipe | 0o644}})
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, destination, 1024)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "non-regular") {
			t.Fatalf("expected incompatible non-regular error, got %v", err)
		}
	})
	t.Run("size limit", func(t *testing.T) {
		archive := buildTestZip(t, []zipTestEntry{{name: "big.bin", content: strings.Repeat("x", 20)}})
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, destination, 10)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "exceeds 10 bytes") {
			t.Fatalf("expected incompatible size error, got %v", err)
		}
	})
	t.Run("too many entries", func(t *testing.T) {
		entries := make([]zipTestEntry, 0, maxEntries+1)
		for index := range maxEntries + 1 {
			entries = append(entries, zipTestEntry{name: "files/entry-" + strconv.Itoa(index) + ".txt", content: ""})
		}
		archive := buildTestZip(t, entries)
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, destination, 1024)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "exceeds 5000 entries") {
			t.Fatalf("expected incompatible entry count error, got %v", err)
		}
	})
	t.Run("pre-existing symlink", func(t *testing.T) {
		target := t.TempDir()
		if err := os.Symlink("/etc/hostname", filepath.Join(target, "link")); err != nil {
			t.Fatal(err)
		}
		archive := buildTestZip(t, []zipTestEntry{{name: "file.txt", content: "ok"}})
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, target, 1024)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("expected incompatible extracted tree symlink error, got %v", err)
		}
	})
	t.Run("destination is a file", func(t *testing.T) {
		destination := filepath.Join(t.TempDir(), "not-a-directory")
		if err := os.WriteFile(destination, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		archive := buildTestZip(t, []zipTestEntry{{name: "nested/file.txt", content: "x"}})
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, destination, 1024)
		if !errors.Is(err, artifact.ErrFilesystem) {
			t.Fatalf("expected filesystem destination error, got %v", err)
		}
	})
	t.Run("pre-existing content exceeds limit", func(t *testing.T) {
		target := t.TempDir()
		if err := os.WriteFile(filepath.Join(target, "existing.bin"), []byte(strings.Repeat("x", 20)), 0o644); err != nil {
			t.Fatal(err)
		}
		archive := buildTestZip(t, []zipTestEntry{{name: "file.txt", content: "ok"}})
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, target, 10)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "exceeds 10 bytes") {
			t.Fatalf("expected incompatible extracted tree size error, got %v", err)
		}
	})
	t.Run("missing destination for empty archive", func(t *testing.T) {
		archive := buildTestZip(t, nil)
		err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
			return archive, nil
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "missing"), 1024)
		if !errors.Is(err, artifact.ErrFilesystem) {
			t.Fatalf("expected filesystem walk error, got %v", err)
		}
	})
}
