package ghapi

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactRemovesTokensAndURLQueryParameters(t *testing.T) {
	input := `request failed for https://example.test/path?signature=secret&token=abc and ghp_1234567890 and github_pat_abcdefgh and Bearer xyz123456`
	redacted := RedactWithToken(input, "raw-secret-token")
	for _, forbidden := range []string{"signature=", "token=abc", "ghp_1234567890", "github_pat_abcdefgh", "xyz123456"} {
		if strings.Contains(redacted, forbidden) {
			t.Fatalf("redacted text still contains %q: %s", forbidden, redacted)
		}
	}
	if !strings.Contains(redacted, "https://example.test/path?[redacted]") || !strings.Contains(redacted, "[redacted]") {
		t.Fatalf("unexpected redacted text: %s", redacted)
	}
	if got := RedactWithToken("exact raw-secret-token", "raw-secret-token"); strings.Contains(got, "raw-secret-token") {
		t.Fatalf("custom token leaked: %s", got)
	}
}

func TestDefaultStreamCallStreamsOutputAndRedactsErrors(t *testing.T) {
	bin := t.TempDir()
	script := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${MOCK_STREAM_FAIL:-}" == "1" ]]; then
  echo "failed https://example.test/x?signature=secret ghp_1234567890" >&2
  exit 7
fi
printf 'streamed-data'
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MOCK_STREAM_FAIL", "")

	reader, err := DefaultStreamCall(context.Background(), "api", "path")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if string(data) != "streamed-data" {
		t.Fatalf("streamed data = %q", data)
	}

	t.Setenv("MOCK_STREAM_FAIL", "1")
	reader, err = DefaultStreamCall(context.Background(), "api", "path")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(reader)
	_ = reader.Close()
	if err == nil || !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("expected command error, got %v", err)
	}
	for _, forbidden := range []string{"signature=secret", "ghp_1234567890"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatalf("stream error leaked %q: %s", forbidden, err)
		}
	}
	if !strings.Contains(err.Error(), "?[redacted]") {
		t.Fatalf("stream error did not redact URL query: %s", err)
	}
}

func TestDefaultStreamCallMissingGhAndBoundedBuffer(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := DefaultStreamCall(context.Background(), "api", "path"); err == nil {
		t.Fatal("missing gh should fail")
	}
	buffer := &boundedBuffer{}
	data := make([]byte, maxStreamErrorMessage+128)
	for index := range data {
		data[index] = 'a'
	}
	if n, err := buffer.Write(data); err != nil || n != len(data) {
		t.Fatalf("boundedBuffer.Write = %d, %v", n, err)
	}
	if len(buffer.String()) != maxStreamErrorMessage {
		t.Fatalf("bounded buffer length = %d, want %d", len(buffer.String()), maxStreamErrorMessage)
	}
	if n, err := buffer.Write([]byte("more")); err != nil || n != 4 {
		t.Fatalf("boundedBuffer.Write after full = %d, %v", n, err)
	}
}
