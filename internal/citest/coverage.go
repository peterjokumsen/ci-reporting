package citest

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var coverLinePattern = regexp.MustCompile(`^(.+):([0-9]+)\.([0-9]+),([0-9]+)\.([0-9]+) ([0-9]+) ([0-9]+)$`)

type coverBlock struct {
	file      string
	startLine int
	startCol  int
	endLine   int
	endCol    int
	numStmt   int
	count     int64
}

func (b coverBlock) key() string {
	return fmt.Sprintf("%s:%d.%d,%d.%d", b.file, b.startLine, b.startCol, b.endLine, b.endCol)
}

// ParseCoverageProfile parses one atomic Go coverage profile.
func ParseCoverageProfile(data []byte) ([]coverBlock, error) {
	if len(data) == 0 {
		return nil, errors.New("coverage profile is empty")
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) == 0 || lines[0] != "mode: atomic" {
		return nil, fmt.Errorf("coverage profile must start with mode: atomic")
	}
	blocks := make([]coverBlock, 0, len(lines)-1)
	seen := map[string]bool{}
	for index, line := range lines[1:] {
		lineNumber := index + 2
		if line == "" {
			return nil, fmt.Errorf("coverage profile line %d is empty", lineNumber)
		}
		match := coverLinePattern.FindStringSubmatch(line)
		if match == nil {
			return nil, fmt.Errorf("coverage profile line %d is malformed: %q", lineNumber, line)
		}
		parseInt := func(value string) (int, error) {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 0 {
				return 0, fmt.Errorf("invalid integer %q", value)
			}
			return parsed, nil
		}
		startLine, err := parseInt(match[2])
		if err != nil {
			return nil, fmt.Errorf("coverage profile line %d: %w", lineNumber, err)
		}
		startCol, err := parseInt(match[3])
		if err != nil {
			return nil, fmt.Errorf("coverage profile line %d: %w", lineNumber, err)
		}
		endLine, err := parseInt(match[4])
		if err != nil {
			return nil, fmt.Errorf("coverage profile line %d: %w", lineNumber, err)
		}
		endCol, err := parseInt(match[5])
		if err != nil {
			return nil, fmt.Errorf("coverage profile line %d: %w", lineNumber, err)
		}
		numStmt, err := parseInt(match[6])
		if err != nil {
			return nil, fmt.Errorf("coverage profile line %d: %w", lineNumber, err)
		}
		count, err := strconv.ParseInt(match[7], 10, 64)
		if err != nil || count < 0 {
			return nil, fmt.Errorf("coverage profile line %d has invalid count %q", lineNumber, match[7])
		}
		if match[1] == "" || strings.ContainsAny(match[1], "\r\n") {
			return nil, fmt.Errorf("coverage profile line %d has invalid file path", lineNumber)
		}
		if startLine <= 0 || endLine < startLine || startCol < 0 || endCol < 0 {
			return nil, fmt.Errorf("coverage profile line %d has invalid block range", lineNumber)
		}
		block := coverBlock{
			file: match[1], startLine: startLine, startCol: startCol,
			endLine: endLine, endCol: endCol, numStmt: numStmt, count: count,
		}
		key := block.key()
		if seen[key] {
			return nil, fmt.Errorf("coverage profile line %d duplicates block %s", lineNumber, key)
		}
		seen[key] = true
		blocks = append(blocks, block)
	}
	return blocks, nil
}

// MergeCoverageProfiles merges atomic Go coverage profiles by summing counts
// for identical blocks and emitting deterministic file/block order.
func MergeCoverageProfiles(profiles [][]byte) ([]byte, error) {
	if len(profiles) == 0 {
		return nil, errors.New("no coverage profiles supplied")
	}
	merged := map[string]coverBlock{}
	for index, profile := range profiles {
		blocks, err := ParseCoverageProfile(profile)
		if err != nil {
			return nil, fmt.Errorf("coverage profile %d: %w", index+1, err)
		}
		for _, block := range blocks {
			key := block.key()
			existing, ok := merged[key]
			if ok {
				if existing.numStmt != block.numStmt {
					return nil, fmt.Errorf("incompatible coverage block %s: statement counts %d and %d", key, existing.numStmt, block.numStmt)
				}
				if existing.count > math.MaxInt64-block.count {
					return nil, fmt.Errorf("coverage count overflow for block %s", key)
				}
				existing.count += block.count
				merged[key] = existing
				continue
			}
			merged[key] = block
		}
	}
	blocks := make([]coverBlock, 0, len(merged))
	for _, block := range merged {
		blocks = append(blocks, block)
	}
	sort.Slice(blocks, func(i, j int) bool {
		a, b := blocks[i], blocks[j]
		if a.file != b.file {
			return a.file < b.file
		}
		if a.startLine != b.startLine {
			return a.startLine < b.startLine
		}
		if a.startCol != b.startCol {
			return a.startCol < b.startCol
		}
		if a.endLine != b.endLine {
			return a.endLine < b.endLine
		}
		return a.endCol < b.endCol
	})
	var output bytes.Buffer
	output.WriteString("mode: atomic\n")
	for _, block := range blocks {
		fmt.Fprintf(&output, "%s:%d.%d,%d.%d %d %d\n", block.file, block.startLine, block.startCol, block.endLine, block.endCol, block.numStmt, block.count)
	}
	return output.Bytes(), nil
}

// MergeCoverageFiles merges coverage profile files in order.
func MergeCoverageFiles(paths []string) ([]byte, error) {
	profiles := make([][]byte, 0, len(paths))
	for _, path := range paths {
		data, err := readRegularFile(path)
		if err != nil {
			return nil, fmt.Errorf("read coverage profile %s: %w", path, err)
		}
		profiles = append(profiles, data)
	}
	return MergeCoverageProfiles(profiles)
}

// WriteCoverageProfile writes a merged profile atomically.
func WriteCoverageProfile(path string, data []byte) error {
	if err := os.MkdirAll(filepathDir(path), 0o755); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func filepathDir(path string) string {
	index := strings.LastIndex(path, string(os.PathSeparator))
	if index < 0 {
		return "."
	}
	return path[:index]
}
