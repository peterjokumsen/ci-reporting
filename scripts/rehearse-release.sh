#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 3 ]]; then
  echo "Usage: $0 <release-tag> <viewer-dist-dir> <empty-output-dir>" >&2
  exit 2
fi

tag="$1"
viewer_dist="$2"
output_dir="$3"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
  echo "Release tag must be a semantic version such as v0.0.0-rehearsal: $tag" >&2
  exit 1
fi
if [[ ! -f "$viewer_dist/index.html" ]]; then
  echo "Viewer build is missing index.html in $viewer_dist" >&2
  exit 1
fi
if [[ -z "$output_dir" || "$output_dir" == "/" ]]; then
  echo "A safe output directory is required" >&2
  exit 2
fi
if [[ -e "$output_dir" && -n "$(ls -A "$output_dir" 2>/dev/null || true)" ]]; then
  echo "Output directory must not exist or must be empty: $output_dir" >&2
  exit 1
fi
mkdir -p "$output_dir"

cli_stage="$(mktemp -d)"
cleanup() {
  rm -rf "$cli_stage"
}
trap cleanup EXIT

bash "$repo_root/scripts/package-viewer.sh" "$tag" "$viewer_dist" "$output_dir"
bash "$repo_root/scripts/package-sonar-local.sh" "$tag" "$repo_root" "$output_dir"
if [[ -n "${CI_REPORT_PREBUILT_CLI:-}" ]]; then
  if [[ ! -f "$CI_REPORT_PREBUILT_CLI" || -L "$CI_REPORT_PREBUILT_CLI" || ! -x "$CI_REPORT_PREBUILT_CLI" ]]; then
    echo "Prebuilt ci-report CLI is missing, unsafe or not executable: $CI_REPORT_PREBUILT_CLI" >&2
    exit 1
  fi
  cp "$CI_REPORT_PREBUILT_CLI" "$cli_stage/ci-report"
  chmod 0755 "$cli_stage/ci-report"
else
  (
    cd "$repo_root"
    go build -trimpath \
      -ldflags "-s -w -X github.com/peterjokumsen/ci-reporting/internal/version.Version=${tag}" \
      -o "$cli_stage/ci-report" ./cmd/ci-report
  )
fi
installed_version="$(env -i PATH=/usr/bin:/bin HOME="$cli_stage" "$cli_stage/ci-report" version)"
if [[ "$installed_version" != "ci-report ${tag}" ]]; then
  echo "Built CLI version '${installed_version}' does not match ${tag}" >&2
  exit 1
fi
cli_asset="ci-report-cli-${tag}-linux-amd64.tar.gz"
tar -C "$cli_stage" -czf "$output_dir/${cli_asset}" ci-report
(
  cd "$output_dir"
  sha256sum "$cli_asset" > "${cli_asset}.sha256"
)
bash "$repo_root/scripts/verify-release-assets.sh" "$tag" "$output_dir"
(
  cd "$repo_root"
  env -u GH_TOKEN -u GITHUB_TOKEN go run ./cmd/ci-release verify --tag "$tag" --assets-dir "$output_dir"
)
echo "Release rehearsal verified for ${tag} (dry run; no publication performed)"
