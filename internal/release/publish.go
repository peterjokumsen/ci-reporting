package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

var errAlreadyPublished = errors.New("release is already published")

// PublishOptions describes a publication request. The publish command always
// re-validates the release and commit state; values from the plan are used only
// as expected invariants.
type PublishOptions struct {
	Mode       string
	ReleaseID  int64
	Tag        string
	SHA        string
	Prerelease bool
	AssetsDir  string
	MainBranch string
	Out        io.Writer
}

func (o PublishOptions) mainBranch() string {
	if branch := strings.TrimSpace(o.MainBranch); branch != "" {
		return branch
	}
	return DefaultMainBranch
}

// Publish performs a resumable, idempotent publication of a release. Draft
// assets are reconciled by immutable release ID, verified remotely, and the
// release is only made public after all four required assets pass verification.
func Publish(ctx context.Context, client *Client, opts PublishOptions) error {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if err := validatePublishOptions(opts); err != nil {
		return err
	}
	local, err := LoadAndVerifyLocalAssets(ctx, opts.Tag, opts.AssetsDir)
	if err != nil {
		return fmt.Errorf("staged release assets failed verification: %w", err)
	}
	logf(opts.Out, "Verified staged release assets for %s (4 files)", opts.Tag)

	switch opts.Mode {
	case ModeCreatePrerelease:
		return createPrerelease(ctx, client, opts, local)
	case ModePublishExisting, ModeVerifyPublished:
		return publishExisting(ctx, client, opts, local)
	default:
		return fmt.Errorf("unsupported publish mode %q", opts.Mode)
	}
}

func validatePublishOptions(opts PublishOptions) error {
	if err := validateTag(opts.Tag); err != nil {
		return err
	}
	if !isValidSHA(strings.TrimSpace(opts.SHA)) {
		return fmt.Errorf("publish requires a valid 40-character lowercase commit SHA (received %q)", opts.SHA)
	}
	if isPrereleaseTag(opts.Tag) != opts.Prerelease {
		return fmt.Errorf("prerelease=%t is inconsistent with tag %s", opts.Prerelease, opts.Tag)
	}
	switch opts.Mode {
	case ModeCreatePrerelease:
		if opts.ReleaseID != 0 {
			return fmt.Errorf("create-prerelease mode must not specify release_id (received %d)", opts.ReleaseID)
		}
		if !isPrereleaseTag(opts.Tag) {
			return fmt.Errorf("create-prerelease mode requires a pre-release tag")
		}
	case ModePublishExisting, ModeVerifyPublished:
		if opts.ReleaseID <= 0 {
			return fmt.Errorf("%s mode requires a positive immutable release_id", opts.Mode)
		}
	default:
		return fmt.Errorf("unsupported publish mode %q", opts.Mode)
	}
	if strings.TrimSpace(opts.AssetsDir) == "" {
		return errors.New("publish requires an assets directory")
	}
	return nil
}

func logf(out io.Writer, format string, args ...any) {
	if out == nil {
		return
	}
	fmt.Fprintf(out, format+"\n", args...)
}

func publishExisting(ctx context.Context, client *Client, opts PublishOptions, local map[string][]byte) error {
	release, err := client.GetReleaseByID(ctx, opts.ReleaseID)
	if err != nil {
		if isKind(err, KindNotFound) {
			return fmt.Errorf("release ID %d was not found: %w", opts.ReleaseID, err)
		}
		return fmt.Errorf("failed to read release ID %d: %w", opts.ReleaseID, err)
	}
	plan, err := validateExistingRelease(ctx, client, release, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("release ID %d failed validation: %w", opts.ReleaseID, err)
	}
	if opts.Mode == ModeVerifyPublished && plan.Mode != ModeVerifyPublished {
		return fmt.Errorf("release ID %d state changed since plan: expected published release, found draft", opts.ReleaseID)
	}
	if plan.Mode == ModeVerifyPublished {
		return verifyPublishedRelease(ctx, client, release, opts)
	}
	return publishDraft(ctx, client, release, opts, local)
}

