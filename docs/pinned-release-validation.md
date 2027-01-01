# Pinned-release validation matrix

This matrix is the repeatable evidence plan for v1 readiness (#105) and the P0
consumer proof under epic #98. It complements [release.md](release.md) and
[security.md](security.md). Actual validation of a released tag must use a
checksum-verified published exact release tag; candidate/pre-release tooling
runs, source-mode dogfood runs and local source builds do **not** count as
pinned-release validation.

## Current status (2026-12-31)

- The recorded 14-asset historical verification baseline is `v0.7.0` at tag
  commit `c2014d80f5bc549ba07cd660356cb2de6ef3c029` (release ID `505624418`,
  release-please PR #158). It is non-draft, non-prerelease, has 14 immutable
  assets (the four ci-report viewer/CLI assets plus five standalone
  `sonar-local` platform archives and their checksums) and an exact-commit
  `ci-success` check from CI run `53003938205`.
- All 14 `v0.7.0` assets were downloaded read-only and verified against REST
  numeric asset IDs, sizes, `sha256:` digests, `.sha256` files, archive layout,
  viewer/CLI/`sonar-local` versions and Go build provenance (`vcs.revision`
  matching the tag commit, `vcs.modified=false`). Full asset IDs/digests are in
  [release.md](release.md#v070-immutable-asset-verification). This is
  downloaded-asset verification, not live consumer evidence.
- Earlier stable releases `v0.1.0` through `v0.6.0` remain published,
  non-draft/non-prerelease with their original four ci-report assets. No
  published prerelease/RC exists and no v1 RC has been authorized.
- The released dogfood lane pin in `.github/workflows/dogfood.yml` is updated
  to exact `v0.7.0` (`CI_REPORT_VERSION`, `reusable-publish.yml@v0.7.0`,
  `ci_report_version`) in this readiness change as a separately approved change
  from candidate/source tooling. The pin is prepared for review; live
  released-lane execution requires maintainer merge/authorization and an
  authorized release/consumer run on trusted `main` (candidate/source runs are
  not released-lane proof).
- `v0.8.0` was published on 2027-01-01 as the final release containing the
  historical `sonar-local` platform assets. The standalone scanner and its
  release packaging were removed after `v0.8.0` (#176); future releases publish
  only the four `ci-report` viewer/CLI assets, while historical tags/assets
  remain immutable and continue to verify against their original asset contract.
- Workspace consumer adoption is prepared separately in
  `peterjokumsen/peterjokumsen-nx-workspace` PR #378 from `v0.4.1` to `v0.7.0`
  (coordinating #336/#337), including affected visual scope, conditional
  trusted snapshot retention inputs, serialized publication, split Pages
  upload/deploy with attempt-specific artifact names, docs and contract tests.
  It is not merged or deployed here; real pinned-consumer execution and live
  Pages verification remain owner-gated.
- The GitHub Pages artifact failure in workspace run `52978266716` was
  investigated: request run #52978266716 produced `github-pages` artifact ID
  `18335297851` and the upload finished at 14:04:51.418Z, but `deploy-pages`
  queried artifact metadata at ~14:04:51.77Z (about 0.35 s later) and saw only
  the two earlier artifacts, failing with `No artifacts named "github-pages"`.
  A prior successful run found all three artifacts ~0.8 s after finalization.
  This matches the known eventual-consistency race between artifact upload
  finalization and `deploy-pages` metadata lookup in the same job. The prepared
  workspace PR #378 and ci-reporting PR #168 split upload and deploy into
  separate jobs, serialize the full trusted snapshot-restore/assembly/upload/
  deployment lifecycle at workflow level (PR reports stay isolated), revalidate
  the latest trusted main source run before publication and immediately before
  deployment, and bind deployment to the actual uploaded Pages artifact
  identity with bounded visibility verification and deploy-only/full-rerun
  retry discovery. No live deployment or publication occurred.

### Historical release contents and verified asset evidence

Verified by git ancestry against the tag commits:

| Release | Commit | Included capabilities |
|---|---|---|
| `v0.4.0` | `ce872ec` | #69–#74 UX stack (`fd25375`). Does **not** include the #96/#97 baseline repo/attempt fix. |
| `v0.4.1` | `062537d` | UX stack plus baseline fix `570a4c6` (#96/#97 repo-scoped runs/attempt provenance). |
| `v0.5.0` | `7be3a6b` | UX stack, #96 fix, #116 consolidated `dogfood.yml` (#119–#121), #118 per-project baselines (#131), #124 retention (#130–#135). Does not include #137/#99/#102 or Sonar local tooling. |
| `v0.6.0` | `17e0f0c` | All of the above plus #137 un-compared state (#138), #99 contract freeze (#139), #102 partial/report resilience (#140), Sonar local tooling (#148–#150). Does not include stack #146. |
| `v0.7.0` | `c2014d8` | All of the above plus merged stack #146 release/security hardening (#143/#144/#145/#159/#160), canonical Sonar local tooling (#153–#155) and standalone `sonar-local` release distribution (#157). |

Each recent release was downloaded from the published release and verified
with `scripts/verify-release-assets.sh <tag> <dir>` (standalone contract for
`v0.7.0`; legacy four-asset contract for `v0.4.0`–`v0.6.0`):

| Release | CLI archive SHA-256 | Viewer archive SHA-256 |
|---|---|---|
| `v0.4.0` | `53c7ee7a24cef72439877dfab849874b72d63556d16ab40a207795571f1eae04` | `d7625f56caaa84c4ba4b6ac9e5cfe56fec595c2b52ce2b60fa2d38cd82e4d643` |
| `v0.4.1` | `28c853f1faef68768491746aee51f94c5d291973186a14e0424c02f7ba6cc5a1` | `28923bb78823bac1a4233e63214e10f6e06498743c71e2f181e5738bfb79e479` |
| `v0.5.0` | `bd87acb77a9579c0d903994eb85e159429d03a6734cb967f1cd40b22c9f8de24` | `cb5326f20974def67b7157371593442810d44ed73b98484d35a69366a0656344` |
| `v0.6.0` | `25f1123308eb868617e1569f860d7f6c3f678b114293ec0cfcd63787ee83cb28` | `1d6284e2529c354f95be264ef742432869a8df74ad4579d254658da9e4d1e816` |
| `v0.7.0` | `94045f51e2fedc7d554a2410ac803dde8ae2a5b2f6ffebdba696cbee27048671` | `ff9408c1e526888d6c38932ba29e9fb5e5b18b8c9ea0e1054105615d917b1b75` |

For `v0.7.0`, the host `sonar-local` archive SHA-256 is
`23124c57f95a35481383629581b7bc206b70e9727e1ec24151bfa2bd515c1fe8`; the other
four platform archive hashes are in
[release.md](release.md#v070-immutable-asset-verification). Downloaded-asset
verification confirms release identity/checksums/archive integrity, versions and
build provenance only; it does not prove consumer rendering, workflow
execution, Pages hosting or rollback behavior.

### Evidence levels (do not conflate)

| Level | What it proves | Current evidence |
|---|---|---|
| **Verified release metadata** | GitHub REST release is published/non-draft, prerelease flag matches the tag form, has exact tag-commit binding, expected four legacy or fourteen standalone assets with positive numeric unique IDs, `uploaded` states, positive sizes and checksums/digests. Does not download/verify asset bytes. | REST `releases/tags` checks with numeric IDs for `v0.4.0`–`v0.7.0` (including all 14 `v0.7.0` assets); workflow metadata validators reject GraphQL node IDs and inconsistent prerelease/draft/tag-commit/asset-size/state/digest metadata. |
| **Downloaded asset verification** | Exact release assets were downloaded, strict checksums/archives extracted safely, viewer/CLI/sonar-local metadata/version checks passed, optionally via isolated clean-room execution. Still not consumer workflow behavior. | `v0.4.0`–`v0.7.0` strict verification + hashes above; `v0.7.0` 14 assets, CLI/sonar-local versions and Go build provenance verified; `v1.0.0-rc.1` supported by validators/tests but no RC published. |
| **Candidate/source validation** | Local Go/web/E2E tests, release rehearsal, workflow contract tests, source-mode dogfood and pre-release candidate tooling work on a candidate commit. **Not pinned-release evidence.** | All local tests/rehearsals/contracts and source-mode tests pass for the readiness stack; dogfood minimal/rich lanes remain pre-release candidate tooling and are explicitly excluded. |
| **Actual pinned-consumer evidence** | A consumer repository/workflow pinned to one exact published tag ran successfully with that tag's verified workflow/tooling/assets, with run ID/attempt, artifact links, browser/Pages evidence and rollback record. | Historical `v0.3.0` and workspace `v0.4.0`/`v0.4.1` consumer validation only; prepared `v0.7.0` workspace adoption and dogfood pin are **pending authorized merge/run**; `v1.0.0-rc.1` RC proof pending authorization. |

## Evidence collection workflow

For an authorized exact stable or prerelease/RC tag (for example
`v1.0.0-rc.1`), record in an evidence artifact or issue comment:

1. Exact tag, release ID, release URL, tag commit SHA (including annotated tag
   peeling), `main` ancestry and exact-commit `ci-success` check evidence.
2. Clean download into an empty directory; strict checksum/archive verification
   with `scripts/verify-release-assets.sh`; isolated CLI `ci-report <tag>` and
   viewer `version.json` (`version == tag`, `manifestSchemaVersion == 1`); `go
   version -m` provenance for Go binaries.
3. Release metadata validation against GitHub's REST release response: numeric
   release/asset IDs, exact `target_commitish` equal to the peeled tag commit,
   positive sizes, `uploaded` states, checksums/digests, exact expected contract
   (four `ci-report` assets for future releases and older legacy tags;
   historical 14-asset standalone contract only for `v0.7.0`/`v0.8.0` source
   tags) and REST `prerelease` must be `true` for a suffix tag such as
   `v1.0.0-rc.1` and `false` for `v1.0.0`; draft, moved tag, target commit
   mismatch, missing/duplicate/unexpected assets or inconsistent prerelease
   flags fail closed.
4. Consumer repository, base commit/ref, workflow reference tag, run ID, run
   attempt, conclusion, artifact IDs/links and site URL where applicable.
5. Test/coverage/SonarCloud/CI outcomes, browser screenshots (desktop/mobile,
   light/dark), runtime/storage measurements, and rollback evidence.
6. Any missing, failed, skipped or untested row with explicit blocker.

```sh
TAG=<authorized-exact-tag>
OUT="/tmp/opencode/pinned-${TAG}"
rm -rf "$OUT" && mkdir -p "$OUT"
gh api "repos/peterjokumsen/ci-reporting/releases/tags/${TAG}" \
  --jq '{id,tag_name,draft,prerelease,target_commitish,html_url,assets:[.assets[]|{id,name,size,state,digest}]}'
gh api "repos/peterjokumsen/ci-reporting/git/ref/tags/${TAG}"
gh release download "$TAG" --repo peterjokumsen/ci-reporting --dir "$OUT"
bash scripts/verify-release-assets.sh "$TAG" "$OUT"
(cd "$OUT" && sha256sum -c *.sha256)
```

`docs/release.md#verification-and-extraction` lists tag/commit/check and
consumer verification commands. Local release scenarios can be rehearsed
without publication via `scripts/rehearse-release.sh`.

### Evidence record template

```json
{
  "evidence_level": "actual-pinned-consumer",
  "release_tag": "vX.Y.Z[-rc.N]",
  "release_id": 0,
  "commit": "40-char-sha",
  "is_prerelease": false,
  "verified_at": "RFC3339",
  "assets": {"asset-name": {"id": 0, "sha256": ""}},
  "cli_version": "ci-report vX.Y.Z",
  "viewer_version": "vX.Y.Z",
  "manifest_schema_version": 1,
  "tag_commit_on_main": true,
  "ci_success": {"run_id": 0, "head_sha": "40-char-sha", "conclusion": "success"},
  "consumer": {"repository": "owner/repo", "ref": "40-char-sha", "run_id": 0, "run_attempt": 1, "conclusion": "success", "artifact_url": "", "site_url": ""},
  "browser": {"viewports": ["desktop", "mobile"], "themes": ["light", "dark"], "screenshots": []},
  "quality": {"ci": "passed", "sonar": "passed", "coverage": "recorded"},
  "runtime_seconds": 0,
  "storage_bytes": 0,
  "rollback": {"previous_tag": "vA.B.C", "verified": true, "evidence": ""},
  "blockers": []
}
```

## Validation matrix

Status values: **verified** = evidence captured at the stated evidence level;
**pending** = implementable now with existing tests but needs an authorized
exact release/consumer change; **blocked** = requires separate authorization or
infrastructure.

| Row | Issue(s) | Scenario / assertions | Status |
|---|---|---|---|
| M1 | #105 | REST release metadata/assets accept stable `vX.Y.Z` with `prerelease=false` and authorized RC `v1.0.0-rc.1` with `prerelease=true`; require numeric REST release/asset IDs, exact tag-commit binding, `uploaded` states, positive sizes, checksums/digests and source-provenance asset contract (four ci-report assets for older/future releases; historical standalone contract only for `v0.7.0`/`v0.8.0` tags); reject GraphQL node IDs, draft, moved/mismatched tag commit, wrong prerelease flag, missing/duplicate/unexpected assets, bad checksums/archive layout or mismatched CLI/viewer versions. | Stable `v0.7.0` historical metadata + all 14 assets verified read-only (standalone removed for future releases); RC workflow supported by validators/tests; authorized `v1.0.0-rc.1` pending |
| M2 | #69–#74 | Released viewer shows consumer repository identity/document titles, consistent header/theme controls, return-to-index/deep navigation, capability-aware Nx/affected sections, overview summary/coverage meters, compact provenance and responsive gallery/comparison; legacy/no-metadata/long-name fallbacks. Record desktop/mobile light/dark screenshots from released assets. | Code included in `v0.4.0`–`v0.7.0`; `v0.7.0` downloaded viewer/version verified; source-mode browser E2E passes; released-asset browser screenshots on authorized RC/consumer pending |
| M3 | #96, #118 | Multi-project affected-only captures select compatible per-project baselines across alternating/overlapping scopes, retries, missing/expired/corrupt/partial evidence; mixed baseline provenance stays per-project; no false new/removed. | #96 fix in `v0.4.1`–`v0.7.0`; #118 in `v0.5.0`–`v0.7.0`; synthetic/unit/E2E tests merged; workspace adoption prepared but pinned workspace execution pending |
| M4 | #102, #137 | Failed/cancelled/partial/retried PR and trusted main runs report honest states; un-compared screenshots differ from unchanged/new; report state/evidence completeness/assembly/artifact statuses are separate; exact attempt replay. | Code included in `v0.6.0`–`v0.7.0` (downloaded assets verified); source-mode browser E2E partial-evidence scenario passes; actual pinned-release validation pending |
| M5 | #109, #116, #124 | Workflow consolidation (9→6) and per-lane trigger matrix; trusted snapshot discovery/restore only from same-repo trusted attempt/commit/publication-window provenance; per-project retention across disjoint/overlapping scopes; explicit retirement/expiry; delayed older run/attempt rejection; fork/PR artifact-only. | Merged and included in `v0.5.0`–`v0.7.0`; trigger-matrix/retention/trusted-snapshot tests and A/B/C/D/E browser retention sequence pass; `v0.7.0` dogfood pin prepared; pinned workspace/live Pages proof pending authorization |
| M6 | #105 | Simple non-Nx/non-monorepo consumer uses zero-config `reusable-report.yml@<exact-tag>` with `workflow_run`, read-only permissions, no checkout/scripts/secrets; PR/fork artifact-only; successful trusted main baseline/no-baseline transitions; stable report links. | Offline minimal generic/non-Nx dashboard regression passes; downloaded `v0.7.0` CLI built a non-Nx fixture report and assembled nightly/PR nested sites with `version.json` `v0.7.0`; real pinned non-Nx consumer workflow run pending authorization |
| M7 | #105 | Progressive consumer uses `report_config_artifact_name` and optional config/evidence adapters (tests, coverage, Sonar, visual, links, extension); malformed/unsafe/expired config artifacts and absent evidence fail closed/unknown without fabricated success. | Configuration/validation/collector negative/partial tests pass; downloaded `v0.7.0` CLI exercised metadata/expected-coverage/visual inputs on the local fixture; real pinned progressive consumer run pending authorization |
| M8 | #105 | Advanced prebuilt path uses `ci-report build` + `reusable-publish.yml@<exact-tag>` and composite action: matching `ci_report_version`/`cli-version` and workflow tag, existing snapshot restore, PR/nightly assembly, consumer-managed static deployment under nested path without workflow deployment permissions. | Advanced assembly/nested-path/rollback/reusable-publish/composite-action tests pass; downloaded `v0.7.0` CLI assembled affected-only A/B nightly snapshot (alpha `not-affected` retained + beta refreshed, `retention.status=applied`) and nested `pr/7/` site; real pinned advanced consumer deployment pending authorization |
| M9 | #118, #124, #105 | Approved multi-project/sharded Nx workspace consumer (`peterjokumsen-nx-workspace` #336/#337) pins exact tag; alpha-only, beta-only and alpha+beta; visual-producing main followed by visual-skipping main preserves other projects; verify real Pages URLs only after authorized consumer merge. | Workspace adoption change prepared on top of `v0.7.0` with affected visual scope/retention/serialized publication; pending owner review/merge and authorized live run/deployment |
| M10 | #100 | RC/release rehearsal: offline packaging/verify dry-run, published-release verification separated from draft reconciliation (verify-published skips source checkout/build/tests/packaging, freshly built archives need not match published bytes), duplicate dispatch idempotency with independently packaged assets, moved-tag/missing-draft/partial-asset fail-closed, concurrent same-filename asset replacement rejection, interrupted publication resume, upgrade pin and rollback to previous known-good exact release without retag/overwrite. | Offline dry-run/automated/unit/workflow-script tests passed (`internal/release`, `cmd/ci-report` release/workflow suites); `v0.7.0` metadata/assets verified read-only; live RC/consumer rehearsal pending authorization |

## Prepared exact-tag dogfood and consumer validation

The prepared exact-tag dogfood change updates `.github/workflows/dogfood.yml`
to pin `CI_REPORT_VERSION: v0.7.0`, `reusable-publish.yml@v0.7.0` and
`ci_report_version: v0.7.0` with matching docs/contract tests. This is a
prepared change: it does not run live released-lane verification until reviewed
and merged by the owner on trusted `main`, or manually dispatched after merge
with authorization. The brought-forward legacy `v0.1.0` lane remains historical
evidence only; no unreleased or floating reference is used.

Prepared workspace consumer adoption (separate authorization in
`peterjokumsen/peterjokumsen-nx-workspace` required): update that repository's
pinned reusable workflow/CLI references from `v0.4.1` to exact `v0.7.0`, add
affected visual scope and trusted snapshot retention inputs with caller
concurrency (`queue: max` for trusted publication plus freshness guards and PR
isolation), split Pages upload/deploy and use attempt-specific artifact names,
and update docs/contract tests. After authorized merge, run a trusted main CI
with visual capture then a trusted main CI with E2E legitimately skipped, and
record run/attempt IDs, retained project manifests/assets, baseline provenance,
browser screenshots, artifact/site links and post-merge Pages URL. Candidate
dogfood runs do not satisfy this row.

## Issue reconciliation evidence

| Issue(s) | Merged evidence | Remaining work / blockers (do not close without authorization) |
|---|---|---|
| #69–#74 | PRs #88–#93 (stack #94, merge commit `fd25375`) implemented UX/UI changes; ancestor of `v0.4.0`–`v0.7.0`; downloaded assets for all four recent releases verified (including `v0.7.0`); before/after images under `docs/ux-evidence/`. | Actual released-asset browser evidence on an authorized RC/consumer and post-authorization live Pages UX confirmation. |
| #96 | Baseline repository scoping/attempt fix `570a4c6` (#96/#97) is included in `v0.4.1`–`v0.7.0` (not `v0.4.0`); regression tests cover no-checkout non-Git runs and exact attempt artifacts. | Confirm workspace consumer behavior against an authorized pinned release (#336/#337). |
| #109 | Trusted snapshot discovery/restore, bounded retention, nested-path navigation, replay and consumer-managed hosting docs/tests merged via #116/#124; included in `v0.5.0`–`v0.7.0`. | Pinned-release restore/rollback evidence and concrete consumer deployment proof pending authorization/consumer change. |
| #116 | Workflow inventory/consolidation documented (9→6 files, single `dogfood.yml` conditional lanes), trigger-matrix/contract tests merged (#119–#121); included in `v0.5.0`–`v0.7.0`; exact `v0.7.0` released dogfood pin prepared. | Per-lane released validation after authorized merge/run against exact `v0.7.0` or RC. |
| #118 | Per-project compatible baseline selection (#131) merged with per-project provenance/not-compared states; included in `v0.5.0`–`v0.7.0`; workspace adoption prepared with affected visual scope. | Actual multi-project workspace consumer proof against an authorized pinned release. |
| #124 | Per-project visual retention/nightly assembly/trusted snapshot/viewer distinction/docs/tests (#130–#135) merged; included in `v0.5.0`–`v0.7.0`; workspace retention inputs prepared. | Authorized workspace adoption + live Pages/artifact evidence and exact-tag released workflow validation. |

Do not publish tags/releases, merge consumer changes, modify repository
settings, or close these issues based only on candidate/source-mode or
downloaded-asset evidence. Record each completed matrix row with the evidence
template below the matching issue and summarize status on #105/#98.
