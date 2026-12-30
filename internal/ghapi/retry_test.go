package ghapi

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRetryCallRetriesTransientAndRateLimitFailures(t *testing.T) {
	for _, failure := range []string{
		"HTTP 503 Service Unavailable",
		"HTTP 429 Too Many Requests",
		"HTTP 403 API rate limit exceeded",
		"Post request: i/o timeout",
		"connection reset by peer",
	} {
		t.Run(failure, func(t *testing.T) {
			attempts := 0
			sleeps := 0
			var logs []string
			output, err := RetryCall(context.Background(), func(context.Context, ...string) ([]byte, error) {
				attempts++
				if attempts < 3 {
					return nil, errors.New(failure)
				}
				return []byte(`{"ok":true}`), nil
			}, RetryOptions{
				MaxAttempts: 3,
				BaseDelay:   time.Millisecond,
				Sleep: func(context.Context, time.Duration) error {
					sleeps++
					return nil
				},
				Log: func(message string) { logs = append(logs, message) },
			}, "api", "repos/acme/widgets")
			if err != nil {
				t.Fatal(err)
			}
			if string(output) != `{"ok":true}` || attempts != 3 || sleeps != 2 || len(logs) != 2 {
				t.Fatalf("output=%s attempts=%d sleeps=%d logs=%v", output, attempts, sleeps, logs)
			}
		})
	}
}

func TestRetryCallNeverRetriesNonRetryableFailures(t *testing.T) {
	for _, failure := range []string{
		"HTTP 401 Bad credentials",
		"HTTP 403 Resource not accessible by integration",
		"HTTP 404 Not Found",
		"HTTP 422 Validation Failed",
		"malformed JSON response",
	} {
		t.Run(failure, func(t *testing.T) {
			attempts := 0
			_, err := RetryCall(context.Background(), func(context.Context, ...string) ([]byte, error) {
				attempts++
				return nil, errors.New(failure)
			}, RetryOptions{
				MaxAttempts: 3,
				Sleep: func(context.Context, time.Duration) error {
					t.Fatal("non-retryable failure must not sleep")
					return nil
				},
			}, "api", "endpoint")
			if err == nil || !strings.Contains(err.Error(), "non-retryable") {
				t.Fatalf("error = %v", err)
			}
			if attempts != 1 {
				t.Fatalf("attempts = %d, want 1", attempts)
			}
		})
	}
}

func TestRetryCallIsBoundedAndHonorsContextCancellation(t *testing.T) {
	attempts := 0
	_, err := RetryCall(context.Background(), func(context.Context, ...string) ([]byte, error) {
		attempts++
		return nil, errors.New("HTTP 502 Bad Gateway")
	}, RetryOptions{
		MaxAttempts: 10,
		BaseDelay:   time.Millisecond,
		Sleep: func(context.Context, time.Duration) error {
			return nil
		},
	}, "api", "endpoint")
	if err == nil || !strings.Contains(err.Error(), "after 5 attempts") || attempts != 5 {
		t.Fatalf("err=%v attempts=%d", err, attempts)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	attempts = 0
	_, err = RetryCall(ctx, func(context.Context, ...string) ([]byte, error) {
		attempts++
		return nil, errors.New("HTTP 503 Service Unavailable")
	}, RetryOptions{MaxAttempts: 3}, "api", "endpoint")
	if err == nil || !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatalf("err=%v attempts=%d", err, attempts)
	}
}

func TestClassifyAndRetryability(t *testing.T) {
	cases := map[string]ErrorKind{
		"HTTP 401 Unauthorized":        ErrorKindAuth,
		"HTTP 403 rate limit exceeded": ErrorKindRateLimited,
		"HTTP 403 forbidden":           ErrorKindAuth,
		"HTTP 404 Not Found":           ErrorKindNotFound,
		"HTTP 422 validation failed":   ErrorKindValidation,
		"HTTP 503 Service Unavailable": ErrorKindTransient,
		"dial tcp: i/o timeout":        ErrorKindTransient,
		"unexpected response shape":    ErrorKindPermanent,
	}
	for message, kind := range cases {
		err := errors.New(message)
		if got := Classify(err); got != kind {
			t.Errorf("Classify(%q) = %s, want %s", message, got, kind)
		}
		wantRetry := kind == ErrorKindTransient || kind == ErrorKindRateLimited
		if got := IsRetryable(err); got != wantRetry {
			t.Errorf("IsRetryable(%q) = %v, want %v", message, got, wantRetry)
		}
	}
	if IsRetryable(nil) {
		t.Fatal("nil error must not be retryable")
	}
}

func TestClassifyCoversStatusCodesAndMarkerGroups(t *testing.T) {
	cases := map[string]ErrorKind{
		"status code 401":                      ErrorKindAuth,
		"status 403":                           ErrorKindAuth,
		"status code 404":                      ErrorKindNotFound,
		"status code 429":                      ErrorKindRateLimited,
		"status code 400":                      ErrorKindValidation,
		"status code 422":                      ErrorKindValidation,
		"status code 503":                      ErrorKindTransient,
		"status code 301":                      ErrorKindPermanent,
		"bad credentials":                      ErrorKindAuth,
		"validation failed for request":        ErrorKindValidation,
		"could not resolve to a repository":    ErrorKindNotFound,
		"temporary failure in name resolution": ErrorKindTransient,
		"too many requests":                    ErrorKindRateLimited,
		"unrecognised failure":                 ErrorKindPermanent,
	}
	for message, want := range cases {
		if got := Classify(errors.New(message)); got != want {
			t.Errorf("Classify(%q) = %s, want %s", message, got, want)
		}
	}
}

func TestRetryDelayBoundsSleepAndErrorPaths(t *testing.T) {
	if got := retryDelay(2, 10*time.Millisecond, time.Second); got != 20*time.Millisecond {
		t.Fatalf("retryDelay normal = %v", got)
	}
	if got := retryDelay(4, time.Second, 3*time.Second); got != 3*time.Second {
		t.Fatalf("retryDelay loop clamp = %v", got)
	}
	if got := retryDelay(1, 5*time.Second, time.Second); got != time.Second {
		t.Fatalf("retryDelay final clamp = %v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepContext(ctx, time.Millisecond); !errors.Is(err, context.Canceled) {
		t.Fatalf("sleepContext canceled = %v", err)
	}
	if err := sleepContext(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("sleepContext normal = %v", err)
	}
	sentinel := errors.New("sleep interrupted")
	_, err := RetryCall(context.Background(), func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("HTTP 503 Service Unavailable")
	}, RetryOptions{
		MaxAttempts: 3,
		BaseDelay:   time.Millisecond,
		Sleep: func(context.Context, time.Duration) error {
			return sentinel
		},
	}, "api", "endpoint")
	if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "waiting to retry") {
		t.Fatalf("sleep error = %v", err)
	}
	if got := normalizeRetryOptions(RetryOptions{MaxAttempts: 10, BaseDelay: -1, MaxDelay: -1}).MaxAttempts; got != 5 {
		t.Fatalf("normalized MaxAttempts = %d", got)
	}
}

func TestDefaultRetryCallSuccess(t *testing.T) {
	output, err := DefaultRetryCall(context.Background(), func(context.Context, ...string) ([]byte, error) {
		return []byte("ok"), nil
	}, "api", "endpoint")
	if err != nil || string(output) != "ok" {
		t.Fatalf("output=%q err=%v", output, err)
	}
}
