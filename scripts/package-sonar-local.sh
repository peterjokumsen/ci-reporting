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

platforms=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64)
if [[ -n "${CI_REPORT_PREBUILT_SONAR_LOCAL_DIR:-}" ]]; then
  prebuilt_dir="$CI_REPORT_PREBUILT_SONAR_LOCAL_DIR"
  if [[ ! -f "$prebuilt_dir/packaging-inputs.json" || -L "$prebuilt_dir/packaging-inputs.json" ]]; then
    echo "Prebuilt packaging manifest is missing or unsafe: $prebuilt_dir/packaging-inputs.json" >&2
    exit 1
  fi
  if ! jq -e --arg tag "$tag" '
    .schemaVersion == 1
    and .tag == $tag
    and (.headSha | type == "string" and test("^[0-9a-f]{40}$"))
    and (.runId | type == "string" and test("^[1-9][0-9]*$"))
    and (.runAttempt | type == "string" and test("^[1-9][0-9]*$"))
    and (.platforms | type == "array" and length == 5)
    and ((.platforms | sort) == ["darwin-amd64","darwin-arm64","linux-amd64","linux-arm64","windows-amd64"])
    and (.includesCiReport == true)
  ' "$prebuilt_dir/packaging-inputs.json" >/dev/null; then
    echo "Prebuilt packaging manifest is invalid or does not match tag ${tag}: $prebuilt_dir/packaging-inputs.json" >&2
    exit 1
  fi
  for platform in "${platforms[@]}"; do
    asset="sonar-local-${tag}-${platform}.tar.gz"
    for file in "$asset" "${asset}.sha256"; do
      if [[ ! -f "$prebuilt_dir/$file" || -L "$prebuilt_dir/$file" ]]; then
        echo "Prebuilt packaging input is missing or unsafe: $prebuilt_dir/$file" >&2
        exit 1
      fi
      cp "$prebuilt_dir/$file" "$output_dir/$file"
    done
    if ! (cd "$output_dir" && sha256sum --status -c "${asset}.sha256"); then
      echo "Prebuilt packaging checksum failed for ${asset}" >&2
      exit 1
    fi
  done
  echo "Packaged standalone sonar-local assets for ${tag} (verified prebuilt)"
  exit 0
fi

selected_targets=()
if [[ -n "${SONAR_LOCAL_TARGETS:-}" ]]; then
  for target in ${SONAR_LOCAL_TARGETS//,/ }; do
    case "$target" in
      linux-amd64|linux-arm64|darwin-amd64|darwin-arm64|windows-amd64) ;;
      *) echo "Unsupported sonar-local target: $target" >&2; exit 1 ;;
    esac
    for existing in "${selected_targets[@]:-}"; do
      if [[ "$existing" == "$target" ]]; then
        echo "Duplicate sonar-local target: $target" >&2
        exit 1
      fi
    done
    selected_targets+=("$target")
  done
  if [[ "${#selected_targets[@]}" -eq 0 ]]; then
    echo "SONAR_LOCAL_TARGETS must select at least one supported target" >&2
    exit 1
  fi
else
  selected_targets=("${platforms[@]}")
fi

host_os="$(go env GOHOSTOS)"
host_arch="$(go env GOHOSTARCH)"

for target in "${selected_targets[@]}"; do
  goos="${target%-*}"
  goarch="${target#*-}"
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
