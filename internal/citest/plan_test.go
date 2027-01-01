package citest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func loadTestPlan(t *testing.T) *Plan {
	t.Helper()
	plan, err := LoadPlan(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func assignmentFor(t *testing.T, plan *Plan, pkg, test string) Assignment {
	t.Helper()
	for _, assignment := range plan.AllAssignments() {
		if assignment.Package == pkg && assignment.Test == test {
			return assignment
		}
	}
	t.Fatalf("missing assignment for %s/%s", pkg, test)
	return Assignment{}
}

func TestPlanConventionDiscoveryAndCoverageOnlyPackages(t *testing.T) {
	t.Parallel()
	plan := loadTestPlan(t)
	if err := plan.ValidateSource(repoRoot(t)); err != nil {
		t.Fatalf("plan validation: %v", err)
	}
	if plan.AssignmentCount() < 450 {
		t.Fatalf("discovered assignments = %d", plan.AssignmentCount())
	}
	if keys := plan.ShardKeys(); len(keys) != 5 || keys[0] != (ShardKey{LaneUnit, "1"}) || keys[4] != (ShardKey{LaneReleasePackaging, "1"}) {
		t.Fatalf("shard keys = %v", keys)
	}
	if coverageOnly := plan.CoverageOnlyPackages(); len(coverageOnly) != 1 || coverageOnly[0] != "internal/artifact" {
		t.Fatalf("coverage-only packages = %v", coverageOnly)
	}
	if lane, shard := plan.CoverageOnlyLaneShard(); lane != LaneUnit || shard != "1" {
		t.Fatalf("coverage-only owner = %s/%s", lane, shard)
	}
	if got := assignmentFor(t, plan, "internal/release", "TestPublishDuplicateDispatchAndAlreadyPublishedAreIdempotent"); got.Lane != LaneReleaseLifecycle || got.Shard != "1" {
		t.Fatalf("lifecycle exception assignment = %+v", got)
	}
	if got := assignmentFor(t, plan, "internal/release", "TestPublishRetriesOnlyTransientFailures"); got.Lane != LaneReleaseLifecycle {
		t.Fatalf("lifecycle assignment = %+v", got)
	}
	for _, tc := range []struct {
		pkg, test, lane string
	}{
		{"cmd/ci-report", "TestReleaseRehearsalRunsOfflineAndVerifiesAssets", LaneReleasePackaging},
		{"cmd/ci-report", "TestVerifyReleaseAssetsValidatesViewerAndCli", LaneReleasePackaging},
		{"cmd/ci-report", "TestArchiveVerificationLibraryBoundsDownloadsAndExtraction", LaneReleasePackaging},
		{"cmd/ci-report", "TestReusableReportToolingStepBehavior", LaneCLIIntegration},
		{"cmd/ci-report", "TestDocumentationCoversCLIAndWorkflowBehavior", LaneUnit},
		{"cmd/sonar-local", "TestStandaloneReleaseAssetsRunExternalConsumerPreflight", LaneReleasePackaging},
		{"cmd/sonar-local", "TestRunCLIIntegrationIsolatedSnapshotSuccessAndCleanup", LaneCLIIntegration},
		{"cmd/sonar-local", "TestRunCLIVersionAndExplicitConfigSelection", LaneUnit},
		{"cmd/ci-test", "TestCLIUsageAndValidationPaths", LaneUnit},
	} {
		if got := assignmentFor(t, plan, tc.pkg, tc.test); got.Lane != tc.lane || got.Shard != "1" {
			t.Errorf("%s/%s = %+v, want lane %s", tc.pkg, tc.test, got, tc.lane)
		}
	}
	for _, shard := range []string{"1", "2"} {
		if len(plan.AssignmentsFor(LaneReleaseLifecycle, shard)) == 0 {
			t.Errorf("lifecycle shard %s has no assignments", shard)
		}
	}
	for index, assignment := range plan.AllAssignments() {
		if assignment.Lane == "" || assignment.Shard == "" || assignment.Test == "" {
			t.Fatalf("incomplete assignment %d: %+v", index, assignment)
		}
	}
}

func TestPlanDiscoversNewTestsRejectsDuplicatesAndIgnoresVendorTrees(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(relative, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg/new_test.go", "package pkg\nimport \"testing\"\nfunc TestNewConvention(t *testing.T) {}\nfunc TestBadMethod(x int) {}\nfunc (x int) TestMethod(t *testing.T) {}\n")
	write("pkg/helper.go", "package pkg\n")
	write("web/ignored/ignored_test.go", "package ignored\nimport \"testing\"\nfunc TestIgnored(t *testing.T) {}\n")
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if plan.AssignmentCount() != 1 {
		t.Fatalf("assignments = %+v", plan.AllAssignments())
	}
	if got := plan.AllAssignments()[0]; got.Lane != LaneUnit || got.Shard != "1" || got.Package != "pkg" {
		t.Fatalf("unexpected default assignment: %+v", got)
	}
	write("other/dup_test.go", "package other\nimport \"testing\"\nfunc TestNewConvention(t *testing.T) {}\n")
	if _, err := LoadPlan(root); err == nil || !strings.Contains(err.Error(), "not globally unique") {
		t.Fatalf("duplicate test name error = %v", err)
	}
	write("broken/broken_test.go", "package broken\nfunc TestBroken( {\n")
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("malformed test file should fail discovery")
	}
}

func TestLifecycleShardIsDeterministicAndBalancesHeavyException(t *testing.T) {
	t.Parallel()
	if first, second := lifecycleShard("TestPublishRetriesOnlyTransientFailures"), lifecycleShard("TestPublishRetriesOnlyTransientFailures"); first != second || (first != "1" && first != "2") {
		t.Fatalf("lifecycleShard not deterministic: %s/%s", first, second)
	}
	if shard := lifecycleShard("TestPublishDuplicateDispatchAndAlreadyPublishedAreIdempotent"); shard != "1" {
		t.Fatalf("exception shard = %s, want 1", shard)
	}
	if got := ShardProducerJob(LaneReleaseLifecycle, "2"); got != "go-release-lifecycle (2)" {
		t.Fatalf("matrix producer job = %q", got)
	}
	if got := ShardProducerJob(LaneUnit, "1"); got != LaneUnit {
		t.Fatalf("single producer job = %q", got)
	}
	if got := ShardArtifactName(LaneUnit, "1", 3); got != "go-shard-go-unit-1-attempt-3" {
		t.Fatalf("shard artifact name = %q", got)
	}
	if got := PackagingProducerJob("linux-amd64"); got != "go-release-packaging-build (linux-amd64)" {
		t.Fatalf("packaging producer job = %q", got)
	}
	if got := PackagingArtifactName("windows-amd64", 2); got != "go-packaging-windows-amd64-attempt-2" {
		t.Fatalf("packaging artifact name = %q", got)
	}
}
