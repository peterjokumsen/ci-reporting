package citest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testRunID   = "42"
	testHeadSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testRepo    = "o/r"
)

func testTime(seconds int) string {
	return fmt.Sprintf("2027-01-01T00:%02d:%02dZ", seconds/60, seconds%60)
}

func validDigestFor(label string) string {
	digest := strings.Repeat("0", 64)
	return "sha256:" + digest[:64-len(label)] + label
}

type fakeGitHubAPI struct {
	run       githubRun
	attempts  map[int]githubAttempt
	jobs      map[int][]githubJob
	artifacts []githubArtifact
	calls     []string
}

func (f *fakeGitHubAPI) runner(_ context.Context, args ...string) ([]byte, error) {
	if len(args) < 2 || args[0] != "api" {
		return nil, fmt.Errorf("unexpected gh args: %v", args)
	}
	f.calls = append(f.calls, args[1])
	rawURL := "https://api.github.test/" + args[1]
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	path := parsed.Path
	prefix := "/repos/" + testRepo + "/actions/runs/" + testRunID
	switch {
	case path == prefix:
		return json.Marshal(f.run)
	case strings.HasPrefix(path, prefix+"/attempts/") && strings.HasSuffix(path, "/jobs"):
		attempt := parseAttemptPath(path, "/jobs")
		jobs := f.jobs[attempt]
		return json.Marshal(map[string]any{"total_count": len(jobs), "jobs": jobs})
	case strings.HasPrefix(path, prefix+"/attempts/"):
		attempt := parseAttemptPath(path, "")
		metadata, ok := f.attempts[attempt]
		if !ok {
			return nil, fmt.Errorf("missing attempt %d", attempt)
		}
		return json.Marshal(metadata)
	case path == prefix+"/artifacts":
		return json.Marshal(map[string]any{"total_count": len(f.artifacts), "artifacts": f.artifacts})
	default:
		return nil, fmt.Errorf("unexpected endpoint %s", path)
	}
}

func parseAttemptPath(path, suffix string) int {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(path, "/repos/"+testRepo+"/actions/runs/"+testRunID+"/attempts/"), suffix)
	var attempt int
	_, _ = fmt.Sscanf(trimmed, "%d", &attempt)
	return attempt
}

func makeJob(name string, attempt, started, completed int, conclusion string) githubJob {
	return githubJob{
		ID: int64(1000 + started + attempt), RunID: 42, RunAttempt: attempt,
		Name: name, Status: "completed", Conclusion: conclusion, HeadSHA: testHeadSHA,
		StartedAt: testTime(started), CompletedAt: testTime(completed),
	}
}

func makeArtifact(name string, id int64, created int, platform, head, runID string) githubArtifact {
	artifact := githubArtifact{
		ID: id, Name: name, SizeInBytes: 100, Expired: false,
		CreatedAt: testTime(created), Digest: validDigestFor(fmt.Sprintf("%02d", id%100)),
	}
	artifact.WorkflowRun.ID = 42
	artifact.WorkflowRun.HeadSHA = head
	if runID != testRunID {
		fmt.Sscanf(runID, "%d", &artifact.WorkflowRun.ID)
	}
	_ = platform
	return artifact
}

func baseFakeAPI() *fakeGitHubAPI {
	fake := &fakeGitHubAPI{
		run: githubRun{ID: 42, RunAttempt: 2, HeadSHA: testHeadSHA, Status: "in_progress"},
		attempts: map[int]githubAttempt{
			1: {ID: 42, RunAttempt: 1, RunStartedAt: testTime(0)},
			2: {ID: 42, RunAttempt: 2, RunStartedAt: testTime(600)},
		},
		jobs: map[int][]githubJob{},
	}
	for _, platform := range SonarLocalPlatforms {
		name := PackagingProducerJob(platform)
		fake.jobs[1] = append(fake.jobs[1], makeJob(name, 1, 10, 50, "success"))
		fake.artifacts = append(fake.artifacts, makeArtifact(PackagingArtifactName(platform, 1), int64(101+len(fake.artifacts)), 40, platform, testHeadSHA, testRunID))
	}
	return fake
}

func selectPackaging(t *testing.T, fake *fakeGitHubAPI, output string) (string, error) {
	t.Helper()
	return SelectArtifacts(context.Background(), SelectOptions{
		Mode: selectModePackaging, Repo: testRepo, RepoRoot: repoRoot(t),
		RunID: testRunID, RunAttempt: "2", HeadSHA: testHeadSHA, OutputPath: output,
	}, fake.runner)
}

