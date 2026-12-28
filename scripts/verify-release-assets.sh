#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "Usage: $0 <release-tag> [release-dir]" >&2
  exit 2
fi

tag="$1"
release_dir="${2:-dist/release}"

if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
  echo "Release tag must be a semantic version such as v0.1.0: $tag" >&2
  exit 1
fi

viewer="ci-report-viewer-${tag}.tar.gz"
cli="ci-report-cli-${tag}-linux-amd64.tar.gz"

for asset in "$viewer" "$cli"; do
  if [[ ! -f "$release_dir/$asset" ]]; then
    echo "Missing release asset: $release_dir/$asset" >&2
    exit 1
  fi
  if [[ ! -f "$release_dir/${asset}.sha256" ]]; then
    echo "Missing checksum file: $release_dir/${asset}.sha256" >&2
    exit 1
  fi
  (
    cd "$release_dir"
    sha256sum -c "${asset}.sha256"
  )
done

staging="$(mktemp -d)"
cleanup() {
  rm -rf "$staging"
}
trap cleanup EXIT
mkdir -p "$staging/viewer" "$staging/cli"

tar -xzf "$release_dir/$viewer" -C "$staging/viewer"
if [[ ! -f "$staging/viewer/index.html" ]]; then
  echo "Viewer archive is missing index.html" >&2
  exit 1
fi
if [[ ! -f "$staging/viewer/version.json" ]]; then
  echo "Viewer archive is missing version.json" >&2
  exit 1
fi
if ! grep -Fq "\"version\":\"${tag}\"" "$staging/viewer/version.json"; then
  echo "Viewer version.json does not match release tag ${tag}" >&2
  exit 1
fi
if ! grep -Fq '"manifestSchemaVersion":1' "$staging/viewer/version.json"; then
  echo "Viewer version.json has an unsupported manifest schema version" >&2
  exit 1
fi

tar -xzf "$release_dir/$cli" -C "$staging/cli"
if [[ ! -x "$staging/cli/ci-report" ]]; then
  echo "CLI archive is missing executable ci-report" >&2
  exit 1
fi
cli_version="$("$staging/cli/ci-report" version)"
if [[ "$cli_version" != "ci-report ${tag}" ]]; then
  echo "CLI version '${cli_version}' does not match release tag ${tag}" >&2
  exit 1
fi
echo "Release assets verified for ${tag}"
