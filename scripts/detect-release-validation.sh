#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 3 ]]; then
  echo "Usage: $0 <base-sha> <head-sha> <output-file>" >&2
  exit 2
fi

base="$1"
head="$2"
output="$3"

if [[ -z "$output" ]]; then
  echo "Output file path is required." >&2
  exit 2
fi
if [[ "$head" != "0000000000000000000000000000000000000000" && ! "$head" =~ ^[0-9a-f]{40}$ ]]; then
  echo "Invalid head commit SHA: $head" >&2
  exit 2
fi
if [[ "$base" != "0000000000000000000000000000000000000000" && ! "$base" =~ ^[0-9a-f]{40}$ ]]; then
  echo "Invalid base commit SHA: $base" >&2
  exit 2
fi

required=false
if [[ "$base" == "0000000000000000000000000000000000000000" || "$head" == "0000000000000000000000000000000000000000" ]]; then
  # New branches have no base commit to diff; run full validation rather than
  # risking an unchecked release-relevant change.
  required=true
else
  if ! changed="$(git diff --name-only --no-renames "$base" "$head")"; then
    echo "Unable to compute changed files between ${base} and ${head}." >&2
    exit 1
  fi
  while IFS= read -r path; do
    [[ -n "$path" ]] || continue
    case "$path" in
      cmd/*|internal/*|scripts/*|web/*|go.mod|go.sum|.github/workflows/ci.yml|.github/workflows/publish-release.yml|release-please-config.json|.release-please-manifest.json)
        required=true
        break
        ;;
      *) ;;
    esac
  done <<<"$changed"
fi

mkdir -p "$(dirname "$output")"
printf 'release_validation_required=%s\n' "$required" >>"$output"
echo "release validation required: ${required}"
