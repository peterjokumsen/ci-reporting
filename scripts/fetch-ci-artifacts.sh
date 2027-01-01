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

metadata_attempts="${ARTIFACT_METADATA_ATTEMPTS:-6}"
metadata_interval="${ARTIFACT_METADATA_INTERVAL:-2}"
if [[ ! "$metadata_attempts" =~ ^[1-9][0-9]*$ ]] || ((metadata_attempts > 20)); then
  echo "ARTIFACT_METADATA_ATTEMPTS must be between 1 and 20." >&2
  exit 2
fi
if [[ ! "$metadata_interval" =~ ^[0-9]+$ ]] || ((metadata_interval > 30)); then
  echo "ARTIFACT_METADATA_INTERVAL must be between 0 and 30 seconds." >&2
  exit 2
fi

mkdir -p "$out_dir"
tmp_dir="$(mktemp -d)"
cleanup() {
  rm -rf "$tmp_dir"
  rm -f "${out_dir}/.resolved-artifact.json" "${out_dir}/.artifact-provenance.ndjson"
}
trap cleanup EXIT
jobs_cache_dir="${tmp_dir}/jobs"
mkdir -p "$jobs_cache_dir"
provenance_lines="${tmp_dir}/artifact-provenance.ndjson"
: >"$provenance_lines"

redact_errors() {
  sed 's/ghp_[A-Za-z0-9]*/[redacted]/g; s/ghs_[A-Za-z0-9]*/[redacted]/g' "$1" >&2 || true
}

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
    redact_errors "$err"
  fi
  rm -f "$tmp" "$err"
  return 1
}

fetch_paginated_slurp() {
  local url="$1" output="$2" label="$3"
  local raw="${output}.raw" err="${tmp_dir}/${label}.err"
  if ! gh api --paginate --slurp "$url" >"$raw" 2>"$err"; then
    echo "warning: unable to fetch ${label} from ${url}" >&2
    [[ ! -s "$err" ]] || redact_errors "$err"
    rm -f "$raw" "$err"
    return 1
  fi
  if ! jq -e 'type == "array"' "$raw" >/dev/null 2>&1; then
    echo "warning: ${label} metadata is malformed" >&2
    rm -f "$raw" "$err"
    return 1
  fi
  mv "$raw" "$output"
  rm -f "$err"
  return 0
}

