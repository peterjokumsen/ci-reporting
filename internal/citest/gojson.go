package citest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type goTestEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
}

// GoTestJSONResult summarizes terminal top-level test results in a stream.
type GoTestJSONResult struct {
	Terminal map[string]bool
}

// ValidateGoTestJSONStream validates one `go test -json` event stream.
func ValidateGoTestJSONStream(data []byte) (GoTestJSONResult, error) {
	lines, err := jsonLines(data)
	if err != nil {
		return GoTestJSONResult{}, err
	}
	terminal, err := terminalEvents(lines)
	if err != nil {
		return GoTestJSONResult{}, err
	}
	if len(terminal) == 0 {
		return GoTestJSONResult{}, errors.New("go test JSON stream has no terminal test results")
	}
	return GoTestJSONResult{Terminal: terminal}, nil
}

func jsonLines(data []byte) ([]string, error) {
	if len(data) == 0 {
		return nil, errors.New("go test JSON stream is empty")
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var lines []string
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			return nil, fmt.Errorf("go test JSON line %d is malformed", lineNumber)
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}

func terminalEvents(lines []string) (map[string]bool, error) {
	terminal := map[string]bool{}
	for _, line := range lines {
		var event goTestEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return nil, err
		}
		if !terminalEvent(event) {
			continue
		}
		if event.Package == "" {
			return nil, errors.New("go test JSON has terminal test event without package")
		}
		key := event.Package + "\x00" + event.Test
		if terminal[key] {
			return nil, fmt.Errorf("go test JSON has duplicate terminal event for %s/%s", event.Package, event.Test)
		}
		terminal[key] = true
	}
	return terminal, nil
}

func terminalEvent(event goTestEvent) bool {
	if event.Test == "" || strings.Contains(event.Test, "/") {
		return false
	}
	return event.Action == "pass" || event.Action == "fail" || event.Action == "skip"
}

// ValidateShardJSON checks a shard stream against its exact assignment set.
func ValidateShardJSON(data []byte, assignments []Assignment) (GoTestJSONResult, error) {
	raw, err := ValidateGoTestJSONStream(data)
	if err != nil {
		return raw, err
	}
	expected := make(map[string]Assignment, len(assignments))
	for _, assignment := range assignments {
		expected[assignment.Package+"\x00"+assignment.Test] = assignment
	}
	matched := map[string]bool{}
	var unexpected []string
	for rawKey := range raw.Terminal {
		key, ok := matchAssignment(rawKey, expected)
		if !ok {
			unexpected = append(unexpected, strings.ReplaceAll(rawKey, "\x00", "/"))
			continue
		}
		if matched[key] {
			return raw, fmt.Errorf("go test JSON has duplicate terminal event for %s", strings.ReplaceAll(key, "\x00", "/"))
		}
		matched[key] = true
	}
	return validateMatchedAssignments(matched, expected, unexpected)
}

func matchAssignment(rawKey string, expected map[string]Assignment) (string, bool) {
	parts := strings.SplitN(rawKey, "\x00", 2)
	eventPackage, test := parts[0], parts[1]
	for key, assignment := range expected {
		if assignment.Test != test {
			continue
		}
		if eventPackage == assignment.Package || strings.HasSuffix(eventPackage, "/"+assignment.Package) {
			return key, true
		}
	}
	return "", false
}

func validateMatchedAssignments(matched map[string]bool, expected map[string]Assignment, unexpected []string) (GoTestJSONResult, error) {
	var missing []string
	for key := range expected {
		if !matched[key] {
			missing = append(missing, strings.ReplaceAll(key, "\x00", "/"))
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return GoTestJSONResult{}, fmt.Errorf("go test JSON missing assigned tests: %s", strings.Join(missing, ", "))
	}
	if len(unexpected) > 0 {
		sort.Strings(unexpected)
		return GoTestJSONResult{}, fmt.Errorf("go test JSON contains unassigned tests: %s", strings.Join(unexpected, ", "))
	}
	return GoTestJSONResult{Terminal: matched}, nil
}

// MergeGoTestJSONStreams preserves every validated event line in shard order.
func MergeGoTestJSONStreams(streams [][]byte) ([]byte, error) {
	if len(streams) == 0 {
		return nil, errors.New("no go test JSON streams supplied")
	}
	var output bytes.Buffer
	for index, stream := range streams {
		lines, err := jsonLines(stream)
		if err != nil {
			return nil, fmt.Errorf("go test JSON stream %d: %w", index+1, err)
		}
		for _, line := range lines {
			output.WriteString(line)
			output.WriteByte('\n')
		}
	}
	if output.Len() == 0 {
		return nil, errors.New("merged go test JSON is empty")
	}
	return output.Bytes(), nil
}
