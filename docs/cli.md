# CLI reference

`ci-report` is a standalone Go CLI. It ships with the release assets and can be
installed deterministically with:

```sh
go install "github.com/peterjokumsen/ci-reporting/cmd/ci-report@v0.1.0"
ci-report version
```

Use an explicit release tag. CLI and viewer versions must be compatible; see
[release.md](release.md).

## Commands

### `ci-report version`

Prints the CLI version as `ci-report <version>` where `<version>` comes from
build metadata or the release tag used by `go install`/`-ldflags`.

- Aliases: `--version`, `-version`
- Exit: `0`

### `ci-report build`

Builds a report directory containing the viewer app, copied screenshot assets,
`manifest.json`, and any optional `dashboard.json` or metadata supplied by the
consumer.

| Flag | Default | Description |
|---|---|---|
| `--current` | `dist/.playwright/screenshots` | Current screenshot directory (`<app>/<device>/<state>.png`). Missing directory produces an empty manifest. |
| `--diff-dir` | directory of `--results` when set | Visual diff assets directory (`previous`, `current`, `diff` PNGs referenced by results). |
| `--results` | `""` | Visual diff results JSON. Missing file is treated as no comparison results. |
| `--app-dir` | `""` | Built viewer app directory copied into the report. When omitted, only report files/assets are written. |
| `--output` | `dist/ci-report/report` | Report output directory. |
| `--baseline-label` | `""` | Overrides baseline label metadata/results; falls back to `none (no baseline found)`. |
| `--expected-coverage` | `""` | Consumer-defined expected coverage JSON file (see [web/README.md](../web/README.md)). |
| `--metadata` | `""` | Optional provenance metadata JSON (`baseline`, `current`, `capture`, `comparison`). |

Failure behaviour:

- Invalid flags: exit `2`.
- Invalid expected coverage/metadata JSON, unreadable screenshot/diff assets,
  invalid manifest, or incompatible viewer version metadata: exit `1`.
- When `--app-dir` contains `version.json` (as in release viewer assets),
  `manifestSchemaVersion` must equal the CLI manifest schema (`1`) and the
  viewer major version must match the CLI major version. Local source builds
  without `version.json` remain supported.

### `ci-report assemble`

Assembles one report into a static site snapshot, updating `nightly/` or
`pr/<number>/`, pruning older PR reports, preserving nightly reports, and
regenerating the root landing page and shared theme assets.

| Flag | Default | Description |
|---|---|---|
| `--report` | required | Report directory containing `manifest.json` and/or `dashboard.json`. |
| `--output` | `dist/ci-report/site` | Output site snapshot directory. Must differ from `--site`. |
| `--site` | `""` | Optional existing site snapshot to copy before adding/replacing the report. |
| `--kind` | `pr` | `pr` or `nightly`. |
| `--pr-number` | `0` | Positive PR number required when `--kind=pr`. |
| `--max-prs` | `5` | Number of recent PR reports retained (most recently updated first). |
| `--run-url` | `""` | Optional source workflow run URL recorded in `meta.json`/root index. |
| `--updated-at` | current UTC | Optional RFC3339 report update timestamp. |

Retention and preservation rules:

- `--site` copies all existing report directories and root assets first.
- The target `nightly/` or `pr/<number>/` report is replaced by `--report`.
- PR reports are sorted by `meta.updatedAt` (newest first) and pruned to
  `--max-prs`; ties sort by PR number descending.
- Nightly reports are preserved when publishing PR reports, and PR reports are
  preserved when publishing nightly reports.
- The root `index.html`, `report-theme.css` and `report-theme.js` are regenerated.
- Report manifests/dashboard files must be regular non-symlink files; invalid
  or missing report inputs, invalid kind/PR number, invalid timestamps, or
  same source/output paths fail with exit `1`.

### `ci-report compare`

Compares current Playwright screenshots against a baseline directory, writes
pixel-diff assets and a comparison HTML report, and emits machine-readable
`results.json` consumed by `ci-report build --results`.

| Flag | Default | Description |
|---|---|---|
| `--current` | `dist/.playwright/screenshots` | Current screenshots directory (`<app>/<device>/<state>.png`). |
| `--baseline` | `""` | Baseline screenshots directory (typically downloaded with `ci-report baseline`). |
| `--output` | `dist/.playwright/visual-diff` | Output directory for diff assets and the HTML comparison report. |
| `--results` | `<output>/results.json` | Machine-readable results JSON path. |
| `--baseline-label` | baseline directory or `none (no baseline found)` | Label recorded for the baseline. |

Missing screenshot directories are treated as empty, so a missing baseline marks
current screenshots as new. Invalid PNGs or write failures exit `1`. Missing or
unknown flags exit `2`.

### `ci-report baseline`

Selects and downloads the latest successful baseline screenshot artifact from
GitHub Actions.

| Flag | Default | Description |
|---|---|---|
| `--workflows` | required | Comma-separated workflow file names to inspect. |
| `--destination` | required | Destination directory for baseline screenshots. |
| `--repository` | required | `owner/repo` to query. |
| `--branch` | `main` | Branch to query. |
| `--artifact-name` | `web-screenshots` | Artifact name to download. |
| `--exclude-run-id` | `0` | Run ID to skip (typically the current run). |
| `--max-runs` | `30` | Maximum runs per workflow to inspect. |
| `--token` | env `GH_TOKEN`/`GITHUB_TOKEN` | Optional GitHub token. |
| `--output` | `""` | Optional path to write the selection JSON. |

Missing required flags exit `2`; GitHub API/artifact validation errors exit `1`.
Selection statuses include available, awaiting baseline, and unavailable reasons
(missing, expired, download failed, empty, or query failed). A first run with no
prior trusted baseline returns `awaiting-baseline`/
`no-prior-baseline`; if `gh` cannot query runs because `GH_TOKEN`/`GITHUB_TOKEN`
is missing or lacks access, the selector returns `unavailable` with reason
`baseline-query-failed` instead of treating the failure as an empty baseline.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success |
| `1` | Validation, file I/O, report contract, compatibility, or GitHub query failure |
| `2` | Missing/unknown command or required flag parsing failure |

## Report artifacts

A report directory produced by `ci-report build` contains:

- `index.html` and hashed viewer assets (when `--app-dir` is supplied)
- `version.json` when the viewer came from a packaged release asset
- `manifest.json` — generic screenshot/visual report contract
- `images/current|previous|diff/...` — copied image assets
- optional `dashboard.json` written by the consumer
- optional `meta.json` added during assembly
