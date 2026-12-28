# Migration and consumer workflow guide

This guide describes migrating a consuming repository from a legacy
screenshot-report workflow to the reusable `ci-reporting` publishing pipeline.

## Responsibility split

Moving to `ci-reporting` does not move your application logic or deployment
credentials into this repository.

| Consumer owns | `ci-reporting` owns |
|---|---|
| Running Playwright/tests and producing screenshots | Copying/viewer asset integration and manifest validation |
| Expected coverage configuration | Parsing/rendering expected coverage and missing cells |
| Generating `dashboard.json` from CI data | Dashboard contract validation and viewer sections |
| Deciding artifact names and retention values | Site layout, root index, PR pruning and nightly preservation |
| Deploying/hosting the static site and granting `pages: write`/`id-token: write` or host credentials | Assembling and uploading the site artifact; never deploying |

The complete working example lives in
[`examples/consumer-repo`](../examples/consumer-repo/README.md); copy/adapt its
workflow and configuration files.

## Input contract

- Screenshots: `dist/.playwright/screenshots/<app>/<device>/<state>.png`.
- Visual diff results: JSON produced by `internal/visualdiff`/the consumer's
  comparison step; assets referenced by results are copied by the CLI.
- Expected coverage: consumer JSON loaded with `--expected-coverage` (see
  [web/README.md](../web/README.md)).
- Report metadata: optional JSON loaded with `--metadata` (`baseline`,
  `current`, `capture`, `comparison`).
- Dashboard data: optional consumer-generated `dashboard.json` conforming to the
  dashboard contract (see [web/README.md](../web/README.md)).
- Baseline: downloaded prior-run screenshot artifact selected with
  `ci-report baseline`.

## Legacy workflow mapping

| Legacy piece | Replacement |
|---|---|
| legacy screenshot report workflow | `ci-report build` job + caller of `.github/workflows/reusable-publish.yml` |
| legacy composite publish step | `.github/actions/publish-report` or reusable workflow artifact handoff |
| legacy custom landing page | `ci-report assemble` root index and theme assets |
| consumer deployment action | consumer-managed deployment job (GH Pages example or your host) |

## Migration steps

1. Choose and pin one release tag for both CLI and viewer (`CI_REPORT_VERSION`,
   for example `v0.1.0`). Do not use a floating latest reference.
2. In a build job:
   - download the pinned CLI asset `ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz`
     and its `.sha256`, verify with `sha256sum -c`, extract and put it on `PATH`
     (non-Linux platforms may use `go install ...@${CI_REPORT_VERSION}`);
   - download `ci-report-viewer-${CI_REPORT_VERSION}.tar.gz` and its `.sha256`,
     verify with `sha256sum -c`, extract to `dist/viewer`;
   - generate screenshots and expected coverage/dashboard data;
   - run `ci-report build --app-dir dist/viewer ...` and upload the report
     directory as an artifact (for example `ci-report`).
3. In a publishing job, call the reusable workflow pinned to the same release
   tag with `report_artifact_name: ci-report`, `kind` (`pr`/`nightly`),
   `pr_number` (for PRs), `max_prs`, optional existing site artifact inputs and
   `ci_report_version`.
4. In a separate deployment job (consumer-owned permissions), download the
   `ci-report-site` artifact and deploy with your host/Pages action.

## Complete consumer workflow example

The full file is
[`examples/consumer-repo/.github/workflows/ci-report.yml`](../examples/consumer-repo/.github/workflows/ci-report.yml).
It downloads and verifies both the CLI and viewer release assets at the same
pinned tag.
Key pieces:

```yaml
env:
  CI_REPORT_VERSION: v0.1.0
```

Build job (artifact producer):

```yaml
- run: |
    mkdir -p dist/release dist/viewer dist/cli
    gh release download "$CI_REPORT_VERSION" --repo peterjokumsen/ci-reporting \
      --dir dist/release \
      --pattern "ci-report-viewer-${CI_REPORT_VERSION}.tar.gz" \
      --pattern "ci-report-viewer-${CI_REPORT_VERSION}.tar.gz.sha256" \
      --pattern "ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz" \
      --pattern "ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz.sha256"
    (cd dist/release && sha256sum -c "ci-report-viewer-${CI_REPORT_VERSION}.tar.gz.sha256" "ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz.sha256")
    tar -xzf "dist/release/ci-report-viewer-${CI_REPORT_VERSION}.tar.gz" -C dist/viewer
    tar -xzf "dist/release/ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz" -C dist/cli
    echo "$PWD/dist/cli" >> "$GITHUB_PATH"
    test "$(dist/cli/ci-report version)" = "ci-report ${CI_REPORT_VERSION}"
- run: |
    ci-report build \
      --current dist/.playwright/screenshots \
      --app-dir dist/viewer \
      --expected-coverage .github/ci-report/expected-coverage.json \
      --metadata dist/ci-report/metadata.json \
      --output dist/ci-report/report
- uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
  with:
    name: ci-report
    path: dist/ci-report/report/
    if-no-files-found: error
```

