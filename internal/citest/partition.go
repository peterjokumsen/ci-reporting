// Package citest provides the deterministic Go test partition, shard runner,
// evidence merger and release-packaging input validation used by CI.
package citest

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed partition.json
var partitionJSON []byte

// Lanes is the stable ordered list of independently scheduled Go test lanes.
var Lanes = []string{
	"go-unit",
	"go-release-lifecycle",
	"go-cli-integration",
	"go-release-packaging",
}

// SonarLocalPlatforms is the canonical supported standalone release target set.
var SonarLocalPlatforms = []string{
	"linux-amd64",
	"linux-arm64",
	"darwin-amd64",
	"darwin-arm64",
	"windows-amd64",
}

var (
	lanePattern  = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	shardPattern = regexp.MustCompile(`^[a-z0-9]+$`)
	packageName  = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
	testName     = regexp.MustCompile(`^(Test|Fuzz)[A-Za-z0-9_]+$`)
)

// Partition is the maintained test ownership manifest.
type Partition struct {
	SchemaVersion        int                   `json:"schemaVersion"`
	Lanes                map[string]LaneConfig `json:"lanes"`
	Assignments          []TestAssignment      `json:"assignments"`
	CoverageOnlyPackages []string              `json:"coverageOnlyPackages"`
}

// LaneConfig lists the deterministic shards configured for a lane.
type LaneConfig struct {
	Shards []string `json:"shards"`
}

// TestAssignment assigns one top-level test to exactly one lane shard.
type TestAssignment struct {
	Package string `json:"package"`
	Test    string `json:"test"`
	Lane    string `json:"lane"`
	Shard   string `json:"shard"`
}

// ShardKey identifies one lane shard.
type ShardKey struct {
	Lane  string
	Shard string
}

// LoadPartition parses and structurally validates the embedded manifest.
func LoadPartition() (*Partition, error) {
	var partition Partition
	if err := json.Unmarshal(partitionJSON, &partition); err != nil {
		return nil, fmt.Errorf("parse test partition: %w", err)
	}
	if err := partition.Validate(); err != nil {
		return nil, err
	}
	return &partition, nil
}

// Validate validates manifest structure and uniqueness.
func (p *Partition) Validate() error {
	if p == nil {
		return errors.New("nil test partition")
	}
	if p.SchemaVersion != 1 {
		return fmt.Errorf("unsupported test partition schemaVersion %d", p.SchemaVersion)
	}
	if len(p.Lanes) != len(Lanes) {
		return fmt.Errorf("test partition lanes = %v, want exactly %v", sortedMapKeys(p.Lanes), Lanes)
	}
	for _, lane := range Lanes {
		config, ok := p.Lanes[lane]
		if !ok {
			return fmt.Errorf("test partition missing lane %q", lane)
		}
		if len(config.Shards) == 0 {
			return fmt.Errorf("lane %q has no shards", lane)
		}
		seen := map[string]bool{}
		for _, shard := range config.Shards {
			if !shardPattern.MatchString(shard) {
				return fmt.Errorf("lane %q has invalid shard %q", lane, shard)
			}
			if seen[shard] {
				return fmt.Errorf("lane %q has duplicate shard %q", lane, shard)
			}
			seen[shard] = true
		}
	}
	seenCoverageOnly := map[string]bool{}
	for _, pkg := range p.CoverageOnlyPackages {
		if !packageName.MatchString(pkg) || strings.HasPrefix(pkg, "/") || strings.Contains(pkg, "..") {
			return fmt.Errorf("invalid coverage-only package %q", pkg)
		}
		if seenCoverageOnly[pkg] {
			return fmt.Errorf("duplicate coverage-only package %q", pkg)
		}
		seenCoverageOnly[pkg] = true
	}
	seenAssignments := map[string]bool{}
	shardCounts := map[ShardKey]int{}
	for _, assignment := range p.Assignments {
		if !packageName.MatchString(assignment.Package) || strings.HasPrefix(assignment.Package, "/") || strings.Contains(assignment.Package, "..") {
			return fmt.Errorf("invalid assignment package %q", assignment.Package)
		}
		if !testName.MatchString(assignment.Test) {
			return fmt.Errorf("invalid assignment test %q", assignment.Test)
		}
		if !lanePattern.MatchString(assignment.Lane) {
			return fmt.Errorf("invalid assignment lane %q", assignment.Lane)
		}
		config, ok := p.Lanes[assignment.Lane]
		if !ok {
			return fmt.Errorf("assignment %s/%s references unknown lane %q", assignment.Package, assignment.Test, assignment.Lane)
		}
		foundShard := false
		for _, shard := range config.Shards {
			if shard == assignment.Shard {
				foundShard = true
				break
			}
		}
		if !foundShard {
			return fmt.Errorf("assignment %s/%s references unknown shard %q in lane %q", assignment.Package, assignment.Test, assignment.Shard, assignment.Lane)
		}
		key := assignment.Package + "\x00" + assignment.Test
		if seenAssignments[key] {
			return fmt.Errorf("duplicate test assignment %s/%s", assignment.Package, assignment.Test)
		}
		seenAssignments[key] = true
		shardCounts[ShardKey{assignment.Lane, assignment.Shard}]++
	}
	for _, lane := range Lanes {
		for _, shard := range p.Lanes[lane].Shards {
			if shardCounts[ShardKey{lane, shard}] == 0 {
				return fmt.Errorf("lane %q shard %q has no assigned tests", lane, shard)
			}
		}
	}
	return nil
}

func sortedMapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// ShardKeys returns manifest shards in deterministic lane/shard order.
func (p *Partition) ShardKeys() []ShardKey {
	var keys []ShardKey
	for _, lane := range Lanes {
		config, ok := p.Lanes[lane]
		if !ok {
			continue
		}
		shards := append([]string(nil), config.Shards...)
		sort.Strings(shards)
		for _, shard := range shards {
			keys = append(keys, ShardKey{lane, shard})
		}
	}
	return keys
}

// AssignmentsFor returns sorted assignments for one lane shard.
func (p *Partition) AssignmentsFor(lane, shard string) []TestAssignment {
	var result []TestAssignment
	for _, assignment := range p.Assignments {
		if assignment.Lane == lane && assignment.Shard == shard {
			result = append(result, assignment)
		}
	}
	sortAssignments(result)
	return result
}

func sortAssignments(assignments []TestAssignment) {
	sort.Slice(assignments, func(i, j int) bool {
		if assignments[i].Package != assignments[j].Package {
			return assignments[i].Package < assignments[j].Package
		}
		return assignments[i].Test < assignments[j].Test
	})
}

// ValidateSource verifies every discovered top-level Go test is assigned
// exactly once and no assignment references a missing test.
func (p *Partition) ValidateSource(root string) error {
	discovered, err := DiscoverTests(root)
	if err != nil {
		return err
	}
	byName := map[string]string{}
	for pkg, tests := range discovered {
		for name := range tests {
			if existing, ok := byName[name]; ok {
				return fmt.Errorf("test name %s is not globally unique: %s and %s", name, existing, pkg)
			}
			byName[name] = pkg
		}
	}
	assigned := map[string]bool{}
	for _, assignment := range p.Assignments {
		key := assignment.Package + "\x00" + assignment.Test
		assigned[key] = true
		tests, ok := discovered[assignment.Package]
		if !ok {
			return fmt.Errorf("assignment %s/%s references a package with no discovered tests", assignment.Package, assignment.Test)
		}
		if !tests[assignment.Test] {
			return fmt.Errorf("assignment %s/%s references an undiscovered test", assignment.Package, assignment.Test)
		}
	}
	var missing []string
	for pkg, tests := range discovered {
		for name := range tests {
			if !assigned[pkg+"\x00"+name] {
				missing = append(missing, pkg+"/"+name)
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("discovered tests missing from partition: %s", strings.Join(missing, ", "))
	}
	if err := p.validateCoverageOnlyPackages(root, discovered); err != nil {
		return err
	}
	return nil
}

func (p *Partition) validateCoverageOnlyPackages(root string, discovered map[string]map[string]bool) error {
	allPackages := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == root {
				return nil
			}
			switch entry.Name() {
			case ".git", "node_modules", "vendor", "dist", "web", "e2e", ".cache":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			relative, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			allPackages[filepath.ToSlash(relative)] = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	expected := map[string]bool{}
	for pkg := range allPackages {
		if _, hasTests := discovered[pkg]; !hasTests {
			expected[pkg] = true
		}
	}
	configured := map[string]bool{}
	for _, pkg := range p.CoverageOnlyPackages {
		configured[pkg] = true
		if !expected[pkg] {
			return fmt.Errorf("coverage-only package %q is missing or has tests", pkg)
		}
	}
	var missing []string
	for pkg := range expected {
		if !configured[pkg] {
			missing = append(missing, pkg)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("packages without tests missing from coverageOnlyPackages: %s", strings.Join(missing, ", "))
	}
	return nil
}

// CoverageOnlyLaneShard returns the shard responsible for instrumenting
// packages without Go tests so merged coverage matches `go test ./...`.
func (p *Partition) CoverageOnlyLaneShard() (string, string) {
	lane := Lanes[0]
	shards := append([]string(nil), p.Lanes[lane].Shards...)
	sort.Strings(shards)
	return lane, shards[0]
}

// DiscoverTests parses Go test sources under root and returns top-level
// Test*/Fuzz* functions keyed by repository-relative package directory.
func DiscoverTests(root string) (map[string]map[string]bool, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	result := map[string]map[string]bool{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == root {
				return nil
			}
			switch entry.Name() {
			case ".git", "node_modules", "vendor", "dist", "web", "e2e", ".cache":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		relativeDir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		relativeDir = filepath.ToSlash(relativeDir)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Type == nil {
				continue
			}
			if !testName.MatchString(fn.Name.Name) || !isGoTestSignature(fn.Type) {
				continue
			}
			if result[relativeDir] == nil {
				result[relativeDir] = map[string]bool{}
			}
			if result[relativeDir][fn.Name.Name] {
				return fmt.Errorf("duplicate test function %s in package %s", fn.Name.Name, relativeDir)
			}
			result[relativeDir][fn.Name.Name] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func isGoTestSignature(fn *ast.FuncType) bool {
	if fn.Params == nil || len(fn.Params.List) != 1 {
		return false
	}
	star, ok := fn.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	selector, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := selector.X.(*ast.Ident)
	if !ok || ident.Name != "testing" {
		return false
	}
	return selector.Sel.Name == "T" || selector.Sel.Name == "F"
}

// validateStrictJSON unmarshals JSON with unknown fields rejected.
func validateStrictJSON(data []byte, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return errors.New("unexpected trailing JSON content")
	} else if !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// readRegularFile reads a non-symlink regular file.
func readRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular non-symlink file", path)
	}
	return os.ReadFile(path)
}
