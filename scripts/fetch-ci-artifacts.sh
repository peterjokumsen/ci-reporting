#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/archive-verification.sh
source "$script_dir/archive-verification.sh"

if [[ $# -ne 4 ]]; then
  echo "Usage: $0 <run-id> <run-attempt> <repository> <output-dir>" >&2
  exit 2
fi

run_id="$1"
attempt="$2"
repo="$3"
out_dir="$4"

if [[ ! "$run_id" =~ ^[1-9][0-9]*$ ]]; then
  echo "Invalid run id: $run_id" >&2
  exit 2
fi
if [[ ! "$attempt" =~ ^[1-9][0-9]*$ ]]; then
  echo "Invalid run attempt: $attempt" >&2
  exit 2
fi
if [[ ! "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "Invalid repository: $repo" >&2
  exit 2
fi
if [[ -z "$out_dir" ]]; then
  echo "Output directory is required." >&2
  exit 2
fi

mkdir -p "$out_dir"

fetch_json() {
  local name="$1" url="$2"
  local target="${out_dir}/${name}"
  local tmp="${target}.tmp"
  local err="${target}.err"
  if gh api "$url" >"$tmp" 2>"$err"; then
    mv "$tmp" "$target"
    rm -f "$err"
    return 0
  fi
  echo "warning: unable to fetch ${name} from ${url}" >&2
  if [[ -s "$err" ]]; then
    sed 's/ghp_[A-Za-z0-9]*/[redacted]/g; s/ghs_[A-Za-z0-9]*/[redacted]/g' "$err" >&2 || true
  fi
  rm -f "$tmp" "$err"
  return 1
}

if ! fetch_json "run.json" "repos/${repo}/actions/runs/${run_id}/attempts/${attempt}"; then
  echo "Failed to fetch source run metadata for run ${run_id} attempt ${attempt}." >&2
  exit 1
fi
# The run metadata is required; the remaining API evidence is best-effort so
# failed, cancelled or partially available runs still produce a truthful report.
fetch_json "jobs.json" "repos/${repo}/actions/runs/${run_id}/attempts/${attempt}/jobs?per_page=100" || true
fetch_json "artifacts.json" "repos/${repo}/actions/runs/${run_id}/artifacts?per_page=100" || true

head_sha="$(jq -r '.head_sha // empty' "${out_dir}/run.json")"
if [[ "$head_sha" =~ ^[0-9a-f]{40}$ ]]; then
  checks_tmp="${out_dir}/checks.json.tmp"
  checks_err="${out_dir}/checks.err"
  if gh api --paginate --slurp "repos/${repo}/commits/${head_sha}/check-runs?per_page=100" 2>"$checks_err" \
    | jq '{check_runs: (map(.check_runs // []) | add // [])}' >"$checks_tmp"; then
    mv "$checks_tmp" "${out_dir}/checks.json"
  else
    echo "warning: unable to fetch check runs for ${head_sha}" >&2
    rm -f "$checks_tmp"
  fi
  rm -f "$checks_err"
fi

artifact_job() {
  case "$1" in
    go-coverage|go-test-results) echo "go-test" ;;
    web-coverage|web-test-results) echo "web-test" ;;
    e2e-results|viewer-screenshots) echo "e2e" ;;
    dogfood-config|report-config|candidate-tools) echo "build" ;;
    candidate-viewer) echo "web" ;;
    *) echo "" ;;
  esac
}

job_succeeded() {
  local job="$1"
  [[ -f "${out_dir}/jobs.json" ]] || return 1
  jq -e --arg name "$job" \
    '[(.jobs // [])[] | select(.name == $name and .conclusion == "success")] | length > 0' \
    "${out_dir}/jobs.json" >/dev/null 2>&1
}

artifact_available() {
  local name="$1" job
  [[ -f "${out_dir}/artifacts.json" ]] || return 1
  job="$(artifact_job "$name")"
  if [[ -n "$job" ]] && ! job_succeeded "$job"; then
    return 1
  fi
  jq -e --arg name "$name" \
    '.artifacts[]? | select(.name == $name and (.expired | not))' \
    "${out_dir}/artifacts.json" >/dev/null 2>&1
}

