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

## Release workflow

File: `.github/workflows/release.yml` (triggered only by pushed `v*` tags).

The workflow:

1. Runs Go build/tests and Angular install/test/build.
2. Builds the CLI with `-X internal/version.Version=<tag>` and verifies
   `ci-report version` prints `ci-report <tag>`.
3. Packages the production viewer with `scripts/package-viewer.sh`.
4. Packages the Linux AMD64 CLI archive.
5. Runs `scripts/verify-release-assets.sh` to verify SHA-256 checksums, archive
   extraction, `version.json`, `index.html`, CLI executable and CLI version.
6. Creates the GitHub Release with generated notes and all verified assets.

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
