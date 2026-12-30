# Local SonarCloud preflight and isolated analysis

`scripts/sonar-local` wraps the repository's shareable `sonar-local` CLI for
developer preflight and optional isolated cloud analysis. The CLI is also
packaged as a standalone binary through the normal ci-reporting release
lifecycle so external repositories can run it without checking out this
repository or duplicating scanner logic. Results are always **advisory**:
required CI jobs (`ci-success`) and exact-head SonarCloud checks remain
authoritative.

## Repository configuration

Each repository owns only its native coverage commands and a small
`sonar-local.json` configuration file (config schema `schemaVersion: 1`,
versioned independently of the result contract). Sonar project identity comes
from the canonical `sonar-project.properties` (`sonar.projectKey` and
`sonar.organization`). Scanner version, distribution URL, CI action pin and
per-platform SHA-256 checksums are embedded in the CLI and shared by CI
contract tests and release packaging (`8.5.0.16571`).

```json
{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {
        "id": "go",
        "argv": ["./scripts/prepare-go-coverage.sh", "coverage/go/coverage.out"],
        "workingDirectory": ".",
        "reports": [
          {
            "path": "coverage/go/coverage.out",
            "format": "go-coverprofile",
            "language": "go"
          }
        ]
      }
    ]
  },
  "local": {
    "targetNamespacePrefix": "local-",
    "defaultResultPath": "dist/sonar-local/result.json",
    "toolCacheDir": ".cache/sonar-scanner"
  }
}
```

Configuration is strict and fail-closed: malformed JSON, unknown fields,
unsupported schema versions, unsafe/absolute/traversal paths, duplicate
command IDs or report paths, empty argv commands, unknown formats or
languages, and language/format relabeling are rejected. Coverage commands are
structured argv arrays executed directly without shell evaluation; relative
executables are resolved inside the repository and must be executable files,
while bare command names resolve through `PATH`. A repository may use scripts
as explicit executables or native commands such as `pnpm` or `pytest`.

Supported coverage report formats and languages:

- `go-coverprofile` — `go`
- `lcov` — `javascript` or `typescript`
- `cobertura` — `python`

A single command can declare multiple reports, and a repository can declare
multiple commands for mixed-language or monorepo coverage. Declared reports
must match the matching `sonar-project.properties` properties exactly
(`sonar.go.coverage.reportPaths`, `sonar.javascript.lcov.reportPaths`,
`sonar.python.coverage.reportPaths`); missing, extra or mismatched scope fails
closed.

### Minimal consumer examples

Go-only repository:

```json
{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {
        "id": "go",
        "argv": ["go", "test", "./...", "-covermode=atomic", "-coverprofile=coverage.out"],
        "workingDirectory": ".",
        "reports": [{"path": "coverage.out", "format": "go-coverprofile", "language": "go"}]
      }
    ]
  },
  "local": {
    "targetNamespacePrefix": "local-",
    "defaultResultPath": "dist/sonar-local/result.json",
    "toolCacheDir": ".cache/sonar-scanner"
  }
}
```

TypeScript/Nx workspace (a single native command; no Angular or pnpm
assumption):

```json
{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {
        "id": "typescript",
        "argv": ["pnpm", "nx", "run-many", "-t", "test", "--coverage"],
        "workingDirectory": ".",
        "reports": [{"path": "coverage/ts/lcov.info", "format": "lcov", "language": "typescript"}]
      }
    ]
  },
  "local": {
    "targetNamespacePrefix": "local-",
    "defaultResultPath": "dist/sonar-local/result.json",
    "toolCacheDir": ".cache/sonar-scanner"
  }
}
```

Python-only repository:

```json
{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {
        "id": "python",
        "argv": ["pytest", "--cov=.", "--cov-report=xml:coverage.xml"],
        "workingDirectory": ".",
        "reports": [{"path": "coverage.xml", "format": "cobertura", "language": "python"}]
      }
    ]
  },
  "local": {
    "targetNamespacePrefix": "local-",
    "defaultResultPath": "dist/sonar-local/result.json",
    "toolCacheDir": ".cache/sonar-scanner"
  }
}
```

Mixed repositories declare one command per language/tool and list each
expected report. The ci-reporting repository itself declares the shared Go and
Angular coverage scripts through `sonar-local.json`; `scripts/prepare-go-coverage.sh`
and `scripts/prepare-web-coverage.sh` keep the existing CI output paths
(`coverage.out`, `go-test.json`, `coverage-web.info`,
`web/coverage/ci-dashboard/lcov.info`). CI keeps using those shared scripts.

## Usage

