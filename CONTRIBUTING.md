# Contributing to ci-reporting

All changes must go through a pull request. Direct pushes to `main` are not allowed.

## Branch protection (configure in GitHub settings)

Apply the following to the `main` branch (Settings → Branches → Branch protection rules, or Rulesets):

- **Require a pull request before merging**
  - Require approvals: 0 (solo dev; CI is the gate)
  - Dismiss stale reviews on new commits (if approvals are ever enabled)
- **Require status checks to pass before merging**
  - Required check: `ci-success` (aggregate job in `.github/workflows/ci.yml`)
- **Require linear history** (squash or rebase merges only)
- **Block force pushes**
- **Block branch deletion**
- **Restrict who can push to matching branches** (only maintainers via PR)

## Workflow

1. Create a branch from `main`: `<type>/<issue-number>-<slug>` (e.g. `feat/42-oauth-login`).
2. Open a PR using the provided template; link the issue.
3. Ensure CI (`ci-success`) passes and a code owner approves.
4. Squash-merge to keep linear history.

## Local validation

### Go

```sh
go build ./...
go test ./...
go vet ./...
gofmt -l .   # must print nothing
```

### Angular (web/)

```sh
cd web
pnpm install --frozen-lockfile
pnpm test --watch=false
pnpm build
```

## Stacked PRs

- Use `gh stack` for dependent changes; identify dependencies and target branches.
- Keep each PR independently reviewable with one responsibility.
- Monitor the entire stack and report per-PR CI and SonarCloud results.

## Code ownership

See `.github/CODEOWNERS`. Changes to any path require approval from the listed owner(s).

## Agent workflow

See `AGENTS.md` for repository conventions, approved-plan adherence, validation, and CI monitoring expectations.