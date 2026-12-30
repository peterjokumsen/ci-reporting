#!/usr/bin/env bash
# Compatibility wrapper for the canonical shared archive verification library.
set -euo pipefail
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=internal/release/assets/archive-verification.sh
source "$script_dir/../internal/release/assets/archive-verification.sh"
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  archive_cli "$@"
fi