The developer wrapper requires Go (`./scripts/sonar-local`); external
repositories use a packaged release binary. Default invocation is read-only local preflight. It reads Git provenance, proposes a unique isolated target,
runs the configured coverage commands, validates every declared report and
performs no SonarCloud API calls, tool download or upload:

```sh
./scripts/sonar-local
./scripts/sonar-local --config sonar-local.json --result dist/sonar-local/preflight.json
```

Explicit cloud submission requires a clean committed candidate, full fresh
coverage, a valid isolated target and `SONAR_TOKEN`. `--submit` explicitly
authorizes uploading repository source files and coverage/analysis data to
SonarCloud:

```sh
SONAR_TOKEN=... ./scripts/sonar-local \
  --submit \
  --target local-<candidate-sha12>-<unique-run-id> \
  --result dist/sonar-local/submit.json
```

Useful flags: `--repo-root <path>`, `--config <repo-relative-path>`,
`--result <path>`, `--version`, `--scan-timeout`, `--task-timeout`,
`--poll-interval`, `--max-poll-attempts`. The command writes the same JSON to
`--result` (default from config, `dist/sonar-local/result.json`) and stdout;
human diagnostics go to stderr. `sonar-local --version` prints
`sonar-local <tag>`. Result schema and examples never contain credentials.

## Coverage and scope

Preflight and submission always prepare **full-repository** coverage through
the declared native commands. Before each command, declared report paths are
removed; every command runs with a bounded timeout and a sanitized environment
that strips credential-like variables. After the command, each report must
exist as a regular non-symlink file inside the repository, be nonempty, be
fresh for this run, stay within bounded size, parse as its declared format
(Go coverprofile, LCOV with source/line/end markers, or Cobertura XML with
class/line records) and match the configured language/format/scope. Any
missing, stale, empty, invalid, partial or affected-only coverage fails closed
with `status: unavailable`. The result records each report's language, format,
path, status, size and SHA-256 and never claims full parity when coverage is
incomplete. Coverage and scan outputs stay under ignored `coverage/` and
`dist/` paths so generated files do not change the source tree.

## Result contract and exit codes

The single canonical pre-v1 result contract is
[`contracts/sonar-local/v1/result.schema.json`](../contracts/sonar-local/v1/result.schema.json)
with examples for
[`preflight`](../contracts/sonar-local/v1/example-preflight.json),
[`Python coverage`](../contracts/sonar-local/v1/example-preflight-python.json),
[`TypeScript coverage`](../contracts/sonar-local/v1/example-preflight-typescript.json),
[`mixed coverage`](../contracts/sonar-local/v1/example-preflight-mixed.json),
[`submitted findings`](../contracts/sonar-local/v1/example-submit-findings.json)
and [`failure`](../contracts/sonar-local/v1/example-failure.json), plus
conformance fixtures and a compatibility manifest under
`contracts/sonar-local/v1/fixtures/compatibility.json` and a
`contracts/sonar-local/v1/SHA256SUMS` digest manifest. There is no v2 contract
or runtime version selection; the intentional pre-1.0 schema extension is
published through normal exact release tags. Consumers pin one exact release
tag and verify `SHA256SUMS`, never a floating branch.

Results include `schemaVersion: 1`, `contract: "sonar-local-result"`,
`advisory: true`, candidate commit/branch/baseline, project/host/target,
coverage scope and reports (language, format, status, size, digest),
submission state, explicit capability evidence (`plan`, `projectVisibility`,
`analysisMode`, `branchAnalysis`), exact task/analysis IDs and verified
candidate revision, gate status, findings status/findings, and bounded
diagnostics and advisory limitations. Parsing rejects malformed JSON, unknown
fields, unknown versions, invalid evidence and language relabeling. This is
separate developer tooling, not a consumer report-viewer API or
`contracts/public-api.json` surface.

Stable result statuses and process exit codes:

| Exit | Status | Meaning |
|---|---|---|
| `0` | `passed` | Preflight ready, or submitted analysis passed the quality gate with no actionable findings. |
| `1` | `invalid` | Invalid CLI arguments, config, contract or scanner argument construction. |
| `2` | `blocked` | Policy/precondition refusal: dirty candidate, missing/rejected auth, invalid or colliding target, wrong host/project, or current plan/capability cannot isolate local analysis. |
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
  data, and requires `SONAR_TOKEN` from the environment only; credentials are
  never accepted as a CLI argument, logged or written to results.
- Submission requires a clean committed tree. It never sends a dirty tree and
  never fabricates an SCM revision or pull-request ID: it uses the actual HEAD
  commit and resolved reference baseline with `sonar.branch.name` and
  `sonar.branch.target` only.
