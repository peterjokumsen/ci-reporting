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

found_run=""
found_artifact=""
found_created=""
saw_expired=false
max_pages=5
page=1
while (( page <= max_pages )); do
  if ! list="$(gh api "repos/${repo}/actions/runs?branch=main&per_page=50&page=${page}")"; then
    echo "Failed to list workflow runs for trusted snapshot resolution." >&2
    exit 1
  fi
  while IFS=$'\t' read -r id event conclusion head_branch workflow_path; do
    [[ -n "$id" ]] || continue
    [[ "$id" != "$current_run_id" ]] || continue
    [[ "$conclusion" == "success" && "$head_branch" == "main" ]] || continue
    case "$event" in
      push|schedule|workflow_dispatch) ;;
      *) continue ;;
    esac
    if [[ -n "$workflow_path" && "$workflow_path" != ".github/workflows/dogfood.yml" && "$workflow_path" != ".github/workflows/dogfood-report.yml" ]]; then
      continue
    fi
    if ! artifacts="$(gh api "repos/${repo}/actions/runs/${id}/artifacts?per_page=100")"; then
      echo "warning: unable to read artifacts for trusted run ${id}" >&2
      continue
    fi
    if jq -e --arg name "$artifact_name" \
      '.artifacts[]? | select(.name == $name and .expired == true)' \
      <<<"$artifacts" >/dev/null 2>&1; then
      saw_expired=true
    fi
    while IFS=$'\t' read -r artifact_id created_at; do
      [[ -n "$artifact_id" ]] || continue
      found_run="$id"
      found_artifact="$artifact_id"
      found_created="$created_at"
      break 2
    done < <(jq -r --arg name "$artifact_name" \
      '.artifacts[]? | select(.name == $name and (.expired | not)) | [(.id | tostring), (.created_at // "")] | @tsv' \
      <<<"$artifacts")
  done < <(jq -r '.workflow_runs[]? | [(.id | tostring), (.event // ""), (.conclusion // ""), (.head_branch // ""), (.path // "")] | @tsv' <<<"$list")
  count="$(jq '.workflow_runs | length' <<<"$list")"
  if (( count < 50 )); then
    break
  fi
  page=$((page + 1))
done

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
