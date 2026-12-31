package release

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	EventRepositoryDispatch = "repository_dispatch"
	EventWorkflowDispatch   = "workflow_dispatch"

	ModePublishExisting  = "publish-existing"
	ModeCreatePrerelease = "create-prerelease"
	ModeVerifyPublished  = "verify-published"

	DefaultMainBranch = "main"
)

var (
	releaseTagPattern       = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
	stableReleaseTagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	fullSHAPattern          = regexp.MustCompile(`^[0-9a-f]{40}$`)
	anyFullSHAPattern       = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	positiveIntegerPattern  = regexp.MustCompile(`^[1-9][0-9]*$`)
)

// ResolveRequest contains the untrusted inputs supplied by workflow events.
type ResolveRequest struct {
	Event       string
	Ref         string
	DispatchSHA string
	Tag         string
	ReleaseID   string
	ExpectedSHA string
	MainBranch  string
}

// Plan is the validated release target produced by Resolve.
type Plan struct {
	Mode          string
	ReleaseID     int64
	Tag           string
	SHA           string
	Prerelease    bool
	Draft         bool
	AssetContract AssetContract
}

func validateTag(tag string) error {
	if !releaseTagPattern.MatchString(tag) {
		return fmt.Errorf("invalid release tag %q: expected vMAJOR.MINOR.PATCH with an optional pre-release suffix", tag)
	}
	return nil
}

func isPrereleaseTag(tag string) bool {
	return releaseTagPattern.MatchString(tag) && !stableReleaseTagPattern.MatchString(tag)
}

func isValidSHA(sha string) bool {
	return fullSHAPattern.MatchString(sha)
}

func parseReleaseID(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	if !positiveIntegerPattern.MatchString(value) {
		return 0, fmt.Errorf("release_id must be a positive integer (received %q)", raw)
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("release_id must be a positive integer (received %q)", raw)
	}
	return parsed, nil
}

// Resolve validates event inputs and resolves the target release by immutable
// release ID or, for manual recovery, paginated exact-tag discovery.
func Resolve(ctx context.Context, client *Client, req ResolveRequest) (Plan, error) {
	if err := validateRepo(client.Repo); err != nil {
		return Plan{}, err
	}
	mainBranch := strings.TrimSpace(req.MainBranch)
	if mainBranch == "" {
		mainBranch = DefaultMainBranch
	}
	tag := strings.TrimSpace(req.Tag)
	if err := validateTag(tag); err != nil {
		return Plan{}, err
	}
	releaseID, err := parseReleaseID(req.ReleaseID)
	if err != nil {
		return Plan{}, err
	}

	switch req.Event {
	case EventRepositoryDispatch:
		return resolveRepositoryDispatch(ctx, client, req, tag, releaseID, mainBranch)
	case EventWorkflowDispatch:
		return resolveWorkflowDispatch(ctx, client, req, tag, releaseID, mainBranch)
	default:
		return Plan{}, fmt.Errorf("unsupported release event %q", req.Event)
	}
}

func resolveRepositoryDispatch(ctx context.Context, client *Client, req ResolveRequest, tag string, releaseID int64, mainBranch string) (Plan, error) {
	if isPrereleaseTag(tag) {
		return Plan{}, fmt.Errorf("repository_dispatch only supports stable release tags; use workflow_dispatch for prereleases (received %s)", tag)
	}
	if releaseID <= 0 {
		return Plan{}, errors.New("repository_dispatch requires a positive release_id payload")
	}
	expectedSHA := strings.TrimSpace(req.ExpectedSHA)
	if !isValidSHA(expectedSHA) {
		return Plan{}, fmt.Errorf("repository_dispatch requires a valid 40-character lowercase commit SHA (received %q)", req.ExpectedSHA)
	}
	release, err := client.GetReleaseByID(ctx, releaseID)
	if err != nil {
		if isKind(err, KindNotFound) {
			return Plan{}, fmt.Errorf("release ID %d was not found: %w", releaseID, err)
		}
		return Plan{}, fmt.Errorf("failed to read release ID %d: %w", releaseID, err)
	}
	return validateExistingRelease(ctx, client, release, tag, expectedSHA, mainBranch)
}

