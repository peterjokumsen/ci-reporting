# Consumer repository example

Runnable configurations for `ci-reporting`. Adoption steps, optional deployment
and full input/config/security contracts live in
[docs/quickstart.md](../../docs/quickstart.md) and
[docs/workflows.md](../../docs/workflows.md); this directory keeps the working
files in sync with those references.

## Minimal workflow

File: `.github/workflows/minimal-report.yml`.

The recommended path calls
`reusable-report.yml@v0.3.0` from a `workflow_run` trigger with read-only
`contents`, `actions` and `checks` permissions. It matches the snippet in
[docs/quickstart.md](../../docs/quickstart.md#1-minimal-reusable-workflow) and
requires only a normal CI workflow named `ci`: no checkout, scripts, artifact
uploads, dashboard JSON or tool installation. The reusable workflow derives the
release tag from its pinned reference, generates the dashboard/report
automatically and uploads artifacts.

## Progressive enhancements

Files: `.github/ci-report/report-config.json`,
`.github/ci-report/expected-coverage.json` and
`.github/ci-report/dashboard.json`.

`report-config.json` demonstrates optional `gate`, `artifacts`, `tests`,
`coverage`, `sonar`, `visual`, `links`, `producer` and `extension` sections. Use
it inline through `report_config`, or upload it from the source CI run and set
`report_config_artifact_name`; see
[docs/workflows.md](../../docs/workflows.md#report-configuration) for field
rules and validation behavior. Defaults work without any optional sections.

## Advanced prebuilt-report path

File: `.github/workflows/ci-report.yml`.

This path preserves custom report builders:

1. Pin `CI_REPORT_VERSION` to one exact release tag and verify both CLI and
   viewer archives with `sha256sum -c`.
2. Generate screenshots, `expected-coverage.json`, optional metadata and
   `dashboard.json`, then run `ci-report build` and upload the report artifact.
3. Call `.github/workflows/reusable-publish.yml@v0.1.0` with
   `ci_report_version`, report artifact, retention and optional existing-site
   inputs.
4. Download the site artifact and deploy in a separate consumer-owned job with
   `pages: write`, `id-token: write` and the `github-pages` environment.

CLI flags and report schemas are in [docs/cli.md](../../docs/cli.md) and
[web/README.md](../../web/README.md); migration choices are in
[docs/migration.md](../../docs/migration.md). The upcoming `v0.4.0` viewer
provides repository identity, URL-backed section navigation, overview
summary/coverage meters, capability-aware sections, readable metadata
disclosures, responsive gallery/comparison layouts and shared themes without
consumer UI code; published `v0.3.0` viewer assets predate these UX changes.
See [UX/UI evidence](../../docs/ux-evidence/README.md).

## Before/after caller complexity

| Measure | Advanced prebuilt caller (`ci-report.yml`) | Minimal reusable caller (`minimal-report.yml`) |
|---|---|---|
| Consumer size | 150 lines, 4 jobs | 15 lines, 1 job (add deployment only if hosting) |
| Consumer scripts/checkout/downloads | Screenshot script, inline shell/Python, 7+ steps | 0 |
| Required evidence files | Screenshots, expected coverage, metadata, dashboard JSON | None for basic mode |
| Extra CI runs/services | 0 / 0 | 0 / 0 |
| Added runner time | Existing assembly jobs | 1 standard-runner report job bounded by a 20-minute timeout; no CI rerun |
| Cost boundary | R0 (existing GitHub Actions/Pages) | R0: no new paid services, secrets or infrastructure; runner minutes, artifact/storage quotas and hosting remain consumer responsibilities |

## Adapting

Replace `ci` in `workflow_run.workflows` with your CI workflow name, keep
deployment in a separate consumer-owned job, add only config sections for
artifacts your CI emits, and pin exact release tags (never `latest`). Upgrade
the pinned workflow reference and matching release assets together.
