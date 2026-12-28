# web

Angular report viewer for published CI report directories. The viewer is built
from this directory and packaged as a versioned release asset
(`ci-report-viewer-<tag>.tar.gz`); it reads `manifest.json`, optional
`dashboard.json` and optional `version.json` from the report directory.

## Build and test

```sh
pnpm install --frozen-lockfile
pnpm test --watch=false
pnpm test:coverage --watch=false
pnpm build
```

Production output is written to `web/dist/browser` and served via a relative
base path so it can be hosted under `nightly/` or `pr/<number>/`.

## Report directory contract

A report directory contains one or both of:

- `manifest.json` — screenshot/visual comparison report (see below).
- `dashboard.json` — structured CI workflow/metrics report (see below).

Plus copied image assets under `images/current`, `images/previous`,
`images/diff` and optional `version.json` for release viewer compatibility.
The CLI writes `manifest.json`; consumers generate/upload `dashboard.json` from
their own CI reporting data.

## Screenshot manifest (`manifest.json`)

Top-level fields:

| Field | Required | Description |
|---|---|---|
| `schemaVersion` | yes | Must be `1`. |
| `generatedAt` | yes | RFC3339 timestamp. |
| `baseline` | no | `{ label, run? }`; label must be non-empty if present. |
| `current` | no | Source run provenance (`runId`, `runUrl`, `commit`, `branch`, `pullRequest`, `capturedAt`, `status`, `scope`). |
| `capture` | no | `{ status, scope, complete?, apps?, run? }`; statuses: `succeeded`, `failed`, `partial`, `not-run`, `unknown`; scopes: `full`, `affected`, `unknown`. |
| `comparison` | no | `{ status, complete?, run? }`; statuses: `compared`, `awaiting-baseline`, `unavailable`, `failed`, `not-run`, `unknown`. |
| `expected` | no | Expected screenshot coverage metadata (see below). Never creates screenshot entries or changes summary counts. |
| `summary` | yes | `{ changed, new, removed, unchanged, total }` matching `entries`. |
| `entries` | yes | Array of screenshot entries. |

Entry fields: `platform` (`web`/`mobile`), `app`, `device`, `state`, `status`
(`changed`/`new`/`removed`/`unchanged`), `images` (`current`/`previous`/`diff`
safe relative paths inside the report), `diffPixels` and `comparisonPixels`
(required positive for changed entries). Asset paths reject absolute paths,
backslashes, colons, percent-encoded input, `.`/`..` segments and encoded
traversal.

## Expected screenshot coverage

Consumer-defined JSON passed to `ci-report build --expected-coverage <file>`.
Both a bare array and an object with an `expected` array are accepted:

```json
{
  "expected": [
    {
      "platform": "web",
      "app": "consumer-web",
      "device": "desktop-chrome",
      "state": "ready",
      "theme": "light"
    },
    {
      "platform": "web",
      "app": "consumer-web",
      "device": "tablet-chrome",
      "state": "ready",
      "theme": "light",
      "outcome": "not-applicable"
    }
  ]
}
```

Fields:

- `platform`: `web` or `mobile`.
- `app`, `device`, `state`: non-empty strings.
- `theme` (optional): `light`, `dark`, `both`, `any`.
- `outcome` (optional): `expected`, `unsupported`, `not-applicable`, `not-run`,
  `unknown`. Default/empty outcomes are resolved from capture metadata.

Duplicate `platform/app/device/state/theme` cells are rejected. The matrix view
distinguishes `captured`, `expected-missing` (Missing), `failed`, `unsupported`,
`not-applicable`, `not-run`, `unknown` and `not-present`; expected-but-missing
cells remain visible with zero captures or when filters match no captures.

## Report metadata (`--metadata`)

Optional JSON consumed by `ci-report build`:

