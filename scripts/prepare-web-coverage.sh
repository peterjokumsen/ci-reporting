#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "Usage: $0 <lcov-report>" >&2
  exit 2
fi

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
output="$1"
if [[ -z "$output" ]]; then
  echo "An LCOV report output path is required." >&2
  exit 2
fi

mkdir -p "$(dirname "$output")"
rm -f "$output"
rm -rf "$root/web/coverage"

(cd "$root/web" && pnpm test:coverage --watch=false)

source_report="$root/web/coverage/ci-dashboard/lcov.info"
if [[ ! -s "$source_report" ]]; then
  echo "Angular coverage report was not produced or is empty: $source_report" >&2
  exit 1
fi
if ! grep -q '^SF:' "$source_report" || ! grep -q '^end_of_record' "$source_report"; then
  echo "Angular coverage report is invalid: $source_report" >&2
  exit 1
fi

cp "$source_report" "$output"
if [[ ! -s "$output" ]]; then
  echo "Copied Angular coverage report is empty: $output" >&2
  exit 1
fi
