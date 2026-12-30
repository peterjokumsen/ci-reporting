#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "Usage: $0 <release-tag> [release-dir]" >&2
  exit 2
fi

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/archive-verification.sh
source "$script_dir/archive-verification.sh"

tag="$1"
release_dir="${2:-dist/release}"
verify_release_directory "$tag" "$release_dir"

staging="$(mktemp -d)"
cleanup() {
  rm -rf "$staging"
}
trap cleanup EXIT
mkdir -p "$staging/viewer" "$staging/cli"
extract_viewer_archive "$tag" "$release_dir" "$staging/viewer"
extract_cli_archive "$tag" "$release_dir" "$staging/cli"
# Execution tests of a downloaded/staged executable must run without inherited
# credentials or unrelated environment variables.
cli_version="$(env -i PATH=/usr/bin:/bin HOME="$staging" "$staging/cli/ci-report" version)"
if [[ "$cli_version" != "ci-report ${tag}" ]]; then
  echo "CLI version '${cli_version}' does not match release tag ${tag}" >&2
  exit 1
fi
echo "Release assets verified for ${tag}"