Publishing job (artifact handoff + retention/preservation):

```yaml
publish-report:
  needs: [build-report, resolve-existing-site]
  permissions:
    contents: read
    actions: read
  uses: peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@v0.1.0
  with:
    report_artifact_name: ci-report
    existing_site_artifact_name: ${{ needs.resolve-existing-site.outputs.run_id != '' && 'ci-report-site' || '' }}
    existing_site_run_id: ${{ needs.resolve-existing-site.outputs.run_id }}
    kind: ${{ github.event_name == 'pull_request' && 'pr' || 'nightly' }}
    pr_number: ${{ github.event_name == 'pull_request' && format('{0}', github.event.pull_request.number) || '' }}
    max_prs: '5'
    run_url: ${{ github.server_url }}/${{ github.repository }}/actions/runs/${{ github.run_id }}
    ci_report_version: v0.1.0
```

Deployment job (consumer-owned; not part of reusable workflow):

```yaml
deploy-pages:
  needs: publish-report
  if: github.event_name != 'pull_request'
  permissions:
    pages: write
    id-token: write
  environment:
    name: github-pages
    url: ${{ steps.deployment.outputs.page_url }}
  steps:
    - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
      with:
        name: ci-report-site
        path: _site
    - uses: actions/configure-pages@45bfe0192ca1faeb007ade9deae92b16b8254a0d # v6.0.0
    - uses: actions/upload-pages-artifact@184611a949513b20f61dfa428290541c8711cfdf # v5.0.1
      with:
        path: _site
    - id: deployment
      uses: actions/deploy-pages@368f82528645a54fb793d4d04e342629a3f51346 # v5.0.1
```

For other hosting, replace `deploy-pages` with your host's upload action using
your own credentials; no `ci-reporting` input or permission changes are needed.

## Consumer-defined configuration files

- `.github/ci-report/expected-coverage.json` — consumer app/device/state matrix;
  missing expected captures remain visible in the matrix.
- `.github/ci-report/dashboard.json` — consumer-defined workflow metrics; see
  [web/README.md](../web/README.md) for the full contract and validation rules.
- `dist/ci-report/metadata.json` — optional provenance generated by the consumer
  build job.

## Baseline selection

Run `ci-report baseline` before building when comparing against a prior run:

```sh
ci-report baseline \
  --workflows ci.yml,e2e.yml \
  --repository "$GITHUB_REPOSITORY" \
  --destination dist/baseline \
  --exclude-run-id "$GITHUB_RUN_ID" \
  --output dist/ci-report/baseline.json
```

Then pass `--baseline-label`/metadata and use the selected baseline in your
visual comparison step. The command invokes `gh`; in workflows export a
`GH_TOKEN` with `actions: read` (or pass `--token`) so a query/auth failure is
not mistaken for `awaiting-baseline`/`no-prior-baseline`.

## Publishing, preservation and retention

- PR reports use `--kind pr --pr-number <n> --max-prs <n>`; older PRs beyond the
  retention count are pruned by update timestamp.
- Nightly reports use `--kind nightly`; existing PR reports are preserved and
  the nightly report is replaced.
- Restore an existing site snapshot with `--site <dir>` (or in the reusable
  workflow via `existing_site_artifact_name` + `existing_site_run_id`) before
  publishing to preserve prior reports across runs.
- The root `index.html` links the latest nightly report and retained PR reports
  with metadata and sharing the `ci-screenshot-report-theme` theme preference.

## Failure behaviour and troubleshooting

- `ci-report build` exits non-zero for invalid expected coverage/metadata JSON,
  unsafe asset paths, invalid manifest or incompatible viewer `version.json`.
- `ci-report assemble` accepts reports with `manifest.json` and/or
  `dashboard.json`; missing/invalid report files, invalid kind/PR number,
  invalid `--updated-at`, same `--site`/`--output`, or `--max-prs` outside CLI
  validation fail non-zero without publishing.
- The reusable workflow validates its inputs before running the CLI; mismatched
  `ci-report version` or CLI/viewer major/schema incompatibility fails early.
- Deployment failures are owned by the consumer deployment job and its host
  credentials/permissions.
