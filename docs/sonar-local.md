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

Mixed/monorepo repositories declare one command per language/tool (or a single
native command with multiple reports) and list each expected report, for example:

```json
{
  "schemaVersion": 1,
  "hostUrl": "https://sonarcloud.io",
  "coverage": {
    "commands": [
      {
        "id": "go",
        "argv": ["go", "test", "./...", "-covermode=atomic", "-coverprofile=coverage/go.out"],
        "workingDirectory": ".",
        "reports": [{"path": "coverage/go.out", "format": "go-coverprofile", "language": "go"}]
      },
      {
        "id": "ts",
        "argv": ["pnpm", "nx", "run-many", "-t", "test", "--coverage"],
        "workingDirectory": ".",
        "reports": [{"path": "coverage/ts/lcov.info", "format": "lcov", "language": "typescript"}]
      },
      {
        "id": "python",
        "argv": ["pytest", "--cov=.", "--cov-report=xml:coverage/python.xml"],
        "workingDirectory": ".",
        "reports": [{"path": "coverage/python.xml", "format": "cobertura", "language": "python"}]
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

The ci-reporting repository itself declares the shared Go and
Angular coverage scripts through `sonar-local.json`; `scripts/prepare-go-coverage.sh`
and `scripts/prepare-web-coverage.sh` keep the canonical output paths
(`coverage.out`, `go-test.json`, `coverage-web.info`,
`web/coverage/ci-dashboard/lcov.info`). Local full-suite runs use those scripts
directly, while CI shards the Go suite and merges validated shard coverage and
test JSON into the same canonical paths.

## Standalone binary distribution and external repositories

The normal release lifecycle publishes an independent `sonar-local` binary for
each supported platform alongside the existing ci-report viewer/CLI assets as
`sonar-local-<tag>-<platform>.tar.gz` for `linux-amd64`, `linux-arm64`,
`darwin-amd64`, `darwin-arm64` and `windows-amd64` (each with a matching
`.sha256` file; the Windows archive contains `sonar-local.exe`). Archives are built from the exact
release commit with the release tag embedded, and both verification and
rehearsal extract every platform archive and run the host binary's
`--version` (`sonar-local <tag>`) and `--help` checks in an isolated
credential-free environment. Consumers pin one exact tag, verify the SHA-256
checksum before extraction, and need no ci-reporting checkout, network
credential, copy/pasted scanner logic or private Go module dependency. A pinned
source install (`go install github.com/peterjokumsen/ci-reporting/cmd/sonar-local@<tag>`)
is an alternative for developers with Go installed.

```sh
VERSION=v0.7.0
PLATFORM=linux-amd64
gh release download "$VERSION" --repo peterjokumsen/ci-reporting \
  --dir /tmp/sonar-local-release \
  --pattern "sonar-local-${VERSION}-${PLATFORM}.tar.gz" \
  --pattern "sonar-local-${VERSION}-${PLATFORM}.tar.gz.sha256"