valid_timestamp() {
  local value="$1"
  [[ "$value" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || return 1
  local normalized
  normalized="$(date -u -d "$value" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null)" || return 1
  [[ "$normalized" == "$value" ]]
}

fetch_jobs_for_attempt() {
  local requested_attempt="$1"
  local target="${jobs_cache_dir}/${requested_attempt}.json"
  if [[ -f "$target" ]]; then
    return 0
  fi
  local raw="${jobs_cache_dir}/${requested_attempt}.raw"
  local err="${jobs_cache_dir}/${requested_attempt}.err"
  if ! gh api --paginate --slurp \
    "repos/${repo}/actions/runs/${run_id}/attempts/${requested_attempt}/jobs?per_page=100" >"$raw" 2>"$err"; then
    echo "warning: unable to fetch jobs for run ${run_id} attempt ${requested_attempt}" >&2
    [[ ! -s "$err" ]] || redact_errors "$err"
    rm -f "$raw" "$err"
    return 1
  fi
  if ! jq '{jobs: (if type == "array" then (map(.jobs // []) | add // []) else (.jobs // []) end)}' \
    "$raw" >"$target" 2>/dev/null; then
    echo "warning: jobs metadata for run ${run_id} attempt ${requested_attempt} is malformed" >&2
    rm -f "$raw" "$err" "$target"
    return 1
  fi
  rm -f "$raw" "$err"
  return 0
}

if ! fetch_json "run.json" "repos/${repo}/actions/runs/${run_id}/attempts/${attempt}"; then
  echo "Failed to fetch source run metadata for run ${run_id} attempt ${attempt}." >&2
  exit 1
fi
# The run metadata is required; the remaining API evidence is best-effort so
# failed, cancelled or partially available runs still produce a truthful report.
if fetch_jobs_for_attempt "$attempt"; then
  cp "${jobs_cache_dir}/${attempt}.json" "${out_dir}/jobs.json"
fi

fetch_artifacts() {
  local raw tmp
  raw="${tmp_dir}/artifacts.pages.json"
  tmp="${out_dir}/artifacts.json.tmp"
  if ! fetch_paginated_slurp \
    "repos/${repo}/actions/runs/${run_id}/artifacts?per_page=100" "$raw" "artifacts"; then
    rm -f "$tmp"
    return 1
  fi
  if ! jq '{artifacts: (map(.artifacts // []) | add // [])}' "$raw" >"$tmp" 2>/dev/null; then
    echo "warning: artifact metadata is malformed" >&2
    rm -f "$raw" "$tmp"
    return 1
  fi
  mv "$tmp" "${out_dir}/artifacts.json"
  rm -f "$raw"
  return 0
}

fetch_artifacts || true

head_sha="$(jq -r '.head_sha // empty' "${out_dir}/run.json")"
if [[ "$head_sha" =~ ^[0-9a-f]{40}$ ]]; then
  checks_tmp="${out_dir}/checks.json.tmp"
  checks_err="${out_dir}/checks.err"
  if gh api --paginate --slurp "repos/${repo}/commits/${head_sha}/check-runs?per_page=100" 2>"$checks_err" |
    jq '{check_runs: (map(.check_runs // []) | add // [])}' >"$checks_tmp"; then
    mv "$checks_tmp" "${out_dir}/checks.json"
  else
    echo "warning: unable to fetch check runs for ${head_sha}" >&2
    rm -f "$checks_tmp"
  fi
  rm -f "$checks_err"
fi

artifact_producer_job() {
  case "$1" in
  dogfood-config | report-config | candidate-tools) printf '%s\n' "build" ;;
  go-coverage | go-test-results) printf '%s\n' "go-test" ;;
  candidate-viewer) printf '%s\n' "web" ;;
  web-coverage | web-test-results) printf '%s\n' "web-test" ;;
  e2e-results | viewer-screenshots) printf '%s\n' "e2e" ;;
  *) return 1 ;;
  esac
}

