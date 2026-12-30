package ghapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

const maxStreamErrorMessage = 64 * 1024

// StreamRunner opens a command whose stdout is streamed to the caller. It is
// used for download paths that must apply a byte limit while reading rather
// than buffering an untrusted response in memory.
type StreamRunner func(ctx context.Context, args ...string) (io.ReadCloser, error)

type boundedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := maxStreamErrorMessage - b.buf.Len()
	if remaining > 0 {
		if len(data) > remaining {
			_, _ = b.buf.Write(data[:remaining])
		} else {
			_, _ = b.buf.Write(data)
		}
	}
	return len(data), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type commandStream struct {
	cmd       *exec.Cmd
	stdout    io.ReadCloser
	stderr    *boundedBuffer
	waitOnce  sync.Once
	closeOnce sync.Once
	waitErr   error
	closeErr  error
}

func (s *commandStream) Read(data []byte) (int, error) {
	n, err := s.stdout.Read(data)
	if errors.Is(err, io.EOF) {
		if waitErr := s.wait(); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

func (s *commandStream) Close() error {
	s.closeOnce.Do(func() {
		if err := s.stdout.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			s.closeErr = err
		}
	})
	waitErr := s.wait()
	if s.closeErr != nil {
		return s.closeErr
	}
	return waitErr
}

func (s *commandStream) wait() error {
	s.waitOnce.Do(func() {
		s.waitErr = s.cmd.Wait()
	})
	if s.waitErr == nil {
		return nil
	}
	message := Redact(strings.TrimSpace(s.stderr.String()))
	if message == "" {
		return s.waitErr
	}
	return fmt.Errorf("%w: %s", s.waitErr, message)
}

// DefaultStreamCall runs `gh` and returns a streaming stdout pipe with bounded
// stderr diagnostics. Cancellation terminates the subprocess through the
// command context.
func DefaultStreamCall(ctx context.Context, args ...string) (io.ReadCloser, error) {
	executable, err := exec.LookPath("gh")
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, executable, args...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &boundedBuffer{}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return nil, err
	}
	return &commandStream{cmd: command, stdout: stdout, stderr: stderr}, nil
}
