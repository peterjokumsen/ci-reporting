# Local SonarCloud preflight and isolated analysis

`scripts/sonar-local` is repository developer tooling, not a consumer-facing
`ci-report` feature or a v1 release blocker. It reuses the coverage preparation
and pinned scanner configuration from CI so a developer can validate a clean
local candidate quickly without repeatedly pushing commits just to run
SonarCloud. The result is always **advisory**: required CI jobs
(`ci-success`) and exact-head SonarCloud checks remain authoritative.

## Setup

Prerequisites:

- Git, Go 1.27+ and Node 22+/pnpm 10 with `cd web && pnpm install --frozen-lockfile`
  for the shared Angular coverage script.
- Network access only when the pinned scanner is first downloaded for explicit
  cloud submission. The verified tool archive is cached under
  `.cache/sonar-scanner/`; candidate coverage and scan workspaces are never
  cached across runs.
- For cloud submission only, a developer-supplied `SONAR_TOKEN` in the
  environment or a developer secret store. Pass it only through the environment;
  it is never accepted as a CLI argument or written to tracked files, stdout,
  result JSON or logs. Do not reuse or extract CI credentials.

The entry point is [`scripts/sonar-local`](../scripts/sonar-local), a thin
wrapper around `go run ./cmd/sonar-local`. Shared configuration lives in
[`config/sonar-scanner.json`](../config/sonar-scanner.json) and the canonical
[`sonar-project.properties`](../sonar-project.properties). The pinned
SonarScanner CLI is `8.5.0.16571` with per-platform SHA-256 digests, matching
the `SonarSource/sonarqube-scan-action` v9.0.0 pin used by CI. CI coverage
preparation uses the same [`scripts/prepare-go-coverage.sh`](../scripts/prepare-go-coverage.sh)
and [`scripts/prepare-web-coverage.sh`](../scripts/prepare-web-coverage.sh)
scripts and keeps the existing `coverage.out`, `go-test.json`,
`coverage-web.info` and `web/coverage/ci-dashboard/lcov.info` paths.

## Usage

Default invocation is read-only local preflight. It reads Git provenance,
proposes a unique isolated target, generates fresh Go and Angular coverage with
the repository's native commands, validates every required report and performs
no SonarCloud API calls, tool download or upload:

```sh
./scripts/sonar-local
./scripts/sonar-local --result dist/sonar-local/preflight.json
```

Explicit cloud submission requires a clean committed candidate, full fresh
coverage, a valid isolated target from the proposed plan and `SONAR_TOKEN`.
`--submit` explicitly authorizes uploading repository source files and
coverage/analysis data to SonarCloud:

```sh
./scripts/sonar-local --result dist/sonar-local/preflight.json
SONAR_TOKEN=... ./scripts/sonar-local \
  --submit \
  --target local-<candidate-sha12>-<unique-run-id> \
  --result dist/sonar-local/submit.json
```

Useful flags: `--repo-root <path>`, `--result <path>`, `--scan-timeout`,
`--task-timeout`, `--poll-interval`, `--max-poll-attempts`. The command writes
the JSON result to `--result` (default `dist/sonar-local/result.json`) and
prints the same JSON to stdout so agents can consume it directly. Human
diagnostics go to stderr; the result schema and examples never contain
credentials.

## Coverage and scope

Preflight and submission always prepare **full-repository** coverage using the
existing native commands through the shared scripts:

- Go: `go test ./... -covermode=atomic -coverprofile=...`
- Angular: `pnpm test:coverage --watch=false` in `web/`, then the LCOV copy to
  `coverage/web/coverage-web.info`

Old reports are removed before generation. A report must exist, be nonempty, be
fresh for this run and parse successfully (Go profile records and LCOV
source/line/end markers). Any missing, stale, empty, invalid, partial or
affected-only coverage fails closed with `status: unavailable`. Never claim
full parity for partial or affected-only coverage. The result records each
report's status, size and SHA-256 and never claims full parity when coverage is
incomplete. Coverage and scan outputs stay under ignored
`coverage/` and `dist/` paths so generated files do not change the source tree.

## Result contract and exit codes

The versioned v1 contract is
[`contracts/sonar-local/v1/result.schema.json`](../contracts/sonar-local/v1/result.schema.json),
with examples such as
[`example-preflight.json`](../contracts/sonar-local/v1/example-preflight.json)
and
[`example-submit-findings.json`](../contracts/sonar-local/v1/example-submit-findings.json).
It is a separate developer-tooling contract, not a consumer report-viewer API.
Results always include `schemaVersion: 1`, `contract: "sonar-local-result"`,
`advisory: true`, candidate commit/branch/baseline, project/host/target, scope
and coverage reports, submission state, exact task/analysis IDs, gate status,
findings status/findings (rule, type, severity/impact, file, line, message,
link), bounded diagnostics and explicit advisory limitations.

Stable result statuses and process exit codes:

