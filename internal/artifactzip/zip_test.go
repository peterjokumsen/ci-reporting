package artifactzip

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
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

func TestDownloadRejectsDuplicateArchivePaths(t *testing.T) {
	archive := buildTestZip(t, []zipTestEntry{
		{name: "nested/file.txt", content: "first"},
		{name: "nested/file.txt", content: "second"},
	})
	err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
		return archive, nil
	}, "acme/widgets", 42, filepath.Join(t.TempDir(), "artifact"), 1024)
	if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "duplicate path") {
		t.Fatalf("expected duplicate path rejection, got %v", err)
	}
}

func TestArchiveLimitIsBounded(t *testing.T) {
	if got := archiveLimitFor(10); got != 10+maxArchiveOverhead {
		t.Fatalf("archiveLimitFor(10) = %d", got)
	}
	if got := archiveLimitFor(0); got != DefaultMaxBytes+maxArchiveOverhead {
		t.Fatalf("archiveLimitFor(0) = %d", got)
	}
	// Existing callers cannot be tricked into accepting an unbounded archive.
	if got := archiveLimitFor(1 << 62); got < 1<<62 {
		t.Fatalf("large limit unexpectedly shrank: %d", got)
	}
}

func TestDownloadRejectsOversizedCompressedArchive(t *testing.T) {
	archive := buildTestZip(t, []zipTestEntry{{name: "file.txt", content: "ok"}})
	// Pad raw bytes beyond the configured extracted-size + overhead bound while
	// keeping a valid zip prefix; the raw archive bound must reject it first.
	oversized := append(archive, make([]byte, maxArchiveOverhead+1)...)
	err := Download(context.Background(), func(context.Context, ...string) ([]byte, error) {
		return oversized, nil
	}, "acme/widgets", 42, filepath.Join(t.TempDir(), "artifact"), 10)
	if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "artifact archive exceeds") {
		t.Fatalf("expected compressed archive bound error, got %v", err)
	}
}

func FuzzSafeZipEntryName(f *testing.F) {
	for _, seed := range []string{"nested/file.txt", "../escape", "/absolute", `dir\file`, "a/./b", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		clean, err := safeZipEntryName(name)
		if err != nil {
			return
		}
		if clean == "" || strings.HasPrefix(clean, "/") || strings.Contains(clean, "\\") || strings.ContainsRune(clean, '\x00') {
			t.Fatalf("accepted unsafe path %q -> %q", name, clean)
		}
		for _, segment := range strings.Split(clean, "/") {
			if segment == "" || segment == "." || segment == ".." {
				t.Fatalf("accepted unsafe segment in %q -> %q", name, clean)
			}
		}
	})
}

func TestDownloadStreamExtractsValidArchiveAndBoundsErrors(t *testing.T) {
	archive := buildTestZip(t, []zipTestEntry{{name: "nested/file.txt", content: "hello"}})
	destination := filepath.Join(t.TempDir(), "artifact")
	opened := false
	err := DownloadStream(context.Background(), func(ctx context.Context, args ...string) (io.ReadCloser, error) {
		opened = true
		return io.NopCloser(bytes.NewReader(archive)), nil
	}, "acme/widgets", 42, destination, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !opened {
		t.Fatal("stream opener was not called")
	}
	data, err := os.ReadFile(filepath.Join(destination, "nested", "file.txt"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("streamed extraction = %q, %v", data, err)
	}

	t.Run("open failure", func(t *testing.T) {
		err := DownloadStream(context.Background(), func(context.Context, ...string) (io.ReadCloser, error) {
			return nil, errors.New("network")
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "out"), 1024)
		if !errors.Is(err, artifact.ErrDownload) || !strings.Contains(err.Error(), "network") {
			t.Fatalf("expected download error, got %v", err)
		}
	})
	t.Run("read failure", func(t *testing.T) {
		err := DownloadStream(context.Background(), func(context.Context, ...string) (io.ReadCloser, error) {
			return &failingReader{}, nil
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "out"), 1024)
		if !errors.Is(err, artifact.ErrDownload) || !strings.Contains(err.Error(), "read failed") {
			t.Fatalf("expected stream read error, got %v", err)
		}
	})
	t.Run("invalid archive", func(t *testing.T) {
		err := DownloadStream(context.Background(), func(context.Context, ...string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("not-a-zip")), nil
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "out"), 1024)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "open artifact archive") {
			t.Fatalf("expected archive error, got %v", err)
		}
	})
	t.Run("unsafe streamed archive", func(t *testing.T) {
		unsafe := buildTestZip(t, []zipTestEntry{{name: "../escape", content: "x"}})
		err := DownloadStream(context.Background(), func(context.Context, ...string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(unsafe)), nil
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "out"), 1024)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "unsafe path") {
			t.Fatalf("expected unsafe archive error, got %v", err)
		}
	})
}

type failingReader struct{}

func (f *failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (f *failingReader) Close() error             { return nil }

type staticReader struct {
	data []byte
	err  error
}

func (r *staticReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

type closeErrorReader struct {
	data []byte
}

func (r *closeErrorReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}
func (r *closeErrorReader) Close() error { return errors.New("close failed") }

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for index := range p {
		p[index] = 0
	}
	return len(p), nil
}

func TestDownloadStreamRejectsOversizedStreamAndCloseFailure(t *testing.T) {
	t.Run("oversized compressed stream", func(t *testing.T) {
		err := DownloadStream(context.Background(), func(context.Context, ...string) (io.ReadCloser, error) {
			return io.NopCloser(zeroReader{}), nil
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "out"), 1)
		if !errors.Is(err, artifact.ErrIncompatible) || !strings.Contains(err.Error(), "artifact archive exceeds") {
			t.Fatalf("expected stream size limit error, got %v", err)
		}
	})
	t.Run("reader close failure", func(t *testing.T) {
		archive := buildTestZip(t, []zipTestEntry{{name: "file.txt", content: "ok"}})
		err := DownloadStream(context.Background(), func(context.Context, ...string) (io.ReadCloser, error) {
			return &closeErrorReader{data: archive}, nil
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "out"), 1024)
		if !errors.Is(err, artifact.ErrDownload) || !strings.Contains(err.Error(), "close failed") {
			t.Fatalf("expected download close error, got %v", err)
		}
	})
	t.Run("reader non-eof error", func(t *testing.T) {
		err := DownloadStream(context.Background(), func(context.Context, ...string) (io.ReadCloser, error) {
			return io.NopCloser(&staticReader{err: errors.New("stream broke")}), nil
		}, "acme/widgets", 42, filepath.Join(t.TempDir(), "out"), 1024)
		if !errors.Is(err, artifact.ErrDownload) || !strings.Contains(err.Error(), "stream broke") {
			t.Fatalf("expected download stream error, got %v", err)
		}
	})
}
