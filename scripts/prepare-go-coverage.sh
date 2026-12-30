#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "Usage: $0 <coverage-profile> [go-test-json]" >&2
  exit 2
fi

output="$1"
json_output="${2:-}"
if [[ -z "$output" ]]; then
  echo "A coverage profile output path is required." >&2
  exit 2
fi

mkdir -p "$(dirname "$output")"
rm -f "$output"

if [[ -n "$json_output" ]]; then
  mkdir -p "$(dirname "$json_output")"
  rm -f "$json_output"
  set -o pipefail
  go test ./... -json -covermode=atomic -coverprofile="$output" | tee "$json_output"
  if [[ ! -s "$json_output" ]]; then
    echo "Go test JSON output was not produced: $json_output" >&2
    exit 1
  fi
else
  go test ./... -covermode=atomic -coverprofile="$output"
fi

if [[ ! -s "$output" ]]; then
  echo "Go coverage report was not produced or is empty: $output" >&2
  exit 1
fi
if ! grep -q '^mode: \(set\|count\|atomic\)$' "$output"; then
  echo "Go coverage report is invalid: $output" >&2
  exit 1
fi
