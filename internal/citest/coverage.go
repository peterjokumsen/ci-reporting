package citest

import (
	"bytes"
	"errors"
	"fmt"
	"math"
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
	lines, err := coverageLines(data)
	if err != nil {
		return nil, err
	}
	blocks := make([]coverBlock, 0, len(lines))
	seen := map[string]bool{}
	for _, line := range lines {
		block, err := parseCoverBlock(line)
		if err != nil {
			return nil, err
		}
		key := block.key()
		if seen[key] {
			return nil, fmt.Errorf("coverage profile duplicates block %s", key)
		}
		seen[key] = true
		blocks = append(blocks, block)
	}
	return blocks, nil
}

func coverageLines(data []byte) ([]string, error) {
	if len(data) == 0 {
		return nil, errors.New("coverage profile is empty")
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) == 0 || lines[0] != "mode: atomic" {
		return nil, errors.New("coverage profile must start with mode: atomic")
	}
	for index, line := range lines[1:] {
		if line == "" {
			return nil, fmt.Errorf("coverage profile line %d is empty", index+2)
		}
	}
	return lines[1:], nil
}

func parseCoverBlock(line string) (coverBlock, error) {
	match := coverLinePattern.FindStringSubmatch(line)
	if match == nil {
		return coverBlock{}, fmt.Errorf("coverage profile line is malformed: %q", line)
	}
	startLine, err := coverInt(match[2])
	if err != nil {
		return coverBlock{}, err
	}
	startCol, err := coverInt(match[3])
	if err != nil {
		return coverBlock{}, err
	}
	endLine, err := coverInt(match[4])
	if err != nil {
		return coverBlock{}, err
	}
	endCol, err := coverInt(match[5])
	if err != nil {
		return coverBlock{}, err
	}
	numStmt, err := coverInt(match[6])
	if err != nil {
		return coverBlock{}, err
	}
	count, err := strconv.ParseInt(match[7], 10, 64)
	if err != nil || count < 0 {
		return coverBlock{}, fmt.Errorf("coverage profile has invalid count %q", match[7])
	}
	if match[1] == "" || strings.ContainsAny(match[1], "\r\n") {
		return coverBlock{}, errors.New("coverage profile has invalid file path")
	}
	if startLine <= 0 || endLine < startLine || startCol < 0 || endCol < 0 {
		return coverBlock{}, errors.New("coverage profile has invalid block range")
	}
	return coverBlock{
		file: match[1], startLine: startLine, startCol: startCol,
		endLine: endLine, endCol: endCol, numStmt: numStmt, count: count,
	}, nil
}

func coverInt(value string) (int, error) {
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("coverage profile has invalid integer %q", value)
	}
	return parsed, nil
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
		if err := addCoverageBlocks(merged, blocks); err != nil {
			return nil, err
		}
	}
	return formatCoverageBlocks(merged), nil
}

func addCoverageBlocks(merged map[string]coverBlock, blocks []coverBlock) error {
	for _, block := range blocks {
		key := block.key()
		existing, ok := merged[key]
		if !ok {
			merged[key] = block
			continue
		}
		if existing.numStmt != block.numStmt {
			return fmt.Errorf("incompatible coverage block %s: statement counts %d and %d", key, existing.numStmt, block.numStmt)
		}
		if existing.count > math.MaxInt64-block.count {
			return fmt.Errorf("coverage count overflow for block %s", key)
		}
		existing.count += block.count
		merged[key] = existing
	}
	return nil
}

func formatCoverageBlocks(merged map[string]coverBlock) []byte {
	blocks := make([]coverBlock, 0, len(merged))
	for _, block := range merged {
		blocks = append(blocks, block)
	}
	sort.Slice(blocks, func(i, j int) bool {
		return coverageBlockLess(blocks[i], blocks[j])
	})
	var output bytes.Buffer
	output.WriteString("mode: atomic\n")
	for _, block := range blocks {
		fmt.Fprintf(&output, "%s:%d.%d,%d.%d %d %d\n", block.file, block.startLine, block.startCol, block.endLine, block.endCol, block.numStmt, block.count)
	}
	return output.Bytes()
}

func coverageBlockLess(a, b coverBlock) bool {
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

// WriteCoverageProfile writes a coverage profile atomically.
func WriteCoverageProfile(path string, data []byte) error {
	return writeFileAtomic(path, data)
}