func TestSelectArtifactsSupportsRetainedPartialRerun(t *testing.T) {
	t.Parallel()
	fake := baseFakeAPI()
	// Attempt 1 packaging build for linux-amd64 failed; attempt 2 reran it only.
	fake.jobs[1][0] = makeJob(PackagingProducerJob("linux-amd64"), 1, 10, 50, "failure")
	fake.artifacts = append(fake.artifacts[:0], fake.artifacts[1:]...)
	fake.jobs[2] = append(fake.jobs[2], makeJob(PackagingProducerJob("linux-amd64"), 2, 610, 650, "success"))
	for _, platform := range SonarLocalPlatforms[1:] {
		mirror := makeJob(PackagingProducerJob(platform), 2, 10, 50, "success")
		fake.jobs[2] = append(fake.jobs[2], mirror)
	}
	fake.artifacts = append(fake.artifacts, makeArtifact(PackagingArtifactName("linux-amd64", 2), 205, 640, "linux-amd64", testHeadSHA, testRunID))
	output := filepath.Join(t.TempDir(), "selection.json")
	ids, err := selectPackaging(t, fake, output)
	if err != nil {
		t.Fatalf("SelectArtifacts: %v", err)
	}
	if !strings.HasPrefix(ids, "205,") || strings.Count(ids, ",") != 4 {
		t.Fatalf("artifact ids = %q", ids)
	}
	selection, err := LoadSelection(output)
	if err != nil {
		t.Fatal(err)
	}
	if selection.Mode != selectModePackaging || selection.RunAttempt != 2 || selection.RunID != testRunID || selection.HeadSHA != testHeadSHA || selection.RunHeadSHA != testHeadSHA {
		t.Fatalf("selection = %+v", selection)
	}
	attempts := map[string]int{}
	for _, artifact := range selection.Artifacts {
		attempts[artifact.Platform] = artifact.ProducerAttempt
		if artifact.ProducerJob != PackagingProducerJob(artifact.Platform) {
			t.Fatalf("producer job mismatch: %+v", artifact)
		}
	}
	if attempts["linux-amd64"] != 2 {
		t.Fatalf("linux-amd64 attempt = %d, want 2", attempts["linux-amd64"])
	}
	for _, platform := range SonarLocalPlatforms[1:] {
		if attempts[platform] != 1 {
			t.Fatalf("%s retained attempt = %d, want 1", platform, attempts[platform])
		}
	}
}

func TestSelectArtifactsRejectsFailedLatestAttemptAndInvalidEvidence(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(*fakeGitHubAPI){
		"failed latest attempt": func(fake *fakeGitHubAPI) {
			fake.jobs[2] = append(fake.jobs[2], makeJob(PackagingProducerJob("linux-amd64"), 2, 610, 650, "failure"))
		},
		"missing producer job": func(fake *fakeGitHubAPI) {
			fake.jobs[1] = fake.jobs[1][1:]
		},
		"duplicate producer job": func(fake *fakeGitHubAPI) {
			fake.jobs[1] = append(fake.jobs[1], fake.jobs[1][0])
		},
		"missing artifact": func(fake *fakeGitHubAPI) {
			fake.artifacts = fake.artifacts[1:]
		},
		"duplicate artifact": func(fake *fakeGitHubAPI) {
			fake.artifacts = append(fake.artifacts, fake.artifacts[0])
		},
		"wrong head sha": func(fake *fakeGitHubAPI) {
			fake.artifacts[0].WorkflowRun.HeadSHA = strings.Repeat("b", 40)
		},
		"wrong run id": func(fake *fakeGitHubAPI) {
			fake.artifacts[0].WorkflowRun.ID = 99
		},
		"expired artifact": func(fake *fakeGitHubAPI) {
			fake.artifacts[0].Expired = true
		},
		"missing digest": func(fake *fakeGitHubAPI) {
			fake.artifacts[0].Digest = ""
		},
		"artifact outside job window": func(fake *fakeGitHubAPI) {
			fake.artifacts[0].CreatedAt = testTime(1)
		},
		"wrong job head sha": func(fake *fakeGitHubAPI) {
			fake.jobs[1][0].HeadSHA = strings.Repeat("b", 40)
		},
		"wrong job run id": func(fake *fakeGitHubAPI) {
			fake.jobs[1][0].RunID = 99
		},
		"invalid attempt metadata": func(fake *fakeGitHubAPI) {
			fake.attempts[1] = githubAttempt{ID: 42, RunAttempt: 2, RunStartedAt: testTime(0)}
		},
		"run metadata failure": func(fake *fakeGitHubAPI) {
			fake.run.HeadSHA = strings.Repeat("b", 40)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := baseFakeAPI()
			mutate(fake)
			if _, err := selectPackaging(t, fake, filepath.Join(t.TempDir(), "selection.json")); err == nil {
				t.Fatalf("%s: SelectArtifacts should fail", name)
			}
		})
	}
}

