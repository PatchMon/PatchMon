#!/usr/bin/env bash
# Builds and signs a PatchMon PRO release on this machine, then publishes it.
# Usage: docker/sign-release.sh [--ssg-version X.Y.Z] <tag> <expected-commit-sha>
set -euo pipefail
set +x

die() { echo "error: $*" >&2; exit 1; }

usage="usage: $0 [--ssg-version X.Y.Z] <tag> <expected-commit-sha>"
ssg_pin=""
while [ $# -gt 0 ]; do
  case "$1" in
    --ssg-version) [ $# -ge 2 ] || die "$usage"; ssg_pin="$2"; shift 2 ;;
    --ssg-version=*) ssg_pin="${1#*=}"; shift ;;
    -*) die "$usage" ;;
    *) break ;;
  esac
done
[ $# -eq 2 ] || die "$usage"
tag="$1"
want_sha="$2"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "tag must look like vX.Y.Z"
[[ "$want_sha" =~ ^[0-9a-f]{40}$ ]] || die "expected commit must be a full 40-character sha"
if [ -n "$ssg_pin" ]; then
  [[ "$ssg_pin" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "--ssg-version must be X.Y.Z"
fi
version="${tag#v}"
repo="${PATCHMON_RELEASE_REPO:-PatchMon/PatchMon}"
[[ "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || die "PATCHMON_RELEASE_REPO must be OWNER/REPO"
seed_file="${PATCHMON_RELEASE_SEED_FILE:-$HOME/.patchmon-release-signing/agent-release.seed}"

[ -z "${PATCHMON_AGENT_TRUSTED_KEY:-}" ] && [ -z "${AGENT_TRUSTED_KEY:-}" ] \
  || die "unset PATCHMON_AGENT_TRUSTED_KEY and AGENT_TRUSTED_KEY before building a release"
for tool in gh go git tar unzip curl shasum; do
  command -v "$tool" > /dev/null || die "$tool is required"
done
[ -f "$seed_file" ] && [ ! -L "$seed_file" ] || die "signing seed not found at $seed_file"
if [ "$(uname -s)" = "Darwin" ]; then
  seed_mode="$(stat -f %Lp "$seed_file")"; seed_owner="$(stat -f %u "$seed_file")"
else
  seed_mode="$(stat -c %a "$seed_file")"; seed_owner="$(stat -c %u "$seed_file")"
fi
[ "$seed_mode" = "600" ] && [ "$seed_owner" = "$(id -u)" ] || die "$seed_file must be mode 600 and owned by you"

if tar --version 2> /dev/null | grep -q bsdtar; then
  tar_create() { COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata -czf "$@"; }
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

echo "==> Checking ${tag} on ${repo}"
draft="$(gh api --paginate "repos/${repo}/releases?per_page=100" \
  --jq ".[] | select(.tag_name == \"${tag}\") | \"\\(.id) \\(.draft)\"")"
[ -n "$draft" ] || die "no release exists for ${tag}; create it as a draft with its notes first"
[ "$(printf '%s\n' "$draft" | wc -l | tr -d ' ')" = "1" ] || die "more than one release uses ${tag}"
release_id="${draft%% *}"
[[ "$release_id" =~ ^[0-9]+$ ]] || die "could not read the release id"
[ "${draft#* }" = "true" ] || die "the release for ${tag} is already published; refusing to replace its assets"

ref_json="$(gh api "repos/${repo}/git/ref/tags/${tag}" --jq '"\(.object.type) \(.object.sha)"')" \
  || die "tag ${tag} does not exist on ${repo}; push it first"
obj_type="${ref_json%% *}"; obj_sha="${ref_json#* }"
if [ "$obj_type" = "tag" ]; then
  ref_json="$(gh api "repos/${repo}/git/tags/${obj_sha}" --jq '"\(.object.type) \(.object.sha)"')"
  obj_type="${ref_json%% *}"; obj_sha="${ref_json#* }"
fi
[ "$obj_type" = "commit" ] || die "tag ${tag} does not point at a commit"
[ "$obj_sha" = "$want_sha" ] || die "tag ${tag} on ${repo} is ${obj_sha}, not ${want_sha}"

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

build_env() {
  env GOFLAGS= GOWORK=off GOEXPERIMENT= CGO_ENABLED=0 "$@"
}

echo "==> Building the signer"
mkdir -p "$work/bin" "$work/agents" "$work/ssg" "$work/ssg-content" "$work/sigs/agents" "$work/sigs/ssg"
(cd "$src/agent-source-code" && build_env go build -trimpath -buildvcs=false -o "$work/bin/patchmon-sign" ./cmd/patchmon-sign)
signer="$work/bin/patchmon-sign"

pub="$(PATCHMON_AGENT_SIGNING_KEY="$(< "$seed_file")" "$signer" public-key)"
prod="$("$signer" production-keys)"
[ "$prod" = "$pub" ] || die "ProductionKeys at ${want_sha} is not exactly the key of this seed (${pub})"
echo "Signing key ${pub}"

banned="$(grep -Eho '"[A-Za-z0-9+/]{43}="' \
  "$src/agent-source-code/internal/release/edgekeys.go" \
  "$src/agent-source-code/internal/release/previewkeys.go" | tr -d '"')"
[ -n "$banned" ] || die "could not read the edge and preview keys at ${want_sha}"

targets="linux/amd64 linux/arm64 linux/386 linux/arm freebsd/amd64 freebsd/arm64 freebsd/386 freebsd/arm windows/amd64 windows/arm64"
expected=""
echo "==> Building agents ${version}"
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
  grep -aqF "$pub" "$f" || die "$name does not contain the production key"
  for k in $banned; do
    if grep -aqF "$k" "$f"; then die "$name contains an edge or preview key"; fi
  done
  bins="${bins} ${f}"
done

echo "==> Fetching SCAP content"
ssg_version="$(sh "$src/docker/ssg-fetch.sh" "$work/ssg" "$ssg_pin" | tail -n 1)"
[[ "$ssg_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "invalid SCAP content version"
[ -z "$ssg_pin" ] || [ "$ssg_version" = "$ssg_pin" ] || die "fetched SCAP content ${ssg_version}, not ${ssg_pin}"
[ -z "$(find "$work/ssg" -mindepth 1 ! -type f)" ] || die "SCAP content contains something other than regular files"
for f in "$work"/ssg/* "$work"/ssg/.[!.]*; do
  [ -e "$f" ] || continue
  n="$(basename "$f")"
  [[ "$n" =~ ^(ssg-[a-z0-9]+-ds\.xml|\.ssg-version|\.ssg-source)$ ]] || die "unexpected SCAP file"
done
[ "$(head -n 1 "$work/ssg/.ssg-version")" = "$ssg_version" ] || die "SCAP version file does not match"
source_line="$(head -n 1 "$work/ssg/.ssg-source")"
zip_sha="${source_line#"scap-security-guide-${ssg_version}.zip sha256 "}"
[ "$zip_sha" != "$source_line" ] && [[ "$zip_sha" =~ ^[0-9a-f]{64}$ ]] || die "invalid SCAP source record"
echo "SCAP content ${ssg_version}: ${source_line}"
cp "$work"/ssg/ssg-*-ds.xml "$work/ssg/.ssg-version" "$work/ssg/.ssg-source" "$work/ssg-content/"

echo "==> Signing"
# shellcheck disable=SC2086
PATCHMON_AGENT_SIGNING_KEY="$(< "$seed_file")" "$signer" sign --channel release --version "$version" $bins
PATCHMON_AGENT_SIGNING_KEY="$(< "$seed_file")" "$signer" sign-ssg --channel release --version "$ssg_version" "$work"/ssg/ssg-*-ds.xml
# shellcheck disable=SC2086
"$signer" verify --channel release --production $bins "$work"/ssg/ssg-*-ds.xml > /dev/null
echo "Verified every signature against ProductionKeys"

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
gh workflow run docker.yml -R "$repo" --ref "$tag" -f push=true -f release_publish=true
run_id=""
for _ in $(seq 1 30); do
  sleep 5
  run_id="$(gh run list -R "$repo" --workflow docker.yml --event workflow_dispatch --limit 10 \
    --json databaseId,headSha --jq "[.[] | select(.headSha == \"${want_sha}\" and .databaseId > ${last_run})][0].databaseId // empty")"
  [ -n "$run_id" ] && break
done
[[ "$run_id" =~ ^[0-9]+$ ]] || die "could not find the publish run; the draft is left unpublished"
echo "Publish run ${run_id}"
gh run watch "$run_id" -R "$repo" --exit-status > /dev/null || die "publish run ${run_id} failed; the draft is left unpublished"

echo "==> Publishing ${tag}"
gh api -X PATCH "repos/${repo}/releases/${release_id}" -F draft=false --jq '"Published \(.html_url)"'
