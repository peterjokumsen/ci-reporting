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

verify_checksum() {
  local archive="$1"
  local checksum_file="${archive}.sha256"
  if [[ ! -f "$release_dir/$archive" ]]; then
    echo "Missing release asset: $release_dir/$archive" >&2
    exit 1
  fi
  if [[ ! -f "$release_dir/$checksum_file" ]]; then
    echo "Missing checksum file: $release_dir/$checksum_file" >&2
    exit 1
  fi
  local line
  line="$(tr -d '\r' < "$release_dir/$checksum_file")"
  if [[ "$line" == *$'\n'* ]]; then
    echo "Checksum file ${checksum_file} must contain exactly one line" >&2
    exit 1
  fi
  if [[ ! "$line" =~ ^([0-9a-f]{64})\ [\ *](.+)$ ]]; then
    echo "Checksum file ${checksum_file} has invalid format" >&2
    exit 1
  fi
  local expected="${BASH_REMATCH[1]}"
  local declared="${BASH_REMATCH[2]}"
  if [[ "$declared" != "$archive" ]]; then
    echo "Checksum file ${checksum_file} references ${declared}, expected ${archive}" >&2
    exit 1
  fi
  local actual
  actual="$(sha256sum "$release_dir/$archive" | awk '{print $1}')"
  if [[ "$actual" != "$expected" ]]; then
    echo "Checksum mismatch for ${archive}" >&2
    exit 1
  fi
  (
    cd "$release_dir"
    sha256sum --status -c "$checksum_file"
  )
}

validate_archive() {
  local archive="$1"
  local path="$release_dir/$archive"
  local names listing count duplicates verbose
  if (( $(wc -c < "$path") > 300000000 )); then
    echo "Archive ${archive} exceeds the compressed size limit" >&2
    exit 1
  fi
  if ! names="$(tar -tzf "$path")"; then
    echo "Archive ${archive} is not a readable tar.gz archive" >&2
    exit 1
  fi
  count="$(printf '%s\n' "$names" | sed '/^$/d' | wc -l | tr -d ' ')"
  if (( count == 0 || count > 10000 )); then
    echo "Archive ${archive} entry count ${count} is outside the supported range" >&2
    exit 1
  fi
  duplicates="$(printf '%s\n' "$names" | sed '/^$/d' | sort | uniq -d | head -n 1)"
  if [[ -n "$duplicates" ]]; then
    echo "Archive ${archive} contains duplicate entry: ${duplicates}" >&2
    exit 1
  fi
  while IFS= read -r name; do
    [[ -z "$name" ]] && continue
    if [[ "$name" == /* || "$name" == *\\* || "/${name}/" == *"/../"* ]]; then
      echo "Archive ${archive} contains an unsafe path: ${name}" >&2
      exit 1
    fi
  done <<< "$names"
  if ! verbose="$(tar -tvzf "$path")"; then
    echo "Archive ${archive} listing failed" >&2
    exit 1
  fi
  while IFS= read -r listing; do
    [[ -z "$listing" ]] && continue
    case "${listing:0:1}" in
      -|d) ;;
      *)
        echo "Archive ${archive} contains a non-regular entry: ${listing}" >&2
        exit 1
        ;;
    esac
  done <<< "$verbose"
}

validate_extracted_tree() {
  local directory="$1"
  local label="$2"
  if find "$directory" -type l -print -quit | grep -q .; then
    echo "${label} archive contains symbolic links" >&2
    exit 1
  fi
  if find "$directory" ! -type f ! -type d -print -quit | grep -q .; then
    echo "${label} archive contains non-regular files" >&2
    exit 1
  fi
  local entries total
  entries="$(find "$directory" | wc -l | tr -d ' ')"
  if (( entries > 10000 )); then
    echo "${label} archive exceeds 10000 entries" >&2
    exit 1
  fi
  total="$(find "$directory" -type f -printf '%s\n' | awk '{ total += $1 } END { print total + 0 }')"
  if (( total > 268435456 )); then
    echo "${label} archive exceeds the 256 MiB extracted size limit" >&2
    exit 1
  fi
}

verify_checksum "$viewer"
verify_checksum "$cli"
validate_archive "$viewer"
validate_archive "$cli"

staging="$(mktemp -d)"
cleanup() {
  rm -rf "$staging"
}
trap cleanup EXIT
mkdir -p "$staging/viewer" "$staging/cli"

tar --no-same-owner --no-same-permissions -xzf "$release_dir/$viewer" -C "$staging/viewer"
validate_extracted_tree "$staging/viewer" "Viewer"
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

tar --no-same-owner --no-same-permissions -xzf "$release_dir/$cli" -C "$staging/cli"
validate_extracted_tree "$staging/cli" "CLI"
entries="$(find "$staging/cli" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')"
if [[ "$entries" != "1" ]]; then
  echo "CLI archive must contain only the ci-report executable" >&2
  exit 1
fi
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
