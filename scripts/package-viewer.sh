#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 3 ]]; then
  echo "Usage: $0 <release-tag> [dist-dir] [output-dir]" >&2
  exit 2
fi

tag="$1"
dist_dir="${2:-web/dist/browser}"
output_dir="${3:-dist/release}"

if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
  echo "Release tag must be a semantic version such as v0.1.0: $tag" >&2
  exit 1
fi
if [[ ! -f "$dist_dir/index.html" ]]; then
  echo "Viewer build is missing index.html in $dist_dir" >&2
  exit 1
fi
if find "$dist_dir" -type l -print -quit | grep -q .; then
  echo "Viewer build contains symbolic links, which are not supported in release archives" >&2
  exit 1
fi
if find "$dist_dir" ! -type f ! -type d -print -quit | grep -q .; then
  echo "Viewer build contains non-regular files, which are not supported in release archives" >&2
  exit 1
fi

mkdir -p "$output_dir"
staging="$(mktemp -d)"
cleanup() {
  rm -rf "$staging"
}
trap cleanup EXIT

cp -a "$dist_dir/." "$staging/"
printf '{"version":"%s","manifestSchemaVersion":1}\n' "$tag" > "$staging/version.json"

asset="ci-report-viewer-${tag}.tar.gz"
tar -C "$staging" -czf "$output_dir/$asset" .
(
  cd "$output_dir"
  sha256sum "$asset" > "${asset}.sha256"
)
echo "$output_dir/$asset"
