# Pinned-release validation matrix

This matrix is the repeatable evidence plan for v1 readiness (#105) and the P0
consumer proof under epic #98. It complements [release.md](release.md) and
[security.md](security.md). Actual validation of a released tag must use a
checksum-verified published exact release tag; candidate/pre-release tooling
runs, source-mode dogfood runs and local source builds do **not** count as
pinned-release validation.

## Current status (2026-12-30)

- Published releases `v0.4.0`, `v0.4.1` and `v0.5.0` are non-draft,
  non-prerelease, each with exactly four versioned assets. Their commits
  (`ce872ec`, `062537d`, `7be3a6b`) contain the merged #69–#74 UX stack (`fd25375`),
  #96 baseline fix, #116 dogfood consolidation, #118 per-project baseline
  selection and #124 retention work (verified by git ancestry against `v0.5.0`).
- `v0.5.0` was independently downloaded and verified read-only on 2026-12-30:
  `scripts/verify-release-assets.sh v0.5.0` passed, viewer `version.json` is
  `{"version":"v0.5.0","manifestSchemaVersion":1}`, CLI reports
  `ci-report v0.5.0`, and archive SHA-256 values are recorded below.
- **Pending:** `main` now includes stack #141 (#137, #99, #102) and this
  security/release/readiness stack, which are not present in any published
  release. Live exact-tag consumer, workspace/Pages, browser and RC validation
  remains **pending an authorized release** and must not be claimed from
  candidate tooling. Issue-specific reconciliation is recorded in the table
  below; issues remain open for explicit maintainer action.

### Verified v0.5.0 asset evidence

| Asset | SHA-256 |
|---|---|
| `ci-report-cli-v0.5.0-linux-amd64.tar.gz` | `bd87acb77a9579c0d903994eb85e159429d03a6734cb967f1cd40b22c9f8de24` |
| `ci-report-viewer-v0.5.0.tar.gz` | `cb5326f20974def67b7157371593442810d44ed73b98484d35a69366a0656344` |

These checksums verify the existing `v0.5.0` release assets; they do not
substitute for validation of the unreleased commits on `main`.

## Evidence collection workflow

For an authorized exact tag (including an authorized RC such as
`v1.0.0-rc.1`), record in an evidence artifact or issue comment:

1. Exact tag, release ID, release URL, tag commit SHA (including annotated tag
   peeling), `main` ancestry and exact-commit `ci-success` check evidence.
2. Clean download into an empty directory, strict checksum verification with
   `scripts/verify-release-assets.sh`, CLI `ci-report <tag>` output and viewer
   `version.json` (`version == tag`, `manifestSchemaVersion == 1`).
3. Consumer repository, base commit/ref, workflow reference tag, run ID,
   run attempt, conclusion, artifact IDs/links and site URL where applicable.
4. Test/coverage/SonarCloud/CI outcomes, browser screenshots (desktop/mobile,
   light/dark), runtime and storage measurements, and rollback evidence.
5. Any missing, failed, skipped or untested row with an explicit blocker.

```sh
TAG=<authorized-exact-tag>
OUT="/tmp/opencode/pinned-${TAG}"
rm -rf "$OUT" && mkdir -p "$OUT"
gh release view "$TAG" --repo peterjokumsen/ci-reporting \
  --json tagName,isDraft,isPrerelease,assets,targetCommitish,url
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
  "release_tag": "vX.Y.Z[-rc.N]",
  "release_id": 0,
  "commit": "40-char-sha",
  "verified_at": "RFC3339",
  "assets": {"asset-name": "sha256"},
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

Status values: **verified** = evidence captured; **pending** = implementable
now with existing tests but needs an authorized exact release; **blocked** =
requires separate authorization/infrastructure.

| Row | Issue(s) | Scenario / assertions | Status |
|---|---|---|---|
| M1 | #105 | Exact published tag is non-draft, non-prerelease (matching suffix), has exactly four versioned assets, strict checksums, matching CLI/viewer versions, tag commit on `main` with `ci-success`; missing/draft/mismatched assets fail closed. | `v0.5.0` asset/checksum/metadata locally verified; new release pending |
| M2 | #69–#74 | Released viewer shows consumer repository identity and document titles, consistent header/theme controls, return-to-index/deep section navigation, capability-aware Nx/affected sections, overview summary/coverage meters, compact provenance and responsive gallery/comparison; legacy/no-metadata/long-name fallbacks. Record desktop/mobile light/dark screenshots from released assets. | Code merged in `v0.4.0`/`v0.4.1`/`v0.5.0`; released-asset browser matrix pending |
| M3 | #96, #118 | Multi-project affected-only captures select compatible per-project baselines across alternating/overlapping scopes, retries, missing/expired/corrupt/partial evidence; mixed baseline provenance stays per-project; no false new/removed. | Synthetic/unit tests merged; pinned workspace consumer proof pending |
| M4 | #102, #137 | Failed/cancelled/partial/retried PR and trusted main runs report honest states; un-compared screenshots are distinct from unchanged/new; report state, evidence completeness, assembly and artifact statuses are separate; exact attempt replay. | Code merged in #141; authorized release validation pending |
| M5 | #109, #116, #124 | Total workflow consolidation (9→6) and per-lane trigger matrix; trusted snapshot discovery/restore only from same-repo trusted attempt/commit/publication-window provenance; per-project retention across disjoint/overlapping scopes; explicit retirement/expiry; delayed older run/attempt rejection; fork/PR artifact-only. | Merged and contract-tested; pinned release/consumer proof pending |
| M6 | #105 | Simple non-Nx/non-monorepo consumer uses zero-config `reusable-report.yml@<exact-tag>` with `workflow_run`, read-only permissions, no checkout/scripts/secrets; PR/fork artifact-only; successful trusted main baseline/no-baseline transitions; stable report links. | Pending authorized release; use independent reproducible fixture or approved repo |
| M7 | #105 | Progressive consumer uses `report_config_artifact_name` and optional config/evidence adapters (tests, coverage, Sonar, visual, links, extension); malformed/unsafe/expired config artifacts and absent evidence fail closed/unknown without fabricated success. | Pending authorized release |
| M8 | #105 | Advanced prebuilt path uses `ci-report build` + `reusable-publish.yml@<exact-tag>` and composite action: matching `ci_report_version`/`cli-version`, existing snapshot restore, PR/nightly assembly, consumer-managed static deployment under a nested base path without workflow deployment permissions. | Pending authorized release |
| M9 | #118, #124, #105 | Approved multi-project/sharded Nx workspace consumer (`peterjokumsen-nx-workspace` #336/#337) pins the exact release; capture alpha-only, beta-only and alpha+beta; visual-producing main followed by visual-skipping main preserves other projects; verify real Pages URLs only after authorized consumer merge. | Pending authorization and release |
| M10 | #100 | Release-candidate/release rehearsal: offline packaging/verify dry-run, duplicate dispatch idempotency, moved-tag/missing-draft/partial-asset fail-closed, interrupted publication resume, upgrade pin and rollback to previous known-good exact release without retag/overwrite. | Local dry-run and automated tests passed; live RC pending authorization |

## Issue reconciliation evidence

| Issue(s) | Merged evidence | Remaining work / blockers (do not close without authorization) |
|---|---|---|
| #69–#74 | PRs #88–#93 (stack #94, merge commit `fd25375`) implemented UX/UI changes; commit is ancestor of `v0.4.0`, `v0.4.1`, `v0.5.0`; before/after images under `docs/ux-evidence/`. | Capture actual released-asset browser evidence on the authorized RC/consumer and confirm live Pages UX after authorization. |
| #96 | Baseline repository scoping/attempt validation merged; regression tests cover no-checkout non-Git runs and exact attempt artifacts; included in `v0.5.0`. | Confirm workspace consumer behavior against the authorized pinned release (#336/#337). |
| #109 | Trusted snapshot discovery/restore, bounded retention, nested-path navigation, replay and consumer-managed hosting docs/tests merged via #116/#124; local release rehearsal available. | Pinned-release restore/rollback evidence and concrete consumer deployment proof pending authorized release/consumer changes. |
| #116 | Workflow inventory/consolidation documented (9→6 files, single `dogfood.yml` conditional lanes), trigger-matrix and contract tests merged (#119–#121); included in `v0.5.0`. | Per-lane released validation against an authorized tag; no new fallback or duplicate runs. |
| #118 | Per-project compatible baseline selection (`PR #131`) merged with per-project provenance and not-compared states; included in `v0.5.0`. | Actual multi-project workspace consumer proof against an authorized pinned release. |
| #124 | Per-project visual retention across nightly assembly, trusted snapshot integration, viewer retained/current distinction and docs/tests merged (#130–#135); included in `v0.5.0`. | Authorized workspace adoption + live Pages check and exact-tag released workflow validation. |

Do not publish tags/releases, merge consumer changes, modify repository
settings, or close these issues based only on candidate/source-mode evidence.
Record each completed matrix row with the evidence template below the matching
issue and summarize status on #105/#98.
