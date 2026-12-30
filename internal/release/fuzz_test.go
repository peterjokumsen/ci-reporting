package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func FuzzReadTarGzArchive(f *testing.F) {
	var seed bytes.Buffer
	gzipWriter := gzip.NewWriter(&seed)
	tarWriter := tar.NewWriter(gzipWriter)
	_ = tarWriter.WriteHeader(&tar.Header{Name: "index.html", Mode: 0o644, Size: 7})
	_, _ = tarWriter.Write([]byte("viewer\n"))
	_ = tarWriter.Close()
	_ = gzipWriter.Close()
	f.Add(seed.Bytes())
	f.Add([]byte("not-a-gzip"))
	f.Add([]byte{})
	limits := archiveLimits{maxEntries: 16, maxEntryBytes: 4096, maxTotalBytes: 8192}
	f.Fuzz(func(t *testing.T, data []byte) {
		entries, err := readTarGzArchiveWithLimits(data, limits)
		if err != nil {
			return
		}
		for name, entry := range entries {
			if name == "" || name == "." || name[0] == '/' || len(entry.Data) > int(limits.maxEntryBytes) {
				t.Fatalf("accepted unsafe archive entry %q (%d bytes)", name, len(entry.Data))
			}
		}
	})
}
