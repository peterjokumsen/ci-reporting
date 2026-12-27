# Contributing to ci-reporting

All changes must go through a pull request. Direct pushes to `main` are not allowed.

## Branch protection (configure in GitHub settings)

Apply the following to the `main` branch (Settings → Branches → Branch protection rules, or Rulesets):

- **Require a pull request before merging**
  - Require approvals: 1 (code owner review counts via CODEOWNERS)
  - Dismiss stale reviews on new commits
  - Require review from Code Owners
- **Require status checks to pass before merging**
  - Required check: `build` (from `.github/workflows/ci.yml`)
- **Require linear history** (squash or rebase merges only)
- **Block force pushes**
- **Block branch deletion**
- **Restrict who can push to matching branches** (only maintainers via PR)

## Workflow

1. Create a branch from `main`: `<type>/<issue-number>-<slug>` (e.g. `feat/42-oauth-login`).
2. Open a PR using the provided template; link the issue.
3. Ensure CI (`build`) passes and a code owner approves.
4. Squash-merge to keep linear history.

## Local validation

```sh
go build ./...
go test ./...
go vet ./...
```

## Code ownership

See `.github/CODEOWNERS`. Changes to any path require approval from the listed owner(s).