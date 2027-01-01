#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/archive-verification.sh
source "$script_dir/archive-verification.sh"

if [[ $# -ne 3 ]]; then
  echo "Usage: $0 <repository> <tag> <output-file>" >&2
  exit 2
fi

repo="$1"
tag="$2"
output="$3"

if [[ ! "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "Invalid repository: $repo" >&2
  exit 2
fi
if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
  echo "Release tag must be an exact semantic version (received: $tag)." >&2
  exit 2
fi
if [[ -z "$output" ]]; then
  echo "Output file path is required." >&2
  exit 2
fi

viewer="ci-report-viewer-${tag}.tar.gz"
cli="ci-report-cli-${tag}-linux-amd64.tar.gz"
legacy_required=("$viewer" "${viewer}.sha256" "$cli" "${cli}.sha256")
# Historical standalone contract (v0.7.0-v0.8.0 only); future releases use the
# four legacy ci-report assets.
sonar_local_assets=()
for platform in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64; do
  asset="sonar-local-${tag}-${platform}.tar.gz"
  sonar_local_assets+=("$asset" "${asset}.sha256")
done

release_json=""
matches=0
page=1
while :; do
  if ! page_json="$(gh api "repos/${repo}/releases?per_page=100&page=${page}")"; then
    echo "Failed to list releases for ${repo}." >&2
    exit 1
  fi
  page_matches="$(jq -c --arg tag "$tag" '.[] | select(.tag_name == $tag)' <<<"$page_json" || true)"
  if [[ -n "$page_matches" ]]; then
    matches=$((matches + $(printf '%s\n' "$page_matches" | grep -c . || true)))
    if [[ -z "$release_json" ]]; then
      release_json="$(printf '%s\n' "$page_matches" | head -n1)"
    fi
  fi
  count="$(jq 'length' <<<"$page_json")"
  if (( count < 100 )); then
    break
  fi
  page=$((page + 1))
done

write_outputs() {
  local available="$1" reason="$2" release_id="$3" release_url="$4"
  {
    echo "available=${available}"
    echo "reason=${reason}"
    echo "release_id=${release_id}"
    echo "release_url=${release_url}"
    echo "release_tag=${tag}"
  } >>"$output"
}

if [[ -z "$release_json" ]]; then
  write_outputs "false" "release-not-found" "" ""
  echo "Released consumer lane BLOCKED: release ${tag} was not found in ${repo}."
  exit 0
fi

if ! jq -e '.id | type == "number" and . == floor and . > 0' <<<"$release_json" >/dev/null; then
  write_outputs "false" "invalid-release-metadata" "" ""
  echo "Released consumer lane BLOCKED: release ${tag} has an invalid immutable numeric release ID."
  exit 0
fi
release_id="$(jq -r '.id' <<<"$release_json")"
release_url="$(jq -r '.html_url // empty' <<<"$release_json")"
draft="$(jq -r '.draft // false' <<<"$release_json")"
if (( matches > 1 )); then
  write_outputs "false" "duplicate-release-tag" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: multiple releases match ${tag}; specify a verified immutable release."
  exit 0
fi
if [[ "$draft" == "true" ]]; then
  write_outputs "false" "release-draft" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: release ${tag} (ID ${release_id}) is still a draft."
  exit 0
fi

if ! tag_commit="$(resolve_github_ref_commit "$repo" "refs/tags/$tag")"; then
  write_outputs "false" "release-tag-resolution-failed" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: release ${tag} tag commit could not be resolved."
  exit 0
fi
if ! contract="$(resolve_release_asset_contract "$repo" "$tag_commit")"; then
  write_outputs "false" "release-asset-contract-unresolved" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: release ${tag} asset contract could not be resolved from verified source commit ${tag_commit}."
  exit 0
fi
if [[ "$contract" == "standalone" ]]; then
  required=("${legacy_required[@]}" "${sonar_local_assets[@]}")
else
  required=("${legacy_required[@]}")
fi
allowed=("${required[@]}")

missing=()
duplicates=()
for asset in "${required[@]}"; do
  asset_count="$(jq --arg name "$asset" '[ (.assets // [])[]? | select(.name == $name) ] | length' <<<"$release_json")"
  if (( asset_count == 0 )); then
    missing+=("$asset")
  elif (( asset_count > 1 )); then
    duplicates+=("$asset")
  fi
done
unexpected="$(jq -r --argjson allowed "$(printf '%s\n' "${allowed[@]}" | jq -R . | jq -s .)" '[ (.assets // [])[].name | select(. as $name | ($allowed | index($name)) | not) ] | unique | join(",")' <<<"$release_json")"
if (( ${#missing[@]} > 0 )); then
  IFS=,
  reason="missing-release-assets:${missing[*]}"
  write_outputs "false" "$reason" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: release ${tag} is missing required assets: ${missing[*]}"
  exit 0
fi
if (( ${#duplicates[@]} > 0 )); then
  IFS=,
  reason="duplicate-release-assets:${duplicates[*]}"
  write_outputs "false" "$reason" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: release ${tag} has duplicate required assets: ${duplicates[*]}"
  exit 0
fi
if [[ -n "$unexpected" ]]; then
  write_outputs "false" "unexpected-release-assets:${unexpected}" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: release ${tag} has unexpected assets: ${unexpected}"
  exit 0
fi
if ! verify_release_metadata "$tag" "$release_json" "$tag_commit" "$contract"; then
  write_outputs "false" "invalid-release-metadata" "$release_id" "$release_url"
  echo "Released consumer lane BLOCKED: release ${tag} metadata does not match tag commit ${tag_commit}, source asset contract ${contract}, prerelease state, or immutable asset IDs/sizes/states."
  exit 0
fi

write_outputs "true" "verified-assets-present" "$release_id" "$release_url"
echo "Released consumer lane assets are available for ${tag} (release ID ${release_id})."
