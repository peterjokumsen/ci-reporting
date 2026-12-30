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
// release is only made public after every required asset passes verification.
func Publish(ctx context.Context, client *Client, opts PublishOptions) error {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if err := validatePublishOptions(opts); err != nil {
		return err
	}
	switch opts.Mode {
	case ModeCreatePrerelease:
		return createPrerelease(ctx, client, opts)
	case ModePublishExisting, ModeVerifyPublished:
		return publishExisting(ctx, client, opts)
	default:
		return fmt.Errorf("unsupported publish mode %q", opts.Mode)
	}
}

func loadVerifiedLocalAssets(ctx context.Context, opts PublishOptions, contract AssetContract) (map[string][]byte, error) {
	files, err := loadLocalAssetsForContract(opts.Tag, opts.AssetsDir, contract)
	if err != nil {
		return nil, fmt.Errorf("staged release assets failed verification: %w", err)
	}
	if err := verifyAssetSetForContract(ctx, opts.Tag, contract, files); err != nil {
		return nil, fmt.Errorf("staged release assets failed verification: %w", err)
	}
	logf(opts.Out, "Verified staged release assets for %s (%d files, contract=%s)", opts.Tag, len(files), contract)
	return files, nil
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
	if opts.Mode != ModeVerifyPublished && strings.TrimSpace(opts.AssetsDir) == "" {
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

func publishExisting(ctx context.Context, client *Client, opts PublishOptions) error {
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
		return verifyPublishedRelease(ctx, client, release, opts, plan.AssetContract)
	}
	local, err := loadVerifiedLocalAssets(ctx, opts, plan.AssetContract)
	if err != nil {
		return err
	}
	return publishDraft(ctx, client, release, opts, plan.AssetContract, local)
}

func createPrerelease(ctx context.Context, client *Client, opts PublishOptions) error {
	existing, err := discoverReleaseByTag(ctx, client, opts.Tag)
	if err != nil {
		return err
	}
	if existing != nil {
		return resumeExistingRelease(ctx, client, existing, opts)
	}
	if err := ensureTagAbsent(ctx, client, opts.Tag); err != nil {
		return err
	}
	if err := validateCommit(ctx, client, opts.SHA, opts.mainBranch()); err != nil {
		return fmt.Errorf("pre-release commit validation failed: %w", err)
	}
	contract, err := selectAssetContract(ctx, client, opts.SHA)
	if err != nil {
		return fmt.Errorf("pre-release asset contract resolution failed: %w", err)
	}
	local, err := loadVerifiedLocalAssets(ctx, opts, contract)
	if err != nil {
		return err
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
		return recoverFailedCreate(ctx, client, opts, contract, local, err)
	}
	if err := validateCreatedPrerelease(created, opts); err != nil {
		return err
	}
	if err := validateCreatedDraft(ctx, client, created, opts, contract); err != nil {
		return err
	}
	logf(opts.Out, "Created draft pre-release release ID %d for %s at %s", created.ID, opts.Tag, opts.SHA)
	return publishDraft(ctx, client, created, opts, contract, local)
}

func resumeExistingRelease(ctx context.Context, client *Client, release *Release, opts PublishOptions) error {
	plan, err := validateExistingRelease(ctx, client, release, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("release for tag %s appeared during publication with inconsistent state: %w", opts.Tag, err)
	}
	if plan.Mode == ModeVerifyPublished {
		logf(opts.Out, "Found existing published release ID %d for %s; verifying without modifying it", release.ID, opts.Tag)
		return verifyPublishedRelease(ctx, client, release, opts, plan.AssetContract)
	}
	local, err := loadVerifiedLocalAssets(ctx, opts, plan.AssetContract)
	if err != nil {
		return err
	}
	logf(opts.Out, "Found existing draft release ID %d for %s; resuming publication", release.ID, opts.Tag)
	return publishDraft(ctx, client, release, opts, plan.AssetContract, local)
}

func ensureTagAbsent(ctx context.Context, client *Client, tag string) error {
	if _, err := client.GetTagRef(ctx, tag); err == nil {
		return fmt.Errorf("tag %s appeared during publication without a release; refusing to create a release", tag)
	} else if !isKind(err, KindNotFound) {
		return fmt.Errorf("failed to check tag %s before creating pre-release: %w", tag, err)
	}
	return nil
}

func recoverFailedCreate(ctx context.Context, client *Client, opts PublishOptions, contract AssetContract, local map[string][]byte, createErr error) error {
	if !isKind(createErr, KindPermanent) {
		return fmt.Errorf("failed to create draft pre-release %s: %w", opts.Tag, createErr)
	}
	discovered, discoverErr := discoverReleaseByTag(ctx, client, opts.Tag)
	if discoverErr != nil || discovered == nil {
		return fmt.Errorf("failed to create draft pre-release %s: %w", opts.Tag, createErr)
	}
	plan, validateErr := validateExistingRelease(ctx, client, discovered, opts.Tag, opts.SHA, opts.mainBranch())
	if validateErr != nil {
		return fmt.Errorf("failed to create pre-release %s (%v); existing release is inconsistent: %w", opts.Tag, createErr, validateErr)
	}
	if plan.AssetContract != contract {
		return fmt.Errorf("failed to create pre-release %s (%v); existing release asset contract changed", opts.Tag, createErr)
	}
	if plan.Mode == ModeVerifyPublished {
		return verifyPublishedRelease(ctx, client, discovered, opts, contract)
	}
	return publishDraft(ctx, client, discovered, opts, contract, local)
}

func validateCreatedPrerelease(created *Release, opts PublishOptions) error {
	if created.ID <= 0 || created.TagName != opts.Tag || !created.Draft || !created.Prerelease {
		return fmt.Errorf("GitHub created unexpected release state for %s (id=%d tag=%q draft=%t prerelease=%t)", opts.Tag, created.ID, created.TagName, created.Draft, created.Prerelease)
	}
	if target := strings.TrimSpace(created.TargetCommitish); !isFullSHAValue(target) || !strings.EqualFold(target, opts.SHA) {
		return fmt.Errorf("created pre-release ID %d targets commit %s, expected %s", created.ID, target, opts.SHA)
	}
	return nil
}

func validateCreatedDraft(ctx context.Context, client *Client, created *Release, opts PublishOptions, contract AssetContract) error {
	plan, err := validateExistingRelease(ctx, client, created, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("created draft pre-release ID %d failed validation: %w", created.ID, err)
	}
	if plan.Mode != ModePublishExisting {
		return fmt.Errorf("created pre-release ID %d is unexpectedly not a draft", created.ID)
	}
	if plan.AssetContract != contract {
		return fmt.Errorf("created pre-release ID %d asset contract %s does not match verified source contract %s", created.ID, plan.AssetContract, contract)
	}
	return nil
}

func publishDraft(ctx context.Context, client *Client, release *Release, opts PublishOptions, contract AssetContract, local map[string][]byte) error {
	if err := reconcileDraftAssets(ctx, client, release, opts, contract, local); err != nil {
		if errors.Is(err, errAlreadyPublished) {
			fresh, getErr := client.GetReleaseByID(ctx, release.ID)
			if getErr != nil {
				return fmt.Errorf("release ID %d was published concurrently but cannot be read: %w", release.ID, getErr)
			}
			return verifyPublishedRelease(ctx, client, fresh, opts, contract)
		}
		return err
	}

	fresh, err := client.GetReleaseByID(ctx, release.ID)
	if err != nil {
		return fmt.Errorf("failed to re-read release ID %d after asset upload: %w", release.ID, err)
	}
	if !fresh.Draft {
		logf(opts.Out, "Release ID %d was published concurrently; verifying published assets", release.ID)
		return verifyPublishedRelease(ctx, client, fresh, opts, contract)
	}
	plan, err := validateExistingRelease(ctx, client, fresh, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("release ID %d state changed before publishing; refusing to publish and leaving the release draft: %w", release.ID, err)
	}
	if plan.Mode != ModePublishExisting {
		return fmt.Errorf("release ID %d is unexpectedly not a draft before publishing", release.ID)
	}
	if plan.AssetContract != contract {
		return fmt.Errorf("release ID %d asset contract changed from %s to %s before publishing; leaving the release draft", release.ID, contract, plan.AssetContract)
	}
	verified, err := verifyRemoteAssets(ctx, client, fresh, opts.Tag, contract, local, opts.Out)
	if err != nil {
		return fmt.Errorf("remote assets failed verification before publishing; release ID %d remains draft and recoverable: %w", release.ID, err)
	}
	logf(opts.Out, "All %d remote assets verified on draft release ID %d (%s); publishing (prerelease=%t)", len(assetNamesForContract(opts.Tag, contract)), release.ID, opts.Tag, opts.Prerelease)
	if err := finalizeDraft(ctx, client, release.ID, opts, contract, verified); err != nil {
		return err
	}
	final, err := client.GetReleaseByID(ctx, release.ID)
	if err != nil {
		return fmt.Errorf("failed to read release ID %d after publishing: %w", release.ID, err)
	}
	if err := verifyPublishedRelease(ctx, client, final, opts, contract); err != nil {
		return fmt.Errorf("published release ID %d failed final verification: %w", release.ID, err)
	}
	logf(opts.Out, "Published release ID %d (%s) at commit %s (draft=false, prerelease=%t, assets=%d)", final.ID, final.TagName, opts.SHA, final.Prerelease, len(assetNamesForContract(opts.Tag, contract)))
	return nil
}

func reconcileDraftAssets(ctx context.Context, client *Client, release *Release, opts PublishOptions, contract AssetContract, local map[string][]byte) error {
	tag := opts.Tag
	if err := removeDraftDuplicates(ctx, client, release.ID, tag, contract, opts.Out); err != nil {
		return err
	}
	for _, name := range assetNamesForContract(tag, contract) {
		if err := reconcileDraftAsset(ctx, client, release.ID, tag, contract, name, local[name], opts); err != nil {
			return err
		}
	}
	return nil
}

func removeDraftDuplicates(ctx context.Context, client *Client, releaseID int64, tag string, contract AssetContract, out io.Writer) error {
	for pass := 0; pass < 10; pass++ {
		current, err := client.GetReleaseByID(ctx, releaseID)
		if err != nil {
			return fmt.Errorf("failed to read draft release ID %d: %w", releaseID, err)
		}
		if !current.Draft {
			return errAlreadyPublished
		}
		grouped, err := groupRemoteAssets(tag, contract, current.Assets)
		if err != nil {
			return fmt.Errorf("draft release ID %d has invalid assets: %w", releaseID, err)
		}
		removed := false
		for _, name := range assetNamesForContract(tag, contract) {
			group := grouped[name]
			if len(group) <= 1 {
				continue
			}
			if err := deleteDuplicateDraftAssets(ctx, client, name, group, out); err != nil {
				return err
			}
			removed = true
		}
		if !removed {
			return nil
		}
	}
	return nil
}

func deleteDuplicateDraftAssets(ctx context.Context, client *Client, name string, group []Asset, out io.Writer) error {
	sort.Slice(group, func(i, j int) bool { return group[i].ID < group[j].ID })
	for _, duplicate := range group[1:] {
		logf(out, "Removing duplicate draft asset %s (ID %d; keeping ID %d)", name, duplicate.ID, group[0].ID)
		if err := client.DeleteAsset(ctx, duplicate.ID); err != nil && !isKind(err, KindNotFound) {
			return fmt.Errorf("failed to remove duplicate draft asset %s (ID %d): %w", name, duplicate.ID, err)
		}
	}
	return nil
}

type uploadRetryState struct {
	maxAttempts       int
	transientFailures int
}

type draftAssetReconciler struct {
	client    *Client
	releaseID int64
	tag       string
	contract  AssetContract
	name      string
	local     []byte
	opts      PublishOptions
	retry     uploadRetryState
}

func reconcileDraftAsset(ctx context.Context, client *Client, releaseID int64, tag string, contract AssetContract, name string, local []byte, opts PublishOptions) error {
	reconciler := &draftAssetReconciler{
		client:    client,
		releaseID: releaseID,
		tag:       tag,
		contract:  contract,
		name:      name,
		local:     local,
		opts:      opts,
		retry:     uploadRetryState{maxAttempts: client.maxAttempts()},
	}
	for step := 0; step < 25; step++ {
		done, err := reconciler.step(ctx)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
	return fmt.Errorf("could not reconcile remote asset %s on draft release ID %d after retries", name, releaseID)
}

func (r *draftAssetReconciler) step(ctx context.Context) (bool, error) {
	current, err := r.client.GetReleaseByID(ctx, r.releaseID)
	if err != nil {
		return false, fmt.Errorf("failed to read draft release ID %d while reconciling %s: %w", r.releaseID, r.name, err)
	}
	if !current.Draft {
		return false, errAlreadyPublished
	}
	grouped, err := groupRemoteAssets(r.tag, r.contract, current.Assets)
	if err != nil {
		return false, fmt.Errorf("draft release ID %d has invalid assets: %w", r.releaseID, err)
	}
	group := grouped[r.name]
	if len(group) > 1 {
		return false, deleteDuplicateDraftAssets(ctx, r.client, r.name, group, r.opts.Out)
	}
	if len(group) == 1 {
		return reconcileExistingDraftAsset(ctx, r.client, group[0], r.name, r.local, r.opts)
	}
	return uploadDraftAsset(ctx, r.client, current, r.name, r.local, r.opts, &r.retry)
}

func reconcileExistingDraftAsset(ctx context.Context, client *Client, asset Asset, name string, local []byte, opts PublishOptions) (bool, error) {
	if asset.State != "" && asset.State != "uploaded" {
		logf(opts.Out, "Draft asset %s (ID %d) has incomplete state %q; replacing", name, asset.ID, asset.State)
		return false, removeDraftAsset(ctx, client, asset, name, "incomplete")
	}
	remote, err := client.DownloadAsset(ctx, asset.ID)
	if err != nil {
		if isKind(err, KindNotFound) {
			logf(opts.Out, "Draft asset %s (ID %d) disappeared during reconciliation; rechecking", name, asset.ID)
			return false, nil
		}
		return false, fmt.Errorf("failed to inspect existing draft asset %s (ID %d): %w", name, asset.ID, err)
	}
	if asset.Size > 0 && int64(len(remote)) != asset.Size {
		logf(opts.Out, "Draft asset %s (ID %d) is incomplete (%d of %d bytes); replacing", name, asset.ID, len(remote), asset.Size)
	} else if bytes.Equal(remote, local) {
		logf(opts.Out, "Verified existing draft asset %s (ID %d); skipping upload", name, asset.ID)
		return true, nil
	} else {
		logf(opts.Out, "Draft asset %s (ID %d) differs from staged file; replacing", name, asset.ID)
	}
	return false, removeDraftAsset(ctx, client, asset, name, "mismatched")
}

func removeDraftAsset(ctx context.Context, client *Client, asset Asset, name, reason string) error {
	if err := client.DeleteAsset(ctx, asset.ID); err != nil && !isKind(err, KindNotFound) {
		return fmt.Errorf("failed to remove %s draft asset %s (ID %d): %w", reason, name, asset.ID, err)
	}
	return nil
}

func uploadDraftAsset(ctx context.Context, client *Client, current *Release, name string, local []byte, opts PublishOptions, retry *uploadRetryState) (bool, error) {
	uploaded, err := client.UploadAsset(ctx, current, name, local)
	if err == nil {
		if uploaded.Name != "" && uploaded.Name != name {
			return false, fmt.Errorf("uploaded asset name %q does not match requested %q", uploaded.Name, name)
		}
		logf(opts.Out, "Uploaded asset %s to draft release ID %d", name, current.ID)
		return true, nil
	}
	if !isRetryable(err) || retry.transientFailures+1 >= retry.maxAttempts {
		return false, fmt.Errorf("failed to upload asset %s to draft release ID %d: %w", name, current.ID, err)
	}
	retry.transientFailures++
	logf(opts.Out, "Transient upload failure for %s (%s); retrying attempt %d/%d", name, apiErrSummary(err), retry.transientFailures+1, retry.maxAttempts)
	if sleepErr := client.sleep(ctx, client.backoff(retry.transientFailures)); sleepErr != nil {
		return false, fmt.Errorf("waiting to retry upload of %s: %w", name, sleepErr)
	}
	return false, nil
}

func finalizeDraft(ctx context.Context, client *Client, releaseID int64, opts PublishOptions, contract AssetContract, expected verifiedRemoteAssets) error {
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
		if plan.AssetContract != contract {
			return fmt.Errorf("release ID %d asset contract changed before final publishing and remains draft", releaseID)
		}
		if _, err := requireExactRemoteAssets(opts.Tag, contract, current.Assets); err != nil {
			return fmt.Errorf("release ID %d assets changed before final publishing and remains draft: %w", releaseID, err)
		}
		actual, err := verifyRemoteAssets(ctx, client, current, opts.Tag, contract, nil, nil)
		if err != nil {
			return fmt.Errorf("release ID %d remote assets failed final revalidation and remains draft: %w", releaseID, err)
		}
		if err := verifyRemoteAssetSnapshot(expected, actual); err != nil {
			return fmt.Errorf("release ID %d %v; remains draft and recoverable", releaseID, err)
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

func verifyPublishedRelease(ctx context.Context, client *Client, release *Release, opts PublishOptions, contract AssetContract) error {
	plan, err := validateExistingRelease(ctx, client, release, opts.Tag, opts.SHA, opts.mainBranch())
	if err != nil {
		return fmt.Errorf("published release ID %d failed validation: %w", release.ID, err)
	}
	if plan.Mode != ModeVerifyPublished || release.Draft {
		return fmt.Errorf("release ID %d is still a draft; expected a published release", release.ID)
	}
	if plan.AssetContract != contract {
		return fmt.Errorf("published release ID %d asset contract changed from %s to %s", release.ID, contract, plan.AssetContract)
	}
	if release.Prerelease != opts.Prerelease {
		return fmt.Errorf("published release ID %d prerelease=%t, expected %t", release.ID, release.Prerelease, opts.Prerelease)
	}
	// Published-release verification is passive and independent of freshly
	// built archives: compare the remote assets against each other and their
	// checksums, never against local bytes that are only reconciled for drafts.
	if _, err := verifyRemoteAssets(ctx, client, release, opts.Tag, contract, nil, opts.Out); err != nil {
		return fmt.Errorf("published release ID %d (%s) failed asset verification; refusing to modify published assets: %w", release.ID, opts.Tag, err)
	}
	logf(opts.Out, "Verified published release ID %d (%s, prerelease=%t, draft=false) with all %d assets", release.ID, opts.Tag, release.Prerelease, len(assetNamesForContract(opts.Tag, contract)))
	return nil
}
