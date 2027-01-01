# Security model and supply-chain controls

This document describes the trust boundaries, verified controls, audit scope
and no-cost supply-chain options for `ci-reporting`. It complements the public
contracts in [contracts.md](contracts.md), workflow boundaries in
[workflows.md](workflows.md) and release lifecycle in [release.md](release.md).

## Reporting a vulnerability

Do not open a public issue for a suspected vulnerability. Use GitHub's private
vulnerability reporting (Security → Advisories → Report a vulnerability) on
`peterjokumsen/ci-reporting`, or contact the maintainer privately through the
repository profile if private reporting is unavailable. Include affected
version/tag or commit, impacted trust boundary, reproduction steps and any
sensitive data redacted. Maintainers aim to acknowledge reports within five
business days, coordinate a fix and advisory, and avoid publishing exploit
details before a fixed release is available. There is no bug bounty or paid
security service. Threat reports should never include live tokens, private
screenshots or production secrets.

## Assets and trust boundaries

| Boundary | Untrusted input | Trusted authority | Enforced controls |
|---|---|---|---|
| Source CI evidence (`workflow_run`) | Source PR/fork artifacts, job/run metadata, optional JSON config artifacts | Same-repository workflow run/attempt identity and GitHub API metadata | Read-only consumer jobs; untrusted archives are size/entry/path/symlink bounded; config artifacts require exactly one regular JSON object; attempt/check attribution fails closed; source PR code is never checked out or executed by reusable workflows. |
| Candidate tooling (pre-release) | `candidate-tools`/`candidate-viewer` artifacts | Same-repository successful trusted-branch `push` CI run with no PR association, exact workflow path, attempt metadata and job windows | Candidate binaries are accepted only from a verified trusted-branch run; PR/fork runs are rejected; release mode ignores candidate assets and uses only checksum/version-verified release assets. |
| Release download and publication | Release API responses, tags, draft assets, upload URLs, packaged archives | Immutable numeric REST release/asset IDs, exact tag-to-commit resolution (including annotated tags, exact `target_commitish` binding), `main` ancestry, `ci-success` on the exact commit, source-provenance asset contract at the verified commit, trusted orchestration scripts | REST numeric ID/tag-commit/size/state/digest validation; expected asset contract derived from verified immutable source provenance (legacy four ci-report assets or full standalone set with sonar-local platform archives); published verification is passive and byte-equality-independent; tag/SHA/CI revalidation before mutation; SHA-pinned actions; strict checksum format; tar path/type/entry/size/decompression limits; no `--clobber`; published assets are never overwritten; write tokens are scoped only to the release plan/publish steps, never source build/test steps. |
| Release build of source commit | Checked-out release commit source and dependency install scripts | Resolved exact commit on `main` with successful `ci-success` | Orchestration scripts are checked out separately; source commit is re-verified before packaging; `go mod verify` and frozen pnpm install; no GitHub token is exposed to build/test/package steps. |
| Artifact restore and assembly | Historical report/site artifacts | Exact trusted workflow path, run/attempt, commit, publication job window and artifact ID | Snapshot restore is nightly-only, rejects `pr/` content, symlinks and non-regular files (including restored assets); checked-in content is hashed/revalidated; retention fails closed. |
| Report viewer and generated pages | Dashboard/manifest JSON, repository/project names, run/check metadata, links, image paths | Schema validation and URL allowlists in CLI and Angular viewer | JSON parsed with strict validation; HTML values escaped; links allow only HTTP(S) without danger schemes; images use relative validated asset paths; no `innerHTML` or script injection from report data; CSP-friendly static output. |
| Consumer deployment | Consumer repository credentials/Pages settings | Consumer-owned job outside reusable workflows | Reusable report/publish workflows never request Pages/OIDC/write permissions, never deploy and never require consumer secrets; consumer example grants deployment permissions only in its separate job. |
| Optional private repositories | Private screenshots, logs, links, repository names, diagnostic metadata | Consumer repository access controls and chosen artifact/Pages visibility | Reports can contain repository/sub-workflow names, commit metadata, job/check links and screenshots. Use private repositories, private Pages/artifact access or sanitize/omit screenshots and links before public publication; never publish private evidence to a public site. |

## Verified hardening controls

