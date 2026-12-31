#!/usr/bin/env bash
# Shared hardened archive download/validation/extraction helpers used by release
# scripts and consumer workflows. Requires bash, gh, jq, tar, unzip and coreutils.
set -euo pipefail

: "${ARCHIVE_MAX_ENTRIES:=10000}"
: "${ARCHIVE_MAX_ENTRY_BYTES:=134217728}"
: "${ARCHIVE_MAX_TOTAL_BYTES:=268435456}"
: "${ARCHIVE_MAX_COMPRESSED_BYTES:=314572800}"
: "${ARCHIVE_MAX_DECOMPRESSED_BYTES:=335544320}"

redact_sensitive_text() {
  sed -E \
    -e 's/(gh[pousr]_[A-Za-z0-9_]{8,})/[redacted]/g' \
    -e 's/(github_pat_[A-Za-z0-9_]{8,})/[redacted]/g' \
    -e 's/(https?:\/\/[^[:space:]"'"'"'<>?#]+)\?[^[:space:]"'"'"'<>]*/\1?[redacted]/g'
}

redact_sensitive_file() {
  local file="$1"
  if [[ -s "$file" ]]; then
    redact_sensitive_text < "$file" >&2
  fi
}

download_bounded() {
  local limit="$1" destination="$2"
  shift 2
  local error_file="${destination}.download.err" statuses=() producer_status limiter_status size
  rm -f "$destination" "$error_file"
  set +e
  "$@" 2>"$error_file" | head -c $((limit + 1)) > "$destination"
  statuses=("${PIPESTATUS[@]}")
  set -e
  producer_status="${statuses[0]:-1}"
  limiter_status="${statuses[1]:-1}"
  size="$(wc -c < "$destination" 2>/dev/null || echo 0)"
  if (( size > limit )); then
    echo "download exceeds the ${limit} byte limit" >&2
    rm -f "$destination" "$error_file"
    return 1
  fi
  if (( producer_status != 0 )); then
    redact_sensitive_file "$error_file"
    echo "download failed (exit ${producer_status})" >&2
    rm -f "$destination" "$error_file"
    return 1
  fi
  if (( limiter_status != 0 )); then
    echo "bounded download writer failed" >&2
    rm -f "$destination" "$error_file"
    return 1
  fi
  rm -f "$error_file"
  return 0
}

download_artifact_zip_bounded() {
  local repository="$1" artifact_id="$2" destination="$3" limit="${4:-$ARCHIVE_MAX_COMPRESSED_BYTES}"
  if [[ ! "$artifact_id" =~ ^[1-9][0-9]*$ ]]; then
    echo "Invalid artifact id: $artifact_id" >&2
    return 1
  fi
  download_bounded "$limit" "$destination" gh api "repos/${repository}/actions/artifacts/${artifact_id}/zip"
}

download_release_asset_bounded() {
  local repository="$1" asset_id="$2" destination="$3" limit="${4:-$ARCHIVE_MAX_COMPRESSED_BYTES}"
  if [[ ! "$asset_id" =~ ^[1-9][0-9]*$ ]]; then
    echo "Invalid release asset id: $asset_id" >&2
    return 1
  fi
  download_bounded "$limit" "$destination" \
    gh api -H "Accept: application/octet-stream" "repos/${repository}/releases/assets/${asset_id}"
}