func resolveWorkflowDispatch(ctx context.Context, client *Client, req ResolveRequest, tag string, releaseID int64, mainBranch string) (Plan, error) {
	if req.Ref != "refs/heads/main" {
		return Plan{}, fmt.Errorf("manual release dispatch must run from refs/heads/main (got %q)", req.Ref)
	}
	var release *Release
	if releaseID > 0 {
		found, err := client.GetReleaseByID(ctx, releaseID)
		if err != nil {
			if isKind(err, KindNotFound) {
				return Plan{}, fmt.Errorf("release ID %d was not found: %w", releaseID, err)
			}
			return Plan{}, fmt.Errorf("failed to read release ID %d: %w", releaseID, err)
		}
		release = found
	} else {
		found, err := discoverReleaseByTag(ctx, client, tag)
		if err != nil {
			return Plan{}, err
		}
		release = found
	}

	if release != nil {
		return validateExistingRelease(ctx, client, release, tag, "", mainBranch)
	}

	// No release exists. Existing tags without releases are never adopted, and
	// manual dispatch can only create prerelease drafts. Stable releases must be
	// proposed by release-please and merged through the release PR.
	_, err := client.GetTagRef(ctx, tag)
	if err == nil {
		return Plan{}, fmt.Errorf("tag %s exists but has no GitHub release; refusing to create a release outside the release-please lifecycle", tag)
	}
	if !isKind(err, KindNotFound) {
		return Plan{}, fmt.Errorf("failed to resolve tag %s: %w", tag, err)
	}
	if !isPrereleaseTag(tag) {
		return Plan{}, fmt.Errorf("manual dispatch cannot create a new stable release (%s); only existing releases or new pre-release tags such as v0.2.0-rc.1 are supported", tag)
	}
	dispatchSHA := strings.TrimSpace(req.DispatchSHA)
	if !isValidSHA(dispatchSHA) {
		return Plan{}, fmt.Errorf("manual pre-release dispatch requires a valid 40-character lowercase commit SHA from main (received %q)", req.DispatchSHA)
	}
	if err := validateCommit(ctx, client, dispatchSHA, mainBranch); err != nil {
		return Plan{}, err
	}
	contract, err := selectAssetContract(ctx, client, dispatchSHA)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		Mode:          ModeCreatePrerelease,
		Tag:           tag,
		SHA:           dispatchSHA,
		Prerelease:    true,
		Draft:         true,
		AssetContract: contract,
	}, nil
}

func discoverReleaseByTag(ctx context.Context, client *Client, tag string) (*Release, error) {
	releases, err := client.ListReleases(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to discover releases for tag %s: %w", tag, err)
	}
	var matches []Release
	for _, release := range releases {
		if release.TagName == tag {
			matches = append(matches, release)
		}
	}
	if len(matches) == 0 {
		return nil, nil
	}
	if len(matches) > 1 {
		ids := make([]string, 0, len(matches))
		for _, match := range matches {
			ids = append(ids, strconv.FormatInt(match.ID, 10))
		}
		sort.Strings(ids)
		return nil, fmt.Errorf("multiple releases match tag %s (IDs %s); specify release_id explicitly", tag, strings.Join(ids, ", "))
	}
	match := matches[0]
	return &match, nil
}

// validateExistingRelease validates immutable release metadata, tag resolution,
// commit provenance and CI evidence for an exact commit.
func validateExistingRelease(ctx context.Context, client *Client, release *Release, expectedTag, expectedSHA, mainBranch string) (Plan, error) {
	if release == nil {
		return Plan{}, errors.New("release metadata is missing")
	}
	if release.ID <= 0 {
		return Plan{}, fmt.Errorf("release metadata has invalid ID %d", release.ID)
	}
	if expectedTag == "" {
		return Plan{}, errors.New("expected release tag is empty")
	}
	if release.TagName != expectedTag {
		return Plan{}, fmt.Errorf("release ID %d tag_name %q does not match expected tag %q", release.ID, release.TagName, expectedTag)
	}
	expectedPrerelease := isPrereleaseTag(expectedTag)
	if release.Prerelease != expectedPrerelease {
		return Plan{}, fmt.Errorf("release ID %d prerelease flag %t is inconsistent with tag %s", release.ID, release.Prerelease, expectedTag)
	}
	sha, err := resolveTagSHA(ctx, client, expectedTag)
	if err != nil {
		if isKind(err, KindNotFound) {
			return Plan{}, fmt.Errorf("release ID %d references tag %s, but the git tag does not exist: %w", release.ID, expectedTag, err)
		}
		return Plan{}, fmt.Errorf("failed to resolve tag %s: %w", expectedTag, err)
	}
	if expectedSHA != "" {
		expected := strings.ToLower(strings.TrimSpace(expectedSHA))
		if !isValidSHA(expected) {
			return Plan{}, fmt.Errorf("invalid expected commit SHA %q", expectedSHA)
		}
		if sha != expected {
			return Plan{}, fmt.Errorf("tag %s points to commit %s, expected %s", expectedTag, sha, expected)
		}
	}
	target := strings.TrimSpace(release.TargetCommitish)
	if target == "" {
		return Plan{}, fmt.Errorf("release ID %d has no target commitish", release.ID)
	}
	if !isFullSHAValue(target) || !strings.EqualFold(target, sha) {
		return Plan{}, fmt.Errorf("release ID %d target commit %s does not match tag %s commit %s", release.ID, target, expectedTag, sha)
	}
	if err := validateCommit(ctx, client, sha, mainBranch); err != nil {
		return Plan{}, err
	}
	contract, err := selectAssetContract(ctx, client, sha)
	if err != nil {
		return Plan{}, err
	}
	mode := ModePublishExisting
	if !release.Draft {
		mode = ModeVerifyPublished
	}
	return Plan{
		Mode:          mode,
		ReleaseID:     release.ID,
		Tag:           expectedTag,
		SHA:           sha,
		Prerelease:    expectedPrerelease,
		Draft:         release.Draft,
		AssetContract: contract,
	}, nil
}