# Produces verified artifact metadata JSON for a name; sets RESOLVE_RETRYABLE
# and RESOLVE_REASON for diagnostics. Ambiguous, expired or mismatched
# provenance fails closed immediately; only delayed visibility is retried.
resolve_artifact_once() {
  local name="$1"
  RESOLVE_RETRYABLE=false
  RESOLVE_REASON="artifact ${name} could not be verified"
  local producer
  if ! producer="$(artifact_producer_job "$name")"; then
    RESOLVE_REASON="artifact ${name} has no known producer job"
    return 1
  fi
  local current="$attempt"
  while ((current >= 1)); do
    if ! fetch_jobs_for_attempt "$current"; then
      RESOLVE_RETRYABLE=true
      RESOLVE_REASON="producer job metadata for attempt ${current} is unavailable"
      return 1
    fi
    local jobs_file="${jobs_cache_dir}/${current}.json"
    local job_count
    if ! job_count="$(jq -r --arg job "$producer" --argjson attempt "$current" '
      [ (.jobs // [])[]
        | select(.name == $job)
        | select((.run_attempt == null) or (.run_attempt == $attempt)) ] | length
    ' "$jobs_file" 2>/dev/null)"; then
      RESOLVE_REASON="producer job metadata for attempt ${current} is malformed"
      return 1
    fi
    if ((job_count > 1)); then
      RESOLVE_REASON="multiple ${producer} producer jobs found in attempt ${current}"
      return 1
    fi
    if ((job_count == 0)); then
      current=$((current - 1))
      continue
    fi
    local job_json job_conclusion job_id job_started job_completed
    job_json="$(jq -c --arg job "$producer" --argjson attempt "$current" '
      [ (.jobs // [])[]
        | select(.name == $job)
        | select((.run_attempt == null) or (.run_attempt == $attempt)) ][0]
    ' "$jobs_file")" || {
      RESOLVE_REASON="producer job metadata for attempt ${current} is malformed"
      return 1
    }
    job_conclusion="$(jq -r '.conclusion // empty' <<<"$job_json")"
    if [[ "$job_conclusion" != "success" ]]; then
      if [[ "$job_conclusion" == "skipped" ]]; then
        current=$((current - 1))
        continue
      fi
      RESOLVE_REASON="producer job ${producer} in attempt ${current} concluded ${job_conclusion:-unknown}"
      return 1
    fi
    job_id="$(jq -r '.id // empty' <<<"$job_json")"
    job_started="$(jq -r '.started_at // empty' <<<"$job_json")"
    job_completed="$(jq -r '.completed_at // empty' <<<"$job_json")"
    if [[ ! "$job_id" =~ ^[1-9][0-9]*$ ]] ||
      ! valid_timestamp "$job_started" ||
      ! valid_timestamp "$job_completed" ||
      [[ "$job_started" > "$job_completed" ]]; then
      RESOLVE_REASON="producer job ${producer} in attempt ${current} has invalid metadata"
      return 1
    fi
    if [[ ! -f "${out_dir}/artifacts.json" ]]; then
      RESOLVE_RETRYABLE=true
      RESOLVE_REASON="artifact metadata is not yet available"
      return 1
    fi
    local window_json match_count active_count expired_count
    if ! window_json="$(jq -c --arg name "$name" --argjson run "$run_id" \
      --arg started "$job_started" --arg completed "$job_completed" '
      [ .artifacts[]?
        | select(.name == $name)
        | select(.workflow_run.id == $run)
        | select((.created_at // "") | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$"))
        | select(.created_at >= $started and .created_at <= $completed)
      ] as $windowed
      | {matches: $windowed, active: [$windowed[] | select(.expired == false)]}
    ' "${out_dir}/artifacts.json" 2>/dev/null)"; then
      RESOLVE_REASON="artifact metadata for ${name} is malformed"
      return 1
    fi
    match_count="$(jq -r '.matches | length' <<<"$window_json")"
    active_count="$(jq -r '.active | length' <<<"$window_json")"
    expired_count=$((match_count - active_count))
    if ((active_count > 1)); then
      RESOLVE_REASON="multiple active ${name} artifacts matched producer job ${producer} attempt ${current}"
      return 1
    fi
    if ((active_count == 0 && expired_count > 0)); then
      RESOLVE_REASON="artifact ${name} for producer job ${producer} attempt ${current} is expired"
      return 1
    fi
    if ((active_count == 0)); then
      local mismatched
      if mismatched="$(jq -r --arg name "$name" --argjson run "$run_id" '
        [ .artifacts[]?
          | select(.name == $name)
          | select((.workflow_run.id // 0) != $run) ] | length
      ' "${out_dir}/artifacts.json" 2>/dev/null)" && ((mismatched > 0)); then
        RESOLVE_REASON="artifact ${name} metadata does not match source run ${run_id}"
        return 1
      fi
      RESOLVE_RETRYABLE=true
      RESOLVE_REASON="artifact ${name} from producer job ${producer} attempt ${current} is not yet visible"
      return 1
    fi
    local artifact_id artifact_name artifact_created size
    artifact_id="$(jq -r '.active[0].id // empty' <<<"$window_json")"
    artifact_name="$(jq -r '.active[0].name // empty' <<<"$window_json")"
    artifact_created="$(jq -r '.active[0].created_at // empty' <<<"$window_json")"
    size="$(jq -r '.active[0].size_in_bytes // empty' <<<"$window_json")"
    if [[ ! "$artifact_id" =~ ^[1-9][0-9]*$ ]] ||
      [[ "$artifact_name" != "$name" ]] ||
      ! valid_timestamp "$artifact_created" ||
      [[ ! "$size" =~ ^[1-9][0-9]*$ ]]; then
      RESOLVE_REASON="artifact ${name} metadata is incomplete or invalid"
      return 1
    fi
    jq -n \
      --arg name "$artifact_name" \
      --arg id "$artifact_id" \
      --arg runId "$run_id" \
      --arg attempt "$current" \
      --arg producerJob "$producer" \
      --arg producerJobId "$job_id" \
      --arg producerStartedAt "$job_started" \
      --arg producerCompletedAt "$job_completed" \
      --arg createdAt "$artifact_created" \
      --arg sizeBytes "$size" \
      '{
        name: $name,
        id: ($id | tonumber),
        runId: ($runId | tonumber),
        attempt: ($attempt | tonumber),
        producerJob: $producerJob,
        producerJobId: ($producerJobId | tonumber),
        producerStartedAt: $producerStartedAt,
        producerCompletedAt: $producerCompletedAt,
        createdAt: $createdAt,
        sizeBytes: ($sizeBytes | tonumber)
      }' >"${out_dir}/.resolved-artifact.json"
    return 0
  done
  RESOLVE_REASON="no successful ${producer} producer job was found for ${name} through attempt ${attempt}"
  return 1
}

resolve_artifact_metadata() {
  local name="$1" try
  for ((try = 1; try <= metadata_attempts; try++)); do
    if [[ ! -f "${out_dir}/artifacts.json" ]]; then
      fetch_artifacts || true
    fi
    if resolve_artifact_once "$name"; then
      return 0
    fi
    if [[ "$RESOLVE_RETRYABLE" != "true" ]]; then
      return 1
    fi
    if ((try < metadata_attempts)); then
      sleep "$metadata_interval"
      rm -f "${out_dir}/artifacts.json"
    fi
  done
  return 1
}

download_artifact() {
  local name="$1" destination="$2"
  rm -f "${out_dir}/.resolved-artifact.json"
  if ! resolve_artifact_metadata "$name"; then
    echo "artifact ${name}: unavailable (${RESOLVE_REASON})"
    return 1
  fi
  local metadata artifact_id tmp
  metadata="$(cat "${out_dir}/.resolved-artifact.json")"
  artifact_id="$(jq -r '.id // empty' <<<"$metadata")"
  if [[ ! "$artifact_id" =~ ^[1-9][0-9]*$ ]]; then
    echo "artifact ${name}: unavailable (invalid immutable artifact id)"
    return 1
  fi
  tmp="${tmp_dir}/download-${name}"
  rm -rf "$tmp"
  mkdir -p "$tmp/extract"
  if ! download_artifact_zip_bounded "$repo" "$artifact_id" "$tmp/artifact.zip" "$ARCHIVE_MAX_COMPRESSED_BYTES"; then
    echo "warning: failed bounded download of artifact ${name} (${artifact_id}) from run ${run_id}" >&2
    rm -rf "$tmp"
    return 1
  fi
  if ! extract_zip "$tmp/artifact.zip" "$tmp/extract" "artifact ${name}"; then
    echo "warning: rejected unsafe or corrupt artifact ${name} (${artifact_id}) from run ${run_id}" >&2
    rm -rf "$tmp"
    return 1
  fi
  rm -rf "$destination"
  mkdir -p "$destination"
  cp -a "$tmp/extract/." "$destination/"
  rm -rf "$tmp"
  printf '%s\n' "$metadata" >>"$provenance_lines"
  echo "artifact ${name}: downloaded ($(jq -r '.id | tostring' <<<"$metadata"), attempt $(jq -r '.attempt | tostring' <<<"$metadata"), job $(jq -r '.producerJob' <<<"$metadata"))"
  return 0
}

save_single_artifact() {
  local artifact="$1" filename="$2" mapped="$3"
  local tmp="${tmp_dir}/artifact-${artifact}"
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

if [[ -s "$provenance_lines" ]]; then
  jq -s '{artifacts: .}' "$provenance_lines" >"${out_dir}/artifact-provenance.json"
else
  printf '{"artifacts":[]}\n' >"${out_dir}/artifact-provenance.json"
fi