func createPrerelease(ctx context.Context, client *Client, opts PublishOptions, local map[string][]byte) error {
	existing, err := discoverReleaseByTag(ctx, client, opts.Tag)
	if err != nil {
		return err
	}
	if existing != nil {
		plan, err := validateExistingRelease(ctx, client, existing, opts.Tag, opts.SHA, opts.mainBranch())
		if err != nil {
			return fmt.Errorf("release for tag %s appeared during publication with inconsistent state: %w", opts.Tag, err)
		}
		if plan.Mode == ModeVerifyPublished {
			logf(opts.Out, "Found existing published release ID %d for %s; verifying without modifying it", existing.ID, opts.Tag)
			return verifyPublishedRelease(ctx, client, existing, opts)
		}
		logf(opts.Out, "Found existing draft release ID %d for %s; resuming publication", existing.ID, opts.Tag)
		return publishDraft(ctx, client, existing, opts, local)
	}

	if _, err := client.GetTagRef(ctx, opts.Tag); err == nil {
		return fmt.Errorf("tag %s appeared during publication without a release; refusing to create a release", opts.Tag)
	} else if !isKind(err, KindNotFound) {
		return fmt.Errorf("failed to check tag %s before creating pre-release: %w", opts.Tag, err)
	}
	if err := validateCommit(ctx, client, opts.SHA, opts.mainBranch()); err != nil {
		return fmt.Errorf("pre-release commit validation failed: %w", err)
	}
	created, err := client.CreateRelease(ctx, createReleaseRequest{
		TagName:              opts.Tag,
		TargetCommitish:      opts.SHA,
		Name:                 opts.Tag,
		Draft:                true,
		Prerelease:           true,
		GenerateReleaseNotes: true,
	})
	if err != nil {
		if isKind(err, KindPermanent) {
			discovered, discoverErr := discoverReleaseByTag(ctx, client, opts.Tag)
			if discoverErr == nil && discovered != nil {
				plan, validateErr := validateExistingRelease(ctx, client, discovered, opts.Tag, opts.SHA, opts.mainBranch())
				if validateErr != nil {
					return fmt.Errorf("failed to create pre-release %s (%v); existing release is inconsistent: %w", opts.Tag, err, validateErr)
				}
				if plan.Mode == ModeVerifyPublished {
					return verifyPublishedRelease(ctx, client, discovered, opts)
				}
				return publishDraft(ctx, client, discovered, opts, local)
			}
		}
		return fmt.Errorf("failed to create draft pre-release %s: %w", opts.Tag, err)
	}
	if created.ID <= 0 || created.TagName != opts.Tag || !created.Draft || !created.Prerelease {
		return fmt.Errorf("GitHub created unexpected release state for %s (id=%d tag=%q draft=%t prerelease=%t)", opts.Tag, created.ID, created.TagName, created.Draft, created.Prerelease)
	}
	if target := strings.TrimSpace(created.TargetCommitish); isFullSHAValue(target) && !strings.EqualFold(target, opts.SHA) {
		return fmt.Errorf("created pre-release ID %d targets commit %s, expected %s", created.ID, target, opts.SHA)
	}
	plan, err := validateExistingRelease(ctx, client, created, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("created draft pre-release ID %d failed validation: %w", created.ID, err)
	}
	if plan.Mode != ModePublishExisting {
		return fmt.Errorf("created pre-release ID %d is unexpectedly not a draft", created.ID)
	}
	logf(opts.Out, "Created draft pre-release release ID %d for %s at %s", created.ID, opts.Tag, opts.SHA)
	return publishDraft(ctx, client, created, opts, local)
}

func publishDraft(ctx context.Context, client *Client, release *Release, opts PublishOptions, local map[string][]byte) error {
	if err := reconcileDraftAssets(ctx, client, release, opts, local); err != nil {
		if errors.Is(err, errAlreadyPublished) {
			fresh, getErr := client.GetReleaseByID(ctx, release.ID)
			if getErr != nil {
				return fmt.Errorf("release ID %d was published concurrently but cannot be read: %w", release.ID, getErr)
			}
			return verifyPublishedRelease(ctx, client, fresh, opts)
		}
		return err
	}

	fresh, err := client.GetReleaseByID(ctx, release.ID)
	if err != nil {
		return fmt.Errorf("failed to re-read release ID %d after asset upload: %w", release.ID, err)
	}
	if !fresh.Draft {
		logf(opts.Out, "Release ID %d was published concurrently; verifying published assets", release.ID)
		return verifyPublishedRelease(ctx, client, fresh, opts)
	}
	plan, err := validateExistingRelease(ctx, client, fresh, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("release ID %d state changed before publishing; refusing to publish and leaving the release draft: %w", release.ID, err)
	}
	if plan.Mode != ModePublishExisting {
		return fmt.Errorf("release ID %d is unexpectedly not a draft before publishing", release.ID)
	}
	if err := verifyRemoteAssets(ctx, client, fresh, opts.Tag, opts.Out); err != nil {
		return fmt.Errorf("remote assets failed verification before publishing; release ID %d remains draft and recoverable: %w", release.ID, err)
	}
	logf(opts.Out, "All four remote assets verified on draft release ID %d (%s); publishing (prerelease=%t)", release.ID, opts.Tag, opts.Prerelease)
	if err := finalizeDraft(ctx, client, release.ID, opts); err != nil {
		return err
	}
	final, err := client.GetReleaseByID(ctx, release.ID)
	if err != nil {
		return fmt.Errorf("failed to read release ID %d after publishing: %w", release.ID, err)
	}
	if err := verifyPublishedRelease(ctx, client, final, opts); err != nil {
		return fmt.Errorf("published release ID %d failed final verification: %w", release.ID, err)
	}
	logf(opts.Out, "Published release ID %d (%s) at commit %s (draft=false, prerelease=%t, assets=4)", final.ID, final.TagName, opts.SHA, final.Prerelease)
	return nil
}

