#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 3 ]]; then
  echo "Usage: $0 <release-tag> [dist-dir] [output-dir]" >&2
  exit 2
fi

tag="$1"
dist_dir="${2:-web/dist/browser}"
output_dir="${3:-dist/release}"

if [[ ! -f "$dist_dir/index.html" ]]; then
  echo "Viewer build is missing index.html in $dist_dir" >&2
  exit 1
fi

mkdir -p "$output_dir"
asset="ci-report-viewer-${tag}.tar.gz"
tar -C "$dist_dir" -czf "$output_dir/$asset" .
(
  cd "$output_dir"
  sha256sum "$asset" > "${asset}.sha256"
)
echo "$output_dir/$asset"
