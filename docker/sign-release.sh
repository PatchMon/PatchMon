#!/usr/bin/env bash
# Builds and signs a PatchMon PRO release on this machine, then publishes it.
# Usage: docker/sign-release.sh [--repo OWNER/REPO] [--ssg-version X.Y.Z --ssg-sha512 HEX] <tag> <expected-commit-sha>
set -euo pipefail
set +x
unset GH_HOST GH_REPO GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN

die() { echo "error: $*" >&2; exit 1; }

usage="usage: $0 [--repo OWNER/REPO] [--ssg-version X.Y.Z --ssg-sha512 HEX] <tag> <expected-commit-sha>"
repo="PatchMon/PatchMon"
ssg_pin=""
ssg_pin_sha512=""
while [ $# -gt 0 ]; do
  case "$1" in
    --repo) [ $# -ge 2 ] || die "$usage"; repo="$2"; shift 2 ;;
    --ssg-version) [ $# -ge 2 ] || die "$usage"; ssg_pin="$2"; shift 2 ;;
    --ssg-sha512) [ $# -ge 2 ] || die "$usage"; ssg_pin_sha512="$2"; shift 2 ;;
    -*) die "$usage" ;;
    *) break ;;
  esac
done
[ $# -eq 2 ] || die "$usage"
tag="$1"
want_sha="$2"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "tag must look like vX.Y.Z"
[[ "$want_sha" =~ ^[0-9a-f]{40}$ ]] || die "expected commit must be a full 40-character sha"
[[ "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || die "--repo must be OWNER/REPO"
if [ -n "$ssg_pin" ] || [ -n "$ssg_pin_sha512" ]; then
  [[ "$ssg_pin" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "--ssg-version must be X.Y.Z and needs --ssg-sha512"
  [[ "$ssg_pin_sha512" =~ ^[0-9a-f]{128}$ ]] || die "--ssg-sha512 must be the 128-character sha512 of the zip and needs --ssg-version"
fi
version="${tag#v}"
sign_dir="${PATCHMON_RELEASE_SIGNING_DIR:-$HOME/.patchmon-release-signing}"
seed_file="${PATCHMON_RELEASE_SEED_FILE:-$sign_dir/agent-release.seed}"
signer="$sign_dir/patchmon-sign"
signer_pin="$sign_dir/patchmon-sign.sha256"
max_ds_bytes=134217728

[ -z "${PATCHMON_AGENT_TRUSTED_KEY:-}" ] && [ -z "${AGENT_TRUSTED_KEY:-}" ] \
  || die "unset PATCHMON_AGENT_TRUSTED_KEY and AGENT_TRUSTED_KEY before building a release"
for tool in gh go git tar unzip curl shasum awk; do
  command -v "$tool" > /dev/null || die "$tool is required"
done

if [ "$(uname -s)" = "Darwin" ]; then
  mode_of() { stat -f %Lp "$1"; }; owner_of() { stat -f %u "$1"; }
else
  mode_of() { stat -c %a "$1"; }; owner_of() { stat -c %u "$1"; }
fi
private_file() {
  [ -f "$1" ] && [ ! -L "$1" ] || die "$1 is missing or not a regular file"
  [ "$(owner_of "$1")" = "$(id -u)" ] || die "$1 must be owned by you"
  case "$(mode_of "$1")" in
    *[2367]? | *[2367]) die "$1 must not be writable by group or others" ;;
  esac
}
[ -d "$sign_dir" ] && [ ! -L "$sign_dir" ] || die "$sign_dir is missing"
[ "$(owner_of "$sign_dir")" = "$(id -u)" ] || die "$sign_dir must be owned by you"
case "$(mode_of "$sign_dir")" in *[2367]? | *[2367]) die "$sign_dir must not be writable by group or others" ;; esac
private_file "$seed_file"
[ "$(mode_of "$seed_file")" = "600" ] || die "$seed_file must be mode 600"
private_file "$signer"
private_file "$signer_pin"
pinned_sum="$(awk 'NR == 1 { print $1 }' "$signer_pin")"
[[ "$pinned_sum" =~ ^[0-9a-f]{64}$ ]] || die "$signer_pin does not hold a sha256"
[ "$(shasum -a 256 "$signer" | awk '{ print $1 }')" = "$pinned_sum" ] || die "$signer does not match the sha256 pinned in $signer_pin"

if tar --version 2> /dev/null | grep -q bsdtar; then
  tar_create() { COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata --uid 0 --gid 0 --uname root --gname root -czf "$@"; }
else
  tar_create() { tar --no-xattrs --owner=0 --group=0 --numeric-owner -czf "$@"; }
fi

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
git_dir="$(git -C "$here" rev-parse --path-format=absolute --git-common-dir)"

remote=""
for r in $(git -C "$here" remote); do
  url="$(git -C "$here" remote get-url "$r")"
  case "$url" in
    "git@github.com:${repo}.git" | "git@github.com:${repo}" | \
    "https://github.com/${repo}.git" | "https://github.com/${repo}" | \
    "ssh://git@github.com/${repo}.git" | "ssh://git@github.com/${repo}")
      remote="$r"; break ;;
  esac
done
[ -n "$remote" ] || die "no git remote points at github.com/${repo}"

work="$(mktemp -d)"
work="$(cd "$work" && pwd -P)"
cleanup() { rm -rf "$work"; }
trap cleanup EXIT

draft_release_id() {
  local found
  found="$(gh api --paginate "repos/${repo}/releases?per_page=100" \
    --jq ".[] | select(.tag_name == \"${tag}\") | \"\\(.id) \\(.draft)\"")"
  [ -n "$found" ] || die "no release exists for ${tag}; create it as a draft with its notes first"
  [ "$(printf '%s\n' "$found" | wc -l | tr -d ' ')" = "1" ] || die "more than one release uses ${tag}"
  [ "${found#* }" = "true" ] || die "the release for ${tag} is already published; refusing to replace its assets"
  [[ "${found%% *}" =~ ^[0-9]+$ ]] || die "could not read the release id"
  printf '%s\n' "${found%% *}"
}

check_tag() {
  local ref obj_type obj_sha
  ref="$(gh api "repos/${repo}/git/ref/tags/${tag}" --jq '"\(.object.type) \(.object.sha)"')" \
    || die "tag ${tag} does not exist on ${repo}; push it first"
  obj_type="${ref%% *}"; obj_sha="${ref#* }"
  if [ "$obj_type" = "tag" ]; then
    ref="$(gh api "repos/${repo}/git/tags/${obj_sha}" --jq '"\(.object.type) \(.object.sha)"')"
    obj_type="${ref%% *}"; obj_sha="${ref#* }"
  fi
  [ "$obj_type" = "commit" ] || die "tag ${tag} does not point at a commit"
  [ "$obj_sha" = "$want_sha" ] || die "tag ${tag} on ${repo} is ${obj_sha}, not ${want_sha}"
}

echo "==> Checking ${tag} on ${repo}"
release_id="$(draft_release_id)"
check_tag

git -C "$here" fetch --quiet --no-tags "$remote" "+refs/heads/main:refs/remotes/${remote}/main"
git -C "$here" cat-file -e "${want_sha}^{commit}" 2> /dev/null || die "${want_sha} is not in ${remote}/main"
git -C "$here" merge-base --is-ancestor "$want_sha" "refs/remotes/${remote}/main" \
  || die "${want_sha} is not on ${repo} main"

echo "==> Checking out ${want_sha}"
src="$work/src"
git clone --quiet --shared --no-checkout "$git_dir" "$src"
git -C "$src" -c advice.detachedHead=false checkout --quiet --detach "$want_sha"
[ "$(git -C "$src" rev-parse HEAD)" = "$want_sha" ] || die "checkout is not at ${want_sha}"
[ -z "$(git -C "$src" status --porcelain --ignored)" ] || die "checkout is not clean"

pub="$("$signer" public-key --key-file "$seed_file")"
[[ "$pub" =~ ^[A-Za-z0-9+/]{43}=$ ]] || die "could not derive the public key from the seed"
prod_block="$(awk '/^var ProductionKeys = \[\]string\{$/ { f = 1; next } f && /^\}$/ { exit } f' \
  "$src/agent-source-code/internal/release/release.go")"
[ -n "$prod_block" ] || die "could not find ProductionKeys at ${want_sha}"
prod_keys=""
while IFS= read -r line; do
  [[ "$line" =~ ^[[:space:]]*\"([A-Za-z0-9+/]{43}=)\",[[:space:]]*$ ]] || die "unexpected line in ProductionKeys at ${want_sha}"
  prod_keys="${prod_keys}${BASH_REMATCH[1]}"$'\n'
done <<< "$prod_block"
printf '%s' "$prod_keys" | grep -qxF "$pub" || die "the seed's key ${pub} is not in ProductionKeys at ${want_sha}"
echo "Signing key ${pub}"

banned="$(grep -Eho '"[A-Za-z0-9+/]{43}="' \
  "$src/agent-source-code/internal/release/edgekeys.go" \
  "$src/agent-source-code/internal/release/previewkeys.go" | tr -d '"')"
[ -n "$banned" ] || die "could not read the edge and preview keys at ${want_sha}"

build_env() {
  env GOENV=off GOTOOLCHAIN=local GOFLAGS= GOWORK=off GOEXPERIMENT= CGO_ENABLED=0 "$@"
}
want_go="go$(awk '$1 == "go" { print $2; exit }' "$src/agent-source-code/go.mod")"
have_go="$(build_env go env GOVERSION)"
[ "$have_go" = "$want_go" ] || die "go on PATH is ${have_go}; the release needs ${want_go} (what CI uses). Put that toolchain first on PATH"
(cd "$src/agent-source-code" && build_env go mod verify > /dev/null) || die "go mod verify failed"

targets="linux/amd64 linux/arm64 linux/386 linux/arm freebsd/amd64 freebsd/arm64 freebsd/386 freebsd/arm windows/amd64 windows/arm64"
mkdir -p "$work/agents" "$work/ssg" "$work/ssg-content" "$work/sigs/agents" "$work/sigs/ssg" "$work/check"
expected=""
echo "==> Building agents ${version} with ${have_go}"
for target in $targets; do
  goos="${target%/*}"; goarch="${target#*/}"
  suffix=""; [ "$goos" = "windows" ] && suffix=".exe"
  name="patchmon-agent-${goos}-${goarch}${suffix}"
  goarm=""; [ "$goarch" = "arm" ] && goarm=6
  (cd "$src/agent-source-code" && build_env GOOS="$goos" GOARCH="$goarch" GOARM="$goarm" \
    go build -trimpath -buildvcs=true \
      -ldflags="-s -w -X patchmon-agent/internal/pkgversion.Version=${version}" \
      -o "$work/agents/$name" ./cmd/patchmon-agent)
  expected="${expected}${name}"$'\n'
done

[ "$(cd "$work/agents" && find . -mindepth 1 | sed "s|^\./||" | LC_ALL=C sort)" = "$(printf '%s' "$expected" | LC_ALL=C sort)" ] \
  || die "the built agents are not exactly the expected set"
[ -z "$(git -C "$src" status --porcelain --ignored)" ] || die "the build modified the checkout"

echo "==> Checking the agents"
bins=""
for name in $expected; do
  f="$work/agents/$name"
  [ -f "$f" ] && [ ! -L "$f" ] || die "$name is not a regular file"
  info="$(go version -m "$f")" || die "$name has no Go build information"
  if printf '%s\n' "$info" | grep -q $'\tbuild\t-tags='; then die "$name was built with build tags"; fi
  printf '%s\n' "$info" | grep -qx $'\tbuild\tvcs.revision='"$want_sha" || die "$name does not record ${want_sha}"
  printf '%s\n' "$info" | grep -qx $'\tbuild\tvcs.modified=false' || die "$name was built from a modified tree"
  grep -aqF "$pub" "$f" || die "$name does not contain the signing key"
  for k in $banned; do
    if grep -aqF "$k" "$f"; then die "$name contains an edge or preview key"; fi
  done
  bins="${bins} ${f}"
done

echo "==> Fetching SCAP content"
if [ -z "$ssg_pin" ]; then
  pin_file="$src/docker/ssg-release.pin"
  [ -f "$pin_file" ] && [ ! -L "$pin_file" ] || die "docker/ssg-release.pin is missing at ${want_sha}"
  ssg_pin="$(awk -F= '$1 == "version" { print $2; exit }' "$pin_file")"
  ssg_pin_sha512="$(awk -F= '$1 == "sha512" { print $2; exit }' "$pin_file")"
  [[ "$ssg_pin" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] && [[ "$ssg_pin_sha512" =~ ^[0-9a-f]{128}$ ]] \
    || die "docker/ssg-release.pin at ${want_sha} must hold version=X.Y.Z and sha512=<128 hex>"
fi
ssg_version="$(sh "$src/docker/ssg-fetch.sh" "$work/ssg" "$ssg_pin" "$ssg_pin_sha512" | tail -n 1)"
[ "$ssg_version" = "$ssg_pin" ] || die "fetched SCAP content is not ${ssg_pin}"
[ -z "$(find "$work/ssg" -mindepth 1 ! -type f)" ] || die "SCAP content contains something other than regular files"
for f in "$work"/ssg/* "$work"/ssg/.[!.]*; do
  [ -e "$f" ] || continue
  n="$(basename "$f")"
  [[ "$n" =~ ^(ssg-[a-z0-9]+-ds\.xml|\.ssg-version|\.ssg-source)$ ]] || die "unexpected SCAP file"
done
for f in "$work"/ssg/ssg-*-ds.xml; do
  [ "$(head -c 5 "$f")" = "<?xml" ] || die "$(basename "$f") is not an XML file"
  [ "$(wc -c < "$f" | tr -d ' ')" -le "$max_ds_bytes" ] || die "$(basename "$f") is larger than ${max_ds_bytes} bytes"
done
[ "$(head -n 1 "$work/ssg/.ssg-version")" = "$ssg_version" ] || die "SCAP version file does not match"
source_line="$(head -n 1 "$work/ssg/.ssg-source")"
zip_sha="${source_line#"scap-security-guide-${ssg_version}.zip sha256 "}"
[ "$zip_sha" != "$source_line" ] && [[ "$zip_sha" =~ ^[0-9a-f]{64}$ ]] || die "invalid SCAP source record"
echo "SCAP content ${ssg_version}, zip sha256 ${zip_sha}"
cp "$work"/ssg/ssg-*-ds.xml "$work/ssg/.ssg-version" "$work/ssg/.ssg-source" "$work/ssg-content/"

echo "==> Signing"
# shellcheck disable=SC2086
"$signer" sign --key-file "$seed_file" --channel release --version "$version" $bins
"$signer" sign-ssg --key-file "$seed_file" --channel release --version "$ssg_version" "$work"/ssg/ssg-*-ds.xml
# shellcheck disable=SC2086
"$signer" verify --channel release --key "$pub" $bins "$work"/ssg/ssg-*-ds.xml > /dev/null
echo "Verified every signature against ${pub}"

cp "$work"/agents/*.sig "$work/sigs/agents/"
cp "$work"/ssg/*.sig "$work/sigs/ssg/"
sig_archive="$work/release-signatures-${tag}.tar.gz"
ssg_archive="$work/ssg-content-${tag}.tar.gz"
tar_create "$sig_archive" -C "$work/sigs" agents ssg
tar_create "$ssg_archive" -C "$work/ssg-content" .
if tar -tzf "$sig_archive" | grep -Evx 'agents/|ssg/|agents/patchmon-agent-[a-z0-9]+-[a-z0-9]+(\.exe)?\.sig|ssg/ssg-[a-z0-9]+-ds\.xml\.sig' > /dev/null; then
  die "the signature archive has unexpected entries"
fi
if tar -tzf "$ssg_archive" | grep -Evx '\./|\./ssg-[a-z0-9]+-ds\.xml|\./\.ssg-version|\./\.ssg-source' > /dev/null; then
  die "the SCAP content archive has unexpected entries"
fi

echo "==> Uploading to the ${tag} draft"
# shellcheck disable=SC2086
gh release upload "$tag" -R "$repo" --clobber $bins "$ssg_archive" "$sig_archive"

echo "==> Starting the publish run"
last_run="$(gh run list -R "$repo" --workflow docker.yml --event workflow_dispatch --limit 1 --json databaseId --jq '.[0].databaseId // 0')"
[[ "$last_run" =~ ^[0-9]+$ ]] || die "could not list workflow runs"
dispatch_out="$(gh workflow run docker.yml -R "$repo" --ref "$tag" -f push=true -f release_publish=true)"
run_id="$(printf '%s\n' "$dispatch_out" | sed -n "s|^https://github.com/${repo}/actions/runs/\([0-9][0-9]*\)$|\1|p" | head -n 1)"
if [ -z "$run_id" ]; then
  for _ in $(seq 1 30); do
    sleep 5
    run_id="$(gh run list -R "$repo" --workflow docker.yml --event workflow_dispatch --limit 20 \
      --json databaseId,headBranch,headSha,event \
      --jq "[.[] | select(.event == \"workflow_dispatch\" and .headBranch == \"${tag}\" and .headSha == \"${want_sha}\" and .databaseId > ${last_run})] | sort_by(.databaseId) | .[0].databaseId // empty")"
    [ -n "$run_id" ] && break
  done
fi
[[ "$run_id" =~ ^[0-9]+$ ]] || die "could not find the publish run; the draft is left unpublished"
run_info="$(gh run view "$run_id" -R "$repo" --json event,headBranch,headSha --jq '"\(.event) \(.headBranch) \(.headSha)"')"
[ "$run_info" = "workflow_dispatch ${tag} ${want_sha}" ] || die "run ${run_id} is not the publish run for ${tag} (${run_info})"
echo "Publish run ${run_id}"
gh run watch "$run_id" -R "$repo" --exit-status > /dev/null || die "publish run ${run_id} failed; the draft is left unpublished"
for job in "Verify the locally signed release" "Build release image" "Publish release binaries, checksums and provenance"; do
  conclusion="$(gh run view "$run_id" -R "$repo" --json jobs --jq ".jobs[] | select(.name == \"${job}\") | .conclusion")"
  [ "$conclusion" = "success" ] || die "job '${job}' in run ${run_id} concluded '${conclusion}'; the draft is left unpublished"
done

echo "==> Checking the draft before publishing"
[ "$(draft_release_id)" = "$release_id" ] || die "the draft release for ${tag} changed during the run"
check_tag
want_assets="SHA256SUMS
sbom-source.cdx.json
release-signatures-${tag}.tar.gz
ssg-content-${tag}.tar.gz"
for name in $expected; do
  want_assets="${want_assets}"$'\n'"${name}"$'\n'"${name}.sig"
done
for arch in amd64 arm64 386 arm; do
  want_assets="${want_assets}"$'\n'"patchmon-server-linux-${arch}"
done
have_assets="$(gh api --paginate "repos/${repo}/releases/${release_id}/assets?per_page=100" --jq '.[].name')"
[ "$(printf '%s\n' "$have_assets" | LC_ALL=C sort)" = "$(printf '%s\n' "$want_assets" | LC_ALL=C sort)" ] \
  || die "the draft's assets are not exactly the expected set"
gh release download "$tag" -R "$repo" -D "$work/check" \
  -p 'patchmon-agent-*' -p "ssg-content-${tag}.tar.gz" -p "release-signatures-${tag}.tar.gz"
for name in $expected; do
  for f in "$name" "$name.sig"; do
    [ "$(shasum -a 256 < "$work/check/$f")" = "$(shasum -a 256 < "$work/agents/$f")" ] || die "the uploaded $f differs from the local build"
  done
done
for f in "ssg-content-${tag}.tar.gz" "release-signatures-${tag}.tar.gz"; do
  [ "$(shasum -a 256 < "$work/check/$f")" = "$(shasum -a 256 < "$work/$f")" ] || die "the uploaded $f differs from the local build"
done

echo "==> Publishing ${tag}"
gh api -X PATCH "repos/${repo}/releases/${release_id}" -F draft=false --jq '"Published \(.html_url)"'
