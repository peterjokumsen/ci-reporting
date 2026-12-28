#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "Usage: $0 <output-file> <repository>" >&2
  exit 2
fi

output="$1"
repo="$2"
if [[ -z "$output" || ! "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "Output file and a valid repository owner/name are required." >&2
  exit 2
fi
if [[ ! "${RUN_ID:-}" =~ ^[1-9][0-9]*$ || ! "${RUN_ATTEMPT:-}" =~ ^[1-9][0-9]*$ ]]; then
  echo "RUN_ID and RUN_ATTEMPT must be positive integers." >&2
  exit 1
fi
if [[ ! "${HEAD_SHA:-}" =~ ^[0-9a-f]{40}$ ]]; then
  echo "HEAD_SHA must be a 40-character lowercase commit SHA." >&2
  exit 1
fi

pr_json="null"
if [[ -n "${PR_NUMBER:-}" ]]; then
  if [[ ! "$PR_NUMBER" =~ ^[1-9][0-9]*$ ]]; then
    echo "PR_NUMBER must be a positive integer when provided." >&2
    exit 1
  fi
  pr_json="$PR_NUMBER"
fi
lane="${LANE:-source}"
if [[ "$lane" != "source" && "$lane" != "released" ]]; then
  echo "LANE must be source or released." >&2
  exit 1
fi
release_tag="${RELEASE_TAG:-}"
if [[ "$lane" == "released" && -z "$release_tag" ]]; then
  echo "RELEASE_TAG is required for the released lane." >&2
  exit 1
fi
mkdir -p "$(dirname "$output")"
jq -n \
  --arg repository "$repo" \
  --arg event "${EVENT:-}" \
  --arg ref "${HEAD_REF:-}" \
  --arg headSha "$HEAD_SHA" \
  --arg baseRef "${BASE_REF:-}" \
  --arg baseSha "${BASE_SHA:-}" \
  --argjson pullRequest "$pr_json" \
  --arg workflow "ci" \
  --argjson runId "$RUN_ID" \
  --argjson attempt "$RUN_ATTEMPT" \
  --arg runUrl "${RUN_URL:-}" \
  --arg conclusion "${CONCLUSION:-}" \
  --arg lane "$lane" \
  --arg releaseTag "$release_tag" \
  '{
    repository: $repository,
    event: $event,
    ref: $ref,
    headSha: $headSha,
    baseRef: $baseRef,
    baseSha: $baseSha,
    pullRequest: $pullRequest,
    workflow: $workflow,
    runId: $runId,
    attempt: $attempt,
    runUrl: $runUrl,
    conclusion: $conclusion,
    lane: $lane
  } + (if $lane == "released" then {releaseTag: $releaseTag} else {} end)' > "$output"