download_artifact() {
  local name="$1" destination="$2"
  if ! artifact_available "$name"; then
    echo "artifact ${name}: unavailable"
    return 1
  fi
  local artifact_id tmp
  artifact_id="$(jq -r --arg name "$name" '[.artifacts[]? | select(.name == $name and (.expired | not)) | .id] | if length == 1 then .[0] | tostring else empty end' "${out_dir}/artifacts.json" 2>/dev/null || true)"
  if [[ ! "$artifact_id" =~ ^[1-9][0-9]*$ ]]; then
    echo "warning: artifact ${name} metadata is ambiguous or missing an immutable id" >&2
    return 1
  fi
  tmp="${out_dir}/.download-${name}"
  rm -rf "$tmp"
  mkdir -p "$tmp/extract"
  if ! download_artifact_zip_bounded "$repo" "$artifact_id" "$tmp/artifact.zip" "$ARCHIVE_MAX_COMPRESSED_BYTES"; then
    echo "warning: failed bounded download of artifact ${name} from run ${run_id}" >&2
    rm -rf "$tmp"
    return 1
  fi
  if ! extract_zip "$tmp/artifact.zip" "$tmp/extract" "artifact ${name}"; then
    echo "warning: rejected unsafe or corrupt artifact ${name} from run ${run_id}" >&2
    rm -rf "$tmp"
    return 1
  fi
  rm -rf "$destination"
  mkdir -p "$destination"
  cp -a "$tmp/extract/." "$destination/"
  rm -rf "$tmp"
  echo "artifact ${name}: downloaded"
  return 0
}

save_single_artifact() {
  local artifact="$1" filename="$2" mapped="$3"
  local tmp="${out_dir}/.artifact-${artifact}"
  rm -rf "$tmp"
  if ! download_artifact "$artifact" "$tmp"; then
    rm -rf "$tmp"
    echo "evidence ${mapped}: unavailable"
    return 0
  fi
  local file
  file="$(find "$tmp" -type f -name "$filename" -print -quit 2>/dev/null || true)"
  if [[ -n "$file" ]]; then
    cp "$file" "${out_dir}/${mapped}"
    echo "evidence ${mapped}: present"
  else
    echo "evidence ${mapped}: unavailable (${filename} missing from ${artifact})"
  fi
  rm -rf "$tmp"
}

save_single_artifact "go-coverage" "coverage.out" "coverage.out"
save_single_artifact "go-test-results" "go-test.json" "go-test.json"
save_single_artifact "web-coverage" "coverage-web.info" "lcov.info"
save_single_artifact "web-test-results" "unit-test-results.json" "web-test.json"
save_single_artifact "e2e-results" "e2e-results.json" "e2e-results.json"
save_single_artifact "dogfood-config" "expected-coverage.json" "expected-coverage.json"

if download_artifact "viewer-screenshots" "${out_dir}/viewer-screenshots"; then
  :
else
  rm -rf "${out_dir}/viewer-screenshots"
fi
if [[ "${SKIP_CANDIDATE_ARTIFACTS:-false}" != "true" ]]; then
  if download_artifact "candidate-tools" "${out_dir}/candidate-tools"; then
    if [[ -f "${out_dir}/candidate-tools/ci-report" ]]; then
      chmod +x "${out_dir}/candidate-tools/ci-report"
    fi
    if [[ -f "${out_dir}/candidate-tools/ci-dogfood" ]]; then
      chmod +x "${out_dir}/candidate-tools/ci-dogfood"
    fi
  else
    rm -rf "${out_dir}/candidate-tools"
  fi
  if ! download_artifact "candidate-viewer" "${out_dir}/candidate-viewer"; then
    rm -rf "${out_dir}/candidate-viewer"
  fi
fi