- **Archive extraction:** ZIP artifacts reject absolute/traversal/backslash/NUL
  paths, duplicate normalized paths, symlinks, non-regular files, >5000 entries,
  >256 MiB extracted content and oversized compressed downloads. Release tar.gz
  archives reject traversal/absolute/NUL/backslash paths, duplicate entries,
  symlinks/hardlinks and unsupported types, with bounded entry count (10,000),
  per-entry (128 MiB) and total decompressed (256 MiB) sizes; CLI archives must
  contain only the `ci-report` executable. `verify-release-assets.sh` and the
  shared `scripts/archive-verification.sh` (backed by the canonical `internal/release/assets/archive-verification.sh` embedded by Go tooling) helper validate checksum
  line/filename/digest format and enforce compressed (300 MiB), per-entry
  (128 MiB), total decompressed (256 MiB), entry-count, duplicate, traversal and
  symlink/regular-file restrictions before and during extraction, plus a
  bounded decompressed stream limit (320 MiB default) that is enforced while
  reading rather than after full expansion. Filesystem entry limits count all
  extracted files and directories, including implicit parent directories, and
  are enforced before/during extraction so failed extractions cannot exceed the
  configured limit. Consumer workflows fetch that helper from
  the exact resolved workflow-ref commit bound to the executing workflow's
  immutable `job.workflow_sha` and revalidate the ref/tag did not move, without
  checking out consumer code.
  Release/artifact downloads stream through bounded writers; oversized responses
  are rejected while reading rather than after buffering to memory or disk.
- **Images and untrusted evidence:** PNG dimensions are checked with
  `image.DecodeConfig`, bounded to 16384 px per side and 32M pixels before decode;
  parsed PNGs are revalidated; corrupt/truncated/non-regular images fail closed.
  Malformed JSON/HTML/URL inputs fail validation or are strictly escaped.
- **Credential and log exposure:** API errors include bounded sanitized GitHub
  response messages, never request headers; release tooling redacts supplied
  tokens, common GitHub token patterns and URL query/signed parameters from
  errors and retry logs; CLI summaries strip control/backtick/newline characters
  from untrusted metadata; release and report workflows fail closed before
  writing or publishing on validation errors. Release HTTP endpoints require
  HTTPS outside loopback tests, restrict credential-bearing requests/redirects
  to trusted hosts, and strip authorization/cookies when following an allowed
  signed asset redirect. Downloaded/staged release executables run only in
  isolated credential-free environments for version verification, separate from
  passive checksum/archive validation and privileged publication. Local
  `sonar-local` coverage subprocesses receive only the documented fail-closed
  noncredential runtime/toolchain allowlist; arbitrary parent variables and
  credential-bearing names or values (connection strings, credential-bearing
  URLs, SAS/storage keys, provider credentials and tokens) are never forwarded.
  Structured and argument-like values (`NX_TASKS_RUNNER_OPTIONS`,
  `PYTEST_ADDOPTS`, `NODE_OPTIONS`, `GOFLAGS`) receive conservative
  per-variable validation that rejects malformed input, duplicate decoded JSON
  member names (including escaped-equivalent and nested JSON-string keys),
  quoted/nested credential keys and separate credential arguments;
  `NX_NO_CLOUD` is only forwarded for
  validated `true`/`false` values. `SONAR_TOKEN` is reserved for the explicit
  scanner submission path.
- **Quotas and resource bounds:** GitHub API reads use bounded pagination and
  retries (≤5 attempts), artifact downloads are bounded, snapshot discovery is
  bounded (5 pages × 50 runs, 10 artifact/job pages), retention defaults to
  50 projects/30 days, metadata state is capped at 16 MiB and workflows use
  7/14/30-day artifact retention.
- **Workflow permissions:** reusable report/publish jobs are read-only
  (`contents`, `actions`, `checks` read), pinned actions use full commit SHAs,
  workflow-level permissions default to `contents: read`, and only explicit
  release/Pages jobs receive write/OIDC permissions. Reusable workflows never
  check out caller/source PR code or use secrets; candidate tooling is restricted
  to trusted-branch CI runs.

Known residual limitations: release checksums are stored alongside release assets and are not a maintainer signature; a repository administrator who can
rewrite a published release could also alter its checksum. GitHub release/tag
immutability controls and branch protection are the root of trust. Consumer
hosting visibility and screenshot/log sensitivity remain consumer
responsibilities.