func TestSelectArtifactsReconcilesPullRequestRunHeadAndSourceSHA(t *testing.T) {
	t.Parallel()
	fake := baseFakeAPI()
	fake.run = githubRun{ID: 42, RunAttempt: 2, HeadSHA: testHeadSHA, Status: "completed", Conclusion: "success"}
	mergeSHA := strings.Repeat("c", 40)
	output := filepath.Join(t.TempDir(), "selection.json")
	_, err := SelectArtifacts(context.Background(), SelectOptions{
		Mode: selectModePackaging, Repo: testRepo, RepoRoot: repoRoot(t),
		RunID: testRunID, RunAttempt: "2", HeadSHA: mergeSHA, OutputPath: output,
	}, fake.runner)
	if err != nil {
		t.Fatalf("SelectArtifacts PR run: %v", err)
	}
	selection, err := LoadSelection(output)
	if err != nil {
		t.Fatal(err)
	}
	if selection.HeadSHA != mergeSHA || selection.RunHeadSHA != testHeadSHA {
		t.Fatalf("selection SHAs = %q / %q", selection.HeadSHA, selection.RunHeadSHA)
	}
}

func TestSelectArtifactsValidatesOptions(t *testing.T) {
	t.Parallel()
	valid := SelectOptions{
		Mode: selectModeShards, Repo: testRepo, RepoRoot: repoRoot(t),
		RunID: testRunID, RunAttempt: "1", HeadSHA: testHeadSHA,
		OutputPath: filepath.Join(t.TempDir(), "selection.json"),
	}
	for name, mutate := range map[string]func(*SelectOptions){
		"mode":    func(o *SelectOptions) { o.Mode = "other" },
		"repo":    func(o *SelectOptions) { o.Repo = "bad" },
		"run id":  func(o *SelectOptions) { o.RunID = "x" },
		"attempt": func(o *SelectOptions) { o.RunAttempt = "0" },
		"sha":     func(o *SelectOptions) { o.HeadSHA = "bad" },
		"output":  func(o *SelectOptions) { o.OutputPath = "" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opts := valid
			mutate(&opts)
			if _, err := SelectArtifacts(context.Background(), opts, baseFakeAPI().runner); err == nil {
				t.Fatalf("%s: options should fail", name)
			}
		})
	}
}

