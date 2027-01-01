// Package citest provides deterministic Go test sharding, evidence merging and
// CI artifact provenance helpers.
package citest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	// LaneUnit runs ordinary unit and fast contract tests.
	LaneUnit = "go-unit"
	// LaneReleaseLifecycle runs release lifecycle, publication and recovery tests.
	LaneReleaseLifecycle = "go-release-lifecycle"
	// LaneCLIIntegration runs CLI, workflow and consumer integration tests.
	LaneCLIIntegration = "go-cli-integration"
	// LaneReleasePackaging runs release rehearsal, packaging and preflight tests.
	LaneReleasePackaging = "go-release-packaging"

	coverageOutFile = "coverage.out"
	testResultsFile = "go-test.json"
	metadataFile    = "metadata.json"
)

// Lanes is the stable ordered list of Go test lanes.
var Lanes = []string{LaneUnit, LaneReleaseLifecycle, LaneCLIIntegration, LaneReleasePackaging}

// SonarLocalPlatforms is the supported standalone release target set.
var SonarLocalPlatforms = []string{
	"linux-amd64",
	"linux-arm64",
	"darwin-amd64",
	"darwin-arm64",
	"windows-amd64",
}

var laneShards = map[string][]string{
	LaneUnit:             {"1"},
	LaneReleaseLifecycle: {"1", "2"},
	LaneCLIIntegration:   {"1"},
	LaneReleasePackaging: {"1"},
}

var ciReportPackagingFiles = map[string]bool{
	"release_assets_test.go":    true,
	"release_rehearsal_test.go": true,
}

var ciReportIntegrationFiles = map[string]bool{
	"dogfood_scripts_test.go":             true,
	"dogfood_trigger_matrix_test.go":      true,
	"pages_publication_scripts_test.go":   true,
	"release_dispatch_test.go":            true,
	"reusable_report_behavior_test.go":    true,
	"reusable_retention_behavior_test.go": true,
	"snapshot_cli_test.go":                true,
	"workflow_visual_integration_test.go": true,
}

var lifecycleShardExceptions = map[string]string{
	// FNV modulo 2 leaves this heavy test in shard 2; move it to balance both shards.
	"TestPublishDuplicateDispatchAndAlreadyPublishedAreIdempotent": "1",
}

// Assignment assigns one top-level test to a lane shard.
type Assignment struct {
	Package string
	Test    string
	Lane    string
	Shard   string
}

// ShardKey identifies one lane shard.
type ShardKey struct {
	Lane  string
	Shard string
}

// Plan is the discovered, deterministic test ownership plan.
type Plan struct {
	assignments  []Assignment
	coverageOnly []string
}

type discoveredTest struct {
	pkg  string
	name string
	file string
}

// LoadPlan discovers Go tests under root and assigns them by convention.
func LoadPlan(root string) (*Plan, error) {
	if root == "" {
		root = "."
	}
	discovered, packageDirs, err := discoverRepository(root)
	if err != nil {
		return nil, err
	}
	assignments := make([]Assignment, 0, len(discovered))
	seenNames := map[string]string{}
	testedPackages := map[string]bool{}
	for _, test := range discovered {
		if existing, ok := seenNames[test.name]; ok {
			return nil, fmt.Errorf("test name %s is not globally unique: %s and %s", test.name, existing, test.pkg)
		}
		seenNames[test.name] = test.pkg
		lane, shard := assignTest(test)
		assignments = append(assignments, Assignment{
			Package: test.pkg, Test: test.name, Lane: lane, Shard: shard,
		})
		testedPackages[test.pkg] = true
	}
	sort.Slice(assignments, func(i, j int) bool {
		if assignments[i].Package != assignments[j].Package {
			return assignments[i].Package < assignments[j].Package
		}
		return assignments[i].Test < assignments[j].Test
	})
	var coverageOnly []string
	for pkg := range packageDirs {
		if !testedPackages[pkg] {
			coverageOnly = append(coverageOnly, pkg)
		}
	}
	sort.Strings(coverageOnly)
	return &Plan{assignments: assignments, coverageOnly: coverageOnly}, nil
}