resolve_github_ref_commit() {
  local repo="$1" ref="$2" endpoint json object_type object_sha depth=0
  case "$ref" in
    refs/tags/*) endpoint="repos/${repo}/git/ref/tags/${ref#refs/tags/}" ;;
    refs/heads/*) endpoint="repos/${repo}/git/ref/heads/${ref#refs/heads/}" ;;
    v[0-9]*) endpoint="repos/${repo}/git/ref/tags/${ref}" ;;
    *) echo "Unsupported GitHub ref: ${ref}" >&2; return 1 ;;
  esac
  json="$(gh api "$endpoint")" || return 1
  if ! jq -e --arg ref "$ref" '(.ref == $ref or (.ref == ("refs/tags/" + ($ref | ltrimstr("refs/tags/"))))) and (.object.type | type == "string") and (.object.sha | type == "string")' <<<"$json" >/dev/null; then
    # Plain tag refs resolve through refs/tags/<tag>; accept exact match for that form too.
    if [[ "$ref" == v[0-9]* ]]; then
      if ! jq -e --arg expected "refs/tags/${ref}" '.ref == $expected and (.object.type | type == "string") and (.object.sha | type == "string")' <<<"$json" >/dev/null; then
        echo "GitHub ref ${ref} metadata is invalid." >&2
        return 1
      fi
    else
      echo "GitHub ref ${ref} metadata is invalid." >&2
      return 1
    fi
  fi
  object_type="$(jq -r '.object.type' <<<"$json")"
  object_sha="$(jq -r '.object.sha' <<<"$json")"
  while [[ "$object_type" == "tag" ]]; do
    depth=$((depth + 1))
    if (( depth > 10 )) || [[ ! "$object_sha" =~ ^[0-9a-f]{40}$ ]]; then
      echo "GitHub ref ${ref} has invalid annotated tag metadata." >&2
      return 1
    fi
    json="$(gh api "repos/${repo}/git/tags/${object_sha}")" || return 1
    object_type="$(jq -r '.object.type // empty' <<<"$json")"
    object_sha="$(jq -r '.object.sha // empty' <<<"$json")"
  done
  if [[ "$object_type" != "commit" || ! "$object_sha" =~ ^[0-9a-f]{40}$ ]]; then
    echo "GitHub ref ${ref} does not resolve to a commit SHA." >&2
    return 1
  fi
  printf '%s\n' "$object_sha"
}

release_legacy_asset_names() {
  local tag="$1"
  jq -cn --arg tag "$tag" '[
    "ci-report-viewer-\($tag).tar.gz",
    "ci-report-viewer-\($tag).tar.gz.sha256",
    "ci-report-cli-\($tag)-linux-amd64.tar.gz",
    "ci-report-cli-\($tag)-linux-amd64.tar.gz.sha256"
  ] | sort'
}

release_asset_names() {
  local tag="$1" platform
  local names=(
    "ci-report-viewer-${tag}.tar.gz"
    "ci-report-viewer-${tag}.tar.gz.sha256"
    "ci-report-cli-${tag}-linux-amd64.tar.gz"
    "ci-report-cli-${tag}-linux-amd64.tar.gz.sha256"
  )
  for platform in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64; do
    names+=("sonar-local-${tag}-${platform}.tar.gz" "sonar-local-${tag}-${platform}.tar.gz.sha256")
  done
  printf '%s\n' "${names[@]}" | jq -R . | jq -s 'sort'
}

release_asset_names_for_contract() {
  local tag="$1" contract="$2"
  case "$contract" in
    legacy) release_legacy_asset_names "$tag" ;;
    standalone) release_asset_names "$tag" ;;
    *)
      echo "Unsupported release asset contract: $contract" >&2
      return 1
      ;;
  esac
}

sonar_local_platforms() {
  printf '%s\n' linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64
}

# Derive the release asset contract from the verified immutable source commit.
# The standalone packaging script exists only in source commits that implement
# the sonar-local release contract; legacy tags predate it.
resolve_release_asset_contract() {
  local repo="$1" commit="$2" path="scripts/package-sonar-local.sh" response
  if [[ ! "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
    echo "Invalid repository for release asset contract resolution: $repo" >&2
    return 1
  fi
  if [[ ! "$commit" =~ ^[0-9a-f]{40}$ ]]; then
    echo "Invalid commit SHA for release asset contract resolution: $commit" >&2
    return 1
  fi
  if response="$(gh api "repos/${repo}/contents/${path}?ref=${commit}" 2>&1)"; then
    if [[ "$response" == *'"message":"Not Found"'* ]]; then
      printf 'legacy\n'
    else
      printf 'standalone\n'
    fi
    return 0
  fi
  if [[ "$response" == *"HTTP 404"* || "$response" == *"Not Found"* || "$response" == *'"message":"Not Found"'* ]]; then
    printf 'legacy\n'
    return 0
  fi
  printf 'Failed to resolve release asset contract from %s@%s: %s\n' "$repo" "$commit" "$(printf '%s' "$response" | redact_sensitive_text)" >&2
  return 1
}

verify_release_metadata() {
  local tag="$1" metadata="$2" expected_commit="${3:-}" contract="${4:-}"
  local expected_prerelease=false expected_assets legacy_assets explicit
  if [[ "$tag" == *-* ]]; then
    expected_prerelease=true
  fi
  if [[ -n "$contract" ]]; then
    expected_assets="$(release_asset_names_for_contract "$tag" "$contract")" || return 1
    legacy_assets='[]'
    explicit=true
  else
    expected_assets="$(release_asset_names "$tag")"
    legacy_assets="$(release_legacy_asset_names "$tag")"
    explicit=false
  fi
  # GitHub REST release metadata only: numeric immutable release/asset IDs,
  # exact tag commit, uploaded states and positive sizes. GraphQL node IDs are
  # deliberately rejected.
  jq -e --arg tag "$tag" --argjson prerelease "$expected_prerelease" --argjson expected "$expected_assets" --argjson legacy "$legacy_assets" --argjson explicit "$explicit" --arg commit "$expected_commit" '
    ($commit | type == "string" and test("^[0-9a-f]{40}$"))
    and (.id | type == "number" and . == floor and . > 0)
    and .draft == false
    and .tag_name == $tag
    and .prerelease == $prerelease
    and (.target_commitish | type == "string" and test("^[0-9a-fA-F]{40}$")
      and (ascii_downcase == ($commit | ascii_downcase)))
    and ((.html_url // "") | type == "string")
    and ((.assets // []) as $assets
      | (($assets | map(.name) | sort) as $names
        | (if $explicit then
            ($names == $expected and ($assets | length) == ($expected | length))
          else
            (($names == $expected and ($assets | length) == ($expected | length))
              or ($names == $legacy and ($assets | length) == ($legacy | length)))
          end))
      and (($assets | map(.id) | unique | length) == ($assets | length))
      and all($assets[];
        (.id | type == "number" and . == floor and . > 0)
        and (.size | type == "number" and . == floor and . > 0)
        and .state == "uploaded"
        and ((.digest == null) or (.digest == "") or
          (.digest | type == "string" and test("^sha256:[0-9a-f]{64}$")))
      ))
  ' <<<"$metadata" >/dev/null
}

download_release_asset_by_name() {
  local repo="$1" metadata="$2" name="$3" destination="$4"
  local asset_json asset_id expected_size expected_digest actual_size actual_digest
  asset_json="$(jq -ce --arg name "$name" '[.assets[]? | select(.name == $name)] | if length == 1 then .[0] else empty end' <<<"$metadata" 2>/dev/null || true)"
  if [[ -z "$asset_json" ]] || ! jq -e '.id | type == "number" and . == floor and . > 0' <<<"$asset_json" >/dev/null; then
    echo "Release asset ${name} has an invalid or ambiguous immutable numeric asset id." >&2
    return 1
  fi
  asset_id="$(jq -r '.id' <<<"$asset_json")"
  if [[ "$(jq -r '.state // ""' <<<"$asset_json")" != "uploaded" ]]; then
    echo "Release asset ${name} has state $(jq -r '.state // "missing"' <<<"$asset_json"), expected uploaded." >&2
    return 1
  fi
  if ! jq -e '.size | type == "number" and . == floor and . > 0' <<<"$asset_json" >/dev/null; then
    echo "Release asset ${name} has an invalid size." >&2
    return 1
  fi
  expected_size="$(jq -r '.size' <<<"$asset_json")"
  expected_digest="$(jq -r '.digest // empty' <<<"$asset_json")"
  if [[ -n "$expected_digest" && ! "$expected_digest" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    echo "Release asset ${name} has an invalid digest." >&2
    return 1
  fi
  if ! download_release_asset_bounded "$repo" "$asset_id" "$destination" "$ARCHIVE_MAX_COMPRESSED_BYTES"; then
    return 1
  fi
  actual_size="$(wc -c < "$destination" | tr -d ' ')"
  if [[ "$actual_size" != "$expected_size" ]]; then
    echo "Release asset ${name} size mismatch: metadata reports ${expected_size} bytes, downloaded ${actual_size}." >&2
    rm -f "$destination"
    return 1
  fi
  if [[ -n "$expected_digest" ]]; then
    actual_digest="$(sha256sum "$destination" | awk '{print $1}')"
    if [[ "sha256:${actual_digest}" != "$expected_digest" ]]; then
      echo "Release asset ${name} digest mismatch against GitHub metadata." >&2
      rm -f "$destination"
      return 1
    fi
  fi
}

verify_checksum_file() {
  local release_dir="$1" archive="$2"
  local checksum_file="${archive}.sha256"
  if [[ ! -f "$release_dir/$archive" ]]; then
    echo "Missing release asset: $release_dir/$archive" >&2
    return 1
  fi
  if [[ ! -f "$release_dir/$checksum_file" ]]; then
    echo "Missing checksum file: $release_dir/$checksum_file" >&2
    return 1
  fi
  local line expected declared actual
  line="$(tr -d '\r' < "$release_dir/$checksum_file")"
  if [[ -z "$line" ]]; then
    echo "invalid checksum file for ${archive}: checksum file is empty" >&2
    return 1
  fi
  if [[ "$line" == *$'\n'* ]]; then
    echo "invalid checksum file for ${archive}: expected exactly one checksum line" >&2
    return 1
  fi
  local -a fields=()
  read -r -a fields <<< "$line"
  if [[ "${#fields[@]}" -ne 2 ]]; then
    echo "invalid checksum file for ${archive}: expected '<sha256>  <filename>'" >&2
    return 1
  fi
  expected="${fields[0]}"
  declared="${fields[1]#\*}"
  if [[ ! "$expected" =~ ^[0-9a-f]{64}$ ]]; then
    echo "invalid checksum file for ${archive}: invalid SHA-256 digest '${expected}'" >&2
    return 1
  fi
  if [[ "$declared" != "$archive" ]]; then
    echo "invalid checksum file for ${archive}: checksum references ${declared}, expected ${archive}" >&2
    return 1
  fi
  actual="$(sha256sum "$release_dir/$archive" | awk '{print $1}')"
  if [[ "$actual" != "$expected" ]]; then
    echo "checksum mismatch for ${archive}" >&2
    return 1
  fi
  (
    cd "$release_dir"
    sha256sum --status -c "$checksum_file"
  )
}

normalize_archive_path() {
  local raw="$1" path="$1" part
  while [[ "$path" == ./* ]]; do
    path="${path#./}"
  done
  path="${path%/}"
  if [[ -z "$path" || "$path" == "." ]]; then
    printf '%s\n' "."
    return 0
  fi
  if [[ "$path" == /* || "$path" == *\\* || "$path" == *$'\n'* || "$path" == *$'\r'* || "$path" == -* ]]; then
    printf 'unsafe archive path (path traversal or invalid segment): %q\n' "$raw" >&2
    return 1
  fi
  local IFS='/'
  local -a segments=()
  read -r -a segments <<< "$path"
  if [[ "${#segments[@]}" -eq 0 ]]; then
    printf 'unsafe archive path (path traversal or invalid segment): %q\n' "$raw" >&2
    return 1
  fi
  for part in "${segments[@]}"; do
    if [[ -z "$part" || "$part" == "." || "$part" == ".." ]]; then
      printf 'unsafe archive path (path traversal or invalid segment): %q\n' "$raw" >&2
      return 1
    fi
  done
  printf '%s\n' "$path"
}

validate_extracted_tree() {
  local directory="$1" label="$2" entries total
  if find "$directory" -type l -print -quit | grep -q .; then
    echo "${label} archive contains symbolic links" >&2
    return 1
  fi
  if find "$directory" ! -type f ! -type d -print -quit | grep -q .; then
    echo "${label} archive contains non-regular files" >&2
    return 1
  fi
  entries="$(find "$directory" -mindepth 1 | wc -l | tr -d ' ')"
  if (( entries > ARCHIVE_MAX_ENTRIES )); then
    echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} filesystem entries" >&2
    return 1
  fi
  total="$(find "$directory" -type f -printf '%s\n' | awk '{ total += $1 } END { print total + 0 }')"
  if (( total > ARCHIVE_MAX_TOTAL_BYTES )); then
    echo "${label} archive exceeds the ${ARCHIVE_MAX_TOTAL_BYTES} byte extracted size limit" >&2
    return 1
  fi
}

tar_entry_command() {
  local destination="${ARCHIVE_EXTRACT_DESTINATION:?}" state="${ARCHIVE_EXTRACT_STATE:?}"
  local name size type mode normalized target existing_total existing_count next_total
  name="${TAR_FILENAME:-}"
  size="${TAR_SIZE:-}"
  type="${TAR_FILETYPE:-}"
  mode="${TAR_MODE:-0644}"
  if [[ "$type" != "f" ]]; then
    echo "tar archive contains unsupported entry type ${type} for ${name}" >&2
    return 1
  fi
  if [[ ! "$size" =~ ^[0-9]+$ || "$size" -gt "$ARCHIVE_MAX_ENTRY_BYTES" ]]; then
    echo "tar archive entry ${name} has invalid or oversized length ${size}" >&2
    return 1
  fi
  normalized="$(normalize_archive_path "$name")" || return 1
  if [[ "$normalized" == "." ]]; then
    echo "tar archive contains unexpected root file entry" >&2
    return 1
  fi
  read -r existing_total existing_count < "$state"
  existing_total="${existing_total:-0}"
  existing_count="${existing_count:-0}"
  next_total=$((existing_total + size))
  if (( existing_count + 1 > ARCHIVE_MAX_ENTRIES )); then
    echo "tar archive exceeds ${ARCHIVE_MAX_ENTRIES} entries" >&2
    return 1
  fi
  if (( next_total > ARCHIVE_MAX_TOTAL_BYTES )); then
    echo "tar archive exceeds the ${ARCHIVE_MAX_TOTAL_BYTES} byte extracted size limit" >&2
    return 1
  fi
  target="${destination}/${normalized}"
  mkdir -p "$(dirname "$target")"
  head -c $((size + 1)) > "$target"
  local written
  written="$(wc -c < "$target" | tr -d ' ')"
  if (( written != size )); then
    echo "tar archive entry ${name} was truncated or exceeded its declared size" >&2
    return 1
  fi
  local numeric_mode
  numeric_mode=$((8#$mode & 0777))
  chmod "$(printf '%o' "$numeric_mode")" "$target"
  printf '%s %s\n' "$next_total" "$((existing_count + 1))" > "$state"
}

extract_tar_gz() {
  local archive="$1" destination="$2" label="$3"
  local compressed_size self="${BASH_SOURCE[0]}"
  if [[ ! -f "$archive" ]]; then
    echo "Missing ${label} archive: $archive" >&2
    return 1
  fi
  compressed_size="$(wc -c < "$archive" | tr -d ' ')"
  if (( compressed_size > ARCHIVE_MAX_COMPRESSED_BYTES )); then
    echo "${label} archive exceeds compressed size limit" >&2
    return 1
  fi
  (
    local decompressed="" error_file="" names_file="" verbose_file="" state=""
    local statuses=() producer_status limiter_status decompressed_size
    local count=0 normalized_name list="" duplicates name filesystem_entries
    trap 'rm -f "$decompressed" "$error_file" "$names_file" "$verbose_file" "$state"' EXIT
    decompressed="$(mktemp)"
    error_file="$(mktemp)"
    set +e
    gzip -dc "$archive" 2>"$error_file" | head -c $((ARCHIVE_MAX_DECOMPRESSED_BYTES + 1)) > "$decompressed"
    statuses=("${PIPESTATUS[@]}")
    set -e
    producer_status="${statuses[0]:-1}"
    limiter_status="${statuses[1]:-1}"
    decompressed_size="$(wc -c < "$decompressed" | tr -d ' ')"
    if (( decompressed_size > ARCHIVE_MAX_DECOMPRESSED_BYTES )); then
      echo "${label} archive exceeds the ${ARCHIVE_MAX_DECOMPRESSED_BYTES} byte decompressed size limit" >&2
      return 1
    fi
    if (( producer_status != 0 )); then
      redact_sensitive_file "$error_file"
      echo "${label} archive is not a readable tar.gz archive (opening gzip stream failed)" >&2
      return 1
    fi
    if (( limiter_status != 0 )); then
      echo "${label} archive decompression failed" >&2
      return 1
    fi
    names_file="$(mktemp)"
    verbose_file="$(mktemp)"
    set +e
    tar -tf "$decompressed" 2>/dev/null | head -n $((ARCHIVE_MAX_ENTRIES + 1)) > "$names_file"
    statuses=("${PIPESTATUS[@]}")
    set -e
    if (( $(wc -l < "$names_file") > ARCHIVE_MAX_ENTRIES )); then
      echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} entries" >&2
      return 1
    fi
    if (( statuses[0] != 0 )); then
      echo "${label} archive is not a readable tar.gz archive (opening gzip stream failed)" >&2
      return 1
    fi
    while IFS= read -r name; do
      [[ -z "$name" ]] && continue
      count=$((count + 1))
      if (( count > ARCHIVE_MAX_ENTRIES )); then
        echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} entries" >&2
        return 1
      fi
      if ! normalized_name="$(normalize_archive_path "$name")"; then
        return 1
      fi
      list="${list}${normalized_name}"$'\n'
    done < "$names_file"
    duplicates="$(printf '%s' "$list" | sed '/^$/d' | sort | uniq -d | head -n 1)"
    if [[ -n "$duplicates" ]]; then
      echo "${label} archive contains duplicate archive entry: ${duplicates}" >&2
      return 1
    fi
    filesystem_entries="$(printf '%s' "$list" | awk '
      $0 == "" || $0 == "." { next }
      {
        n = split($0, parts, "/")
        path = ""
        for (i = 1; i <= n; i++) {
          path = (i == 1 ? parts[i] : path "/" parts[i])
          if (!(path in seen)) { seen[path] = 1; count++ }
        }
      }
      END { print count + 0 }
    ')"
    if (( filesystem_entries > ARCHIVE_MAX_ENTRIES )); then
      echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} filesystem entries (including implicit parent directories)" >&2
      return 1
    fi
    set +e
    tar -tvf "$decompressed" --numeric-owner 2>/dev/null | head -n $((ARCHIVE_MAX_ENTRIES + 1)) > "$verbose_file"
    statuses=("${PIPESTATUS[@]}")
    set -e
    if (( $(wc -l < "$verbose_file") > ARCHIVE_MAX_ENTRIES )); then
      echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} entries" >&2
      return 1
    fi
    if (( statuses[0] != 0 )); then
      echo "${label} archive listing failed" >&2
      return 1
    fi
    if ! awk -v max_entry="$ARCHIVE_MAX_ENTRY_BYTES" -v max_total="$ARCHIVE_MAX_TOTAL_BYTES" -v max_entries="$ARCHIVE_MAX_ENTRIES" '
      BEGIN { count = 0; total = 0 }
      {
        type = substr($1, 1, 1)
        if (type != "-" && type != "d") {
          printf "archive contains non-regular entry type in %s\n", $1 > "/dev/stderr"
          exit 2
        }
        size = $3
        if (size !~ /^[0-9]+$/ || length(size) > 18) {
          printf "invalid tar entry size %s\n", size > "/dev/stderr"
          exit 3
        }
        count++
        total += size
        if (count > max_entries) {
          printf "tar archive exceeds %d entries\n", max_entries > "/dev/stderr"
          exit 4
        }
        if (size + 0 > max_entry) {
          printf "tar archive entry exceeds %d bytes\n", max_entry > "/dev/stderr"
          exit 5
        }
        if (total > max_total) {
          printf "tar archive exceeds %d bytes total\n", max_total > "/dev/stderr"
          exit 6
        }
      }
    ' "$verbose_file"; then
      echo "${label} archive failed metadata validation" >&2
      return 1
    fi
    if [[ -e "$destination" && -n "$(ls -A "$destination" 2>/dev/null || true)" ]]; then
      echo "${label} extraction destination must be empty: $destination" >&2
      return 1
    fi
    mkdir -p "$destination"
    state="$(mktemp)"
    printf '0 0\n' > "$state"
    if ! ARCHIVE_EXTRACT_DESTINATION="$destination" ARCHIVE_EXTRACT_STATE="$state" \
      tar --no-same-owner --no-same-permissions -xf "$decompressed" -C "$destination" \
        --to-command="bash '$self' _tar-entry"; then
      echo "${label} archive extraction failed" >&2
      return 1
    fi
    validate_extracted_tree "$destination" "$label"
  )
}

escape_unzip_pattern() {
  local value="$1"
  value="${value//\\/\\\\}"
  value="${value//\*/\\*}"
  value="${value//\?/\\?}"
  value="${value//\[/\\[}"
  value="${value//\]/\\]}"
  printf '%s' "$value"
}

