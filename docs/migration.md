# Migration guide

Use this guide to move an existing CI reporting setup to the minimal reusable
report path, or to keep an advanced prebuilt-report pipeline. For first-time
adoption and deployment, follow [quickstart.md](quickstart.md); for full
contracts and configuration, see [workflows.md](workflows.md).

## 1. Choose the migration path

| Existing setup | Preserved replacement |
|---|---|
| Custom screenshot/report workflow | Minimal: call `reusable-report.yml@v0.5.0` directly; advanced: keep a `ci-report build` job and call `.github/workflows/reusable-publish.yml` |
| Consumer-generated `dashboard.json` and scripts | Minimal: let `reusable-report.yml` collect evidence and generate `dashboard.json` automatically; progressive: add `report_config` mappings only for evidence your CI already emits |
| Composite publish step | `.github/actions/publish-report` or reusable publish workflow artifact handoff |
| Custom landing page | `ci-report assemble` root index and theme assets |
| Consumer deployment action | Keep it as a separate consumer-owned job with only the hosting permissions you choose |

The runnable configurations live in
[`examples/consumer-repo`](../examples/consumer-repo/README.md).

## 2. Migrate to the minimal reusable workflow

Replace the existing report/publish workflows with a single `workflow_run`
caller described in [quickstart.md](quickstart.md) using
`reusable-report.yml@v0.5.0`. No source checkout, scripts, custom artifacts,
dashboard JSON or expected coverage are required for basic mode.

- The workflow derives the exact release tag from its pinned reference; an
  explicit `ci_report_version` is optional and must match. Never use a branch or
  floating latest reference.
- Permissions stay read-only (`contents`, `actions`, `checks`); no secrets,
  PR code execution, Pages write or OIDC permissions are requested.
- The workflow uploads bounded-retention report/site artifacts and publishes
  artifact details and dashboard/gate/visual/baseline states as outputs and in
  the run summary.