func TestLoadSelectionRejectsMalformedSelections(t *testing.T) {
	t.Parallel()
	valid := Selection{
		SchemaVersion: 1, Mode: selectModePackaging, RunID: testRunID, RunAttempt: 2, HeadSHA: testHeadSHA, RunHeadSHA: testHeadSHA,
		Artifacts: []SelectionArtifact{{
			ID: 1, Name: "artifact", Digest: validDigestFor("01"),
			ProducerJob: "job", ProducerAttempt: 1, Platform: "linux-amd64",
		}},
	}
	write := func(t *testing.T, value any) string {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "selection.json")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if _, err := LoadSelection(write(t, valid)); err != nil {
		t.Fatalf("valid selection rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Selection){
		"schema":           func(s *Selection) { s.SchemaVersion = 2 },
		"mode":             func(s *Selection) { s.Mode = "other" },
		"run id":           func(s *Selection) { s.RunID = "bad" },
		"attempt":          func(s *Selection) { s.RunAttempt = 0 },
		"head":             func(s *Selection) { s.HeadSHA = "bad" },
		"no entries":       func(s *Selection) { s.Artifacts = nil },
		"artifact id":      func(s *Selection) { s.Artifacts[0].ID = 0 },
		"artifact name":    func(s *Selection) { s.Artifacts[0].Name = "" },
		"producer":         func(s *Selection) { s.Artifacts[0].ProducerJob = "" },
		"producer attempt": func(s *Selection) { s.Artifacts[0].ProducerAttempt = 0 },
		"digest":           func(s *Selection) { s.Artifacts[0].Digest = "bad" },
		"duplicate id":     func(s *Selection) { s.Artifacts = append(s.Artifacts, s.Artifacts[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			selection := valid
			selection.Artifacts = append([]SelectionArtifact(nil), valid.Artifacts...)
			mutate(&selection)
			if _, err := LoadSelection(write(t, selection)); err == nil {
				t.Fatalf("%s: LoadSelection should fail", name)
			}
		})
	}
}

func TestSelectArtifactsShardsModeMapsProducerJobs(t *testing.T) {
	t.Parallel()
	plan := loadTestPlan(t)
	fake := &fakeGitHubAPI{
		run:      githubRun{ID: 42, RunAttempt: 1, HeadSHA: testHeadSHA, Status: "completed", Conclusion: "success"},
		attempts: map[int]githubAttempt{1: {ID: 42, RunAttempt: 1, RunStartedAt: testTime(0)}},
		jobs:     map[int][]githubJob{},
	}
	for index, key := range plan.ShardKeys() {
		fake.jobs[1] = append(fake.jobs[1], makeJob(ShardProducerJob(key.Lane, key.Shard), 1, 10, 50, "success"))
		fake.artifacts = append(fake.artifacts, makeArtifact(ShardArtifactName(key.Lane, key.Shard, 1), int64(300+index), 40, "", testHeadSHA, testRunID))
	}
	output := filepath.Join(t.TempDir(), "selection.json")
	ids, err := SelectArtifacts(context.Background(), SelectOptions{
		Mode: selectModeShards, Repo: testRepo, RepoRoot: repoRoot(t),
		RunID: testRunID, RunAttempt: "1", HeadSHA: testHeadSHA, OutputPath: output,
	}, fake.runner)
	if err != nil {
		t.Fatalf("SelectArtifacts shards: %v", err)
	}
	if strings.Count(ids, ",") != len(plan.ShardKeys())-1 {
		t.Fatalf("shard ids = %q", ids)
	}
	selection, err := LoadSelection(output)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, artifact := range selection.Artifacts {
		seen[artifact.Lane+"/"+artifact.Shard] = true
		if artifact.ProducerAttempt != 1 || artifact.Platform != "" {
			t.Fatalf("unexpected shard artifact selection: %+v", artifact)
		}
	}
	for _, key := range plan.ShardKeys() {
		if !seen[key.Lane+"/"+key.Shard] {
			t.Errorf("selection missing shard %s/%s", key.Lane, key.Shard)
		}
	}
	if len(seen) != len(plan.ShardKeys()) {
		t.Fatalf("selected shards = %v", seen)
	}
}

func TestSelectArtifactsRejectsFailedLifecycleShardRerunWithoutFallback(t *testing.T) {
	t.Parallel()
	plan := loadTestPlan(t)
	fake := &fakeGitHubAPI{
		run: githubRun{ID: 42, RunAttempt: 2, HeadSHA: testHeadSHA, Status: "completed", Conclusion: "failure"},
		attempts: map[int]githubAttempt{
			1: {ID: 42, RunAttempt: 1, RunStartedAt: testTime(0)},
			2: {ID: 42, RunAttempt: 2, RunStartedAt: testTime(600)},
		},
		jobs: map[int][]githubJob{},
	}
	for index, key := range plan.ShardKeys() {
		jobName := ShardProducerJob(key.Lane, key.Shard)
		fake.jobs[1] = append(fake.jobs[1], makeJob(jobName, 1, 10, 50, "success"))
		fake.artifacts = append(fake.artifacts, makeArtifact(ShardArtifactName(key.Lane, key.Shard, 1), int64(400+index), 40, "", testHeadSHA, testRunID))
	}
	// Rerun attempt 2 re-executed the first lifecycle shard and failed it;
	// selection must not fall back to its previous successful attempt.
	fake.jobs[2] = append(fake.jobs[2], makeJob(ShardProducerJob(LaneReleaseLifecycle, "1"), 2, 610, 650, "failure"))
	if _, err := SelectArtifacts(context.Background(), SelectOptions{
		Mode: selectModeShards, Repo: testRepo, RepoRoot: repoRoot(t),
		RunID: testRunID, RunAttempt: "2", HeadSHA: testHeadSHA, OutputPath: filepath.Join(t.TempDir(), "selection.json"),
	}, fake.runner); err == nil || !strings.Contains(err.Error(), "not successful") {
		t.Fatalf("failed lifecycle rerun error = %v", err)
	}
}