func isFullSHAValue(value string) bool {
	return anyFullSHAPattern.MatchString(value)
}

func resolveTagSHA(ctx context.Context, client *Client, tag string) (string, error) {
	ref, err := client.GetTagRef(ctx, tag)
	if err != nil {
		return "", err
	}
	objectType := strings.TrimSpace(ref.Object.Type)
	objectSHA := strings.TrimSpace(ref.Object.SHA)
	const maxTagDepth = 10
	for depth := 0; objectType == "tag"; depth++ {
		if depth >= maxTagDepth {
			return "", fmt.Errorf("tag %s has more than %d nested annotated tag objects", tag, maxTagDepth)
		}
		if !isValidSHA(objectSHA) {
			return "", fmt.Errorf("tag %s references invalid tag object SHA %q", tag, objectSHA)
		}
		tagObject, err := client.GetTagObject(ctx, objectSHA)
		if err != nil {
			return "", fmt.Errorf("failed to peel annotated tag %s (%s): %w", tag, objectSHA, err)
		}
		objectType = strings.TrimSpace(tagObject.Object.Type)
		objectSHA = strings.TrimSpace(tagObject.Object.SHA)
	}
	if objectType != "commit" {
		return "", fmt.Errorf("tag %s resolves to object type %q, not a commit", tag, objectType)
	}
	if !isValidSHA(objectSHA) {
		return "", fmt.Errorf("tag %s resolves to invalid commit SHA %q", tag, objectSHA)
	}
	return objectSHA, nil
}

func validateCommit(ctx context.Context, client *Client, sha, mainBranch string) error {
	if !isValidSHA(sha) {
		return fmt.Errorf("invalid release commit SHA %q", sha)
	}
	if err := validateCommitOnMain(ctx, client, sha, mainBranch); err != nil {
		return err
	}
	return validateCIEvidence(ctx, client, sha)
}

func validateCommitOnMain(ctx context.Context, client *Client, sha, mainBranch string) error {
	result, err := client.Compare(ctx, sha, mainBranch)
	if err != nil {
		if isKind(err, KindNotFound) {
			return fmt.Errorf("cannot verify commit %s on %s because the commit or branch was not found: %w", sha, mainBranch, err)
		}
		return fmt.Errorf("failed to verify commit %s is on %s: %w", sha, mainBranch, err)
	}
	if result.Status != "ahead" && result.Status != "identical" {
		return fmt.Errorf("release commit %s is not contained on %s (compare status %q)", sha, mainBranch, result.Status)
	}
	return nil
}

func validateCIEvidence(ctx context.Context, client *Client, sha string) error {
	checkRuns, err := client.ListCheckRuns(ctx, sha)
	if err != nil {
		return fmt.Errorf("failed to read CI check runs for commit %s: %w", sha, err)
	}
	var eligible int
	var observed []string
	for _, run := range checkRuns {
		if run.Name != "ci-success" {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(run.HeadSHA), sha) {
			observed = append(observed, fmt.Sprintf("ci-success@%s", run.HeadSHA))
			continue
		}
		if run.App == nil || run.App.Slug != "github-actions" {
			observed = append(observed, fmt.Sprintf("ci-success(app=%s)", checkRunAppSlug(run)))
			continue
		}
		eligible++
		if run.Status == "completed" && run.Conclusion == "success" {
			return nil
		}
		observed = append(observed, fmt.Sprintf("ci-success(status=%s,conclusion=%s)", run.Status, run.Conclusion))
	}
	return describeMissingCISuccess(sha, eligible, observed)
}

func checkRunAppSlug(run checkRun) string {
	if run.App == nil {
		return ""
	}
	return run.App.Slug
}

func describeMissingCISuccess(sha string, eligible int, observed []string) error {
	if eligible == 0 {
		detail := ""
		if len(observed) > 0 {
			detail = " (observed " + strings.Join(observed, ", ") + ")"
		}
		return fmt.Errorf("commit %s has no ci-success check run from github-actions for the exact commit%s", sha, detail)
	}
	return fmt.Errorf("commit %s has no successful completed ci-success check run (observed %s)", sha, strings.Join(observed, ", "))
}
