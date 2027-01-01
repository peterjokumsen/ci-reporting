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
	Terminal map[string]bool // package/test -> terminal event observed
}

// ValidateGoTestJSONStream validates one `go test -json` event stream.
func ValidateGoTestJSONStream(data []byte) (GoTestJSONResult, error) {
	result := GoTestJSONResult{Terminal: map[string]bool{}}
	if len(data) == 0 {
		return result, errors.New("go test JSON stream is empty")
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			return result, fmt.Errorf("go test JSON line %d is malformed", lineNumber)
		}
		var event goTestEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return result, fmt.Errorf("go test JSON line %d: %w", lineNumber, err)
		}
		if event.Test == "" || strings.Contains(event.Test, "/") {
			continue
		}
		if event.Action != "pass" && event.Action != "fail" && event.Action != "skip" {
			continue
		}
		if event.Package == "" {
			return result, fmt.Errorf("go test JSON line %d has terminal test event without package", lineNumber)
		}
		key := event.Package + "\x00" + event.Test
		if result.Terminal[key] {
			return result, fmt.Errorf("go test JSON stream has duplicate terminal event for %s/%s", event.Package, event.Test)
		}
		result.Terminal[key] = true
	}
	if err := scanner.Err(); err != nil {
		return result, err
	}
	if len(result.Terminal) == 0 {
		return result, errors.New("go test JSON stream has no terminal test results")
	}
	return result, nil
}

// ValidateShardJSON checks a shard stream against its exact assignment set.
func ValidateShardJSON(data []byte, assignments []TestAssignment) (GoTestJSONResult, error) {
	raw, err := ValidateGoTestJSONStream(data)
	if err != nil {
		return raw, err
	}
	expected := map[string]TestAssignment{}
	covered := map[string]bool{}
	for _, assignment := range assignments {
		key := assignment.Package + "\x00" + assignment.Test
		expected[key] = assignment
		covered[key] = false
	}
	result := GoTestJSONResult{Terminal: map[string]bool{}}
	var unexpected []string
	for rawKey := range raw.Terminal {
		parts := strings.SplitN(rawKey, "\x00", 2)
		eventPackage, test := parts[0], parts[1]
		matched := false
		for key, assignment := range expected {
			if assignment.Test != test {
				continue
			}
			if eventPackage != assignment.Package && !strings.HasSuffix(eventPackage, "/"+assignment.Package) {
				continue
			}
			if covered[key] {
				return result, fmt.Errorf("go test JSON stream has duplicate terminal event for %s/%s", assignment.Package, test)
			}
			covered[key] = true
			result.Terminal[key] = true
			matched = true
			break
		}
		if !matched {
			unexpected = append(unexpected, eventPackage+"/"+test)
		}
	}
	var missing []string
	for key, seen := range covered {
		if !seen {
			missing = append(missing, strings.ReplaceAll(key, "\x00", "/"))
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return result, fmt.Errorf("go test JSON missing assigned tests: %s", strings.Join(missing, ", "))
	}
	if len(unexpected) > 0 {
		sort.Strings(unexpected)
		return result, fmt.Errorf("go test JSON contains unassigned tests: %s", strings.Join(unexpected, ", "))
	}
	return result, nil
}

// MergeGoTestJSONStreams preserves every validated event line in shard order.
func MergeGoTestJSONStreams(streams [][]byte) ([]byte, error) {
	if len(streams) == 0 {
		return nil, errors.New("no go test JSON streams supplied")
	}
	var output bytes.Buffer
	for index, stream := range streams {
		if len(stream) == 0 {
			return nil, fmt.Errorf("go test JSON stream %d is empty", index+1)
		}
		scanner := bufio.NewScanner(bytes.NewReader(stream))
		scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			if !json.Valid([]byte(line)) {
				return nil, fmt.Errorf("go test JSON stream %d contains malformed line", index+1)
			}
			output.WriteString(line)
			output.WriteByte('\n')
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("read go test JSON stream %d: %w", index+1, err)
		}
	}
	if output.Len() == 0 {
		return nil, errors.New("merged go test JSON is empty")
	}
	return output.Bytes(), nil
}
