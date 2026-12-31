# Public contracts, compatibility and v1 migration

`ci-reporting` publishes machine-readable schemas and golden compatibility
fixtures for every consumer-facing report, configuration and tooling contract.
Product versions (`v0.x`/`v1.x`) and schema versions are independent: reaching
`v1.0.0` does not by itself change `schemaVersion: 1`.

## Schema inventory

All schemas use JSON Schema draft 2020-12 under `schemas/v1/` and annotate
fields with `x-stability` (`stable`, `optional`, `extension`, or
`internal` in prose where a contract is not public).

| Contract | Schema | Fixtures / validation |
|---|---|---|
| Report manifest (`manifest.json`) | [`schemas/v1/manifest.schema.json`](../schemas/v1/manifest.schema.json) | `manifest-v0.5-legacy`, `manifest-missing-optional`, `manifest-v1-not-compared`, future-schema and malformed negative fixtures |
| Dashboard report (`dashboard.json`) | [`schemas/v1/dashboard.schema.json`](../schemas/v1/dashboard.schema.json) | `dashboard-valid`, `dashboard-missing-optional`, `dashboard-not-compared`, `dashboard-future-schema` and negative type/status/count/link/gate fixtures |
| Report configuration (`report_config` / config artifact) | [`schemas/v1/report-config.schema.json`](../schemas/v1/report-config.schema.json) | `report-config-valid`, `report-config-invalid` (strict unknown-field rejection), `report-config-missing-visual-artifact`, artifact mapping/mutual-exclusion, zero-default and validation negative fixtures |
| Baseline selection (`baseline.json`) | [`schemas/v1/baseline-selection.schema.json`](../schemas/v1/baseline-selection.schema.json) | `baseline-selection-valid`, `baseline-selection-invalid-status` |
| Visual evidence / report metadata (`visual-evidence.json`, `--metadata`) | [`schemas/v1/visual-evidence.schema.json`](../schemas/v1/visual-evidence.schema.json) | `visual-evidence-valid` |
| Expected coverage (`expected-coverage.json`) | [`schemas/v1/expected-coverage.schema.json`](../schemas/v1/expected-coverage.schema.json) | `expected-coverage-valid`, `expected-coverage-invalid` |
| Assembly metadata (`meta.json` and root-index projections) | [`schemas/v1/assembly-meta.schema.json`](../schemas/v1/assembly-meta.schema.json) | `assembly-meta-valid`, `assembly-meta-missing-summary` |
| Viewer release metadata (`version.json`) | [`schemas/v1/version.schema.json`](../schemas/v1/version.schema.json) | `version-valid`, `version-invalid-format`, `version-unknown-extension`, `version-future-schema` |

`contracts/fixtures/compatibility.json` lists every positive/negative fixture
case, including conditional `not-compared` entry requirements (comparison
status/reason, current-only images, no pixel metrics/diff), changed/new/removed
image and metric requirements, and dashboard/schema negative cases aligned with
runtime validators. The same files are exercised by:

- Standards-compliant JSON Schema validation (`santhosh-tekuri/jsonschema/v6`
  against draft 2020-12) plus Go runtime validators
  (`internal/contracts/contracts_test.go`, `internal/screenshotreport`,
  `internal/reporting`);
- Angular producer/viewer validation (`web/src/app/contracts.spec.ts`,
  `manifest.spec.ts`, `dashboard-report.spec.ts`);
- full release tooling verification (`ci-report build` checks viewer
  `version.json` schema/major compatibility; release workflows verify exact-tag
  assets and checksums).

Private/internal state (`visual-state.json`, evidence collection files and
raw `dashboard.json` production internals) is not a consumer contract. It is
still validated fail-closed by the producer; only the documented public
projections above are frozen.

### Field stability

- **Stable:** required for the documented schema version; removing, renaming or
  changing semantics is breaking.
