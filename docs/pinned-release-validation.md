# Pinned-release validation matrix

This matrix is the repeatable evidence plan for v1 readiness (#105) and the P0
consumer proof under epic #98. It complements [release.md](release.md) and
[security.md](security.md). Actual validation of a released tag must use a
checksum-verified published exact release tag; candidate/pre-release tooling
runs, source-mode dogfood runs and local source builds do **not** count as
pinned-release validation.

## Current status (2026-12-30)

- Latest published stable release is `v0.6.0` at commit `17e0f0c` (release-please
  PR #142). `main` has advanced beyond it: merged stack #146
  (#143/#101 security, #144/#100 release lifecycle, #145/#105 readiness) plus
  the subsequent security/release-verification remediation are unreleased.
  Those changes are **not** included in `v0.6.0` or any other published tag.
- Stack #146 is merged on `main`; the follow-up remediation stack remains
  open/unreleased. **No v1 prerelease/RC has been published or authorized yet;
  no release currently contains stack #146 or its remediation.**
- Published stable releases `v0.1.0` through `v0.6.0` are all non-draft,
  non-prerelease with four versioned assets. No published prerelease/RC exists.
- All four recent stable releases (`v0.4.0`, `v0.4.1`, `v0.5.0`, `v0.6.0`) were
  independently downloaded read-only and passed strict checksum/archive and
  isolated CLI version verification with `scripts/verify-release-assets.sh`
  (viewer `version.json` matched each tag with `manifestSchemaVersion: 1`).
- Their REST release metadata was revalidated read-only with numeric release
  IDs, numeric unique asset IDs, exact tag commits, `uploaded` states, positive
  sizes and checksums/digests; GraphQL node-ID release queries are no longer
  used because they are incompatible with numeric REST verification.
- Live exact-tag consumer, workspace/Pages, browser and RC validation remains
  **pending an authorized release and consumer change**; it must not be claimed
  from candidate tooling or downloaded-asset checks alone.

### Historical release contents and verified asset evidence

Verified by git ancestry against the tag commits:

| Release | Commit | Included capabilities |
|---|---|---|
| `v0.4.0` | `ce872ec` | #69–#74 UX stack (`fd25375`). Does **not** include the #96/#97 baseline repo/attempt fix. |
| `v0.4.1` | `062537d` | UX stack plus baseline fix `570a4c6` (#96/#97 repo-scoped runs/attempt provenance). |
| `v0.5.0` | `7be3a6b` | UX stack, #96 fix, #116 consolidated `dogfood.yml` (#119–#121), #118 per-project baselines (#131), #124 retention (#130–#135). Does not include #137/#99/#102 or Sonar local tooling. |
| `v0.6.0` | `17e0f0c` | All of the above plus #137 un-compared state (#138), #99 contract freeze (#139), #102 partial/report resilience (#140), Sonar local tooling (#148–#150). Does not include stack #146. |

Each row below was downloaded from the published release and verified with
`scripts/verify-release-assets.sh <tag> <dir>` on 2026-12-30:

| Release | CLI archive SHA-256 | Viewer archive SHA-256 |
|---|---|---|
| `v0.4.0` | `53c7ee7a24cef72439877dfab849874b72d63556d16ab40a207795571f1eae04` | `d7625f56caaa84c4ba4b6ac9e5cfe56fec595c2b52ce2b60fa2d38cd82e4d643` |
| `v0.4.1` | `28c853f1faef68768491746aee51f94c5d291973186a14e0424c02f7ba6cc5a1` | `28923bb78823bac1a4233e63214e10f6e06498743c71e2f181e5738bfb79e479` |
| `v0.5.0` | `bd87acb77a9579c0d903994eb85e159429d03a6734cb967f1cd40b22c9f8de24` | `cb5326f20974def67b7157371593442810d44ed73b98484d35a69366a0656344` |
| `v0.6.0` | `25f1123308eb868617e1569f860d7f6c3f678b114293ec0cfcd63787ee83cb28` | `1d6284e2529c354f95be264ef742432869a8df74ad4579d254658da9e4d1e816` |

Downloaded-asset verification confirms release identity/checksums/archive
integrity and version metadata only; it does not prove consumer rendering,
workflow execution, Pages hosting or rollback behavior.

### Evidence levels (do not conflate)

| Level | What it proves | Current evidence |
|---|---|---|
| **Verified release metadata** | GitHub REST release is published/non-draft, prerelease flag matches the tag form, has exact tag-commit binding, exactly four named assets with positive numeric unique IDs, `uploaded` states, positive sizes and checksums/digests. Does not download/verify asset bytes. | REST `releases/tags` checks with numeric IDs for `v0.4.0`–`v0.6.0`; workflow metadata validators reject GraphQL node IDs, inconsistent prerelease/draft/tag-commit/asset-size/state/digest metadata. |
| **Downloaded asset verification** | Exact release assets were downloaded, strict checksums/archives extracted safely, viewer/CLI metadata/version checks passed, optionally via isolated clean-room execution. Still not consumer workflow behavior. | `v0.4.0`, `v0.4.1`, `v0.5.0`, `v0.6.0` strict verification + hashes above; `v1.0.0-rc.1` supported by validators but no RC published. |
| **Candidate/source validation** | Local Go/web/E2E tests, release rehearsal, workflow contract tests, source-mode dogfood and pre-release candidate tooling work on a candidate commit. **Not pinned-release evidence.** | All local tests/rehearsals/contracts and source-mode tests pass for stack #146; dogfood minimal/rich lanes use pre-release candidate tooling and are explicitly excluded. |
| **Actual pinned-consumer evidence** | A consumer repository/workflow pinned to one exact published tag ran successfully with that tag's verified workflow/tooling/assets, with run ID/attempt, artifact links, browser/Pages evidence and rollback record. | Historical `v0.3.0` consumer validation only; current `v0.6.0` and future `v1.0.0-rc.1` consumer/workspace proof **pending authorization**; released dogfood lane still intentionally pinned to legacy `v0.1.0`. |

## Evidence collection workflow

For an authorized exact stable or prerelease/RC tag (for example
`v1.0.0-rc.1`), record in an evidence artifact or issue comment:

1. Exact tag, release ID, release URL, tag commit SHA (including annotated tag
   peeling), `main` ancestry and exact-commit `ci-success` check evidence.
2. Clean download into an empty directory; strict checksum/archive verification
   with `scripts/verify-release-assets.sh`; isolated CLI `ci-report <tag>`
   output and viewer `version.json` (`version == tag`,
   `manifestSchemaVersion == 1`).
3. Release metadata validation against GitHub's REST release response: numeric
   release/asset IDs, exact `target_commitish` equal to the peeled tag commit,
   positive sizes, `uploaded` states, checksums/digests, and REST `prerelease`
   must be `true` for a suffix tag such as `v1.0.0-rc.1` and `false` for
   `v1.0.0`; draft, moved tag, target commit mismatch, missing/duplicate/
   unexpected assets or inconsistent prerelease flags fail closed.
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
gh release download "$TAG" --repo peterjokumsen/ci-reporting --dir "$OUT" \
  --pattern "ci-report-viewer-${TAG}.tar.gz" \
  --pattern "ci-report-viewer-${TAG}.tar.gz.sha256" \
  --pattern "ci-report-cli-${TAG}-linux-amd64.tar.gz" \
  --pattern "ci-report-cli-${TAG}-linux-amd64.tar.gz.sha256"
bash scripts/verify-release-assets.sh "$TAG" "$OUT"
sha256sum "$OUT"/*.tar.gz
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
| M1 | #105 | REST release metadata/assets accept stable `vX.Y.Z` with `prerelease=false` and authorized RC `v1.0.0-rc.1` with `prerelease=true`; require numeric REST release/asset IDs, exact tag-commit binding, `uploaded` states, positive sizes and checksums/digests; reject GraphQL node IDs, draft, moved/mismatched tag commit, wrong prerelease flag, missing/duplicate/unexpected assets, bad checksums/archive layout or mismatched CLI/viewer versions. | REST metadata + downloaded assets verified read-only for stable `v0.4.0`–`v0.6.0`; RC workflow supported by validators/tests; authorized `v1.0.0-rc.1` pending |
| M2 | #69–#74 | Released viewer shows consumer repository identity/document titles, consistent header/theme controls, return-to-index/deep navigation, capability-aware Nx/affected sections, overview summary/coverage meters, compact provenance and responsive gallery/comparison; legacy/no-metadata/long-name fallbacks. Record desktop/mobile light/dark screenshots from released assets. | Code included in `v0.4.0`–`v0.6.0` (downloaded assets verified); released-asset browser/consumer evidence pending |
| M3 | #96, #118 | Multi-project affected-only captures select compatible per-project baselines across alternating/overlapping scopes, retries, missing/expired/corrupt/partial evidence; mixed baseline provenance stays per-project; no false new/removed. | #96 fix in `v0.4.1`–`v0.6.0`; #118 in `v0.5.0`–`v0.6.0`; synthetic/unit tests merged; pinned workspace consumer proof pending |
| M4 | #102, #137 | Failed/cancelled/partial/retried PR and trusted main runs report honest states; un-compared screenshots differ from unchanged/new; report state/evidence completeness/assembly/artifact statuses are separate; exact attempt replay. | Code included in `v0.6.0` (downloaded assets verified); actual pinned-release validation pending |
| M5 | #109, #116, #124 | Workflow consolidation (9→6) and per-lane trigger matrix; trusted snapshot discovery/restore only from same-repo trusted attempt/commit/publication-window provenance; per-project retention across disjoint/overlapping scopes; explicit retirement/expiry; delayed older run/attempt rejection; fork/PR artifact-only. | Merged and included in `v0.5.0`–`v0.6.0`; pinned release/consumer proof pending |
| M6 | #105 | Simple non-Nx/non-monorepo consumer uses zero-config `reusable-report.yml@<exact-tag>` with `workflow_run`, read-only permissions, no checkout/scripts/secrets; PR/fork artifact-only; successful trusted main baseline/no-baseline transitions; stable report links. | Pending authorized exact release/consumer change |
| M7 | #105 | Progressive consumer uses `report_config_artifact_name` and optional config/evidence adapters (tests, coverage, Sonar, visual, links, extension); malformed/unsafe/expired config artifacts and absent evidence fail closed/unknown without fabricated success. | Pending authorized exact release/consumer change |
| M8 | #105 | Advanced prebuilt path uses `ci-report build` + `reusable-publish.yml@<exact-tag>` and composite action: matching `ci_report_version`/`cli-version` and workflow tag, existing snapshot restore, PR/nightly assembly, consumer-managed static deployment under nested path without workflow deployment permissions. | Pending authorized exact release/consumer change |
| M9 | #118, #124, #105 | Approved multi-project/sharded Nx workspace consumer (`peterjokumsen-nx-workspace` #336/#337) pins exact tag; alpha-only, beta-only and alpha+beta; visual-producing main followed by visual-skipping main preserves other projects; verify real Pages URLs only after authorized consumer merge. | Pending separate consumer authorization and exact release |
| M10 | #100 | RC/release rehearsal: offline packaging/verify dry-run, published-release verification separated from draft reconciliation (verify-published skips source checkout/build/tests/packaging, freshly built archives need not match published bytes), duplicate dispatch idempotency with independently packaged assets, moved-tag/missing-draft/partial-asset fail-closed, concurrent same-filename asset replacement rejection, interrupted publication resume, upgrade pin and rollback to previous known-good exact release without retag/overwrite. | Local dry-run/automated/unit/workflow-script tests passed; live RC/consumer rehearsal pending authorization |

## Prepared exact-tag dogfood and consumer validation

The internal dogfood released lane is intentionally still pinned to historical
`v0.1.0` to exercise the legacy `reusable-publish.yml@v0.1.0` path. Updating
that pin is a **separately approved change**, not part of stack #146 and not
performed here. When authorized for exact target tag `T` (for example verified
stable `v0.6.0` or an authorized `v1.0.0-rc.1`), the prepared change must:

1. Update all three references together in `.github/workflows/dogfood.yml`:
   `CI_REPORT_VERSION: T`, `reusable-publish.yml@T`, and
   `ci_report_version: T` (plus remove/reword the legacy `v0.1.0` notes in
   `docs/dogfooding.md`/`docs/release.md` and update the corresponding workflow
   contract tests).
2. Run `go test ./cmd/ci-report -run 'TestDogfood'` and the full validation
   commands, then trigger/await a trusted successful main run or authorized
   manual released-lane dispatch and record source/run/attempt, released
   artifact IDs/links, browser verification and any runtime/storage measurements.
3. Keep exact-tag pinning and fail closed on missing/draft/mismatched release
   assets; never fall back to candidate source or floating references.

Prepared workspace consumer validation (separate authorization in
`peterjokumsen-nx-workspace` required): update that repository's pinned reusable
workflow/CLI references to the authorized exact tag, run a trusted main CI with
visual capture then a trusted main CI with E2E legitimately skipped, and record
run/attempt IDs, retained project manifests/assets, baseline provenance,
browser screenshots, artifact/site links and post-merge Pages URL. Candidate
dogfood runs do not satisfy this row.

## Issue reconciliation evidence

| Issue(s) | Merged evidence | Remaining work / blockers (do not close without authorization) |
|---|---|---|
| #69–#74 | PRs #88–#93 (stack #94, merge commit `fd25375`) implemented UX/UI changes; ancestor of `v0.4.0`–`v0.6.0`; downloaded assets for all four verified; before/after images under `docs/ux-evidence/`. | Actual released-asset browser evidence on an authorized RC/consumer and post-authorization live Pages UX confirmation. |
| #96 | Baseline repository scoping/attempt fix `570a4c6` (#96/#97) is included in `v0.4.1`–`v0.6.0` (not `v0.4.0`); regression tests cover no-checkout non-Git runs and exact attempt artifacts. | Confirm workspace consumer behavior against an authorized pinned release (#336/#337). |
| #109 | Trusted snapshot discovery/restore, bounded retention, nested-path navigation, replay and consumer-managed hosting docs/tests merged via #116/#124; included in `v0.5.0`–`v0.6.0`. | Pinned-release restore/rollback evidence and concrete consumer deployment proof pending authorization/consumer change. |
| #116 | Workflow inventory/consolidation documented (9→6 files, single `dogfood.yml` conditional lanes), trigger-matrix/contract tests merged (#119–#121); included in `v0.5.0`–`v0.6.0`. | Per-lane released validation against an authorized exact tag; dogfood pin update requires separate approval. |
| #118 | Per-project compatible baseline selection (#131) merged with per-project provenance/not-compared states; included in `v0.5.0`–`v0.6.0`. | Actual multi-project workspace consumer proof against an authorized pinned release. |
| #124 | Per-project visual retention/nightly assembly/trusted snapshot/viewer distinction/docs/tests (#130–#135) merged; included in `v0.5.0`–`v0.6.0`. | Authorized workspace adoption + live Pages/artifact evidence and exact-tag released workflow validation. |

Do not publish tags/releases, merge consumer changes, modify repository
settings, or close these issues based only on candidate/source-mode or
downloaded-asset evidence. Record each completed matrix row with the evidence
template below the matching issue and summarize status on #105/#98.
