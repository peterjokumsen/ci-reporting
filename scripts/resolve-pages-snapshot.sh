#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 4 ]]; then
  echo "Usage: $0 <repository> <current-run-id> <artifact-name> <output-file>" >&2
  exit 2
fi

repo="$1"
current_run_id="$2"
artifact_name="$3"
output="$4"

if [[ ! "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "Invalid repository: $repo" >&2
  exit 2
fi
if [[ ! "$current_run_id" =~ ^[1-9][0-9]*$ ]]; then
  echo "Invalid current run id: $current_run_id" >&2
  exit 2
fi
if [[ ! "$artifact_name" =~ ^[A-Za-z0-9._-]+$ ]]; then
  echo "Invalid artifact name: $artifact_name" >&2
  exit 2
fi
if [[ -z "$output" ]]; then
  echo "Output file path is required." >&2
  exit 2
fi

write_outputs() {
  local status="$1" run_id="$2" artifact_id="$3" created_at="$4" reason="$5"
  {
    echo "snapshot_status=${status}"
    echo "snapshot_run_id=${run_id}"
    echo "snapshot_artifact_id=${artifact_id}"
    echo "snapshot_artifact_name=${artifact_name}"
    echo "snapshot_created_at=${created_at}"
    echo "snapshot_reason=${reason}"
  } >>"$output"
}

valid_timestamp() {
  local value="$1"
  [[ "$value" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || return 1
  local normalized
  normalized="$(date -u -d "$value" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null)" || return 1
  [[ "$normalized" == "$value" ]]
}

found_run=""
found_artifact=""
found_created=""
saw_expired=false
max_pages=5

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT
candidates="${tmp_dir}/runs.tsv"
: >"$candidates"

# Query only the current and legacy trusted dogfood workflow endpoints so
# unrelated workflow runs cannot consume the per-workflow pagination budget.
for workflow in "dogfood.yml" "dogfood-report.yml"; do
  page=1
  while (( page <= max_pages )); do
    error_file="${tmp_dir}/error"
    if ! list="$(gh api "repos/${repo}/actions/workflows/${workflow}/runs?branch=main&per_page=50&page=${page}" 2>"$error_file")"; then
      # The legacy workflow file may no longer exist after the rename; treat a
      # missing legacy workflow endpoint as no historical runs, but fail closed
      # for any other API failure.
      if [[ "$workflow" == "dogfood-report.yml" ]] && grep -q "HTTP 404" "$error_file"; then
        break
      fi
      cat "$error_file" >&2
      echo "Failed to list ${workflow} runs for trusted snapshot resolution." >&2
      exit 1
    fi
    jq -r '.workflow_runs[]? | [(.id | tostring), (.event // "-"), (.conclusion // "-"), (.head_branch // "-"), (.path // "-"), (.run_attempt // "-"), (.repository.full_name // "-"), (.head_repository.full_name // "-"), ((.pull_requests // []) | length | tostring)] | @tsv' <<<"$list" >>"$candidates"
    count="$(jq '.workflow_runs | length' <<<"$list")"
    if (( count < 50 )); then
      break
    fi
    page=$((page + 1))
  done
done

while IFS=$'\t' read -r id event conclusion head_branch workflow_path run_attempt repository head_repository pull_request_count; do
  [[ -n "$id" ]] || continue
  [[ "$id" != "$current_run_id" ]] || continue
  [[ "$head_branch" == "main" ]] || continue
  case "$event" in
    push|schedule|workflow_dispatch|workflow_run) ;;
    *) continue ;;
  esac
  # Require an exact trusted workflow identity. Missing or mismatched paths are
  # rejected, including historical legacy dogfood runs from before the rename.
  case "$workflow_path" in
    ".github/workflows/dogfood.yml"|".github/workflows/dogfood-report.yml") ;;
    *) continue ;;
  esac
  # Preserve source repository provenance when the API provides it.
  if [[ "$repository" != "-" && "$repository" != "$repo" ]]; then
    continue
  fi
  if [[ "$head_repository" != "-" && "$head_repository" != "$repo" ]]; then
    continue
  fi
  # Exclude PR-controlled workflow_run content from trusted publication history.
  if [[ "$event" == "workflow_run" && "$pull_request_count" != "0" ]]; then
    continue
  fi
  # Missing attempt metadata is rejected; never default to attempt 1.
  if [[ ! "$run_attempt" =~ ^[1-9][0-9]*$ ]]; then
    echo "warning: run ${id} is missing a valid run attempt" >&2
    continue
  fi
  # Verify the trusted Pages publication job succeeded in the corresponding
  # attempt and capture its execution window for artifact attempt binding.
  # This is independent of unrelated lane failures in the overall run.
  if ! jobs="$(gh api "repos/${repo}/actions/runs/${id}/attempts/${run_attempt}/jobs?per_page=100" 2>/dev/null)"; then
    echo "warning: unable to verify publish-pages job for run ${id} attempt ${run_attempt}" >&2
    continue
  fi
  job_info="$(jq -r --arg attempt "$run_attempt" '
    [(.jobs // [])[] | select(.name == "publish-pages" and .conclusion == "success" and ((.run_attempt == null) or (.run_attempt == ($attempt | tonumber))))][0]
    | if . == null then empty else [(.started_at // ""), (.completed_at // "")] | @tsv end
  ' <<<"$jobs")"
  if [[ -z "$job_info" ]]; then
    echo "Skipping run ${id} attempt ${run_attempt}: publish-pages job did not succeed." >&2
    continue
  fi
  IFS=$'\t' read -r job_started job_completed <<<"$job_info"
  if ! valid_timestamp "$job_started" || ! valid_timestamp "$job_completed"; then
    echo "Skipping run ${id} attempt ${run_attempt}: publish-pages job timestamps are missing or invalid." >&2
    continue
  fi
  if [[ "$job_started" > "$job_completed" ]]; then
    echo "Skipping run ${id} attempt ${run_attempt}: publish-pages job timestamps are inconsistent." >&2
    continue
  fi
  # Do not require overall workflow run success: an unrelated dogfood lane may
  # fail while publish-pages still uploaded a valid trusted snapshot artifact.
  if ! artifacts="$(gh api "repos/${repo}/actions/runs/${id}/artifacts?per_page=100")"; then
    echo "warning: unable to read artifacts for trusted run ${id}" >&2
    continue
  fi
  if jq -e --arg name "$artifact_name" --arg run_id "$id" \
    '.artifacts[]? | select(.name == $name and ((.workflow_run.id // ($run_id | tonumber)) == ($run_id | tonumber)) and .expired == true)' \
    <<<"$artifacts" >/dev/null 2>&1; then
    saw_expired=true
  fi
  # Bind the artifact to the exact run attempt by requiring its immutable run ID
  # and creation timestamp within the publish-pages job window for that attempt.
  bound_artifacts="$(jq -r --arg name "$artifact_name" --arg run_id "$id" --arg started "$job_started" --arg completed "$job_completed" '
    .artifacts[]?
    | select(.name == $name and ((.workflow_run.id // ($run_id | tonumber)) == ($run_id | tonumber)))
    | select(.expired | not)
    | select((.created_at // "") != "" and .created_at >= $started and .created_at <= $completed)
    | [(.id | tostring), (.created_at // "")] | @tsv
  ' <<<"$artifacts")"
  while IFS=$'\t' read -r artifact_id created_at; do
    [[ -n "$artifact_id" ]] || continue
    if ! valid_timestamp "$created_at"; then
      continue
    fi
    found_run="$id"
    found_artifact="$artifact_id"
    found_created="$created_at"
    break 2
  done <<<"$bound_artifacts"
done < <(sort -t $'\t' -k1,1nr "$candidates" | awk -F $'\t' '!seen[$1]++')

if [[ -n "$found_run" && -n "$found_artifact" ]]; then
  write_outputs "found" "$found_run" "$found_artifact" "$found_created" "trusted-snapshot-found"
  echo "Trusted Pages snapshot artifact ${artifact_name} found in run ${found_run} (artifact ${found_artifact})."
  exit 0
fi

reason="no-snapshot"
if [[ "$saw_expired" == "true" ]]; then
  reason="expired-snapshot"
fi
write_outputs "none" "" "" "" "$reason"
echo "No restorable trusted Pages snapshot artifact found (${reason}); deployment will start from an empty site snapshot."