extract_zip() {
  local archive="$1" destination="$2" label="$3"
  local compressed_size
  if [[ ! -f "$archive" ]]; then
    echo "Missing ${label} archive: $archive" >&2
    return 1
  fi
  compressed_size="$(wc -c < "$archive" | tr -d ' ')"
  if (( compressed_size > ARCHIVE_MAX_COMPRESSED_BYTES )); then
    echo "${label} archive exceeds compressed size limit" >&2
    return 1
  fi
  (
    local names_file="" meta_file="" error_file="" entry_error_file="" statuses=()
    local name_count
    trap 'rm -f "$names_file" "$meta_file" "$error_file" "$entry_error_file"' EXIT
    names_file="$(mktemp)"
    meta_file="$(mktemp)"
    error_file="$(mktemp)"
    set +e
    unzip -Z1 "$archive" 2>"$error_file" | head -n $((ARCHIVE_MAX_ENTRIES + 1)) > "$names_file"
    statuses=("${PIPESTATUS[@]}")
    set -e
    name_count="$(wc -l < "$names_file" | tr -d ' ')"
    if (( name_count > ARCHIVE_MAX_ENTRIES )); then
      echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} entries" >&2
      return 1
    fi
    if (( statuses[0] != 0 )); then
      redact_sensitive_file "$error_file"
      echo "${label} archive is not a readable zip archive" >&2
      return 1
    fi
    if (( name_count == 0 )); then
      echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} entries (found 0)" >&2
      return 1
    fi
    if unzip -Z -v "$archive" 2>/dev/null | grep -q 'file security status:[[:space:]]*encrypted'; then
      echo "${label} archive contains encrypted entries" >&2
      return 1
    fi
    local names=() meta_lines=() i raw normalized perms size type
    local total=0 count=0 expected_total=0 filesystem_count=0
    declare -A seen_paths=() filesystem_paths=()
    mapfile -t names < "$names_file"
    mapfile -t meta_lines < <(unzip -Z -l "$archive" 2>/dev/null | awk '$1 ~ /^[-dlbcps?]/ { print }' | head -n $((ARCHIVE_MAX_ENTRIES + 1)))
    if [[ "${#names[@]}" -ne "${#meta_lines[@]}" ]]; then
      echo "${label} archive metadata entry count does not match its name list" >&2
      return 1
    fi
    for ((i = 0; i < ${#names[@]}; i++)); do
      raw="${names[$i]}"
      normalized="$(normalize_archive_path "$raw")" || return 1
      if [[ "$normalized" == "." ]]; then
        echo "${label} archive contains an unexpected root entry" >&2
        return 1
      fi
      if [[ -n "${seen_paths[$normalized]+x}" ]]; then
        echo "${label} archive contains duplicate archive entry: ${normalized}" >&2
        return 1
      fi
      seen_paths["$normalized"]=1
      local prefix="" segment
      local -a path_segments=()
      IFS='/' read -r -a path_segments <<< "$normalized"
      for segment in "${path_segments[@]}"; do
        if [[ -z "$prefix" ]]; then prefix="$segment"; else prefix="${prefix}/${segment}"; fi
        if [[ -z "${filesystem_paths[$prefix]+x}" ]]; then
          filesystem_paths["$prefix"]=1
          filesystem_count=$((filesystem_count + 1))
          if (( filesystem_count > ARCHIVE_MAX_ENTRIES )); then
            echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} filesystem entries (including implicit parent directories)" >&2
            return 1
          fi
        fi
      done
      read -r perms _ _ size _ <<< "${meta_lines[$i]}"
      type="${perms:0:1}"
      if [[ "$type" != "-" && "$type" != "d" ]]; then
        echo "${label} archive contains unsupported entry type ${type} for ${raw}" >&2
        return 1
      fi
      if [[ ! "$size" =~ ^[0-9]+$ || ${#size} -gt 18 ]]; then
        echo "${label} archive entry ${raw} has invalid size" >&2
        return 1
      fi
      if (( 10#$size > ARCHIVE_MAX_ENTRY_BYTES )); then
        echo "${label} archive entry ${raw} exceeds ${ARCHIVE_MAX_ENTRY_BYTES} bytes" >&2
        return 1
      fi
      expected_total=$((expected_total + 10#$size))
      if (( expected_total > ARCHIVE_MAX_TOTAL_BYTES )); then
        echo "${label} archive exceeds the ${ARCHIVE_MAX_TOTAL_BYTES} byte extracted size limit" >&2
        return 1
      fi
      if (( expected_total > ARCHIVE_MAX_DECOMPRESSED_BYTES )); then
        echo "${label} archive exceeds the ${ARCHIVE_MAX_DECOMPRESSED_BYTES} byte decompressed size limit" >&2
        return 1
      fi
      count=$((count + 1))
      if (( count > ARCHIVE_MAX_ENTRIES )); then
        echo "${label} archive exceeds ${ARCHIVE_MAX_ENTRIES} entries" >&2
        return 1
      fi
    done
    if [[ -e "$destination" && -n "$(ls -A "$destination" 2>/dev/null || true)" ]]; then
      echo "${label} extraction destination must be empty: $destination" >&2
      return 1
    fi
    mkdir -p "$destination"
    local -a extract_statuses=()
    for ((i = 0; i < ${#names[@]}; i++)); do
      raw="${names[$i]}"
      normalized="$(normalize_archive_path "$raw")" || return 1
      read -r perms _ _ size _ <<< "${meta_lines[$i]}"
      type="${perms:0:1}"
      target="${destination}/${normalized}"
      if [[ "$type" == "d" || "$raw" == */ ]]; then
        mkdir -p "$target"
        continue
      fi
      mkdir -p "$(dirname "$target")"
      local escaped max_write="${ARCHIVE_MAX_ENTRY_BYTES}" remaining
      remaining=$((ARCHIVE_MAX_DECOMPRESSED_BYTES - total))
      if (( remaining < max_write )); then
        max_write="$remaining"
      fi
      if (( max_write < 0 )); then
        echo "${label} archive exceeds the ${ARCHIVE_MAX_DECOMPRESSED_BYTES} byte decompressed size limit" >&2
        return 1
      fi
      escaped="$(escape_unzip_pattern "$raw")"
      entry_error_file="${archive}.entry.err"
      set +e
      unzip -p "$archive" "$escaped" 2>"$entry_error_file" | head -c $((max_write + 1)) > "$target"
      extract_statuses=("${PIPESTATUS[@]}")
      set -e
      if (( extract_statuses[0] != 0 )); then
        redact_sensitive_file "$entry_error_file"
        rm -f "$entry_error_file"
        echo "${label} archive entry ${raw} failed extraction" >&2
        return 1
      fi
      rm -f "$entry_error_file"
      if (( extract_statuses[1] != 0 )); then
        echo "${label} archive entry ${raw} bounded extraction failed" >&2
        return 1
      fi
      local written
      written="$(wc -c < "$target" | tr -d ' ')"
      if (( written > max_write )); then
        if (( total + written > ARCHIVE_MAX_DECOMPRESSED_BYTES )); then
          echo "${label} archive exceeds the ${ARCHIVE_MAX_DECOMPRESSED_BYTES} byte decompressed size limit" >&2
        else
          echo "${label} archive entry ${raw} exceeds ${ARCHIVE_MAX_ENTRY_BYTES} bytes" >&2
        fi
        return 1
      fi
      if (( written != 10#$size )); then
        echo "${label} archive entry ${raw} size does not match archive metadata" >&2
        return 1
      fi
      total=$((total + written))
      if (( total > ARCHIVE_MAX_TOTAL_BYTES )); then
        echo "${label} archive exceeds the ${ARCHIVE_MAX_TOTAL_BYTES} byte extracted size limit" >&2
        return 1
      fi
      if (( total > ARCHIVE_MAX_DECOMPRESSED_BYTES )); then
        echo "${label} archive exceeds the ${ARCHIVE_MAX_DECOMPRESSED_BYTES} byte decompressed size limit" >&2
        return 1
      fi
    done
    validate_extracted_tree "$destination" "$label"
  )
}

verify_release_directory() {
  local tag="$1" release_dir="$2" contract="${3:-}"
  local viewer="ci-report-viewer-${tag}.tar.gz"
  local cli="ci-report-cli-${tag}-linux-amd64.tar.gz"
  local platform asset actual_list legacy_list full_list
  local legacy_assets=("$viewer" "${viewer}.sha256" "$cli" "${cli}.sha256")
  local full_assets=("${legacy_assets[@]}")
  if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
    echo "Release tag must be a semantic version such as v0.1.0: $tag" >&2
    return 1
  fi
  if [[ ! -d "$release_dir" ]]; then
    echo "Release directory does not exist: $release_dir" >&2
    return 1
  fi
  if find "$release_dir" -mindepth 1 -type l -print -quit | grep -q .; then
    echo "Release directory contains symbolic links" >&2
    return 1
  fi
  if find "$release_dir" -mindepth 1 ! -type f ! -type d -print -quit | grep -q .; then
    echo "Release directory contains non-regular files" >&2
    return 1
  fi
  for platform in $(sonar_local_platforms); do
    full_assets+=("sonar-local-${tag}-${platform}.tar.gz" "sonar-local-${tag}-${platform}.tar.gz.sha256")
  done
  actual_list="$(find "$release_dir" -mindepth 1 -maxdepth 1 -type f -printf '%f\n' | sort)"
  legacy_list="$(printf '%s\n' "${legacy_assets[@]}" | sort)"
  full_list="$(printf '%s\n' "${full_assets[@]}" | sort)"
  case "$contract" in
    '')
      if [[ "$actual_list" != "$full_list" && "$actual_list" != "$legacy_list" ]]; then
        echo "Release directory must contain either the complete release asset set or the legacy ci-report-only asset set" >&2
        return 1
      fi
      ;;
    legacy)
      if [[ "$actual_list" != "$legacy_list" ]]; then
        echo "Release directory does not match the legacy release asset contract" >&2
        return 1
      fi
      ;;
    standalone)
      if [[ "$actual_list" != "$full_list" ]]; then
        echo "Release directory does not match the standalone release asset contract" >&2
        return 1
      fi
      ;;
    *)
      echo "Unsupported release asset contract: $contract" >&2
      return 1
      ;;
  esac
  if [[ "$actual_list" == "$full_list" ]]; then
    for asset in "${full_assets[@]}"; do
      [[ "$asset" == *.sha256 ]] && continue
      verify_checksum_file "$release_dir" "$asset"
    done
  else
    for asset in "${legacy_assets[@]}"; do
      [[ "$asset" == *.sha256 ]] && continue
      verify_checksum_file "$release_dir" "$asset"
    done
  fi
}

extract_viewer_archive() {
  local tag="$1" release_dir="$2" destination="$3"
  local viewer="ci-report-viewer-${tag}.tar.gz"
  extract_tar_gz "$release_dir/$viewer" "$destination" "Viewer"
  if [[ ! -f "$destination/index.html" ]]; then
    echo "Viewer archive is missing index.html" >&2
    return 1
  fi
  if [[ ! -s "$destination/index.html" ]]; then
    echo "Viewer archive has an empty index.html" >&2
    return 1
  fi
  if [[ ! -f "$destination/version.json" ]]; then
    echo "Viewer archive is missing version.json" >&2
    return 1
  fi
  if ! jq -e 'type == "object"' "$destination/version.json" >/dev/null 2>&1; then
    echo "Viewer version.json is not valid JSON" >&2
    return 1
  fi
  local viewer_version viewer_schema
  viewer_version="$(jq -r '.version // empty' "$destination/version.json")"
  viewer_schema="$(jq -r '.manifestSchemaVersion // empty' "$destination/version.json")"
  if [[ "$viewer_version" != "$tag" ]]; then
    echo "Viewer version.json version '${viewer_version}' does not match release tag ${tag}" >&2
    return 1
  fi
  if [[ "$viewer_schema" != "1" ]]; then
    echo "Viewer version.json manifestSchemaVersion is ${viewer_schema}, expected 1" >&2
    return 1
  fi
}

extract_cli_archive() {
  local tag="$1" release_dir="$2" destination="$3"
  local cli="ci-report-cli-${tag}-linux-amd64.tar.gz"
  extract_tar_gz "$release_dir/$cli" "$destination" "CLI"
  local entries
  if [[ ! -f "$destination/ci-report" ]]; then
    echo "CLI archive is missing ci-report executable" >&2
    return 1
  fi
  entries="$(find "$destination" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')"
  if [[ "$entries" != "1" ]]; then
    echo "CLI archive must contain only ci-report executable" >&2
    return 1
  fi
  if [[ ! -x "$destination/ci-report" ]]; then
    echo "CLI archive entry ci-report is not executable" >&2
    return 1
  fi
}

extract_sonar_local_archive() {
  local tag="$1" release_dir="$2" destination="$3" platform="$4"
  local asset="sonar-local-${tag}-${platform}.tar.gz"
  local binary="sonar-local" expected_entries=1
  if [[ "$platform" == "windows-amd64" ]]; then
    binary="sonar-local.exe"
  fi
  case "$platform" in
    linux-amd64|linux-arm64|darwin-amd64|darwin-arm64|windows-amd64) ;;
    *) echo "Unsupported sonar-local release platform: $platform" >&2; return 1 ;;
  esac
  extract_tar_gz "$release_dir/$asset" "$destination" "sonar-local"
  local entries
  entries="$(find "$destination" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')"
  if [[ "$entries" != "$expected_entries" || ! -f "$destination/$binary" ]]; then
    echo "sonar-local archive must contain only ${binary} executable" >&2
    return 1
  fi
  if [[ ! -x "$destination/$binary" ]]; then
    echo "sonar-local archive entry ${binary} is not executable" >&2
    return 1
  fi
}

archive_cli() {
  if [[ "${1:-}" == "_tar-entry" ]]; then
    tar_entry_command
    return $?
  fi
  if [[ $# -lt 1 ]]; then
    echo "Usage: $0 <extract-zip|extract-tar-gz|verify-release-dir|...> [args]" >&2
    return 2
  fi
  local command="$1"
  shift
  case "$command" in
    download-artifact) download_artifact_zip_bounded "$@" ;;
    download-release-asset) download_release_asset_bounded "$@" ;;
    verify-checksum) verify_checksum_file "$@" ;;
    resolve-ref-commit) resolve_github_ref_commit "$@" ;;
    verify-release-metadata) verify_release_metadata "$@" ;;
    verify-release-dir) verify_release_directory "$@" ;;
    download-release-asset-by-name) download_release_asset_by_name "$@" ;;
    extract-zip) extract_zip "$@" ;;
    extract-tar-gz) extract_tar_gz "$@" ;;
    extract-viewer) extract_viewer_archive "$@" ;;
    extract-cli) extract_cli_archive "$@" ;;
    extract-sonar-local) extract_sonar_local_archive "$@" ;;
    *) echo "Unknown archive verification command: $command" >&2; return 2 ;;
  esac
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  archive_cli "$@"
fi
