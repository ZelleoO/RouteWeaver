#!/usr/bin/env bash
set -Eeuo pipefail

fail() {
  printf 'Routing-data release publication failed: %s\n' "$*" >&2
  exit 1
}

release_dir="${1:-}"
[[ "$release_dir" =~ ^build/releases/[a-f0-9]{64}$ ]] || fail "release directory must be build/releases/<64-character lowercase SHA-256>"
[[ -d build && ! -L build ]] || fail "build is not a real directory"
[[ -d build/releases && ! -L build/releases ]] || fail "build/releases is not a real directory"
[[ -d "$release_dir" && ! -L "$release_dir" ]] || fail "release directory is missing or is a symlink"

: "${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
: "${GITHUB_RUN_ID:?GITHUB_RUN_ID is required}"
: "${GITHUB_RUN_ATTEMPT:?GITHUB_RUN_ATTEMPT is required}"
[[ "$GITHUB_REPOSITORY" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || fail "invalid GITHUB_REPOSITORY"
[[ "$GITHUB_RUN_ID" =~ ^[0-9]+$ ]] || fail "invalid GITHUB_RUN_ID"
[[ "$GITHUB_RUN_ATTEMPT" =~ ^[1-9][0-9]*$ ]] || fail "invalid GITHUB_RUN_ATTEMPT"

required_assets=(
  aggregation.json
  conflicts.json
  xray-routing.json
  manifest.json
  SHA256SUMS
)
assets=()
for name in "${required_assets[@]}"; do
  path="$release_dir/$name"
  [[ -f "$path" && ! -L "$path" && -s "$path" ]] || fail "required asset is missing, empty, or not a regular file: $path"
  assets+=("$path")
done

# Defense in depth: only manifests whose complete source set explicitly
# permits public redistribution may be uploaded to a public GitHub Release.
jq -e '.can_redistribute == true' "$release_dir/manifest.json" >/dev/null \
  || fail "manifest is not eligible for public redistribution"

for name in geosite.dat geoip.dat; do
  path="$release_dir/$name"
  if [[ -e "$path" || -L "$path" ]]; then
    [[ -f "$path" && ! -L "$path" && -s "$path" ]] || fail "optional asset is not a non-empty regular file: $path"
    assets+=("$path")
  fi
done

tag="routing-data-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
title="RouteWeaver routing data run $GITHUB_RUN_ID attempt $GITHUB_RUN_ATTEMPT"

# Keep the release unpublished while all assets are uploaded. The explicit
# false value also protects the CLI's semantic Latest release from data tags.
gh release create "$tag" "${assets[@]}" \
  --draft \
  --latest=false \
  --title "$title" \
  --notes "Automated RouteWeaver build. Xray-core compatibility is checked in CI."

release_id="$(gh api "repos/$GITHUB_REPOSITORY/releases/tags/$tag" --jq .id)"
[[ "$release_id" =~ ^[0-9]+$ ]] || fail "GitHub API returned an invalid release ID"

gh api --method PATCH "repos/$GITHUB_REPOSITORY/releases/$release_id" \
  -F draft=false \
  -F make_latest=false

published="$(gh api "repos/$GITHUB_REPOSITORY/releases/$release_id" --jq '.draft == false and .make_latest == false')"
[[ "$published" == "true" ]] || fail "GitHub API did not confirm draft=false and make_latest=false"

printf 'Published %s without changing the repository Latest release.\n' "$tag"
