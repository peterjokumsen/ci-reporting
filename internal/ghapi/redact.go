package ghapi

import (
	"regexp"
	"strings"
)

var (
	secretPattern   = regexp.MustCompile(`(gh[pousr]_[A-Za-z0-9_]{8,}|github_pat_[A-Za-z0-9_]{8,}|Bearer\s+[A-Za-z0-9._~+/=-]{8,})`)
	urlQueryPattern = regexp.MustCompile(`(https?://[^\s"'<>?#]+)\?[^\s"'<>]*`)
)

// Redact removes credentials and URL query parameters (including signed URL
// tokens) from diagnostics and errors.
func Redact(value string) string {
	redacted := secretPattern.ReplaceAllString(value, "[redacted]")
	return urlQueryPattern.ReplaceAllString(redacted, "$1?[redacted]")
}

// RedactWithToken also removes a specific bearer token that may not match the
// standard GitHub token prefixes.
func RedactWithToken(value, token string) string {
	if strings.TrimSpace(token) != "" {
		value = strings.ReplaceAll(value, token, "[redacted]")
	}
	return Redact(value)
}