func reconcileDraftAssets(ctx context.Context, client *Client, release *Release, opts PublishOptions, local map[string][]byte) error {
	tag := opts.Tag
	for pass := 0; pass < 10; pass++ {
		current, err := client.GetReleaseByID(ctx, release.ID)
		if err != nil {
			return fmt.Errorf("failed to read draft release ID %d: %w", release.ID, err)
		}
		if !current.Draft {
			return errAlreadyPublished
		}
		grouped, err := groupRemoteAssets(tag, current.Assets)
		if err != nil {
			return fmt.Errorf("draft release ID %d has invalid assets: %w", release.ID, err)
		}
		removed := false
		for _, name := range assetNames(tag) {
			group := grouped[name]
			if len(group) <= 1 {
				continue
			}
			sort.Slice(group, func(i, j int) bool { return group[i].ID < group[j].ID })
			for _, duplicate := range group[1:] {
				logf(opts.Out, "Removing duplicate draft asset %s (ID %d; keeping ID %d)", name, duplicate.ID, group[0].ID)
				if err := client.DeleteAsset(ctx, duplicate.ID); err != nil {
					if isKind(err, KindNotFound) {
						continue
					}
					return fmt.Errorf("failed to remove duplicate draft asset %s (ID %d): %w", name, duplicate.ID, err)
				}
				removed = true
			}
		}
		if !removed {
			break
		}
	}
	for _, name := range assetNames(tag) {
		if err := reconcileDraftAsset(ctx, client, release.ID, tag, name, local[name], opts); err != nil {
			return err
		}
	}
	return nil
}

func reconcileDraftAsset(ctx context.Context, client *Client, releaseID int64, tag, name string, local []byte, opts PublishOptions) error {
	maxUploadAttempts := client.maxAttempts()
	transientFailures := 0
	for step := 0; step < 25; step++ {
		current, err := client.GetReleaseByID(ctx, releaseID)
		if err != nil {
			return fmt.Errorf("failed to read draft release ID %d while reconciling %s: %w", releaseID, name, err)
		}
		if !current.Draft {
			return errAlreadyPublished
		}
		grouped, err := groupRemoteAssets(tag, current.Assets)
		if err != nil {
			return fmt.Errorf("draft release ID %d has invalid assets: %w", releaseID, err)
		}
		group := grouped[name]
		if len(group) > 1 {
			sort.Slice(group, func(i, j int) bool { return group[i].ID < group[j].ID })
			for _, duplicate := range group[1:] {
				logf(opts.Out, "Removing duplicate draft asset %s (ID %d; keeping ID %d)", name, duplicate.ID, group[0].ID)
				if err := client.DeleteAsset(ctx, duplicate.ID); err != nil && !isKind(err, KindNotFound) {
					return fmt.Errorf("failed to remove duplicate draft asset %s (ID %d): %w", name, duplicate.ID, err)
				}
			}
			continue
		}
		if len(group) == 1 {
			asset := group[0]
			if asset.State != "" && asset.State != "uploaded" {
				logf(opts.Out, "Draft asset %s (ID %d) has incomplete state %q; replacing", name, asset.ID, asset.State)
				if err := client.DeleteAsset(ctx, asset.ID); err != nil {
					if isKind(err, KindNotFound) {
						continue
					}
					return fmt.Errorf("failed to remove incomplete draft asset %s (ID %d): %w", name, asset.ID, err)
				}
				continue
			}
			remote, err := client.DownloadAsset(ctx, asset.ID)
			if err != nil {
				if isKind(err, KindNotFound) {
					logf(opts.Out, "Draft asset %s (ID %d) disappeared during reconciliation; rechecking", name, asset.ID)
					continue
				}
				return fmt.Errorf("failed to inspect existing draft asset %s (ID %d): %w", name, asset.ID, err)
			}
			if asset.Size > 0 && int64(len(remote)) != asset.Size {
				logf(opts.Out, "Draft asset %s (ID %d) is incomplete (%d of %d bytes); replacing", name, asset.ID, len(remote), asset.Size)
			} else if bytes.Equal(remote, local) {
				logf(opts.Out, "Verified existing draft asset %s (ID %d); skipping upload", name, asset.ID)
				return nil
			} else {
				logf(opts.Out, "Draft asset %s (ID %d) differs from staged file; replacing", name, asset.ID)
			}
			if err := client.DeleteAsset(ctx, asset.ID); err != nil {
				if isKind(err, KindNotFound) {
					continue
				}
				return fmt.Errorf("failed to remove mismatched draft asset %s (ID %d): %w", name, asset.ID, err)
			}
			continue
		}
		uploaded, err := client.UploadAsset(ctx, current, name, local)
		if err == nil {
			if uploaded.Name != "" && uploaded.Name != name {
				return fmt.Errorf("uploaded asset name %q does not match requested %q", uploaded.Name, name)
			}
			logf(opts.Out, "Uploaded asset %s to draft release ID %d", name, releaseID)
			return nil
		}
		if isRetryable(err) && transientFailures+1 < maxUploadAttempts {
			transientFailures++
			logf(opts.Out, "Transient upload failure for %s (%s); retrying attempt %d/%d", name, apiErrSummary(err), transientFailures+1, maxUploadAttempts)
			if sleepErr := client.sleep(ctx, client.backoff(transientFailures)); sleepErr != nil {
				return fmt.Errorf("waiting to retry upload of %s: %w", name, sleepErr)
			}
			continue
		}
		return fmt.Errorf("failed to upload asset %s to draft release ID %d: %w", name, releaseID, err)
	}
	return fmt.Errorf("could not reconcile remote asset %s on draft release ID %d after retries", name, releaseID)
}