- The target must be in the reserved `local-<candidate-sha12>-<unique-run-id>`
  namespace. Preflight proposes a unique per-run target; pre-submit checks
  reject official/main/PR targets and existing branch collisions, and
  post-analysis checks require exactly the submitted analysis ID and candidate
  revision (stale/racing analyses fail closed).
- Candidate/coverage provenance is revalidated after coverage preparation,
  after tool setup, immediately before and after scanning, before publication
  and around findings retrieval; stale, replaced or dirty evidence fails closed.
  An isolated detached Git worktree snapshot of the exact committed candidate
  is used for analysis, so ignored/untracked/private artifacts are excluded and
  results bind the exact CE task, analysis ID and candidate revision. Coverage
  report source paths are normalized/validated against the committed snapshot;
  missing source paths or language prerequisites fail closed instead of copying
  arbitrary ignored files, credentials or unrelated source.
- Local submissions for the same isolated target are serialized with an
  exclusive nonblocking target lock; concurrent submissions fail closed before
  upload, and missing/duplicate/malformed branch lists from the API are
  rejected rather than treated as collision-free.
- Findings retrieval is target-scoped: exact analysis/revision attribution and
  candidate/coverage provenance are verified immediately before and after the
  complete paginated response; replacement/racing analyses, duplicate or
  partial pages, page-size drift and mid-retrieval candidate changes fail
  closed with no findings or pass claimed.
- Sonar API HTTP clients reject redirects that leave the approved origin
  (scheme and host) before credentials can be forwarded; bounded read-only
  retries/redaction apply to errors. Coverage build/test subprocesses receive a
  sanitized environment that strips credential-like variables, while the
  scanner receives only its minimal allowlist plus `SONAR_TOKEN`.
- Before upload the runner validates the allowed host (`https://sonarcloud.io`),
  configured organization/project identity and modeled capability evidence.
  Capability checks use documented read-only API responses, distinguish
  eligible OSS from FREE where verified, and block unknown, automatic,
  unsupported or unverified states with honest diagnostics:
  - Supported plans with branch analysis require verified project visibility
    and ci-based analysis mode.
  - `FREE` cannot isolate branch analysis and is blocked with
    `plan-isolation-unavailable`; unknown/unsupported plans are blocked with
    `plan-unknown`; missing/unknown visibility is blocked with
    `project-visibility-unknown`/`project-visibility-ineligible`.
  - Enabled automatic analysis (`sonar.autoscan.enabled=true`) is blocked with
    `auto-analysis-enabled`; missing/unknown analysis mode is blocked with
    `analysis-mode-unknown`/`capability-unverified`. All blocked outcomes
    direct developers to IDE Connected Mode instead of changing plans or owner
    settings. Preflight records capability as `not-evaluated` because it never
    calls the SonarCloud API, and never runs the analyzer or evaluates a gate.
  - The runner never creates projects, changes settings, deletes branches or
    analyses, changes paid tiers or changes secrets.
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
  and verified against embedded pinned SHA-256 digests before extraction with
  path and size guards. Only the tool is cached under `.cache/`; candidate
  evidence is regenerated per run. Branch analyses on a paid plan are not
  automatically deleted (no cleanup without owner approval).

## Advisory semantics and limitations

Local analysis is **advisory preflight only**. A preflight `passed` means
readiness only (clean commit, fresh full coverage and contract validation),
never an analyzer pass or quality-gate result; `gate` and `findings` remain
`not-evaluated`. It does not establish full parity with CI or replace exact-head
GitHub checks:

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
2. Read the JSON `status`, `diagnostics`, `scope`, `capability`, `gate` and
   `findings`. `blocked` means fix the prerequisite (commit/clean the tree,
   correct target, provide a developer token, or use IDE Connected Mode on an
   isolated plan); `unavailable` means restore coverage/tool/API evidence;
   `findings`/`gate-failed` means fix the reported rule/file/line items locally.
3. Commit fixes and re-run preflight without pushing. Only run `--submit` when
   explicit cloud submission is authorized for an isolated target; never loop
   production/official main or PR targets.
4. After pushing/opening the PR, still verify exact-head `ci-success` and
   SonarCloud checks (use the `monitor-pr` skill for stacks). Never report an
   advisory local pass as authoritative PR evidence.
5. Offline tests and CI never require a live token or submission; regression
   tests use local fakes, fixtures and HTTP test servers. Keep lint/format/unit
   tests in the normal fast workflow; do not run full scans in commit hooks.
