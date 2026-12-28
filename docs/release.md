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

Release automation uses two workflows:

- `.github/workflows/release.yml` runs release-please and never checks out
  repository code.
- `.github/workflows/publish-release.yml` validates a release target, checks
  out the release commit, builds/verifies assets, and publishes the release.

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
   `force-tag-creation: true`), then `release.yml` dispatches
   `publish-release.yml` with the tag and release commit.
5. `publish-release.yml` validates that the tag points at the release commit on
   `main`, the commit has a successful `ci-success` check run, and the release
   is a draft. It then checks out the release commit and:
   - runs Go build/tests and Angular install/test/build;
   - builds the CLI with `-X internal/version.Version=<tag>` and verifies
     `ci-report version` prints `ci-report <tag>`;
   - packages the production viewer with `scripts/package-viewer.sh`;
   - packages the Linux AMD64 CLI archive and SHA-256 checksums;
   - runs `scripts/verify-release-assets.sh` to verify checksums, archive
     extraction, `version.json`, `index.html`, CLI executable and CLI version;
   - uploads all assets to the draft release and publishes the draft.

No public GitHub release is created until asset verification succeeds. Pushing
a `v*` tag directly no longer triggers a release.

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
`GITHUB_TOKEN`-created PRs do not trigger required checks.

### Pre-releases and republishing (manual dispatch)

Run the `publish-release` workflow manually from `main` with the `version` input
set to an exact tag:

- **Existing tag with a release (republish)**: verifies the tag/release commit
  is on `main` and has a successful `ci-success` check, then rebuilds, verifies
  and re-uploads the assets with `--clobber`; a draft release is published.
- **New pre-release tag** (for example `v0.2.0-rc.1`): the tag must include a
  pre-release suffix and must not already exist. Verifies the dispatch commit is
  on `main` with a successful `ci-success` check, creates a draft pre-release
  with generated notes, builds and verifies assets, uploads them and publishes
  the release marked as a GitHub pre-release.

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

## Compatibility and upgrade rules

- Pin `ci_report_version` and any viewer download to an exact release tag; do
  not use `latest`.
- Upgrade CLI and viewer together when changing tags.
- `ci-report build` fails when a packaged viewer's `version.json` declares an
  incompatible schema or major version; missing `version.json` is allowed for
  local source builds.
- The reusable workflow verifies the installed CLI version matches
  `ci_report_version` before assembling a site.
- Artifact names and report directories are not versioned; only release assets
  and compatibility metadata carry the version tag.