func discoverRepository(root string) ([]discoveredTest, map[string]bool, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, err
	}
	if _, err := os.Stat(filepath.Join(absolute, "go.mod")); err != nil {
		return nil, nil, fmt.Errorf("repository root %s is missing go.mod: %w", root, err)
	}
	var tests []discoveredTest
	packageDirs := map[string]bool{}
	err = filepath.WalkDir(absolute, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == absolute {
				return nil
			}
			if ignoredDirectory(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		relative, err := filepath.Rel(absolute, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(relative)
		if !strings.HasSuffix(entry.Name(), "_test.go") {
			packageDirs[pkg] = true
			return nil
		}
		fileTests, err := parseTestFunctions(path, pkg, entry.Name())
		if err != nil {
			return err
		}
		tests = append(tests, fileTests...)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(tests, func(i, j int) bool {
		if tests[i].pkg != tests[j].pkg {
			return tests[i].pkg < tests[j].pkg
		}
		return tests[i].name < tests[j].name
	})
	return tests, packageDirs, nil
}

func ignoredDirectory(name string) bool {
	switch name {
	case ".git", "node_modules", "vendor", "dist", "web", "e2e", ".cache":
		return true
	default:
		return false
	}
}

func parseTestFunctions(path, pkg, fileName string) ([]discoveredTest, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var tests []discoveredTest
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Type == nil || !isGoTestFunction(fn) {
			continue
		}
		tests = append(tests, discoveredTest{pkg: pkg, name: fn.Name.Name, file: fileName})
	}
	return tests, nil
}

func isGoTestFunction(fn *ast.FuncDecl) bool {
	name := fn.Name.Name
	if !(strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz")) {
		return false
	}
	if fn.Type.Params == nil || len(fn.Type.Params.List) != 1 {
		return false
	}
	star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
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

func assignTest(test discoveredTest) (string, string) {
	switch test.pkg {
	case "internal/release":
		return LaneReleaseLifecycle, lifecycleShard(test.name)
	case "cmd/ci-report":
		return assignCIReportTest(test), "1"
	case "cmd/sonar-local":
		return assignSonarLocalTest(test), "1"
	default:
		return LaneUnit, "1"
	}
}

func assignCIReportTest(test discoveredTest) string {
	if ciReportPackagingFiles[test.file] || strings.HasPrefix(test.name, "TestVerifyReleaseAssets") || strings.HasPrefix(test.name, "TestArchiveVerification") {
		return LaneReleasePackaging
	}
	if ciReportIntegrationFiles[test.file] {
		return LaneCLIIntegration
	}
	return LaneUnit
}

func assignSonarLocalTest(test discoveredTest) string {
	if test.name == "TestStandaloneReleaseAssetsRunExternalConsumerPreflight" {
		return LaneReleasePackaging
	}
	if test.file == "integration_test.go" {
		return LaneCLIIntegration
	}
	return LaneUnit
}

func lifecycleShard(name string) string {
	if shard, ok := lifecycleShardExceptions[name]; ok {
		return shard
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(name))
	return strconv.Itoa(int(hash.Sum32()%2) + 1)
}

// ShardKeys returns plan shards in deterministic lane/shard order.
func (p *Plan) ShardKeys() []ShardKey {
	var keys []ShardKey
	for _, lane := range Lanes {
		for _, shard := range laneShards[lane] {
			keys = append(keys, ShardKey{Lane: lane, Shard: shard})
		}
	}
	return keys
}

// AssignmentsFor returns sorted assignments for one lane shard.
func (p *Plan) AssignmentsFor(lane, shard string) []Assignment {
	var result []Assignment
	for _, assignment := range p.assignments {
		if assignment.Lane == lane && assignment.Shard == shard {
			result = append(result, assignment)
		}
	}
	sortAssignments(result)
	return result
}

func sortAssignments(assignments []Assignment) {
	sort.Slice(assignments, func(i, j int) bool {
		if assignments[i].Package != assignments[j].Package {
			return assignments[i].Package < assignments[j].Package
		}
		return assignments[i].Test < assignments[j].Test
	})
}

// CoverageOnlyPackages returns production packages without Go tests.
func (p *Plan) CoverageOnlyPackages() []string {
	return append([]string(nil), p.coverageOnly...)
}

// CoverageOnlyLaneShard returns the shard responsible for coverage-only packages.
func (p *Plan) CoverageOnlyLaneShard() (string, string) {
	return Lanes[0], laneShards[Lanes[0]][0]
}

// AllAssignments returns a copy of every assignment.
func (p *Plan) AllAssignments() []Assignment {
	return append([]Assignment(nil), p.assignments...)
}

// AssignmentCount returns the number of discovered tests.
func (p *Plan) AssignmentCount() int { return len(p.assignments) }

// ValidateSource verifies the plan covers every discovered test exactly once.
func (p *Plan) ValidateSource(root string) error {
	fresh, err := LoadPlan(root)
	if err != nil {
		return err
	}
	if len(fresh.assignments) != len(p.assignments) {
		return fmt.Errorf("plan assignment count %d differs from discovered %d", len(p.assignments), len(fresh.assignments))
	}
	seen := map[string]bool{}
	for _, assignment := range p.assignments {
		key := assignment.Package + "\x00" + assignment.Test
		if seen[key] {
			return fmt.Errorf("duplicate assignment %s/%s", assignment.Package, assignment.Test)
		}
		seen[key] = true
	}
	for _, assignment := range fresh.assignments {
		if !seen[assignment.Package+"\x00"+assignment.Test] {
			return fmt.Errorf("discovered test missing from plan: %s/%s", assignment.Package, assignment.Test)
		}
	}
	return nil
}

// ShardProducerJob returns the GitHub job name that produces a shard artifact.
func ShardProducerJob(lane, shard string) string {
	if len(laneShards[lane]) > 1 {
		return lane + " (" + shard + ")"
	}
	return lane
}

// ShardArtifactName returns the attempt-scoped shard artifact name.
func ShardArtifactName(lane, shard string, attempt int) string {
	return fmt.Sprintf("go-shard-%s-%s-attempt-%d", lane, shard, attempt)
}

// PackagingProducerJob returns the GitHub job name for one packaging target.
func PackagingProducerJob(platform string) string {
	return "go-release-packaging-build (" + platform + ")"
}

// PackagingArtifactName returns the attempt-scoped packaging artifact name.
func PackagingArtifactName(platform string, attempt int) string {
	return fmt.Sprintf("go-packaging-%s-attempt-%d", platform, attempt)
}