- **Optional:** additive fields within `schemaVersion: 1`; producers may omit
  them and older reports without them remain valid. Missing optional evidence
  never becomes success, zero counts or a guessed status.
- **Extension:** consumer-defined dashboard top-level fields supplied via
  report config `extension` (non-reserved keys only); unknown manifest and
  viewer `version.json` metadata fields are ignored. Report configuration
  rejects unknown fields (strict fail-closed); `version.json` still requires a
  valid semantic `version` tag and supported `manifestSchemaVersion`.
- **Per-status evolution:** `not-compared` is an additive manifest entry status
  paired with `comparisonStatus`/`comparisonReason` and optional
  `summary.notCompared`. It distinguishes unavailable/awaiting comparisons from
  genuine `unchanged`/`new` outcomes; older viewers fail closed on the unknown
  status, so CLI and viewer must be upgraded together on the same exact tag.
  New viewers continue to accept legacy v0.x manifests without these fields.

### Local developer tooling contract

The local Sonar preflight/result contract is separate repository developer
tooling, not a consumer report-viewer schema or public product API. Its single
canonical pre-v1 schema, examples, conformance fixtures and `SHA256SUMS` digest
manifest live under
[`contracts/sonar-local/v1/`](../contracts/sonar-local/v1/result.schema.json).
The contract supports `go` coverprofile, LCOV (`javascript`/`typescript`) and
Python Cobertura coverage, exact task revision/analysis provenance and explicit
capability evidence while retaining status, exit-code, advisory and provenance
semantics. There is no v2 contract or runtime schema-version selection; the
intentional pre-1.0 compatibility break is communicated and pinned by exact
release tag and digest verification. Invocation, configuration, exit codes,
isolation, release-tag publication and advisory semantics are documented in
[`docs/sonar-local.md`](sonar-local.md). The machine contract contains no
credentials and does not alter the public CLI/workflow surface in
`contracts/public-api.json`.

## Compatibility rules

1. **Additive fields:** new optional fields may be added to manifest,
   dashboard, visual evidence/metadata or assembly metadata within schema `1`.
   New consumers must treat absent optional fields as unavailable/unknown, not
   zero/success.
2. **Enum/status evolution:** statuses and outcomes are closed sets in the
   schema. An additive status (such as `not-compared`) is allowed only with
   producer/viewer tests, compatibility fixtures, documentation and the
   requirement that CLI/viewer releases are upgraded together on exact matching
   tags. Removing a status or reusing its meaning requires a breaking migration.
3. **Validation:** producers write validated documents; viewers reject malformed
   JSON, unsupported future `schemaVersion`, unsafe paths/URLs and invalid enum
   values. Configuration is strict (`additionalProperties: false`); dashboard
   extension fields are preserved only outside reserved keys.
4. **Unknown extensions:** advanced consumers may add non-reserved dashboard
   top-level fields through `extension`; viewers ignore unknown manifest fields
   and reject unknown configuration/workflow-version fields where fail-closed
   validation is required.
5. **Breaking changes and deprecation:** removing/renaming fields, changing
   enum semantics, changing required workflow inputs or narrowing supported
   viewer versions requires a deliberate schema version bump, a migration
   entry in [migration.md](migration.md), updated compatibility fixtures and an
   explicit compatibility-matrix update. Deprecations are documented for at
   least one minor release before removal; no silent fallback is introduced.
6. **Exact-tag tooling verification:** `reusable-report.yml` derives the
   release tag from `job.workflow_ref`, rejects floating refs and mismatched
   `ci_report_version`, verifies release/draft status, checksums, CLI version
   and viewer `version.json` `manifestSchemaVersion`/major compatibility.
   `reusable-publish.yml` derives the exact workflow tag, requires
   `ci_report_version` to match it, binds release metadata/downloads to the
   exact resolved tag commit and immutable release/asset IDs, verifies bounded
   checksums/archive structure and clean-room CLI version; the composite action
   verifies the exact pinned CLI.
   Consumers never mix versions or use floating `latest`.

