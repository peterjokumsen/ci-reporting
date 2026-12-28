package screenshotreport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ExpectedScenario describes one expected screenshot coverage cell without
// creating an actual image entry or affecting summary counts.
type ExpectedScenario struct {
	Platform string `json:"platform"`
	App      string `json:"app"`
	Device   string `json:"device"`
	State    string `json:"state"`
	Theme    string `json:"theme,omitempty"`
	Outcome  string `json:"outcome,omitempty"`
}

// ValidateExpectedCoverage validates consumer-provided expected coverage
// scenarios against the public manifest contract.
func ValidateExpectedCoverage(scenarios []ExpectedScenario) error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	validateExpectedScenarios(scenarios, add)
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

// ParseExpectedCoverage parses expected coverage scenarios from a JSON array
// or an object with an "expected" array. Consumer repositories define their own
// matrix; the report tooling carries no repository-specific scenarios.
func ParseExpectedCoverage(data []byte) ([]ExpectedScenario, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, errors.New("expected coverage config must contain scenarios")
	}
	var scenarios []ExpectedScenario
	if err := json.Unmarshal(trimmed, &scenarios); err != nil {
		var envelope struct {
			Expected []ExpectedScenario `json:"expected"`
		}
		if err := json.Unmarshal(trimmed, &envelope); err != nil {
			return nil, errors.New("expected coverage config must be a JSON array or object with an expected array")
		}
		if envelope.Expected == nil {
			return nil, errors.New("expected coverage config must contain an expected array")
		}
		scenarios = envelope.Expected
	}
	if err := ValidateExpectedCoverage(scenarios); err != nil {
		return nil, err
	}
	return scenarios, nil
}

// LoadExpectedCoverage reads a consumer-provided expected coverage config file.
func LoadExpectedCoverage(path string) ([]ExpectedScenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read expected coverage %s: %w", path, err)
	}
	scenarios, err := ParseExpectedCoverage(data)
	if err != nil {
		return nil, fmt.Errorf("parse expected coverage %s: %w", path, err)
	}
	return scenarios, nil
}
