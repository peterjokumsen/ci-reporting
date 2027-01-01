# Release and version compatibility

## Versioning

- Release tags use semantic versions: `vMAJOR.MINOR.PATCH` (optional pre-release
  suffix such as `-rc.1`).
- CLI and Angular viewer are released from the same tag. Consumers must use one
  matching tag for both; never mix versions or use floating `latest`.
- `ci-report version` prints the installed CLI version (`ci-report <version>`)
  and `sonar-local --version` prints `sonar-local <version>` from build metadata
  or the release tag. The release workflow verifies both match the tag before
  publishing.
- Packaged viewer assets include `version.json`:

  ```json
  { "version": "v0.7.0", "manifestSchemaVersion": 1 }
  ```

- The packaged viewer delivers the current report UI (repository identity,
  URL-backed section navigation, summary/coverage meters, capability-aware
  sections, readable metadata disclosures, responsive gallery/comparison layouts
  and shared themes). These UX changes are included in published `v0.5.0`
  through `v0.7.0` assets; the published `v0.3.0` viewer predates them.
  `v0.7.0` additionally distributes the standalone `sonar-local` CLI as ten
  platform archives/checksums (14 release assets total). Upgrade viewer and CLI
  together on matching tags. Public schemas and compatibility rules are in
  [contracts.md](contracts.md).

- CLI/viewer compatibility requires the same manifest schema (`1`) and the same
  major version. Breaking changes bump major and schema together. Local source
  builds without `version.json` remain accepted by `ci-report build`.