## Public CLI, workflow and action API snapshots

`contracts/public-api.json` snapshots:

- CLI commands, flags, types, defaults and exit-code meanings (`0` success,
  `1` validation/IO/contract/compatibility/GitHub query failure, `2` missing or
  unknown command/required flag).
- `reusable-report.yml` and `reusable-publish.yml` `workflow_call` inputs,
  outputs, defaults and job permissions.
- `.github/actions/publish-report/action.yml` inputs/defaults.

`cmd/ci-report/public_contract_test.go` fails when the live CLI/workflow/action
surface differs from the snapshot. Contract tests also verify the minimal
zero-config caller and the prebuilt advanced consumer still have no new
mandatory inputs and keep read-only/consumer-owned deployment boundaries. Any
intentional public API change requires updating the snapshot together with the
docs (`docs/cli.md`, `docs/workflows.md`) and migration notes.

## Support policy and compatibility matrix

- **Supported release line:** each published exact semantic tag is
  self-consistent; consumers must use the matching CLI and viewer tag and the
  matching reusable workflow/action reference. Security and correctness fixes
  target the latest published minor line; older tags remain immutable and
  usable, without automatic archive/API rewrites.
- **Schema support:** public manifest/dashboard/report-config/assembly/version
  contracts use `schemaVersion: 1` throughout v0.5.x and v1.0.0-rc/v1.0.0.
  Future schema versions fail closed until explicitly supported.
- **Advanced producers:** custom prebuilt reports using `ci-report build` and
  `reusable-publish.yml` are supported when they emit schema-valid
  manifest/dashboard/version-compatible documents and exact-tag tooling.

| Consumer / producer | Manifest schema 1 (v0.1–v0.5 legacy) | Additive `not-compared` (post-v0.5 release) | Dashboard schema 1 | Config schema 1 |
|---|---|---|---|---|
| Released viewer before `not-compared` | Accepted | Rejected fail-closed; upgrade CLI/viewer together | Accepted | n/a |
| Viewer at/after `not-compared` | Accepted with legacy behavior | Accepted with explicit current-only presentation | Accepted (optional fields tolerated) | n/a |
| Current CLI `build`/`compare` | Reads legacy results/reports | Emits explicit `not-compared` state | Generates/consumes schema 1 | Strict validation |
| Custom prebuilt consumer | Accepted if valid | Optional; must provide current-only images and real comparison evidence | Accepted | Strict validation |

## v0.x-to-v1 migration guide

1. Pin one verified published exact tag (for example `v0.5.0` or a later
   verified v1 release) in the reusable workflow reference; for
   `reusable-publish.yml` also set the matching `ci_report_version`. Never use a
   branch or floating `latest`.
2. Upgrade CLI and viewer together to the same tag. Existing `manifest.json`,
   `dashboard.json`, expected coverage, retention assemblies and `meta.json`
   remain readable with `schemaVersion: 1`; no schema rewrite is required.
3. Reports containing un-compared screenshots need a viewer that understands
   `not-compared`; older viewers intentionally reject the unknown status rather
   than rendering it as unchanged/new. Rebuild the report with the matching CLI.
4. Keep report config schema `1`; strict validation now reports faulty fields
   instead of silently ignoring them. Add the `visual.scope` only if using
   affected-only captures.
5. For hosted/static sites, keep deployment consumer-managed and retain the
   existing read-only reusable workflow boundaries. Verify artifacts/site output
   before authorized publication.

## Breaking-change release gate

A change is breaking if it removes/renames a stable field, adds a required
field/input, narrows an enum without migration, changes status semantics or
requires a manifest/config schema bump. Such changes are blocked unless the PR
includes: an explicit schema version bump and updated schemas, updated
producer/viewer validators and compatibility fixtures, a migration section in
[migration.md](migration.md), updated workflow/CLI snapshots and support matrix,
and passing Go, Angular, browser E2E and SonarCloud gates without weakening
quality thresholds.