```json
{
  "baseline": { "label": "nightly run #100", "run": { "runId": 100, "commit": "abc1234" } },
  "current": { "runId": 101, "pullRequest": 42, "commit": "def5678", "runUrl": "https://github.com/example-org/example-app/actions/runs/101" },
  "capture": { "status": "succeeded", "scope": "full", "complete": true },
  "comparison": { "status": "compared", "complete": true }
}
```

## Dashboard contract (`dashboard.json`)

`dashboard.json` is consumer-defined data conforming to this versioned contract.
Invalid files are reported separately while the screenshot report remains
available. Unknown consumer extension fields are preserved/ignored.

Top-level fields:

| Field | Description |
|---|---|
| `schemaVersion` | Must be `1`. |
| `kind` | Must be `ci-dashboard-report`. |
| `generatedAt` | ISO timestamp. |
| `repository` | `owner/repo` string. |
| `status` | Overall report status string. |
| `reportingStatus` | Completeness indicator (for example `complete`, `partial`). |
| `noAffected` | Boolean or `null`. |
| `run` | `{ id, attempt >= 1, url, event, workflow, status, conclusion, title, elapsedSeconds }`. |
| `candidate` | `{ sha, ref, baseRef, baseSha, pullRequest }`. |
| `scope` | Scope modes/ranges plus `incremental`/`cumulative` sides (`mode`, `base`, `head`, `reason`, `status`, `planStatus`, `targets`, `taskCount`, `affectedProjects`, `affectedProjectCount`, `affectedProjectsKnown`, `affectedProjectsTruncated`) and `overlap`. Consumer-specific fields are not required. |
| `gate` | `{ status, authoritative, required, failedJobs, results: [{ job, result, status, required, reason }] }`. |
| `checks` | Array of `{ id, label, producer, required, status, reason, durationSeconds }`. |
| `nx` | Optional Nx execution metrics object: status/cloud/aggregate/invocations/slowest/failed tasks/by project/by target/timeline/critical path/resource usage/workers/credits. |
| `tests` | Array of test records `{ id, label, platform, producer, status, totals, reason, projects? }`. |
| `coverage` | `{ status, reason, groups: [{ id, label, status, source, totals, reports, reason }] }`; totals include `linePercent`, `branchPercent`, covered/total lines and branches. |
| `sonar` | `{ status, gateStatus, analysisId, projectKey, reason, dashboardUrl }`. |
| `visual` | Visual baseline/capture/comparison status and counts. |
| `timings` | `{ status, elapsedSeconds, completedJobSeconds, reason, jobs }`. |
| `diagnostics` | Array of `{ severity, code, message, checkId, url }`. |
| `links` | Array of `{ label, url, kind }` where kind is `run`, `job`, `artifact`, `cloud`, `report`, `docs`, `check` or `pages`. |
| `producers` | Array of `{ producer, label, status }`. |

Supported viewer metrics:

- Overview: gate/candidate context, failed checks, diagnostics, run/candidate
  provenance, scope, no-affected status, elapsed time and links.
- Check matrix: gate dependency outcomes with consumer-defined job link labels
  (no hardcoded job-name mappings) and recorded checks.
- Affected projects: incremental/cumulative scopes, search/target filtering,
  identical-scope collapse, truncation/unknown/mismatch notices and full-scope
  fallback.
- Nx execution: aggregate task/cache counts, invocations/tasks, slowest/failed
  tasks, breakdowns, timeline/critical path/resource usage, workers and credits.
- Tests and quality: test totals/by-project records, coverage groups/reports,
  Sonar analysis details, visual counts and quality links.

URLs are validated as HTTP(S), bounded strings are length-limited, control
characters are rejected and unsafe links are not rendered as clickable actions.

## Repository identity and headers

The viewer displays the consuming repository from `dashboard.json`'s
authoritative `repository` field in the shared application header and in
document titles across dashboard and screenshot sections (including direct
screenshot links). Reports without repository metadata show a truthful generic
`CI Report Dashboard` fallback. The generated root index reads repository
identity from assembly `meta.json` (populated from `dashboard.json` and
preserved for older snapshots during root-index regeneration).

