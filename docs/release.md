# Release and version compatibility

## Versioning

- Release tags use semantic versions: `vMAJOR.MINOR.PATCH` (optional pre-release
  suffix such as `-rc.1`).
- The CLI and Angular viewer are released from the same tag. Consumers must use
  the same tag for the CLI (`ci_report_version`/`go install ...@tag`) and the
  viewer archive (`ci-report-viewer-<tag>.tar.gz`).
- `ci-report version` reports the installed CLI version. The release workflow
  verifies it matches the tag before publishing assets.
- Packaged viewer assets include `version.json`:

  ```json
  { "version": "v0.1.0", "manifestSchemaVersion": 1 }
  ```

- CLI/viewer compatibility requires:
  - the same manifest schema version (`1`);
  - the same major version (for example `v0.1.x` CLI with `v0.1.y` viewer);
  - for announced breaking changes, bump the major version and schema together.
- Local development builds without `version.json` remain accepted by
  `ci-report build`.

Version numbers are derived from Conventional Commits by
[release-please](https://github.com/googleapis/release-please):

- `fix:` bumps the patch version;
- `feat:` bumps the minor version;
- `!`/`BREAKING CHANGE:` bumps the minor version while on `0.x`
  (`bump-minor-pre-major: true`); moving to `1.0.0` is a manual decision.

The repository is bootstrapped at `0.0.0` in
`.release-please-manifest.json` with `"initial-version": "0.1.0"` in
`release-please-config.json`, so the first release PR proposes `v0.1.0`.
Each release PR also updates `CHANGELOG.md` (release-please default sections),
`web/package.json` and `internal/version/version.go` (`FallbackVersion`).

## Release automation

Release automation uses two workflows and a release lifecycle tool:

- `.github/workflows/release.yml` runs release-please and reconciliation
  dispatch. It never checks out repository code.
- `.github/workflows/publish-release.yml` validates a release target, builds
  assets from the exact release commit, verifies them, and publishes them.
- `cmd/ci-release` / `internal/release` implement release resolution,
  validation, resumable asset reconciliation, remote verification and
  idempotent publishing.

### Stable releases (push to `main` after CI success)

1. A `workflow_run` trigger starts `release.yml` only after the `ci` workflow
   completes successfully for a `push` to `main` (so `ci-success` has passed).
2. `release-please-action` runs in manifest mode with
   `release-please-config.json` and `.release-please-manifest.json`, using a
   GitHub App installation token (secrets `RELEASE_APP_ID` and
   `RELEASE_APP_PRIVATE_KEY`).
3. When no release PR is pending, release-please opens or updates the release
   PR with the next version, `CHANGELOG.md`, `web/package.json` and
   `internal/version/version.go`. Because it uses the GitHub App token, the
   repository's required `ci-success` and `SonarCloud Code Analysis` checks run
   on that PR. A maintainer merges the release PR manually.
4. After the release PR merge is followed by a successful `ci` run on `main`,
   release-please creates a **draft** GitHub release and tag (`draft: true`,
   `force-tag-creation: true`).
5. On every successful `main` CI run (not only when release-please reports
   `release_created`), `release.yml` lists releases with pagination and
   dispatches `publish-release` for each pending stable draft
   (`draft == true`, `prerelease == false`, stable `vX.Y.Z` tag). It peels
   annotated tags to the commit SHA and sends the immutable `release_id`, exact
   `tag` and resolved commit `sha` in the dispatch payload. It never uses the
   triggering workflow SHA.
6. `publish-release.yml` resolves the release by immutable `release_id`
   (including drafts, for which the release-by-tag endpoint may return HTTP
   404). It validates:
   - the release metadata (`id`, `tag_name`, draft/prerelease flags and target
     commitish when it is an immutable SHA);
   - the tag resolves to the exact commit SHA, including annotated tag objects;
   - that commit is contained on `main` (`compare` status `ahead` or
     `identical`, so a newer `main` does not invalidate an older release);
   - a real completed, successful `ci-success` check run from GitHub Actions for
     the exact commit SHA.
   Any missing release, metadata mismatch, moved tag, off-`main` commit or
   missing/failed CI evidence fails closed before any mutation.
7. Trusted orchestration is checked out from the dispatch/`main` commit into a
   separate `orchestration/` directory. The release commit is then checked out
   into `source/`, its `HEAD` is verified to equal the resolved commit SHA, and
   Go/Web builds and tests run from that commit. Packaging and verification use
   the trusted scripts from `orchestration/`.
8. The CLI is built with
   `-X github.com/peterjokumsen/ci-reporting/internal/version.Version=<tag>` and
   its `version` output must be exactly `ci-report <tag>`. The viewer is
   packaged with `scripts/package-viewer.sh`, the CLI archive and both SHA-256
   checksum files are created, and `scripts/verify-release-assets.sh` verifies
   the staged four-file set before any remote mutation.
9. `cmd/ci-release publish` publishes resumably and idempotently:
   - verifies the staged four assets locally first;
   - re-reads the release by immutable ID and reconciles draft assets:
     byte-identical existing assets are reused, incomplete/mismatched draft
     assets are removed and replaced, duplicate draft asset names are cleaned,
     and unexpected assets fail closed;
   - revalidates release metadata, tag commit, `main` membership and CI evidence
     before publishing;
   - keeps the release a draft until all four remote assets have been downloaded
     and verified: checksum files match their archives, viewer `version.json`
     matches the tag with `manifestSchemaVersion: 1`, and the CLI archive
     contains an executable whose `version` prints `ci-report <tag>`;
   - publishes by changing only draft/prerelease flags, preserving name, tag,
     target and release notes, then verifies the final published flags and all
     four remote assets.
10. Failures leave a recoverable draft with actionable logs. Transient
    GitHub API errors (network, HTTP 5xx, rate-limited 429/403) use bounded
    retries with backoff; missing resources (404), permission errors (401/403)
    and permanent API validation errors (4xx) fail immediately and are reported
    distinctly. Tokens and credentials are never printed.

No public GitHub release is created until all four assets pass remote
verification. Pushing a `v*` tag directly does not trigger a release.

### Idempotency, concurrency and already-published releases

- Workflow concurrency group `publish-release` (with
  `cancel-in-progress: false`) serializes publication runs.
- Duplicate dispatches and retries are safe: an already published release with
  all four valid assets is verified and returned successfully without any
  mutation.
- A published release with missing, partial, duplicate or mismatched assets
  fails closed. Published assets are never silently overwritten with `--clobber`
  and no duplicate release/version is created; remediation requires maintainer
  investigation.
- Re-reading the release by ID and revalidating the tag/commit/CI evidence
  immediately before publishing prevents stale plans or moved tags from
  publishing inconsistent content.

### Automatic recovery of pending stable drafts

Because `release.yml` dispatches every pending stable draft on each successful
`main` CI run, a stranded draft is reconciled automatically after the fix or
next change merges to `main`. Recovery targets the existing release ID, tag and
original release commit; it does not bump the version, retag, delete/recreate
the release, or change release notes.

If automatic reconciliation cannot proceed, a maintainer can retry manually
from `main` with `workflow_dispatch`:

```sh
gh workflow run publish-release.yml \
  --repo peterjokumsen/ci-reporting \
  --ref main \
  -f version=v0.1.0 \
  -f release_id=500898224
```

`version` is the exact tag. `release_id` is optional but recommended for draft
recovery; when omitted, the workflow performs paginated exact-tag discovery
across published and draft releases and fails if no release or multiple
releases match. Manual dispatch from any ref other than `main` is rejected.

### One-time GitHub App setup

Create a GitHub App installed on this repository with these repository
permissions and add the secrets to the repository:

| Secret | Value |
|---|---|
| `RELEASE_APP_ID` | GitHub App ID or Client ID (passed to the action's `client-id` input) |
| `RELEASE_APP_PRIVATE_KEY` | GitHub App private key (PEM) |

Required App permissions: **Contents** read/write, **Issues** read/write,
**Pull requests** read/write. Also create the repository labels
`autorelease: pending` and `autorelease: tagged`; release-please applies them to
release PRs and refuses to add labels that do not exist. The default
`GITHUB_TOKEN` is used only by the publish job (`contents: write`,
`checks: read`) and is not used to create the release PR, because
`GITHUB_TOKEN`-created PRs do not trigger required checks. The App token is also
used by `release.yml` for release-please and deployment `repository_dispatch`.

### Manual pre-releases and republishing

Run the `publish-release` workflow manually from `main` with the `version` input
set to an exact tag (and optionally `release_id`):

- **Existing draft release** (stable or pre-release): resolves the immutable
  release ID, validates metadata/tag/commit/`main`/CI evidence, resumes or
  reconciles the draft assets, verifies them remotely, and publishes the draft
  with its matching `prerelease` flag. Stable drafts are recovered this way
  without creating a new version.
- **Existing published release** (republish/verification): verifies the release
  and all four assets are complete and valid; returns success without
  overwriting anything. Missing or invalid published assets fail closed.
- **New pre-release tag** (for example `v0.2.0-rc.1`): the tag must include a
  pre-release suffix, must not already exist, and must not have a release. The
  dispatch commit on `main` must have a successful `ci-success` check run. The
  workflow creates a draft pre-release with generated notes targeting the exact
  dispatch commit, builds/verifies assets from that commit, uploads them and
  publishes the release marked as a GitHub pre-release.
- **New stable tag**: manual dispatch cannot create a stable release or adopt an
  existing tag that has no release. Stable versions must come from the
  release-please release PR and its draft release.

Pre-releases are tag + assets + notes only: they do not change
`.release-please-manifest.json` or `CHANGELOG.md`, so the next stable release PR
still includes all changes merged since the last stable release.

## Release assets

| Asset | Contents |
|---|---|
| `ci-report-viewer-<tag>.tar.gz` | Production Angular viewer files plus `version.json` (version and manifest schema). |
| `ci-report-viewer-<tag>.tar.gz.sha256` | SHA-256 checksum line for the viewer archive. |
| `ci-report-cli-<tag>-linux-amd64.tar.gz` | `ci-report` Linux AMD64 executable built with the release tag. |
| `ci-report-cli-<tag>-linux-amd64.tar.gz.sha256` | SHA-256 checksum line for the CLI archive. |

Other platforms can install the exact same CLI tag with:

```sh
go install "github.com/peterjokumsen/ci-reporting/cmd/ci-report@<tag>"
```

## Verification and extraction

Verify checksums before extracting:

```sh
VERSION=v0.1.0
mkdir -p dist/release
gh release download "$VERSION" --repo peterjokumsen/ci-reporting \
  --dir dist/release \
  --pattern "ci-report-viewer-${VERSION}.tar.gz" \
  --pattern "ci-report-viewer-${VERSION}.tar.gz.sha256" \
  --pattern "ci-report-cli-${VERSION}-linux-amd64.tar.gz" \
  --pattern "ci-report-cli-${VERSION}-linux-amd64.tar.gz.sha256"
(cd dist/release && sha256sum -c "ci-report-viewer-${VERSION}.tar.gz.sha256" "ci-report-cli-${VERSION}-linux-amd64.tar.gz.sha256")
mkdir -p dist/viewer
tar -xzf "dist/release/ci-report-viewer-${VERSION}.tar.gz" -C dist/viewer
tar -xzf "dist/release/ci-report-cli-${VERSION}-linux-amd64.tar.gz" -C dist/release
cat dist/viewer/version.json
dist/release/ci-report version
```

Expected `version.json` version equals `<tag>`, `manifestSchemaVersion` is `1`,
and `ci-report version` prints `ci-report <tag>`.

### Proving a release is consumable

A release is consumable only when all of the following are independently
verified from remote state:

1. **Final release state and asset completeness** — published, non-draft, with
   the expected `prerelease` flag and exactly the four versioned assets:

   ```sh
   gh release view "$VERSION" --repo peterjokumsen/ci-reporting \
     --json tagName,isDraft,isPrerelease,assets \
     --jq '{tag:.tagName,draft:.isDraft,prerelease:.isPrerelease,assets:[.assets[].name]}'
   ```

   For a stable release expect `draft: false`, `prerelease: false` and the four
   asset names from the table above (a pre-release has `prerelease: true`).
2. **Provenance** — the tag resolves (including annotated tags) to the expected
   original commit, which is contained on `main` with a successful
   `ci-success` check run:

   ```sh
   gh api "repos/peterjokumsen/ci-reporting/git/ref/tags/${VERSION}"
   gh api "repos/peterjokumsen/ci-reporting/commits/<commit-sha>/check-runs" \
     --jq '.check_runs[] | select(.name=="ci-success" and .status=="completed" and .conclusion=="success") | .head_sha'
   ```

3. **Clean consumer download** — download, checksum, extract and check CLI
   version and viewer metadata as in the commands above. Confirm the CLI
   version is `ci-report <tag>` and `version.json` has the same tag and
   `manifestSchemaVersion: 1`.
4. **Consumer integration** — use that exact tag in `ci_report_version` and in
   the pinned reusable workflow reference (`reusable-publish.yml@<tag>`), and
   verify a consumer build (for example `examples/consumer-repo`) completes with
   the downloaded CLI and viewer. CLI and viewer must have the same major
   version and manifest schema; never use floating `latest` references.

The release can be validated locally without publishing:

```sh
cd web && pnpm build && cd ..
./scripts/package-viewer.sh v0.1.0 web/dist/browser /tmp/ci-release
go build -trimpath \
  -ldflags "-s -w -X github.com/peterjokumsen/ci-reporting/internal/version.Version=v0.1.0" \
  -o /tmp/ci-release/ci-report ./cmd/ci-report
tar -C /tmp/ci-release -czf /tmp/ci-release/ci-report-cli-v0.1.0-linux-amd64.tar.gz ci-report
(cd /tmp/ci-release && sha256sum ci-report-cli-v0.1.0-linux-amd64.tar.gz > ci-report-cli-v0.1.0-linux-amd64.tar.gz.sha256)
./scripts/verify-release-assets.sh v0.1.0 /tmp/ci-release
```

## Diagnostics

Release validation and publishing errors are classified so failures are
actionable:

- **Missing release/tag/asset** (`404`): the immutable release ID or tag does
  not exist, or remote assets are incomplete/duplicate/unexpected.
- **Permission/authentication** (`401`/non-rate-limited `403`): credentials lack
  release, check-run or repository access; not retried.
- **Transient/rate-limited**: network errors, `5xx`, `429` or rate-limited
  `403` are retried with bounded backoff for reads/uploads/final publish, then
  fail with attempt counts.
- **Permanent validation** (`4xx` other than the above): invalid release
  metadata, moved tag, off-`main` commit, missing/failed `ci-success`, invalid
  local asset set, or unexpected remote asset state; not retried and fails
  closed before mutation.

Failures before publishing keep the release as a recoverable draft; logs
include release ID, tag, commit SHA and the failed invariant without printing
tokens or credentials.

## Dogfooding the released consumer contract

The repository's `dogfood-released.yml` workflow is a real consumer of the
released assets. It pins one exact tag (`v0.1.0`) for the downloaded CLI,
viewer and reusable publishing workflow (`ci_report_version` and workflow
`@v0.1.0` reference). It verifies availability, SHA-256 checksums, archive
contents, viewer `version.json` and CLI `ci-report version` before using the
assets. If the pinned release is missing, still a draft or missing any of the
four required assets, the workflow records an explicit blocked summary and skips
the released lane instead of falling back to candidate source or a floating
`latest` reference. This is independent of the source reporting lane and never
writes to GitHub Releases.

When upgrading the released consumer pin, update the `CI_REPORT_VERSION` value,
the workflow reference and the `ci_report_version` input together and run the
workflow contract tests. Baseline-selection steps invoke the GitHub CLI and
must export `GH_TOKEN` (with `actions: read`); missing auth surfaces as
`baseline-query-failed`, not as a first-run `awaiting-baseline`. See
[`docs/dogfooding.md`](dogfooding.md) for details.

The end-to-end `reusable-report.yml` workflow is not part of the published
`v0.1.0` or `v0.2.0` releases. Its minimal dogfooding lane uses same-revision
local workflow orchestration and explicitly trusted pre-release candidate
tooling (validated trusted-branch non-fork successful CI provenance), which is
pre-release validation only and is not a released consumer smoke test. The next
exact target release tag containing `reusable-report.yml` is `v0.3.0`; live
pinned-release validation must be performed after that release is published,
using the exact `@v0.3.0` workflow reference and no candidate tooling override.
Never claim a release-based workflow is validated before its tag and assets
actually exist and are consumable.

## Compatibility and upgrade rules

- Pin `ci_report_version` and any viewer download to an exact release tag; do
  not use `latest`.
- Upgrade CLI and viewer together when changing tags.
- `ci-report build` fails when a packaged viewer's `version.json` declares an
  incompatible schema or major version; missing `version.json` is allowed for
  local source builds.
- The reusable workflow verifies the installed CLI version matches
  `ci_report_version` before assembling a site.
- `reusable-report.yml` derives the exact release tag from GitHub's actual
  `job.workflow_ref` (`@refs/tags/vX.Y.Z`) for both CLI and viewer assets,
  rejects floating branch refs, verifies release/draft status, SHA-256
  checksums, CLI version and viewer `version.json` compatibility, and rejects a
  mismatched explicit `ci_report_version`; minimal callers need no redundant
  version input, and release mode never falls back to floating latest or source
  builds.
- Artifact names and report directories are not versioned; only release assets
  and compatibility metadata carry the version tag.