func finalizeDraft(ctx context.Context, client *Client, releaseID int64, opts PublishOptions) error {
	attempts := client.maxAttempts()
	for attempt := 1; attempt <= attempts; attempt++ {
		current, err := client.GetReleaseByID(ctx, releaseID)
		if err != nil {
			return fmt.Errorf("failed to read release ID %d before publishing: %w", releaseID, err)
		}
		if !current.Draft {
			return nil
		}
		plan, err := validateExistingRelease(ctx, client, current, opts.Tag, opts.SHA, opts.mainBranch())
		if err != nil {
			return fmt.Errorf("release ID %d state changed before final publishing and remains draft: %w", releaseID, err)
		}
		if plan.Mode != ModePublishExisting {
			return fmt.Errorf("release ID %d is unexpectedly not a draft before publishing", releaseID)
		}
		if _, err := requireExactRemoteAssets(opts.Tag, current.Assets); err != nil {
			return fmt.Errorf("release ID %d assets changed before final publishing and remains draft: %w", releaseID, err)
		}
		if _, err := client.UpdateRelease(ctx, releaseID, false, opts.Prerelease); err == nil {
			return nil
		} else if isRetryable(err) && attempt < attempts {
			logf(opts.Out, "Transient publish failure for release ID %d (%s); retrying attempt %d/%d", releaseID, apiErrSummary(err), attempt+1, attempts)
			if sleepErr := client.sleep(ctx, client.backoff(attempt)); sleepErr != nil {
				return fmt.Errorf("waiting to retry publishing release ID %d: %w", releaseID, sleepErr)
			}
			continue
		} else {
			return fmt.Errorf("failed to publish release ID %d (%s); release remains draft and recoverable: %w", releaseID, opts.Tag, err)
		}
	}
	return fmt.Errorf("failed to publish release ID %d (%s) after retries; release remains draft and recoverable", releaseID, opts.Tag)
}

func verifyPublishedRelease(ctx context.Context, client *Client, release *Release, opts PublishOptions) error {
	plan, err := validateExistingRelease(ctx, client, release, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("published release ID %d failed validation: %w", release.ID, err)
	}
	if plan.Mode != ModeVerifyPublished || release.Draft {
		return fmt.Errorf("release ID %d is still a draft; expected a published release", release.ID)
	}
	if release.Prerelease != opts.Prerelease {
		return fmt.Errorf("published release ID %d prerelease=%t, expected %t", release.ID, release.Prerelease, opts.Prerelease)
	}
	if err := verifyRemoteAssets(ctx, client, release, opts.Tag, opts.Out); err != nil {
		return fmt.Errorf("published release ID %d (%s) failed asset verification; refusing to modify published assets: %w", release.ID, opts.Tag, err)
	}
	logf(opts.Out, "Verified published release ID %d (%s, prerelease=%t, draft=false) with all four assets", release.ID, opts.Tag, release.Prerelease)
	return nil
}
