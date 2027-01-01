#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 2 || $# -gt 3 ]]; then
  echo "Usage: $0 <release-tag> <source-dir> [output-dir]" >&2
  exit 2
fi

tag="$1"
source_dir="$2"
output_dir="${3:-dist/release}"

if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
  echo "Release tag must be a semantic version such as v0.1.0: $tag" >&2
  exit 1
fi
if [[ ! -d "$source_dir" || ! -f "$source_dir/go.mod" ]]; then
  echo "Source directory with go.mod is required: $source_dir" >&2
  exit 1
fi
if [[ ! -f "$source_dir/scripts/package-sonar-local.sh" ]]; then
  echo "Source directory does not implement the standalone sonar-local release contract: $source_dir" >&2
  exit 1
fi
source_dir="$(cd "$source_dir" && pwd)"
mkdir -p "$output_dir"
output_dir="$(cd "$output_dir" && pwd)"

host_os="$(go env GOHOSTOS)"
host_arch="$(go env GOHOSTARCH)"

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do
  goos="${target%/*}"
  goarch="${target#*/}"
  binary="sonar-local"
  if [[ "$goos" == "windows" ]]; then
    binary="sonar-local.exe"
  fi
  stage="$(mktemp -d)"
  (
    cd "$source_dir"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath \
      -ldflags "-s -w -X github.com/peterjokumsen/ci-reporting/internal/version.Version=${tag}" \
      -o "$stage/$binary" ./cmd/sonar-local
  )
  if [[ "$goos" == "$host_os" && "$goarch" == "$host_arch" ]]; then
    version_output="$(env -i PATH=/usr/bin:/bin HOME="$stage" "$stage/$binary" --version)"
    if [[ "$version_output" != "sonar-local ${tag}" ]]; then
      echo "Built sonar-local version '${version_output}' does not match ${tag}." >&2
      rm -rf "$stage"
      exit 1
    fi
  fi
  asset="sonar-local-${tag}-${goos}-${goarch}.tar.gz"
  tar -C "$stage" -czf "$output_dir/$asset" "$binary"
  rm -rf "$stage"
  (
    cd "$output_dir"
    sha256sum "$asset" > "${asset}.sha256"
  )
done

echo "Packaged standalone sonar-local assets for ${tag}"