(cd /tmp/sonar-local-release && sha256sum -c "sonar-local-${VERSION}-${PLATFORM}.tar.gz.sha256")
tar -xzf "/tmp/sonar-local-release/sonar-local-${VERSION}-${PLATFORM}.tar.gz" -C /usr/local/bin
sonar-local --version
sonar-local --help
```

From any external checkout run the installed binary with current-directory
discovery or explicit `--repo-root`/`--config`:

```sh
cd /path/to/consumer-repo
sonar-local --result dist/sonar-local/preflight.json
sonar-local --repo-root /path/to/consumer-repo --config sonar-local.json
```

The CLI owns scanner download/pin/checksum, tool cache, host/project/target
validation, capability and analysis-mode checks, exact task polling, quality
gate verification, complete paginated findings retrieval, provenance and
bounded timeouts. Consumers only provide normal coverage preparation,
`sonar-local.json` and `sonar-project.properties`; no consumer-side scanner
adapter or duplicated Sonar API logic is required. Offline tests exercise small
Go-only, TypeScript-only, Python-only and mixed fixture repositories plus an
installed release-shaped binary against an external checkout without
ci-reporting present. Preflight needs no scanner/runtime dependencies beyond
Git and the declared coverage commands; cloud submission also needs the pinned
SonarScanner prerequisites (including a compatible Java runtime on the
submission host) and a developer token.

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
removed; every command runs with a bounded timeout and a fail-closed allowlist
environment. Arbitrary parent environment variables are never forwarded; there
is no blanket passthrough or opt-in override. Credential-bearing names
(connection strings such as `DATABASE_URL` and
`AZURE_STORAGE_CONNECTION_STRING`, credential-bearing URLs, SAS values,
storage keys, tokens, secrets, passwords, API/access/private keys, auth headers
and conventional provider credentials, case-insensitively) are rejected, and an
allowlisted variable whose value contains credential-bearing URL userinfo,
key/value credential assignments, SAS signatures, provider tokens, private
keys or storage keys is dropped. Mixed-case and Windows drive entries such as
`=C:` are handled without changing the allowlist; Windows names match
case-insensitively while Unix accepts canonical uppercase names plus the
documented lowercase proxy and `npm_config_*` aliases.

Supported safe noncredential variables are:

- Runtime/platform: `PATH`, `PATHEXT`, `COMSPEC`, `SYSTEMROOT`, `SYSTEMDRIVE`,
  `WINDIR`, `HOME`, `USERPROFILE`, `HOMEDRIVE`, `HOMEPATH`, `APPDATA`,
  `LOCALAPPDATA`, `XDG_CACHE_HOME`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`,
  `XDG_STATE_HOME`, `TMPDIR`, `TMP`, `TEMP`, `LANG`, `LC_ALL`, `LC_CTYPE`,
  `TZ`, `CI`, `NO_COLOR`, `SSL_CERT_FILE`, `SSL_CERT_DIR`,
  `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`,
  `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, `ALL_PROXY` (proxy values with
  credentials are dropped; the lowercase proxy forms are accepted on Unix).
- Go: `GOROOT`, `GOPATH`, `GOCACHE`, `GOMODCACHE`, `GOENV`, `GOFLAGS`,
  `GOTOOLCHAIN`, `GOWORK`, `GOPROXY`, `GONOPROXY`, `GONOSUMDB`, `GOPRIVATE`,
  `GOSUMDB`, `GOVCS`, `GOOS`, `GOARCH`, `GO111MODULE`, `CGO_ENABLED`, `CC`,
  `CXX`, `AR`, `PKG_CONFIG`, `GOMAXPROCS`, `GOEXPERIMENT`.
- Python: `VIRTUAL_ENV`, `CONDA_PREFIX`, `PYTHONHOME`, `PYTHONPATH`,
  `PYTHONUSERBASE`, `PYTHONIOENCODING`, `PYTHONUTF8`, `PYTHONDONTWRITEBYTECODE`,
  `PYTHONHASHSEED`, `PYTHONUNBUFFERED`, `PYTHONWARNINGS`, `PYTEST_ADDOPTS`.
- Node/JavaScript/TypeScript, pnpm and Nx: `NODE_ENV`, `NODE_OPTIONS`,
  `NODE_PATH`, `NPM_CONFIG_CACHE`, `NPM_CONFIG_USERCONFIG`,
  `NPM_CONFIG_REGISTRY`, `NPM_CONFIG_PREFIX`, `NPM_CONFIG_OFFLINE`,
  `NPM_CONFIG_PREFER_OFFLINE`, `NPM_CONFIG_FUND`, `NPM_CONFIG_AUDIT`,
  `PNPM_HOME`, `PNPM_STORE_DIR`, `PNPM_CACHE_DIR`, `COREPACK_HOME`,
  `NX_DAEMON`, `NX_NO_CLOUD`, `NX_SKIP_NX_CACHE`, `NX_CACHE_DIRECTORY`,
  `NX_PARALLEL`, `NX_MAX_PARALLEL`, `NX_TASKS_RUNNER_OPTIONS`,
  `NX_VERBOSE_LOGGING`, `NX_DRY_RUN` (credential variables such as
  `NX_CLOUD_ACCESS_TOKEN` and npm auth tokens are never forwarded).
  `NX_NO_CLOUD` is limited to exact `true`/`false` values so validated
  no-cloud/offline Nx coverage runs remain disabled as requested; malformed
  values are dropped rather than forwarded.

Free-form option variables are validated per variable rather than passed
through: `NX_TASKS_RUNNER_OPTIONS` must be a JSON object (including nested
objects/arrays) with noncredential keys and safe string values; duplicate
decoded JSON member names (including escaped-equivalent keys and nested JSON
strings) are rejected before forwarding;
`PYTEST_ADDOPTS`, `NODE_OPTIONS` and `GOFLAGS` are parsed as quoted argument
lists with malformed quoting/escapes, credential-like option names (including
separate argument values such as `--password value`) and credential-bearing
values rejected. This is conservative validation for supported safe option
forms, not universal secret detection; unsafe, malformed or unrecognized forms
fail closed.

This is subprocess environment isolation, not a sandbox for arbitrary
repository code or credentials stored on disk; `SONAR_TOKEN` is never exposed
to coverage commands. After the command, each report must exist as a regular
non-symlink file inside the repository, be nonempty, be fresh for this run,
stay within bounded size, parse as its declared format (Go coverprofile, LCOV
with source/line/end markers, or Cobertura XML with class/line records) and
match the configured language/format/scope. Any missing, stale, empty, invalid,
partial or affected-only coverage fails closed with `status: unavailable`. The
result records each report's language, format, path, status, size and SHA-256
and never claims full parity when coverage is incomplete. Coverage and scan
outputs stay under ignored `coverage/` and `dist/` paths so generated files do
not change the source tree.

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

This is an intentional pre-v1 schema extension: it supersedes the earlier
pre-release v1 shape and the proposed v2/dual-version direction was removed.
Existing published tags/assets remain immutable; consumers pin the new verified
exact release and verify its `SHA256SUMS` contract manifest rather than using a
floating branch.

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
  and around findings retrieval (including before returning attributed
  findings); stale, replaced or dirty evidence fails closed. An isolated
  detached Git worktree snapshot of the exact committed candidate is
  materialized directly from immutable Git tree and blob objects without
  invoking checkout hooks, smudge/eol filters or symlink rewriting, so
  committed bytes are exact and ignored/untracked/private artifacts are
  excluded. Provenance-sensitive Git commands disable Git replacement objects,
  sanitize Git environment overrides and suppress hook/fsmonitor configuration
  so replaced blobs, trees and commits cannot alter candidate provenance.
  The snapshot index is initialized from the exact committed tree and verified
  against the immutable tree and tracked sources, keeping SCM tooling
  compatible while coverage artifacts remain available. Snapshot manifest
  entries bind source paths, modes, symlink targets, Git object IDs and blob
  digests to the immutable commit tree, and every checkpoint verifies the live
  snapshot contents against those identities; checkout/filter/concurrent
  mutations fail closed. Results bind the exact CE task, analysis ID and
  candidate revision. Coverage report source paths are
  normalized/validated against the committed snapshot; missing source paths or
  language prerequisites fail closed instead of copying arbitrary ignored
  files, credentials or unrelated source. Untracked or ignored generated files
  are not copied into the snapshot; coverage that maps to a path absent from
  the committed candidate blocks with an explicit diagnostic rather than
  claiming CI parity.
- Coverage report cleanup/reads, configuration reads, result writes and scanner
  cache operations stay within the canonical repository root, reject symbolic
  link path components, avoid deleting or overwriting tracked files, and fail
  closed on unsafe paths or filesystem drift.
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
  retries/redaction apply to errors. Coverage build/test subprocesses receive
  only the documented fail-closed noncredential allowlist environment (with
  credential-bearing values dropped), while the scanner receives only its
  minimal allowlist plus `SONAR_TOKEN`.
- Before upload the runner validates the allowed host (`https://sonarcloud.io`),
  configured organization/project identity and modeled capability evidence.
  Capability checks use read-only API evidence and fail closed on unknown,
  automatic, unsupported or unverified states with honest diagnostics and IDE
  Connected Mode guidance:
  - Observed `/api/navigation/organization` subscription values are `FREE` or
    `PAID` (not TEAM/ENTERPRISE); `PAID` subscriptions with verified project
    visibility and ci-based analysis mode are supported. Explicit `OSS` is
    recognized only when API evidence reports it and requires a verified
    `public` project; the current documented public v1 API does not expose a
    reliable OSS-vs-FREE plan distinction, so unverified/free OSS eligibility
    blocks rather than assuming branch analysis exists.
  - `FREE` is blocked with `plan-isolation-unavailable`; unknown/unverified
    plans with `plan-unknown`; missing/unknown project visibility from
    `/api/components/show` with `project-visibility-unknown` and ineligible
    visibility with `project-visibility-ineligible`.
  - Analysis mode requires an explicit `sonar.autoscan.enabled=false` project
    setting via `/api/settings/values`; `true` blocks with
    `auto-analysis-enabled` and missing/duplicate/unknown/unreadable settings
    block with `analysis-mode-unknown`/`capability-unverified` (or fail as
    unavailable before upload). Mocked setting data is not treated as proof
    that a live project can safely accept upload; unknown and automatic states
    always block. All blocked outcomes direct developers to IDE Connected Mode
    instead of changing plans or owner settings. Preflight records capability as
    `not-evaluated` because it never calls the SonarCloud API, and never runs
    the analyzer or evaluates a gate.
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
  evidence is regenerated per run. Every cache reuse re-verifies the retained
  archive against the embedded pin and compares the executable, libraries and
  runtime dependencies byte-for-byte (and executable modes) against that
  archive; mutable markers or locally generated checksums are never trusted.
  Execution always uses a freshly verified invocation-owned copy of the pinned
  distribution, and the cache lock is held until that copy is released after
  scanner execution so cache repair or replacement cannot race execution.
  Cleanup only removes positively identified, untracked managed cache paths one
  by one; unexpected files, unexpected directories, symlinks, tracked contents
  and unowned/external paths are preserved and fail closed. Branch analyses on
  a paid plan are not automatically deleted (no cleanup without owner
  approval).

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