| Exit | Status | Meaning |
|---|---|---|
| `0` | `passed` | Preflight ready, or submitted analysis passed the quality gate with no actionable findings. |
| `1` | `invalid` | Invalid CLI arguments, config, contract or scanner argument construction. |
| `2` | `blocked` | Policy/precondition refusal: dirty candidate, missing/rejected auth, invalid or colliding target, wrong host/project, or current plan cannot isolate local analysis. |
| `3` | `unavailable` | Missing/invalid/partial/stale coverage, tool/scanner failure, API/timeout failure, failed/canceled/unknown task, stale/racing analysis attribution, incomplete pagination or unavailable/unknown gate/findings evidence. |
| `4` | `gate-failed` | Exact-analysis quality gate is failed/warning (not `OK`); findings may also be present. |
| `5` | `findings` | Quality gate passed but actionable analyzer findings were returned for the target. |

If multiple failures apply, the result uses deterministic precedence:
`invalid` > `blocked` > `unavailable` > `gate-failed` > `findings` > `passed`.
No stale result, missing page, unknown status or unavailable evidence can be
reported as success. Transport/API failures and analyzer findings are reported
distinctly.

## Isolation, verification and safety

- Default execution is read-only planning/preflight. Cloud submission happens
  only with explicit `--submit`, is documented as uploading source/coverage
  data, and requires `SONAR_TOKEN` from the environment.
- Submission requires a clean committed tree. It never sends a dirty tree and
  never fabricates an SCM revision or pull-request ID: it uses the actual HEAD
  commit and resolved `main` reference baseline with `sonar.branch.name` and
  `sonar.branch.target` only.
- The target must be in the reserved `local-<candidate-sha12>-<unique-run-id>`
  namespace. Preflight proposes a unique per-run target; pre-submit checks
  reject official/main/PR targets and existing branch collisions, and
  post-analysis checks require exactly the submitted analysis ID and candidate
  revision (stale/racing analyses fail closed).
- Before upload the runner validates the allowed host (`https://sonarcloud.io`),
  the configured organization/project identity and plan capability. SonarCloud
  branch analysis requires a Team or Enterprise plan; on Free or unknown plans
  it reports `blocked` (`plan-isolation-unavailable`) and directs the developer
  to IDE Connected Mode instead. It never creates projects, changes settings,
  deletes/cleans up branches or analyses, changes paid tiers or changes
  secrets.
- The scanner is invoked with the pinned CLI version/checksum and canonical
  analysis arguments. It receives the token only through a minimal environment
  allowlist (`SONAR_TOKEN`), never through CLI arguments.
- After scanning, the runner reads the scanner report-task metadata, verifies
  project/host/task identity, polls the exact Compute Engine task with bounded
  timeouts/poll limits, requires terminal `SUCCESS` with an analysis ID, checks
  the analysis is attributed to the exact isolated target and candidate commit,
  resolves the quality gate by `analysisId`, and retrieves all paginated
  findings scoped by target branch. Missing pages, duplicate/malformed issues,
  unknown statuses and mismatches fail closed.
- Developer credentials are redacted from diagnostics and never included in
  result JSON. CI keeps its existing secretless OIDC authentication
  (`SonarSource/sonarqube-auth-action`), `sonar` job identity and `ci-success`
  gates; local preflight is not a substitute for them.
- The official SonarScanner archive is downloaded only on explicit submission
  and verified against pinned SHA-256 digests before extraction with path and
  size guards. Only the tool is cached; candidate evidence is regenerated per
  run. Branch analyses created on a paid plan are not automatically deleted
  (no cleanup without owner approval).

## Advisory semantics and limitations

Local analysis is **advisory preflight only**. It does not establish full parity
with CI or replace exact-head GitHub checks:

- Isolated branch analysis differs from PR analysis (no PR decoration, and
  new-code/reference-branch/coverage semantics can differ from PR/new-code
  calculations). Branch quality gates can also differ from PR gates.
- Coverage is full-repository local coverage generated on the committed
  candidate; CI still uploads its own exact-head coverage artifacts.
- Quality gate and findings are advisory; required CI `ci-success` and exact-head
  SonarCloud results remain authoritative. Always verify those checks on the
  exact pushed PR head after publishing.

## Optional VS Code Connected Mode

When branch isolation is unavailable on the current plan, use SonarQube for IDE
Connected Mode (the repository recommends `SonarSource.sonarqube` in
`.vscode/extensions.json`): install the extension, open the repository, sign in
with a developer token stored in the IDE secret store, bind to the configured
organization/project, and analyze changed files locally. Do not commit tokens or
IDE connection files containing secrets.

## Developer and agent remediation loop

1. Run `./scripts/sonar-local` before pushing when the entry point is available
   and local preflight is authorized. It requires no live credential.
2. Read the JSON `status`, `diagnostics`, `scope`, `gate` and `findings`.
   `blocked` means fix the prerequisite (commit/clean the tree, correct target,
   provide a developer token, or use IDE Connected Mode on an isolated plan);
   `unavailable` means restore coverage/tool/API evidence; `findings`/`gate-failed`
   means fix the reported rule/file/line items locally.
3. Commit fixes and re-run preflight without pushing. Only run `--submit` when
   explicit cloud submission is authorized for an isolated target; never loop
   production/official main or PR targets.
4. After pushing/opening the PR, still verify exact-head `ci-success` and
   SonarCloud checks (use the `monitor-pr` skill for stacks). Never report an
   advisory local pass as authoritative PR evidence.
5. Offline tests and CI never require a live token or submission; regression
   tests use local fakes, fixtures and HTTP test servers. Keep lint/format/unit
   tests in the normal fast workflow; do not run full scans in commit hooks.