## Navigation, section links and report index

Dashboard sections use the shareable `section` query parameter (`overview`,
`affected`, `nx`, `quality`, `screenshots`) and restore on reload and
browser back/forward navigation while preserving screenshot filter, sort,
view, `shot` and `mode` parameters. Invalid or unavailable section links fall
back to an available section with an announced notice without discarding valid
screenshot URL state. Assembled `nightly/` and `pr/<number>/` reports link back
to the generated report index at the site root (including repository subpath
hosting); standalone reports do not render a fabricated index link.

## Capability-aware dashboard sections

Nx execution and affected-project sections are hidden only when structured
report evidence explicitly marks the corresponding capability `not-applicable`
(for affected projects, both scope sides must be explicitly not applicable and
no project/task evidence may be retained). Partial, unknown, unavailable or
legacy data keeps sections visible with truthful warnings/states. Deep links to
non-applicable or unavailable sections fall back to an available section with
an announced notice and preserve other URL state. Measured zero-task reports
remain visible and clearly separated from unknown/not-applicable states.

## Overview results summary

The Overview opens with a compact summary of required gate outcomes (with
explicit required-check denominators), reporting completeness (kept distinct
from CI success), measured duration, test outcomes, visual change counts and
line/branch coverage by reported group. Coverage bars include text and
accessible progressbar semantics; original counts and report-level details
remain in Tests & quality, and Sonar new-code coverage is never conflated with
overall group coverage. Missing, partial or non-applicable evidence renders
neutral unavailable/N/A states instead of inferred zero or success values.
Actions link to the check matrix, Tests & quality and screenshot changes.

## Metadata readability and progressive disclosure

Candidate and baseline commits render as shortened IDs with an accessible
`Full SHA` disclosure containing the exact, selectable commit ID. Timestamps
display readable UTC text (`Dec 28, 2026, 17:47 UTC`) with the exact original
ISO value preserved in `<time datetime>`, `title` and an `Exact UTC` disclosure.
Baseline/current provenance layouts stay compact; secondary technical detail
(run state, scope bases and report status details) lives behind native
`<details>` disclosures while gate/baseline warnings remain visible. Report
links are grouped into workflow/checks, reports/artifacts and
analysis/documentation groups. Comparison views consistently use Baseline and
Current labels, and copied-link mutability warnings use one concise shared
notice component.

## Screenshot gallery and comparison layout

Gallery and Changes views consume available width with responsive cards and
natural-aspect previews: desktop captures render landscape previews side by
side, mobile/portrait captures use narrower cards and preserved full-image
aspect ratios (no stretch or misleading crop). Changed entries span the
available width and show Baseline, Current and Pixel diff previews with
change counts/percentages; new/removed entries are prioritized in Changes with
unchanged entries behind an explicit toggle. Matrix, Gallery and Changes views
remain available, the Changes view exposes visible and hidden result counts,
and the comparison viewer preserves a flex-filling image stage, responsive
toolbars, clear Baseline/Current/Diff captions, zoom/pan/download/deep links
and the existing overlay reveal slider behavior.

## Shared theme and compatibility

- Theme preference is stored under
  `localStorage['ci-screenshot-report-theme']` (`system`, `light`, `dark`) and
  shared with the Go-generated root landing page.
- Release viewer archives include `version.json`:

  ```json
  { "version": "v0.1.0", "manifestSchemaVersion": 1 }
  ```

  `ci-report build` requires a matching manifest schema version and major
  version when this file is present. Local builds without it are accepted.

## Consumer vs viewer responsibilities

The viewer renders and validates consumer-provided data; it does not generate
dashboard metrics, choose expected coverage or host/deploy the site. Consumers
supply `manifest.json` (through the CLI), optional `dashboard.json`, expected
coverage configuration and deployment permissions/hosting.
