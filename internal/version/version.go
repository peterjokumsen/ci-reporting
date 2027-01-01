// Package version reports the ci-reporting release identity.
package version

import (
	"runtime/debug"
	"strings"
)

// FallbackVersion is used for source builds that have no build metadata.
const FallbackVersion = "v0.9.0" // x-release-please-version

// Version can be injected at build time with:
//
//	-ldflags "-X github.com/peterjokumsen/ci-reporting/internal/version.Version=v1.2.3"
var Version string

// String returns the release version with a leading "v" when available.
func String() string {
	if value := strings.TrimSpace(Version); value != "" {
		return normalize(value)
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if value := strings.TrimSpace(info.Main.Version); value != "" && value != "(devel)" {
			return normalize(value)
		}
	}
	return FallbackVersion
}

// Major extracts the semantic-version major component for compatibility checks.
func Major(value string) (string, bool) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(value), "v"))
	if trimmed == "" {
		return "", false
	}
	major, _, _ := strings.Cut(trimmed, ".")
	if major == "" {
		return "", false
	}
	for _, char := range major {
		if char < '0' || char > '9' {
			return "", false
		}
	}
	return major, true
}

func normalize(value string) string {
	if strings.HasPrefix(value, "v") {
		return value
	}
	return "v" + value
}