Version numbers come from Conventional Commits via
[release-please](https://github.com/googleapis/release-please): `fix:` bumps
patch, `feat:` bumps minor, and `!`/`BREAKING CHANGE:` bumps minor while on
`0.x` (`bump-minor-pre-major: true`; moving to `1.0.0` is a manual decision).
Release PRs update `CHANGELOG.md`, `web/package.json` and
`internal/version/version.go` (`FallbackVersion`). The release config starts at
`initial-version: 0.1.0`; `.release-please-manifest.json` currently records
`0.7.0`.

## Release automation

- `.github/workflows/release.yml` runs release-please and pending-draft
  reconciliation dispatch after successful `main` CI runs.
- `.github/workflows/publish-release.yml` validates a release target, runs the
  full `release_validation` Go rehearsal/preflight tests, builds all release
  assets from the exact release commit, verifies them and publishes them.
  Ordinary `ci` runs execute those full cross-platform tests in the
  `release-validation` job only when release-relevant code, shared
  dependencies, scripts, viewer files or release workflows change; change
  detection fails closed on missing/invalid revisions.
- `cmd/ci-release` / `internal/release` implement release planning, resumable
  asset reconciliation, remote verification and idempotent publishing.

### Stable releases

1. `release.yml` starts after a successful `ci` workflow run for a `push` to
   `main`.
2. release-please (GitHub App token) opens or updates a release PR when none is
   pending. Required checks (`ci-success`, SonarCloud) run on that PR; a
   maintainer merges it manually.
3. After the release PR merge and successful `main` CI, release-please creates
   a draft GitHub release and tag (`draft: true`, `force-tag-creation: true`).
4. On every successful `main` CI run, `release.yml` paginates draft releases and
   dispatches `publish-release` for each pending stable draft (`draft == true`,
   `prerelease == false`, stable `vX.Y.Z`). It peels annotated tags to a commit
   SHA and sends immutable `release_id`, exact tag and commit SHA; it never uses
   the triggering workflow SHA.
5. `publish-release.yml` resolves the release by immutable `release_id`
   (including drafts, where tag lookup may return 404) and validates metadata,
   that the tag resolves to the exact commit, that the commit is contained on
   `main` (`ahead` or `identical`), and that a completed successful
   `ci-success` GitHub Actions check exists for that SHA. Missing/mismatched
   metadata, moved tags, off-`main` commits or missing/failed CI fail closed
   before mutation. When the resolved mode is `verify-published`, the workflow
   skips source checkout, source verification, builds, tests and asset
   packaging entirely and verifies the existing release from remote metadata and
   assets only, with no publication mutation.
6. For draft/create publication modes, trusted orchestration is checked out
   separately into `orchestration/`; the release commit is checked out into
   `source/` and verified to equal the resolved SHA. For stable tags,
   `web/package.json`, the release-please manifest and
   `internal/version.FallbackVersion` must match the exact tag so mismatched
   tooling/source versions fail closed. Go/web tests and builds run from that
   commit; packaging and verification use trusted scripts from
   `orchestration/`.
7. The CLI and standalone `sonar-local` binaries are built with the tag injected
   into `internal/version.Version` and must print exactly `ci-report <tag>` and
   `sonar-local <tag>`. The viewer is packaged with `scripts/package-viewer.sh`
   and, for standalone-contract source commits, the five platform standalone
   binaries (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`,
   `windows-amd64`) with `scripts/package-sonar-local.sh`; viewer, ci-report
   CLI, sonar-local archives and all SHA-256 checksums are staged, and the
   shared `scripts/archive-verification.sh` helper (canonical implementation
   embedded by Go tooling and fetched by consumer workflows at the exact
   executing workflow commit bound to `job.workflow_ref`/`job.workflow_sha`)
   verifies strict checksum line format and bounded compressed/decompressed
   archive extraction before remote mutation. Passive asset verification is
   separated from isolated credential-free CLI execution and sonar-local
   version/help tests (`ci-release verify` and `verify-release-assets.sh` run
   host executables with a scrubbed environment, not publication credentials).
8. `cmd/ci-release publish` separates published-release verification from draft
   reconciliation and binds the expected asset contract to verified immutable
   source provenance at the resolved tag commit (`scripts/package-sonar-local.sh`
   marker): legacy source commits expect the original four ci-report assets,
   while new source commits require those four plus the ten standalone
   sonar-local assets (14 files total). Partial, unexpected, duplicate or
   corrupted assets fail closed. For an existing published release it performs
   passive remote verification only: REST numeric release/asset IDs, exact
   tag-commit binding, uploaded states, positive sizes, digests/checksums,
   viewer `version.json` (`version == tag`, `manifestSchemaVersion == 1`) and
   archive structure; it does not reconcile assets or require freshly built
   local archives to byte-match previously published bytes. For a draft it
   verifies staged assets locally for the resolved contract, re-reads the
   release by immutable ID, reconciles draft assets (reusing byte-identical
   assets, replacing incomplete/mismatched ones and rejecting unexpected
   assets), revalidates metadata/tag/exact tag commit/`main`/CI, and keeps the
   release draft until all remote contract assets are downloaded by numeric
   immutable asset ID and verified against the staged bytes: strict checksums
   match, viewer metadata matches the tag and archive structure is valid.
   Downloaded release executables are not run with the privileged publish token.
9. Before publishing, the publisher re-reads the release and revalidates every
   remote asset's immutable asset ID and SHA-256 content immediately before the
   draft/prerelease flag update, rejecting concurrent same-filename replacement
   while leaving the draft recoverable. Publication changes only draft/prerelease
   flags while preserving name, tag, target and release notes, then verifies
   final flags and all required release assets. No public release appears until
   remote verification passes. Pushing a `v*` tag directly does not trigger a
   release.

### Idempotency, concurrency and recovery

- Workflow concurrency group `publish-release` (`cancel-in-progress: false`)
  serializes publication. Duplicate dispatches and retries verify and return an
  already-published complete release without mutation, even when the rebuilding
  workflow packages independently packaged but valid archive bytes for the same
  tag; published verification never requires local/new archive byte equality.
- Published releases with missing, partial, duplicate or mismatched assets fail
  closed; assets are never silently overwritten with `--clobber`, and duplicate
  versions/releases are not created. Remediation requires maintainer
  investigation.
- Because `release.yml` dispatches every pending stable draft on each successful
  `main` CI run, a stranded draft reconciles automatically after the fix
  merges. Recovery targets the existing release ID, tag and original release
  commit without bumping the version, retagging, recreating the release or
  changing notes.
- Manual recovery from `main` is available when automatic reconciliation
  cannot proceed:

  ```sh
  gh workflow run publish-release.yml \
    --repo peterjokumsen/ci-reporting \
    --ref main \
    -f version=v0.7.0 \
    -f release_id=<release-id>
  ```

  `version` is the exact tag; `release_id` is optional but recommended for
  draft recovery. Without it, the workflow performs paginated exact-tag
  discovery across published and draft releases and fails if none or multiple
  match. Manual dispatch from any ref other than `main` is rejected.

### GitHub App setup (one-time)

Install a GitHub App on the repository and add these secrets:

| Secret | Value |
|---|---|
| `RELEASE_APP_ID` | GitHub App ID or Client ID (action `client-id` input) |
| `RELEASE_APP_PRIVATE_KEY` | GitHub App private key (PEM) |

Required App permissions: **Contents** read/write, **Issues** read/write,
**Pull requests** read/write. Create labels `autorelease: pending` and
`autorelease: tagged`; release-please refuses to add missing labels. The default
`GITHUB_TOKEN` is used only by the publish job (`contents: write`,
`checks: read`) and not to create release PRs (its PRs do not trigger required
checks). The App token is used by `release.yml` for release-please and the
`publish-release` dispatch.

### Manual pre-releases and republishing

Dispatch `publish-release` from `main` with an exact `version` (and optionally
`release_id`):

- **Existing draft release** (stable or pre-release): resolves the immutable ID,
  validates metadata/tag/commit/`main`/CI, resumes/reconciles assets, verifies
  remotely and publishes with the matching `prerelease` flag. Stable drafts
  recover without creating a new version.
- **Existing published release**: `verify-published` skips source checkout,
  build, tests and packaging, resolves the expected legacy or standalone asset
  contract from the verified tag commit, verifies the exact required remote
  asset set and returns success without overwriting anything; missing/invalid
  published assets fail closed.
- **New pre-release tag** (for example `v0.2.0-rc.1`): tag must include a
  pre-release suffix, must not exist and must have no release. The dispatch
  commit on `main` must have a successful `ci-success` check. The workflow
  creates a draft pre-release with generated notes targeting that commit,
  builds/verifies/uploads assets and publishes marked as a pre-release.
- **New stable tag:** manual dispatch cannot create a stable release or adopt an
  existing tag without a release; stable versions come only from release-please.

Pre-releases do not change `.release-please-manifest.json` or `CHANGELOG.md`.

### 0.x to 1.0 transition and release-candidate approval

Moving from `0.x` to `1.0.0` is an explicit maintainer decision, not an automatic
side effect of a Conventional Commit (`bump-minor-pre-major: true` keeps `feat:`
on `0.x` at a minor bump). The approved transition is:

1. Freeze public contracts and confirm required CI, SonarCloud, security and
   release lifecycle checks pass on `main` (see [contracts.md](contracts.md)
   and [security.md](security.md)).
2. Prepare `CHANGELOG.md`, `web/package.json`, `internal/version/version.go`
   (`FallbackVersion`) and `.release-please-manifest.json` consistency through
   an approved release-please PR. For a forced `1.0.0` release, use an approved
   commit with the documented `Release-As: 1.0.0` footer (or an explicitly
   reviewed release PR correction); never hand-push or retag `v1.0.0`.
3. For a release candidate, dispatch a new pre-release exact tag from a
   reviewed `main` commit with successful `ci-success`:
   `gh workflow run publish-release.yml --ref main -f version=v1.0.0-rc.1`.
   The workflow creates a draft pre-release, builds/verifies all release assets
   from that exact commit and publishes only after remote verification.
4. Run the [pinned-release validation matrix](pinned-release-validation.md)
   against that exact RC tag. Candidate/pre-release tooling does not substitute for released
   asset validation.
5. Only after maintainer review of the RC evidence and explicit authorization,
   merge the stable release-please PR. `release.yml` then reconciles the stable
   draft and publishes it through the same verified path. Stable tags are never
   created by manual dispatch.

Maintainer-only approval checklist before authorizing stable publication:

- [ ] Exact release commit is on `main`, has successful `ci-success` and
  SonarCloud quality gate with no unresolved security/release blockers.
- [ ] Version, changelog, viewer `package.json` and CLI fallback/version
  metadata agree on the exact tag.
- [ ] Required CI jobs, Go/Angular/E2E tests and release lifecycle/dry-run
  checks passed on the candidate commit.
- [ ] All release assets (viewer, ci-report CLI, sonar-local platform archives)
  were built from the exact tag commit, checksums pass strict verification and
  CLI/viewer/sonar-local versions match the tag and schema `1`.
- [ ] RC pinned-release matrix and rollback rehearsal evidence are recorded,
  with remaining limitations explicit.
- [ ] Maintainer authorization is recorded; no release is published from an
  unverified commit or by manually pushing a tag.

### RC preparation and owner-gated commands

The v0.7.0 release is the current verified baseline (14 assets, release ID
`505624418`, commit `c2014d80f5bc549ba07cd660356cb2de6ef3c029`). Preparing
`v1.0.0-rc.1` is **not authorized by this documentation**: the maintainer must
confirm the exact reviewed `main` commit, record authorization and then run the
owner-gated dispatch. Before approval, verify:

- [ ] `main` is green (`ci-success` and authoritative SonarCloud gate) on the
  exact candidate commit and contains the complete #101/#100/#105 evidence.
- [ ] `CHANGELOG.md`, `web/package.json`, `internal/version/version.go` and
  `.release-please-manifest.json` match the intended release plan; never
  hand-edit versions for an RC.
- [ ] Offline lifecycle/security/consumer tests and local Sonar preflight
  passed; downloaded `v0.7.0` baseline assets and existing releases remain
  immutable.
- [ ] RC consumer matrix owners (non-Nx fixture/simple consumer, progressive
  config, advanced prebuilt/composite action, and workspace #336/#337) are
  ready for separately authorized execution after the RC exists.
- [ ] Maintainer approval is recorded in the release/RC issue or epic #98 with
  exact candidate SHA and time; rollback target is the previous verified exact
  release (`v0.7.0` until a newer stable release exists).

Owner-gated RC publication command (after explicit approval only):

```sh
gh workflow run publish-release.yml \
  --repo peterjokumsen/ci-reporting \
  --ref main \
  -f version=v1.0.0-rc.1
```

Verify the RC before any consumer adoption: REST release ID/asset IDs and
digests, exact peeled tag commit, `draft=false`/`prerelease=true`,
`ci-success` on the exact commit, strict checksum/archive verification, isolated
CLI and host `sonar-local` version/help, viewer `version.json` matching
`v1.0.0-rc.1` with schema `1`, and no mutation of published stable releases.
Then execute `docs/pinned-release-validation.md` M1–M10 and attach evidence to
#105/#98. Stable `v1.0.0` is published only by merging the approved
release-please PR after RC evidence review.

### Exact tags versus a mutable v1 alias

The supported default remains an **exact release tag** such as `v1.0.0` in
workflow `uses:` references and `ci_report_version`/`cli-version`. A mutable
`v1` branch/tag alias is **not provided**: GitHub Actions cannot prove that a
mutable `v1` reference resolves atomically to one immutable caller workflow SHA
and matching CLI/viewer asset set, and a moving alias can race or silently mix
versions across the CLI, viewer and reusable workflow. There is no `latest` or
branch fallback. For no-cost upgrade automation, consumers may configure
Dependabot for `github-actions` updates on a pinned exact tag and review the
resulting PR; Dependabot updates the workflow `uses:` reference, while callers
of `reusable-publish.yml`/the composite action must update the matching
`ci_report_version`/`cli-version` input (and CLI/viewer together) in the same
change. Example optional config:

```yaml
version: 2
updates:
  - package-ecosystem: github-actions
    directory: /
    schedule:
      interval: weekly
```

The same reviewed-update rule applies to SHA-pinned third-party actions: keep
full commit SHAs with version comments and verify CI/quality gates on the
upgrade PR.

### Rollback runbook and checklists

Published releases and tags are immutable: never overwrite assets, force-push
or delete/retag a published version to roll back. Exact tag resolution is bound
to immutable numeric REST release/asset IDs, exact tag-commit binding, uploaded
states, positive sizes and strict checksums/digests, and consumer helper
retrieval is bound to the executing workflow's immutable commit
(`job.workflow_sha`); moved tags or mismatched workflow/tooling versions
(`ci_report_version` vs reusable workflow tag) fail closed. Checksum-verified
release state and fail-closed published-release verification prevent silent
replacement.

- **Consumer upgrade checklist (for example `v0.4.1` or `v0.6.0` to `v0.7.0`):**
  verify the target exact release metadata/14 assets and checksums first; update
  the pinned `uses:` workflow tag, matching `ci_report_version` or
  `cli-version`, and any embedded viewer/CLI download version in one reviewed
  change; run consumer CI, confirm the report used the verified release tag and
  inspect artifact/site output; update docs/examples only to the verified tag.
  Never mix a new workflow tag with an older `ci_report_version`/viewer asset.
- **Consumer rollback (fast path):** pin the previous known-good exact tag in
  the workflow reference and `ci_report_version`/`cli-version` together, then
  rerun the consumer report workflow. For `reusable-report.yml` only the exact
  workflow tag changes; derived CLI/viewer assets match automatically. Confirm
  the report workflow succeeds with checksum/version verification and inspect
  the resulting artifact/site before redeploying. Record the prior and restored
  tags, run ID/attempt and artifact links. Rollback is read-only with respect to
  published releases: verify the old exact tag/assets again rather than
  retagging or overwriting anything.
- **Interrupted or failed draft release:** leave the draft in place; rerun
  `publish-release.yml` from `main` with the same exact tag (and `release_id`
  when known) or let `release.yml` reconcile it on the next successful `main`
  CI. Reconciliation reuses verified uploaded assets, replaces incomplete or
  mismatched draft assets only, and publishes only after remote verification.
- **Wrongly prepared unpublished draft (bad assets, wrong metadata):** do not
  publish it. Fix the source/configuration on `main`, then resume the same
  release ID/tag after validation; if the draft cannot be safely reconciled,
  escalate to maintainers rather than overwriting or recreating a published
  release.
- **Published release found defective:** stop adoption, pin consumers to the
  previous known-good exact release, fix forward on `main` and publish a new
  patch/minor version. Published assets are never silently repaired; a missing,
  duplicate or mismatched published asset remains a hard failure for diagnosis.
- **Pages/snapshot rollback:** follow the trusted snapshot recovery guidance in
  [dogfooding.md](dogfooding.md#failure-handling-and-rollback). Consumer-owned
  deployments can also redeploy their last verified site artifact; report
  assembly never mutates historical snapshots.

Dry-run rehearsal (no network, no API token and no publication) packages and
verifies staged assets, including failed-packaging and checksum failure paths
in tests:

```sh
cd web && pnpm build && cd ..
./scripts/rehearse-release.sh v0.0.0-rehearsal web/dist/browser /tmp/ci-release-rehearsal
# or verify an already staged directory offline:
go run ./cmd/ci-release verify --tag v0.7.0 --assets-dir /tmp/ci-release
```

The rehearsal script refuses non-empty output directories and viewer builds
containing symlinks/non-regular files, builds the ci-report CLI and standalone
sonar-local platform binaries with the injected tag, strictly verifies
checksums and archive layout, then runs the offline `ci-release verify` path
with `GH_TOKEN`/`GITHUB_TOKEN` unset.

## Release assets

| Asset | Contents |
|---|---|
| `ci-report-viewer-<tag>.tar.gz` | Production Angular viewer files plus `version.json`. |
| `ci-report-viewer-<tag>.tar.gz.sha256` | SHA-256 checksum line for the viewer archive. |
| `ci-report-cli-<tag>-linux-amd64.tar.gz` | Linux AMD64 `ci-report` executable built with the release tag. |
| `ci-report-cli-<tag>-linux-amd64.tar.gz.sha256` | SHA-256 checksum line for the CLI archive. |
| `sonar-local-<tag>-<platform>.tar.gz` | Standalone `sonar-local` executable for `linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64` or `windows-amd64` (`sonar-local.exe` inside Windows archives). |
| `sonar-local-<tag>-<platform>.tar.gz.sha256` | SHA-256 checksum line for each sonar-local platform archive. |

Existing published releases (`v0.1.0`–`v0.6.0`) remain immutable with their
original four ci-report assets. `v0.7.0` and later standalone-contract releases
include the ci-report assets unchanged plus the ten standalone sonar-local
assets (14 files total). The
expected contract is derived from the verified immutable tag commit
(`scripts/package-sonar-local.sh` source marker), not from a caller flag, asset
presence or version guess: legacy source commits verify their four ci-report
assets and new source commits require the complete 14-file set. Consumer
workflow metadata verification uses the same source-provenance contract for
pinned-release compatibility; partial, malformed or unexpected sets fail closed.

Other platforms can install the exact same ci-report CLI tag with:

```sh
go install "github.com/peterjokumsen/ci-reporting/cmd/ci-report@<tag>"
```

Standalone `sonar-local` installation uses the checksum-verified release
archive for the host platform (no ci-reporting checkout or Go module required):

```sh
VERSION=v0.7.0
PLATFORM=linux-amd64
gh release download "$VERSION" --repo peterjokumsen/ci-reporting \
  --dir /tmp/sonar-local-release \
  --pattern "sonar-local-${VERSION}-${PLATFORM}.tar.gz" \
  --pattern "sonar-local-${VERSION}-${PLATFORM}.tar.gz.sha256"
(cd /tmp/sonar-local-release && sha256sum -c "sonar-local-${VERSION}-${PLATFORM}.tar.gz.sha256")
tar -xzf "/tmp/sonar-local-release/sonar-local-${VERSION}-${PLATFORM}.tar.gz" -C /usr/local/bin
sonar-local --version
sonar-local --help
```

## Verification and extraction

Verify checksums before extracting:

```sh
VERSION=v0.7.0
mkdir -p dist/release
gh release download "$VERSION" --repo peterjokumsen/ci-reporting \
  --dir dist/release \
  --pattern "ci-report-viewer-${VERSION}.tar.gz" \
  --pattern "ci-report-viewer-${VERSION}.tar.gz.sha256" \
  --pattern "ci-report-cli-${VERSION}-linux-amd64.tar.gz" \
  --pattern "ci-report-cli-${VERSION}-linux-amd64.tar.gz.sha256" \
  --pattern "sonar-local-${VERSION}-linux-amd64.tar.gz" \
  --pattern "sonar-local-${VERSION}-linux-amd64.tar.gz.sha256"
(cd dist/release && sha256sum -c "ci-report-viewer-${VERSION}.tar.gz.sha256" "ci-report-cli-${VERSION}-linux-amd64.tar.gz.sha256" "sonar-local-${VERSION}-linux-amd64.tar.gz.sha256")
mkdir -p dist/viewer
tar -xzf "dist/release/ci-report-viewer-${VERSION}.tar.gz" -C dist/viewer
tar -xzf "dist/release/ci-report-cli-${VERSION}-linux-amd64.tar.gz" -C dist/release
tar -xzf "dist/release/sonar-local-${VERSION}-linux-amd64.tar.gz" -C dist/release
cat dist/viewer/version.json
dist/release/ci-report version
dist/release/sonar-local --version
```

Expected: `version.json` version equals `<tag>` with `manifestSchemaVersion: 1`,
`ci-report version` prints `ci-report <tag>`, and `sonar-local --version`
prints `sonar-local <tag>`.

A release is consumable only when verified from remote state:

1. **Final state/assets** — published, non-draft, expected REST `prerelease`
   flag, exact tag commit, and the exact asset set selected from verified
   source provenance (legacy four ci-report assets for older releases;
   fourteen assets including sonar-local for new releases) with numeric IDs,
   `uploaded` states, positive sizes and checksums/digests:

   ```sh
   gh api "repos/peterjokumsen/ci-reporting/releases/tags/${VERSION}" \
     --jq '{id,tag_name,draft,prerelease,target_commitish,html_url,assets:[.assets[]|{id,name,size,state,digest}]}'
   ```

2. **Provenance** — tag resolves (including annotated tags) to the original
   commit, contained on `main` with a successful `ci-success` check:

   ```sh
   gh api "repos/peterjokumsen/ci-reporting/git/ref/tags/${VERSION}"
   gh api "repos/peterjokumsen/ci-reporting/commits/<commit-sha>/check-runs" \
     --jq '.check_runs[] | select(.name=="ci-success" and .status=="completed" and .conclusion=="success") | .head_sha'
   ```

3. **Clean consumer download** — download, checksum, extract and verify CLI
   version and viewer metadata as above.
4. **Consumer integration** — use one exact tag in the pinned reusable workflow
   reference and (for `reusable-publish.yml`) `ci_report_version`; verify a
   consumer build such as `examples/consumer-repo`.

Local pre-publication validation:

```sh
cd web && pnpm build && cd ..
./scripts/package-viewer.sh v0.7.0 web/dist/browser /tmp/ci-release
./scripts/package-sonar-local.sh v0.7.0 . /tmp/ci-release
go build -trimpath \
  -ldflags "-s -w -X github.com/peterjokumsen/ci-reporting/internal/version.Version=v0.7.0" \
  -o /tmp/ci-release/ci-report ./cmd/ci-report
tar -C /tmp/ci-release -czf /tmp/ci-release/ci-report-cli-v0.7.0-linux-amd64.tar.gz ci-report
(cd /tmp/ci-release && sha256sum ci-report-cli-v0.7.0-linux-amd64.tar.gz > ci-report-cli-v0.7.0-linux-amd64.tar.gz.sha256)
./scripts/verify-release-assets.sh v0.7.0 /tmp/ci-release
```

## Post-release validation

Published stable releases verified through remote GitHub release metadata and
downloaded-asset checks on 2026-12-31:

| Release | Published | Status / assets |
|---|---|---|
| `v0.7.0` | 2026-12-31 | Published, non-draft, non-prerelease; latest verified stable release. Release ID `505624418`, tag commit `c2014d80f5bc549ba07cd660356cb2de6ef3c029`, exact commit CI `ci-success` success (run `53003938205`), 14 immutable assets (four ci-report assets plus ten standalone `sonar-local` archives/checksums). All 14 downloaded read-only; REST IDs/sizes/strict `sha256:` digests, `.sha256` files, archive layouts, CLI/viewer/`sonar-local` versions and Go build provenance matched. Includes released-lane exact-tag checks, standalone Sonar CLI distribution and REST/verify-published hardening. |
| `v0.6.0` | 2026-12-30 | Published, non-draft, non-prerelease; its original four ci-report versioned assets present and independently downloaded/checksum/version verified with `scripts/verify-release-assets.sh` (SHA-256 evidence in [pinned-release-validation.md](pinned-release-validation.md)); includes #137/#99/#102 and local Sonar tooling. Legacy source contract remains verified for recovery; superseded by `v0.7.0`. |
| `v0.5.0` | 2026-12-30 | Published, non-draft, non-prerelease; its original four ci-report assets present and independently downloaded/checksum/version verified (evidence in [pinned-release-validation.md](pinned-release-validation.md)). |
| `v0.4.1` | 2026-12-29 | Published, non-draft, non-prerelease; its original four ci-report assets present. |
| `v0.4.0` | 2026-12-29 | Published, non-draft, non-prerelease; includes the UX/UI viewer changes. |
| `v0.3.0` | 2026-12-28 | Published with its original four ci-report assets; introduced `reusable-report.yml`. Remote verification recorded matching checksums, viewer `version.json` (`v0.3.0`, schema `1`), CLI `ci-report v0.3.0`; a pinned-release consumer run verified the path. |
| `v0.1.0`, `v0.2.0` | 2026-12-28 | Published before `reusable-report.yml` existed. |

### v0.7.0 immutable asset verification

REST `repos/peterjokumsen/ci-reporting/releases/tags/v0.7.0` reported release ID
`505624418`, `tag_name=v0.7.0`, `draft=false`, `prerelease=false`,
`target_commitish=c2014d80f5bc549ba07cd660356cb2de6ef3c029`; the peeled tag ref
resolved to the same commit, which is an ancestor of `main` and has a
successful completed `ci-success` check from GitHub Actions. Every asset was
`uploaded`, had a positive numeric ID and size, and its `digest` matched the
downloaded bytes and `.sha256` line:

| Asset | Immutable ID | Bytes | SHA-256 |
|---|---:|---:|---|
| `ci-report-cli-v0.7.0-linux-amd64.tar.gz` | `979226230` | `3614093` | `94045f51e2fedc7d554a2410ac803dde8ae2a5b2f6ffebdba696cbee27048671` |
| `ci-report-cli-v0.7.0-linux-amd64.tar.gz.sha256` | `979226322` | `106` | `a87463f87ea6b574fb1dbb62ff71fde364e3de8440838524281d74ebb96e4fc9` |
| `ci-report-viewer-v0.7.0.tar.gz` | `979226069` | `115907` | `ff9408c1e526888d6c38932ba29e9fb5e5b18b8c9ea0e1054105615d917b1b75` |
| `ci-report-viewer-v0.7.0.tar.gz.sha256` | `979226158` | `97` | `5b3c7c2d45107d09d63929990681d8efeadaffd082bb8918755fea10972748f1` |
| `sonar-local-v0.7.0-darwin-amd64.tar.gz` | `979226683` | `3391084` | `c888d1705acfbff2cadd953c701f8190f0a2bd032c8253bc4c315ab9e42a97be` |
| `sonar-local-v0.7.0-darwin-amd64.tar.gz.sha256` | `979226778` | `105` | `bca5a4cb08f8fb6b2a21cb726801e6b93ebed51561309c5a1a61feef38be564b` |
| `sonar-local-v0.7.0-darwin-arm64.tar.gz` | `979226855` | `3108107` | `376275ebfdadfa19b8e9d3a63057625afd453a12dad6696b79a7a668d8cc0351` |
| `sonar-local-v0.7.0-darwin-arm64.tar.gz.sha256` | `979226962` | `105` | `ceb302a3dac59f5439e428102d7e369fe319ff763fc885d7ccb6bfe71f0538e1` |
| `sonar-local-v0.7.0-linux-amd64.tar.gz` | `979226360` | `3351256` | `23124c57f95a35481383629581b7bc206b70e9727e1ec24151bfa2bd515c1fe8` |
| `sonar-local-v0.7.0-linux-amd64.tar.gz.sha256` | `979226472` | `104` | `891c7bdb735777f6a552dcbf2b2248d02be73c5c8cffbe9902853f7da45e2809` |
| `sonar-local-v0.7.0-linux-arm64.tar.gz` | `979226524` | `3007959` | `97bf9e67d978b6ada3ebefd97ec0fac41b1721fcc6b88a322896fe54341c0d52` |
| `sonar-local-v0.7.0-linux-arm64.tar.gz.sha256` | `979226613` | `104` | `0934dcfdc739fcb7df78e3e8557cca3bc1f3a6c35f6f6c3463daf6fa74206dce` |
| `sonar-local-v0.7.0-windows-amd64.tar.gz` | `979227020` | `3445197` | `f33942068cc95fe6a45c111246e77afa4e00b631c1b4373ece09c00b6c0d8416` |
| `sonar-local-v0.7.0-windows-amd64.tar.gz.sha256` | `979227465` | `106` | `da4ec282b418062d80c85acac440e00065ac20c3c9ecb70c6314e95cf25010f9` |

Downloaded-asset checks: `scripts/verify-release-assets.sh v0.7.0 <dir>
standalone` passed; `sha256sum -c *.sha256` passed; extracted CLI printed
`ci-report v0.7.0`; extracted host `sonar-local` printed `sonar-local v0.7.0`
and `--help` usage; viewer `version.json` was
`{"version":"v0.7.0","manifestSchemaVersion":1}`; `go version -m` on both Linux
binaries reported `vcs.revision=c2014d80f5bc549ba07cd660356cb2de6ef3c029` and
`vcs.modified=false`; the tag commit contains the standalone source marker
`scripts/package-sonar-local.sh`. Non-host `sonar-local` archives were verified
structurally and by checksum, not executed on the Linux host. These are
**downloaded-asset verification** results, distinct from real pinned-consumer
execution.

Release lifecycle rehearsal evidence (offline tests, no live release mutation):
`internal/release/lifecycle_scenarios_test.go` covers interrupted publication
from a partially uploaded draft, duplicate dispatch with independently packaged
assets, passive published-release verification, concurrent same-filename asset
replacement rejection, upgrade publication and read-only rollback to the prior
exact release; `cmd/ci-report/release_rehearsal_test.go` covers offline
packaging/verification and failed-packaging/non-empty-output refusal. Existing
published releases are never mutated by these rehearsals.

`dogfood.yml` is pinned to the exact verified `v0.7.0` release for its
released-lane assets and `reusable-publish.yml`/`ci_report_version`; the pin is
prepared in the #105 readiness change and live released-lane execution occurs
only after maintainer-authorized merge/run. Published stable releases
`v0.4.0`–`v0.7.0` have downloaded/checksum/version-verified assets; re-run
exact-tag consumer smoke validation when adopting or upgrading a pinned
consumer. No v1 prerelease/RC has been published or authorized. When
upgrading any pinned consumer, update the workflow reference and matching
`ci_report_version` (where applicable) together. Never claim a release-based
path is validated before its exact tag and assets exist and are consumable; see
[contracts.md](contracts.md) for schema support/compatibility rules.

## Dogfooding the released consumer contract

`dogfood.yml` is a real consumer of the pinned release. It pins one
exact tag (`v0.7.0`) for the downloaded CLI/viewer and
`reusable-publish.yml@v0.7.0` (`ci_report_version: v0.7.0`), verifying
checksums, archive contents, viewer metadata and CLI version before use. The
released lane
runs for successful trusted `main` CI push runs and manual
`workflow_dispatch` from `main` with `lane=released`; other triggers and manual
lanes skip the released jobs and summary without reporting them as blocked. If
the pinned release is missing, draft, incomplete or unusable, it records an
explicit blocked summary and skips the released lane with no fallback to
candidate source or floating `latest`; it never writes to GitHub Releases.
Baseline selection steps require `GH_TOKEN` with `actions: read`; missing auth
surfaces as `baseline-query-failed`. See [dogfooding.md](dogfooding.md) for lane
details.

The local Sonar developer-tooling contract lives under
`contracts/sonar-local/v1/` with `contracts/sonar-local/v1/SHA256SUMS`. The
intentional pre-1.0 canonical v1 contract extension (Python/TypeScript/LCOV,
capability evidence and task revision) supersedes the previous pre-release
local result shape; there is no v2 contract or runtime schema-version switch.
Pin consumers to the new verified exact release and keep published historical
tags/assets immutable.

## Compatibility and upgrade rules

- Pin exact release tags everywhere; never use `latest` or floating branches.
- Upgrade CLI and viewer together. `ci-report build` rejects incompatible
  packaged viewer schema/major versions; missing `version.json` is allowed only
  for local source builds.
- `reusable-publish.yml` verifies the installed CLI matches `ci_report_version`
  before assembly.
- `reusable-report.yml` derives the exact tag from `job.workflow_ref`
  (`@refs/tags/vX.Y.Z`) for CLI and viewer, rejects floating refs, verifies
  release/draft status, checksums, CLI version and viewer compatibility, and
  rejects mismatched `ci_report_version`. Minimal callers need no version input.
- Only release assets and compatibility metadata carry version tags; artifact
  names and report directories are unversioned.

## Diagnostics

Release planning/publishing reports an explicit mode/state (`publish-existing`,
`verify-published` or `create-prerelease`) and exits non-zero without mutation
when any invariant fails. Status/failure diagnostics distinguish:

| Condition | Behavior/recovery |
|---|---|
| Missing release/tag/asset (`404`) | Immutable ID/tag absent, or remote assets incomplete/duplicate/unexpected; fail closed, verify the exact tag/release ID and publish/recover only the intended release. |
| Draft release | Validated and reconciled in place; incomplete/mismatched draft assets are replaced, published assets are never modified. |
| Moved/mismatched tag | Tag resolution no longer equals the release/expected commit; leave draft untouched, investigate tag/release history and recover the original exact tag/commit. |
| Missing/failed/off-platform `ci-success` or off-`main` commit | Refuse publication; restore required CI/branch ancestry before retrying. |
| Interrupted upload/publish | Draft remains; rerun reconciliation or wait for automatic pending-draft dispatch. |
| Published complete release | Duplicate dispatch verifies all required assets and returns success without mutation. |
| Published missing/partial/duplicate/mismatched asset | Fail closed as published-asset incident; do not overwrite assets; publish a corrected version. |
| Invalid local packaging/assets/checksum/archive | Fail before any remote mutation after read-only release/source-provenance validation; fix build/package output and rerun offline `ci-release verify`/rehearsal. |

Additional failure classifications:
- **Permission/authentication** (`401`/non-rate-limited `403`): credentials lack
  release, check-run or repository access; not retried.
- **Transient/rate-limited**: network errors, `5xx`, `429` or rate-limited `403`
  retry with bounded backoff, then fail with attempt counts.
- **Permanent validation** (`4xx` otherwise): invalid metadata, moved tag,
  off-`main` commit, missing/failed `ci-success`, invalid local assets or
  unexpected remote assets; fail closed without retry.

Pre-publish failures leave a recoverable draft; logs include release ID, tag,
commit SHA and the failed invariant without printing tokens or credentials.