## Audit and published v0.7.0 verification (2026-12-31)

This reconciliation audited the merged hardening on `main` and the published
`v0.7.0` release (release ID `505624418`, tag commit
`c2014d80f5bc549ba07cd660356cb2de6ef3c029`, non-draft, non-prerelease, 14
assets). It deliberately separates three evidence levels:

- **Offline tests and contract checks:** Go unit/fuzz/security tests, workflow
  contract tests, archive/credential/provenance regression tests and local
  Sonar preflight run without network credentials or live publication.
- **Downloaded-asset verification:** all 14 `v0.7.0` assets were downloaded
  read-only and checked against immutable REST asset IDs, sizes, `sha256:`
  digests, `.sha256` files, archive layout, viewer `version.json`, CLI and
  host `sonar-local` versions, and Go build provenance. Full per-asset IDs and
  digests are recorded in [release.md](release.md#post-release-validation).
- **Real pinned-consumer execution:** a consumer repository/workflow pinned to
  `v0.7.0` has not yet been merged/run with authorization. Workspace adoption
  and exact-tag dogfood changes are prepared separately under #105; downloaded
  asset checks do not substitute for that live evidence.

Verified controls and results:

- **Archive protections:** `scripts/verify-release-assets.sh v0.7.0 <dir>
  standalone` verified the complete 14-file set, strict checksum lines,
  bounded compressed/decompressed/entry limits, duplicate/traversal/symlink/
  non-regular rejection and CLI/`sonar-local` archive structure. Offline suites
  cover zip/tar traversal, symlink, duplicate, decompression-bomb, implicit
  parent-directory, image-dimension/pixel and streamed-download bounds.
- **Credential isolation:** release HTTP clients enforce HTTPS outside
  loopback, trusted-host checks, bounded responses, signed-URL redaction and
  credential stripping on allowed redirects; downloaded/filesystem binaries
  are executed only in credential-free environments; reusable report/publish
  jobs remain read-only and receive no secrets or write/Pages/OIDC permissions.
- **Immutable workflow and release provenance:** consumer workflows require an
  exact semver tag, bind helper retrieval to the executing
  `job.workflow_sha`, revalidate moved refs/tags, validate REST release/asset
  metadata and source-provenance asset contracts, and never use GraphQL node
  IDs or floating refs. Both `v0.7.0` Go binaries report
  `vcs.revision=c2014d80f5bc549ba07cd660356cb2de6ef3c029` and
  `vcs.modified=false` via `go version -m`; the exact tag commit has a
  successful `ci-success` check from GitHub Actions CI run `53003938205`.
- **Standalone Sonar CLI distribution:** `v0.7.0` contains `sonar-local`
  archives and checksums for `linux-amd64`, `linux-arm64`, `darwin-amd64`,
  `darwin-arm64` and `windows-amd64` built from the exact release commit.
  Host (`linux-amd64`) execution verified `sonar-local v0.7.0` and `--help`
  in a scrubbed environment; non-host platform archives were verified
  structurally/checksum-wise only (not executed on this Linux host).
- **Dependency and supply-chain controls:** `go mod verify` and the frozen
  pnpm lockfiles are part of CI/release validation; every third-party action in
  workflows/examples is pinned to a 40-character commit SHA. CI Go shards and
  matrix-built release packaging artifacts are resolved from authoritative
  GitHub job/attempt and immutable artifact metadata (exact run, source/run
  commit, producer job window, digest and checksums) rather than artifact-name
  trust alone, including safe handling of retained successful producers during
  partial reruns; failed, stale, duplicate or superseded evidence fails closed.
  Selection jobs receive only read-only `actions: read` plus the default
  read-only workflow token, and packaging jobs run without release credentials
  or publication. Canonical artifacts use overwrite semantics and explicit
  failure markers. The existing no-cost SBOM/attestation evaluation remains
  unchanged: attestations are optional and require explicit maintainer
  approval before adding privileged publish-job permissions.
- **SonarCloud finding:** at audit time the only open project issue was
  `githubactions:S1192` (repeated `"success"` literals in `ci.yml`'s
  `ci-success` gate). The gate now uses one `EXPECTED_RESULT: success`
  environment constant while preserving fail-closed verification of all seven
  required jobs; contract tests enforce the single-constant form. The
  authoritative exact-head CI `ci-success` and SonarCloud quality gate remain
  the required verification after publishing.

Representative reproduction (read-only, no credentials printed):

```sh
TAG=v0.7.0
OUT=/tmp/opencode/pinned-${TAG}
rm -rf "$OUT" && mkdir -p "$OUT"
gh api "repos/peterjokumsen/ci-reporting/releases/tags/${TAG}" \
  --jq '{id,tag_name,draft,prerelease,target_commitish,assets:[.assets[]|{id,name,size,state,digest}]}'
gh release download "$TAG" --repo peterjokumsen/ci-reporting --dir "$OUT"
./scripts/verify-release-assets.sh "$TAG" "$OUT" standalone
(cd "$OUT" && sha256sum -c *.sha256)
tar -xzf "$OUT/ci-report-cli-${TAG}-linux-amd64.tar.gz" -C "$OUT"
tar -xzf "$OUT/sonar-local-${TAG}-linux-amd64.tar.gz" -C "$OUT"
env -i PATH=/usr/bin:/bin HOME="$OUT" "$OUT/ci-report" version
env -i PATH=/usr/bin:/bin HOME="$OUT" "$OUT/sonar-local" --version
go version -m "$OUT/ci-report"
go version -m "$OUT/sonar-local"
```

Offline validation commands include `go build ./...`, `go test ./...`, `go vet
./...`, `gofmt -l .`, viewer tests/build, browser E2E, and `./scripts/sonar-local`
(advisory preflight). No paid service, secret, release mutation or consumer
change was introduced by this audit.

## Supply-chain evaluation (no additional cost)

| Option | Cost/secret impact | Assessment |
|---|---|---|
| Exact tag/SHA pinning + GitHub release checksums + exact-commit `ci-success` | Existing GitHub features, no new secret | **Adopted required baseline.** Prevents floating refs, draft/moved tags and mismatched assets; checksums verify transport/content against the release record. |
| `go mod verify` / `go.sum` + frozen pnpm lockfile | Existing tooling, no secret | **Adopted in CI/release build.** Verifies downloaded Go modules and deterministic JS dependency lock; actions remain SHA-pinned and dependency updates are reviewed. |
| `go version -m` / build info | Existing tooling, no secret | Available for local inspection of the built module graph; not a full third-party SBOM. |
| GitHub artifact attestations / Sigstore provenance (`actions/attest-build-provenance`, `gh attestation verify`) | Free for public repositories; requires `attestations: write`/`id-token: write` in the publish job and an additional SHA-pinned action | **Evaluated, not mandatory.** Adds independent provenance verification value but expands privileged publish-job permissions and action supply chain. Adopt only with explicit maintainer approval; private repositories may require paid plans, so it must remain optional. |
| GitHub dependency graph / SBOM export (or external Syft/CycloneDX) | GitHub feature or developer-run local tool, no mandatory secret/service | **Evaluated, optional.** Suitable for periodic/offline SBOM generation and review; not required for release consumption and adds no mandatory runtime dependency. |
| Signed commits/tags or SLSA provenance generator | May require maintainer keys or additional build infrastructure | Recommend only if maintainer signing policy is approved; current release IDs, exact tag/SHA checks and CI evidence remain the enforced gate. |

## Safe usage for private repositories

- Reports are intended for sharing with trusted reviewers. Treat screenshots,
  diagnostics, job names, commit SHAs, run URLs and links as potentially
  sensitive. Pre-review generated artifacts before uploading them to public
  storage or a public Pages site.
- Prefer private repositories and access-controlled Pages/static hosting for
  private applications; do not make a report site public unless the screenshots
  and metadata are safe to disclose. The workflow does not sanitize screenshot
  pixels or private application content.
- Keep consumer write/deployment credentials out of reusable report/publish
  jobs; grant `pages: write`/`id-token: write` only to a separate consumer-owned
  deployment job after trusted provenance checks.
- Never put secrets in `report_config`, artifact names, commit messages or
  diagnostics. Use synthetic fixture screenshots for public examples.
- Reports from forked pull requests remain artifact-only and read-only; do not
  route untrusted artifacts into jobs with write tokens or secrets.