- Deployment remains consumer-managed in a separate job (see
  [quickstart.md](quickstart.md#3-optional-consumer-managed-deployment)).

## 3. Add progressive integrations

Add `report_config` only for evidence your CI already produces, or use a single
source-run config artifact via `report_config_artifact_name`. Typical migrations:

- Map existing artifacts with `artifacts`, then enable the matching `tests`
  (`go-test-json`, `vitest-json`, `playwright-json`) and `coverage`
  (`go-coverprofile`, `lcov`) adapters.
- Enable `sonar` with your SonarCloud project key and job name.
- Enable `visual` with artifact/workflow settings for trusted baseline
  selection and comparison, plus optional expected coverage.
- Add `gate` with explicit required jobs, and optional `links`, `producer`,
  `extension` or `nx` fields.
- Keep `trusted_branch` (default `main`) aligned with `visual.branch`; artifact
  and snapshot security boundaries always come from workflow inputs, not config
  artifacts.

See [workflows.md](workflows.md#report-configuration) for every field and
validation rule. Missing/expired evidence is reported honestly; invalid config,
unsafe artifacts, provenance/API failures and release mismatches fail closed.

## 4. Keep or migrate an advanced prebuilt report

Repositories with custom report builders can keep using `ci-report build` and
[`reusable-publish.yml`](workflows.md#advanced-reusable-publish-workflow):

- Pin `CI_REPORT_VERSION` to one exact release tag for both CLI and viewer
  assets, verify checksums and versions, then build/upload the report artifact.
- Call `reusable-publish.yml` with `ci_report_version`, `report_artifact_name`,
  `kind`, `pr_number`, `max_prs` and optional `existing_site_artifact_name` /
  `existing_site_run_id`.
- Optionally supply custom `dashboard.json`, `expected-coverage.json`, metadata
  and visual diff results; schemas are documented in [web/README.md](../web/README.md)
  and CLI options in [cli.md](cli.md).
- Deploy the assembled site in a separate consumer-owned job with `pages: write`
  and `id-token: write` (or your host's credentials).

The working advanced example is
[`examples/consumer-repo/.github/workflows/ci-report.yml`](../examples/consumer-repo/.github/workflows/ci-report.yml).

## 5. Per-project visual retention migration

The per-project `projects` and `retention` fields are optional additions to the
existing manifest/dashboard `schemaVersion: 1`; no schema bump or consumer code
change is required. Existing consumers/viewers ignore optional fields, and old
manifests/snapshots remain valid. A pre-retention nightly snapshot without
`visual-state.json` is migrated on the next retained nightly assembly after its
manifest, PNG assets, checksums and provenance are validated.

To adopt retention, opt into trusted snapshot restoration and retention on an
exact release tag that contains the feature:

```yaml
jobs:
  report:
    permissions:
      contents: read
      actions: read
      checks: read
    concurrency:
      group: ci-report-${{ github.repository }}-nightly
      cancel-in-progress: false
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@<exact-release-tag>
    with:
      existing_site_artifact_name: ci-report-site
      discover_existing_site: 'true'
      retain_visual_evidence: 'true'
      max_retained_projects: '50'
      max_retained_age_days: '30'
```

Baseline selection and snapshot retention are separate operations: baseline
selection chooses compatible historical baselines per project for current
captures (`#118`), while retention preserves the latest valid per-project visual
report when a later CI run skips or does not affect that project (`#124`/`#109`).
For recovery/rollback steps and bounded cost measurements, see
[workflows.md](workflows.md#trusted-snapshot-retention-recovery-and-cost-bounds).

## 6. Versions, retention and failure modes

- **Pinning/upgrades:** upgrade CLI and viewer together on exact tags.
  `reusable-report.yml` callers update only the pinned workflow reference;
  `reusable-publish.yml` callers also update `ci_report_version`. Never use
  floating `latest` or branch references. Published `v0.5.0` brings repository
  identity, section navigation, summary/coverage meters, capability-aware
  sections, readable metadata disclosures and responsive gallery/comparison
  layouts without consumer UI code; published `v0.3.0` predates these UX
  changes, and legacy or screenshot-only reports keep truthful fallbacks.
  Schema versions remain `1`; see [contracts.md](contracts.md) for the concise
  v0.x-to-v1 migration guide, support policy and compatibility matrix.
- **Artifacts/retention:** `reusable-report.yml` defaults to 14-day artifact
  retention (configurable 1–90 days) and `max_prs: 5` (1–100). Existing site
  snapshots can be preserved with `existing_site_artifact_name` +
  `existing_site_run_id`, or discovered safely on `trusted_branch` with
  `discover_existing_site: 'true'`; restore is nightly-only and requires trusted
  provenance and caller-side concurrency serialization. Nightly
  `retain_visual_evidence` preserves the latest valid visual report per project
  across skipped/affected-only runs (default 50 projects / 30 days; explicit
  retirement and expiry/pruning diagnostics supported). PR reports are
  artifact-only and never consume or write trusted snapshot state.
- **Hosting:** reusable workflows never deploy or request Pages/OIDC
  credentials. Deployment remains consumer-managed.
- **Failure modes:** missing/expired/invalid optional evidence yields an honest
  unavailable/partial dashboard; release availability/checksum/version
  mismatches, floating refs, API/provenance failures, attempt mismatches,
  ambiguous artifacts/check attribution, symlink/size/path violations, unsafe
  candidate tooling provenance and unsafe snapshot restore fail closed before
  publishing.
- **Cost/time:** both reusable paths reuse the existing CI execution rather than
  rerunning CI. Basic reporting adds one standard-runner job bounded by a
  20-minute timeout and no paid services (R0). GitHub Actions runner minutes,
  artifact/storage quotas and consumer hosting remain consumer
  responsibilities.
- **Release status:** verified published releases through `v0.5.0` have
  matching CLI/viewer assets; `v0.3.0` introduced `reusable-report.yml` and
  post-release validation is recorded in
  [release.md](release.md#post-release-validation). See
  [contracts.md](contracts.md) for schema support and migration.

## 7. v0.x to v1 public-contract migration

- Pin one verified published exact tag for the reusable workflow and matching
  CLI/viewer assets; never mix tags or floating branches. Update `ci_report_version`
  for `reusable-publish.yml`/the composite action with the same tag.
- `manifest.json`, `dashboard.json`, report config, expected coverage,
  `meta.json` and viewer `version.json` remain `schemaVersion: 1`; no document
  rewrite is required for v1.0.0.
- Legacy v0.x manifests/dashboards remain valid in newer viewers. Manifests
  containing the additive `not-compared` entry state require the matching newer
  viewer (older viewers fail closed instead of misreporting them as
  unchanged/new).
- Strict report-config validation fails on unknown fields; remove unsupported
  fields before upgrading. Existing minimal and advanced callers keep their
  inputs and artifact handoffs without new mandatory configuration.
- See [contracts.md](contracts.md) for the schema inventory, compatibility
  rules, support policy, compatibility matrix and breaking-change release gate.


## Removal of standalone sonar-local

The standalone `sonar-local` scanner, its source/contracts/fixtures/tests,
coverage-runner configuration, local preflight workflow and release packaging
were removed after `v0.8.0`. This is a breaking removal on the `0.x` line and
ships as the next minor release; `v0.7.0` and `v0.8.0` remain immutable and
keep their originally published assets, but no future release publishes
`sonar-local` archives or expects `sonar-local.json`. Future releases contain
only the four `ci-report` viewer/CLI assets.

Consumers should remove `sonar-local` binaries, `sonar-local.json` and any
local/CI preflight commands, and use their existing official SonarCloud CI
analysis and quality gates instead. CI reporting remains unchanged: configure
the `sonar` adapter in `report_config` to report existing SonarCloud check and
quality-gate evidence read-only. Downstream scanner adoption attempts were
closed without merge; coordinate consumer pin updates separately and move
pinned workflows, CLI and viewer references together on one exact tag. Never
rewrite historical tags, checksums or release assets.
