package ghapi

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ErrorKind classifies read-only GitHub API failures for bounded retry policy.
type ErrorKind string

const (
	ErrorKindTransient   ErrorKind = "transient"
	ErrorKindRateLimited ErrorKind = "rate-limited"
	ErrorKindAuth        ErrorKind = "authentication"
	ErrorKindNotFound    ErrorKind = "not-found"
	ErrorKindValidation  ErrorKind = "validation"
	ErrorKindPermanent   ErrorKind = "permanent"
)

// DefaultMaxAttempts and DefaultBaseDelay bound safe read-only retries.
const (
	DefaultMaxAttempts = 3
	DefaultBaseDelay   = 100 * time.Millisecond
	DefaultMaxDelay    = 2 * time.Second
)

// IsRetryable reports whether a classified API error is safe to retry for a
// read-only request. Authentication, validation, not-found and permanent
// failures are explicitly non-retryable.
func IsRetryable(err error) bool {
	return retryableKind(Classify(err))
}

func retryableKind(kind ErrorKind) bool {
	return kind == ErrorKindTransient || kind == ErrorKindRateLimited
}

// Classify returns the retry/error classification for a GitHub API failure.
func Classify(err error) ErrorKind {
	if err == nil {
		return ErrorKindPermanent
	}
	return classifyMessage(strings.ToLower(err.Error()))
}

var (
	statusPattern     = regexp.MustCompile(`(?i)(?:http\s*|status(?:\s*code)?[\s:=]+)([1-5][0-9]{2})\b`)
	rateLimitPatterns = []string{
		"rate limit", "secondary rate", "abuse detection", "too many requests",
		"retry-after", "retry after",
	}
	transientPatterns = []string{
		"timeout", "timed out", "deadline exceeded", "connection reset", "connection refused",
		"connection closed", "broken pipe", "temporary failure", "tls handshake",
		"i/o timeout", "temporarily unavailable", "service unavailable", "bad gateway",
		"gateway timeout", "unexpected eof", "eof", "network is unreachable", "no such host",
		"server error", "internal server error", "try again",
	}
	authPatterns = []string{
		"http 401", "bad credentials", "requires authentication", "authentication required",
		"not logged into", "gh_token", "github_token", "permission denied", "resource not accessible",
		"forbidden", "http 403",
	}
	validationPatterns = []string{
		"http 400", "http 422", "invalid request", "validation failed", "unprocessable",
	}
	notFoundPatterns = []string{"http 404", "not found", "could not resolve to a repository"}
)

func classifyMessage(message string) ErrorKind {
	if containsAny(message, rateLimitPatterns) {
		return ErrorKindRateLimited
	}
	if kind := classifyStatus(message); kind != "" {
		return kind
	}
	for _, group := range markerGroups() {
		if containsAny(message, group.markers) {
			return group.kind
		}
	}
	return ErrorKindPermanent
}

func classifyStatus(message string) ErrorKind {
	match := statusPattern.FindStringSubmatch(message)
	if match == nil {
		return ""
	}
	switch match[1] {
	case "401", "403":
		return ErrorKindAuth
	case "404":
		return ErrorKindNotFound
	case "429":
		return ErrorKindRateLimited
	case "400", "422":
		return ErrorKindValidation
	}
	if strings.HasPrefix(match[1], "5") {
		return ErrorKindTransient
	}
	return ""
}

type markerGroup struct {
	kind    ErrorKind
	markers []string
}

func markerGroups() []markerGroup {
	return []markerGroup{
		{kind: ErrorKindAuth, markers: authPatterns},
		{kind: ErrorKindValidation, markers: validationPatterns},
		{kind: ErrorKindNotFound, markers: notFoundPatterns},
		{kind: ErrorKindTransient, markers: transientPatterns},
	}
}

func containsAny(message string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// RetryOptions configures bounded read-only retries.
type RetryOptions struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
	Sleep       func(context.Context, time.Duration) error
	Log         func(string)
}

// RetryCall executes one read-only runner call with bounded retries. It is
// intended for idempotent GET/API requests only; writes must never use it.
func RetryCall(
	ctx context.Context,
	runner func(context.Context, ...string) ([]byte, error),
	opts RetryOptions,
	args ...string,
) ([]byte, error) {
	options := normalizeRetryOptions(opts)
	for attempt := 1; ; attempt++ {
		output, err := runner(ctx, args...)
		if err == nil {
			return output, nil
		}
		kind := Classify(err)
		if !retryableKind(kind) {
			return nil, fmt.Errorf("non-retryable %s: %w", kind, err)
		}
		if attempt >= options.MaxAttempts {
			return nil, fmt.Errorf("retryable %s failed after %d attempts: %w", kind, options.MaxAttempts, err)
		}
		if options.Log != nil {
			options.Log(fmt.Sprintf("transient GitHub API %s failure (%s); retrying attempt %d/%d", kind, err, attempt+1, options.MaxAttempts))
		}
		delay := retryDelay(attempt, options.BaseDelay, options.MaxDelay)
		if sleepErr := options.Sleep(ctx, delay); sleepErr != nil {
			return nil, fmt.Errorf("waiting to retry GitHub API request: %w", sleepErr)
		}
	}
}

func normalizeRetryOptions(opts RetryOptions) RetryOptions {
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = DefaultMaxAttempts
	}
	if opts.MaxAttempts > 5 {
		opts.MaxAttempts = 5
	}
	if opts.BaseDelay <= 0 {
		opts.BaseDelay = DefaultBaseDelay
	}
	if opts.MaxDelay <= 0 {
		opts.MaxDelay = DefaultMaxDelay
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepContext
	}
	return opts
}

func retryDelay(attempt int, base, maximum time.Duration) time.Duration {
	delay := base
	for step := 1; step < attempt; step++ {
		delay *= 2
		if delay >= maximum {
			return maximum
		}
	}
	if delay > maximum {
		return maximum
	}
	return delay
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// DefaultRetryCall wraps a read-only gh runner with the bounded default policy.
func DefaultRetryCall(ctx context.Context, runner func(context.Context, ...string) ([]byte, error), args ...string) ([]byte, error) {
	return RetryCall(ctx, runner, RetryOptions{}, args...)
}
