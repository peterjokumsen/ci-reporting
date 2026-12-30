#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 3 ]]; then
  echo "Usage: $0 <release-tag> [release-dir] [legacy|standalone]" >&2
  exit 2
fi

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/archive-verification.sh
source "$script_dir/archive-verification.sh"

tag="$1"
release_dir="${2:-dist/release}"
contract="${3:-}"
case "$contract" in
  '') ;;
  legacy|standalone) ;;
  *)
    echo "Unsupported release asset contract: $contract" >&2
    exit 2
    ;;
esac
if [[ -n "$contract" ]]; then
  verify_release_directory "$tag" "$release_dir" "$contract"
else
  verify_release_directory "$tag" "$release_dir"
  if [[ -f "$release_dir/sonar-local-${tag}-linux-amd64.tar.gz" ]]; then
    contract="standalone"
  else
    contract="legacy"
  fi
fi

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

if [[ "$contract" == "standalone" ]]; then
  host_platform=""
  case "$(uname -s)-$(uname -m)" in
    Linux-x86_64) host_platform="linux-amd64" ;;
    Linux-aarch64|Linux-arm64) host_platform="linux-arm64" ;;
    Darwin-x86_64) host_platform="darwin-amd64" ;;
    Darwin-arm64) host_platform="darwin-arm64" ;;
    *) host_platform="" ;;
  esac

  while IFS= read -r platform; do
    [[ -n "$platform" ]] || continue
    destination="$staging/sonar-local-$platform"
    mkdir -p "$destination"
    extract_sonar_local_archive "$tag" "$release_dir" "$destination" "$platform"
    if [[ "$platform" == "$host_platform" ]]; then
      binary="$destination/sonar-local"
      [[ "$platform" == "windows-amd64" ]] && binary="$destination/sonar-local.exe"
      version="$(env -i PATH=/usr/bin:/bin HOME="$staging" "$binary" --version)"
      if [[ "$version" != "sonar-local ${tag}" ]]; then
        echo "sonar-local version '${version}' does not match release tag ${tag}" >&2
        exit 1
      fi
      help_output="$(env -i PATH=/usr/bin:/bin HOME="$staging" "$binary" --help 2>&1 || true)"
      if [[ "$help_output" != *"Usage: sonar-local"* ]]; then
        echo "sonar-local help output is missing usage information" >&2
        exit 1
      fi
    fi
  done < <(sonar_local_platforms)
fi

echo "Release assets verified for ${tag}"
