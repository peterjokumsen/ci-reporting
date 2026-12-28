#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 4 ]]; then
  echo "Usage: $0 <event-name> <input-run-id> <input-run-attempt> <repository>" >&2
  exit 2
fi

event_name="$1"
input_run_id="$2"
input_run_attempt="$3"
repo="$4"

if [[ ! "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "Invalid repository: $repo" >&2
  exit 1
fi

run_json=""
if [[ "$event_name" == "workflow_run" ]]; then
  if [[ -z "${WORKFLOW_RUN_JSON:-}" ]]; then
    echo "WORKFLOW_RUN_JSON is required for workflow_run events." >&2
    exit 1
  fi
  run_json="$WORKFLOW_RUN_JSON"
elif [[ "$event_name" == "workflow_dispatch" ]]; then
  if [[ ! "$input_run_id" =~ ^[1-9][0-9]*$ ]]; then
    echo "workflow_dispatch requires a positive run_id input (received: $input_run_id)." >&2
    exit 1
  fi
  path="repos/${repo}/actions/runs/${input_run_id}"
  if [[ -n "$input_run_attempt" ]]; then
    if [[ ! "$input_run_attempt" =~ ^[1-9][0-9]*$ ]]; then
      echo "run_attempt must be a positive integer when provided." >&2
      exit 1
    fi
    path="${path}/attempts/${input_run_attempt}"
  fi
  if ! run_json="$(gh api "$path")"; then
    echo "Failed to read CI workflow run ${input_run_id} from ${repo}." >&2
    exit 1
  fi
elif [[ "$event_name" == "schedule" ]]; then
  if ! runs_json="$(gh api "repos/${repo}/actions/workflows/ci.yml/runs?branch=main&event=push&status=success&per_page=1")"; then
    echo "Failed to resolve the latest successful main CI run for the scheduled report." >&2
    exit 1
  fi
  run_json="$(jq -c '.workflow_runs[0] // empty' <<<"$runs_json")"
  if [[ -z "$run_json" ]]; then
    echo "No successful main CI run was available for the scheduled report." >&2
    exit 1
  fi
else
  echo "Unsupported event for source resolution: ${event_name}" >&2
  exit 1
fi

run_id="$(jq -r '.id // empty' <<<"$run_json")"
attempt="$(jq -r '.run_attempt // 1' <<<"$run_json")"
head_sha="$(jq -r '.head_sha // empty' <<<"$run_json")"
head_ref="$(jq -r '.head_branch // empty' <<<"$run_json")"
event="$(jq -r '.event // empty' <<<"$run_json")"
conclusion="$(jq -r '.conclusion // empty' <<<"$run_json")"
run_url="$(jq -r '.html_url // empty' <<<"$run_json")"
pr_number="$(jq -r '(.pull_requests // [])[0].number // empty' <<<"$run_json")"
base_ref="$(jq -r '(.pull_requests // [])[0].base.ref // empty' <<<"$run_json")"
base_sha="$(jq -r '(.pull_requests // [])[0].base.sha // empty' <<<"$run_json")"
if [[ -z "$base_ref" && "$event" == "push" ]]; then
  base_ref="$head_ref"
  base_sha="$head_sha"
fi

if [[ ! "$run_id" =~ ^[1-9][0-9]*$ ]]; then
  echo "Source run metadata is missing a positive id." >&2
  exit 1
fi
if [[ ! "$attempt" =~ ^[1-9][0-9]*$ ]]; then
  echo "Source run metadata is missing a valid attempt number." >&2
  exit 1
fi
if [[ ! "$head_sha" =~ ^[0-9a-f]{40}$ ]]; then
  echo "Source run metadata is missing a valid commit SHA." >&2
  exit 1
fi
trusted=false
if [[ "$event" == "push" && "$head_ref" == "main" ]]; then
  trusted=true
fi
if [[ -n "$pr_number" && ! "$pr_number" =~ ^[1-9][0-9]*$ ]]; then
  echo "Source run metadata has an invalid pull request number: $pr_number" >&2
  exit 1
fi

cat <<EOF
run_id=${run_id}
run_attempt=${attempt}
head_sha=${head_sha}
head_ref=${head_ref}
event=${event}
pr_number=${pr_number}
trusted=${trusted}
conclusion=${conclusion}
run_url=${run_url}
base_ref=${base_ref}
base_sha=${base_sha}
EOF
