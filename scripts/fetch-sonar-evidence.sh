#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 4 ]]; then
  echo "Usage: $0 <output-dir> <project-key> <branch> <pr-number>" >&2
  exit 2
fi

out_dir="$1"
project_key="$2"
branch="$3"
pr_number="$4"

if [[ -z "$out_dir" || -z "$project_key" ]]; then
  echo "Output directory and project key are required." >&2
  exit 2
fi
if [[ ! "$project_key" =~ ^[A-Za-z0-9_.:-]+$ ]]; then
  echo "Invalid Sonar project key: $project_key" >&2
  exit 2
fi
if [[ -n "$pr_number" && ! "$pr_number" =~ ^[1-9][0-9]*$ ]]; then
  echo "Invalid pull request number: $pr_number" >&2
  exit 2
fi
mkdir -p "$out_dir"

fetch() {
  local target="$1"
  shift
  local tmp="${target}.tmp"
  local err="${target}.err"
  if curl -fsS --max-time 30 --retry 2 --retry-delay 1 --retry-max-time 20 "$@" -o "$tmp" 2>"$err"; then
    mv "$tmp" "$target"
    rm -f "$err"
    echo "sonar evidence ${target}: present"
  else
    echo "warning: SonarCloud evidence unavailable for ${target}" >&2
    rm -f "$tmp"
    if [[ -s "$err" ]]; then
      sed 's/token[^ ]*/token=[redacted]/Ig' "$err" >&2 || true
    fi
    rm -f "$err"
  fi
}

gate_args=(--get "https://sonarcloud.io/api/qualitygates/project_status" --data-urlencode "projectKey=${project_key}")
analyses_args=(--get "https://sonarcloud.io/api/project_analyses/search" --data-urlencode "project=${project_key}" --data-urlencode "ps=1")
if [[ -n "$pr_number" ]]; then
  gate_args+=(--data-urlencode "pullRequest=${pr_number}")
  analyses_args+=(--data-urlencode "pullRequest=${pr_number}")
elif [[ -n "$branch" ]]; then
  gate_args+=(--data-urlencode "branch=${branch}")
  analyses_args+=(--data-urlencode "branch=${branch}")
fi

fetch "${out_dir}/sonar-gate.json" "${gate_args[@]}"
fetch "${out_dir}/sonar-analyses.json" "${analyses_args[@]}"
if [[ -n "$pr_number" ]]; then
  fetch "${out_dir}/sonar-pull-requests.json" \
    --get "https://sonarcloud.io/api/project_pull_requests/list" \
    --data-urlencode "project=${project_key}"
fi
