#!/bin/bash -p
# Builds and signs a PatchMon release on this machine, then publishes it. Runs only as the
# copy docker/install-signing-kit.sh installs; run it from a PatchMon clone:
#   ~/.patchmon-release-signing/sign-release.sh [--repo OWNER/REPO] [--ssg-version X.Y.Z --ssg-sha512 HEX] <tag> <expected-commit-sha>
set -euo pipefail
set +x
case "$-" in *p*) ;; *) printf '%s\n' "error: run $0 directly, not through bash, so it starts as /bin/bash -p" >&2; exit 1 ;; esac
die() { printf '%s\n' "error: $*" >&2; exit 1; }
keep_names=(HOME PATH TERM USER LOGNAME TMPDIR SSH_AUTH_SOCK PATCHMON_RELEASE_SIGNING_DIR GH_TOKEN GITHUB_TOKEN DBUS_SESSION_BUS_ADDRESS)
rerun="${PATCHMON_SIGNING_RERUN:-}"
for v in $(compgen -e); do
  case "$v" in
    LD_* | DYLD_*) die "$v is set, which loads code into this shell and every tool it starts; nothing was signed. Run it from a clean login shell without $v" ;;
    BASH_XTRACEFD) die "BASH_XTRACEFD is set, which hands this script's trace to an inherited file descriptor; nothing was signed. Run it from a clean login shell without it" ;;
    PATCHMON_AGENT_TRUSTED_KEY | AGENT_TRUSTED_KEY) die "unset $v before building a release" ;;
  esac
  case " ${keep_names[*]} " in
    *" $v "*) ;;
    *) unset "$v" 2> /dev/null || true ;;
  esac
done
env_left="$(/usr/bin/env -0 | /usr/bin/tr '\0\n' '\n?')" || die "could not list the environment"
if [ "$(/usr/bin/grep -cvE "^($(IFS='|'; printf '%s' "${keep_names[*]}")|_)=" <<< "$env_left" || true)" != 0 ]; then
  [ -z "$rerun" ] || die "the environment holds names other than ${keep_names[*]} while PATCHMON_SIGNING_RERUN is set; nothing was signed. If you set PATCHMON_SIGNING_RERUN yourself, unset it and run again"
  keep=(PATCHMON_SIGNING_RERUN=1)
  exported=" $(compgen -e | /usr/bin/tr '\n' ' ') "
  for v in "${keep_names[@]}"; do
    case "$exported" in *" $v "*) keep+=("$v=${!v}") ;; esac
  done
  exec /usr/bin/env -i "${keep[@]}" /bin/bash -p "$0" "$@"
fi
export LC_ALL=C LANG=C
case ":${PATH:-}:" in *::*) die "PATH has an empty entry, which runs commands from the current directory; remove it" ;; esac
IFS=: read -r -a path_dirs <<< "$PATH"
for d in "${path_dirs[@]}"; do
  case "$d" in /*) ;; *) die "PATH entry '${d}' is not absolute; remove it" ;; esac
done
[ -n "${HOME:-}" ] || die "HOME is not set"
for v in HOME TMPDIR PATCHMON_RELEASE_SIGNING_DIR; do
  [ -z "${!v+x}" ] || case "${!v}" in /*) ;; *) die "$v is empty or not an absolute path" ;; esac
done

usage="usage: $0 [--repo OWNER/REPO] [--ssg-version X.Y.Z --ssg-sha512 HEX] [--first-release] <tag> <expected-commit-sha>"
repo="PatchMon/PatchMon"
ssg_pin=""
ssg_pin_sha512=""
first_release=false
while [ $# -gt 0 ]; do
  case "$1" in
    --repo) [ $# -ge 2 ] || die "$usage"; repo="$2"; shift 2 ;;
    --ssg-version) [ $# -ge 2 ] || die "$usage"; ssg_pin="$2"; shift 2 ;;
    --ssg-sha512) [ $# -ge 2 ] || die "$usage"; ssg_pin_sha512="$2"; shift 2 ;;
    --first-release) first_release=true; shift ;;
    -*) die "$usage" ;;
    *) break ;;
  esac
done
[ $# -eq 2 ] || die "$usage"
tag="$1"
want_sha="$2"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || die "tag must look like vX.Y.Z or vX.Y.Z-pre"
[[ "$want_sha" =~ ^[0-9a-f]{40}$ ]] || die "expected commit must be a full 40-character sha"
[[ "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || die "--repo must be OWNER/REPO"
if [ -n "$ssg_pin" ] || [ -n "$ssg_pin_sha512" ]; then
  [[ "$ssg_pin" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "--ssg-version must be X.Y.Z and needs --ssg-sha512"
  [[ "$ssg_pin_sha512" =~ ^[0-9a-f]{128}$ ]] || die "--ssg-sha512 must be the 128-character sha512 of the zip and needs --ssg-version"
fi
[ -t 0 ] || die "stdin is not a terminal; signing needs an operator to read the review and confirm"
version="${tag#v}"
prerelease=false
case "$version" in *-*) prerelease=true ;; esac
kit="${PATCHMON_RELEASE_SIGNING_DIR:-$HOME/.patchmon-release-signing}"
seed_file="$kit/agent-release.seed"
signer="$kit/patchmon-sign"
manifest="$kit/kit.manifest"
keys_pin="$kit/production-keys.pin"
root_pin="$kit/root-keys.pin"
team_pin="$kit/apple-team.pin"
kit_bundle="$kit/keys.bundle"
record="$kit/release.record"
record_bundle="$kit/shipped-release.bundle"

gh_bin="$(command -v gh)" || die "gh is required"
go_on_path="$(command -v go)" || die "go is required"
export PATH=/usr/bin:/bin
gh() { "$gh_bin" "$@"; }
for tool in tar shasum awk sed cmp sync readlink dirname basename stat mktemp find grep sort uniq tr wc head tail seq cut; do
  command -v "$tool" > /dev/null || die "$tool is required in /usr/bin or /bin"
done
[ -x /usr/bin/git ] || die "/usr/bin/git is required"
[ -x /bin/pwd ] || die "/bin/pwd is required"
[ "$(uname -s)" = "Darwin" ] && [ -x /usr/bin/codesign ] || die "releases include the macOS agents, which are checked with /usr/bin/codesign; sign on a Mac"
for tool in /usr/sbin/pkgutil /usr/sbin/spctl /usr/bin/xcrun /usr/bin/lipo /usr/bin/plutil; do
  [ -x "$tool" ] || die "$tool is required to check PatchMonAgent.pkg"
done
for tool in stapler lipo; do
  /usr/bin/xcrun --find "$tool" > /dev/null 2>&1 || die "${tool} needs the Xcode command line tools; install them with xcode-select --install"
done
[ ! -t 1 ] || [ -x /usr/bin/less ] || die "/usr/bin/less is required to show the review"
real_path() {
  local p="$1" t n=0
  while [ -L "$p" ]; do
    n=$((n + 1))
    [ "$n" -le 40 ] || return 1
    t="$(readlink "$p")"
    case "$t" in /*) p="$t" ;; *) p="$(dirname "$p")/$t" ;; esac
  done
  printf '%s/%s\n' "$(cd "$(dirname "$p")" && pwd -P)" "$(basename "$p")"
}
go_bin="$(real_path "$go_on_path")" || die "could not resolve go on PATH"
[ -f "$go_bin" ] && [ -x "$go_bin" ] || die "${go_bin} is not an executable file"

if [ "$(uname -s)" = "Darwin" ]; then
  mode_of() { stat -f %Lp "$1"; }; owner_of() { stat -f %u "$1"; }
else
  mode_of() { stat -c %a "$1"; }; owner_of() { stat -c %u "$1"; }
fi
private_file() {
  [ -f "$1" ] && [ ! -L "$1" ] || die "$1 is missing or not a regular file"
  [ "$(owner_of "$1")" = "$(id -u)" ] || die "$1 must be owned by you"
  case "$(mode_of "$1")" in *[2367]? | *[2367]) die "$1 must not be writable by group or others" ;; esac
}
sha256_of() { shasum -a 256 "$1" | awk '{ print $1 }'; }
cleangit() {
  env -i PATH=/usr/bin:/bin HOME="$build_home" ${SSH_AUTH_SOCK:+SSH_AUTH_SOCK="$SSH_AUTH_SOCK"} \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 /usr/bin/git -c core.attributesFile=/dev/null "$@"
}
[ -d "$kit" ] && [ ! -L "$kit" ] || die "$kit is missing; install the kit with docker/install-signing-kit.sh"
kit="$(cd "$kit" && pwd -P)"
[ "$(owner_of "$kit")" = "$(id -u)" ] || die "$kit must be owned by you"
[ "$(mode_of "$kit")" = "700" ] || die "$kit must be mode 700"
for f in "$seed_file" "$signer" "$manifest" "$keys_pin" "$root_pin" "$team_pin"; do private_file "$f"; done
for f in "$seed_file" "$keys_pin" "$root_pin" "$team_pin"; do
  [ "$(mode_of "$f")" = "600" ] || die "$f must be mode 600"
done

self="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)/$(basename "${BASH_SOURCE[0]}")"
[ "$self" = "$kit/sign-release.sh" ] || die "run the installed copy, $kit/sign-release.sh, not $self"
private_file "$self"
manifest_sum() { awk -v n="$1" '$1 == "sha256" && $2 == n { print $3 }' "$manifest"; }
[ "$(sha256_of "$self")" = "$(manifest_sum sign-release.sh)" ] || die "$self does not match $manifest; reinstall the kit"
[ "$(sha256_of "$signer")" = "$(manifest_sum patchmon-sign)" ] || die "$signer does not match $manifest; reinstall the kit"
kit_commit="$(awk '$1 == "commit" { print $2 }' "$manifest")"
printf '%s\n' "Signing kit from ${kit_commit}"

read_pin() {
  local keys k
  keys="$(LC_ALL=C sort -u "$1")"
  [ -n "$keys" ] || die "$1 is empty"
  while IFS= read -r k; do
    [[ "$k" =~ ^[A-Za-z0-9+/]{43}=$ ]] || die "$1 must hold one base64 key per line"
  done <<< "$keys"
  printf '%s\n' "$keys"
}
pinned_keys="$(read_pin "$keys_pin")"
pinned_roots="$(read_pin "$root_pin")"
apple_team="$(cat "$team_pin")"
[[ "$apple_team" =~ ^[A-Z0-9]{10}$ ]] || die "$team_pin must hold the 10-character Apple Developer Team ID that codesigns the macOS agents"
darwin_req="identifier \"net.patchmon.agent\" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = \"${apple_team}\""
darwin_team="TeamIdentifier=${apple_team}"
root_args=""
while IFS= read -r k; do root_args="${root_args} --root ${k}"; done <<< "$pinned_roots"
if [ -e "$kit_bundle" ]; then
  private_file "$kit_bundle"
  # shellcheck disable=SC2086
  "$signer" verify-bundle $root_args --release "$kit_bundle" > /dev/null || die "$kit_bundle does not verify against $root_pin as a release bundle"
fi

if tar --version 2> /dev/null | grep -q bsdtar; then
  tar_create() { COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata --uid 0 --gid 0 --uname root --gname root -czf "$@"; }
else
  tar_create() { tar --no-xattrs --owner=0 --group=0 --numeric-owner -czf "$@"; }
fi

work="$(mktemp -d)"
work="$(cd "$work" && pwd -P)"
record_tmp=""
bundle_tmp=""
trap 'rm -rf "$work"; rm -f "$record_tmp" "$bundle_tmp"' EXIT

build_home="$work/home"
mkdir -m 700 "$build_home"
git_dir="$(cleangit rev-parse --path-format=absolute --git-common-dir 2> /dev/null)" || die "run this from a PatchMon clone"
remote=""
for r in $(cleangit remote); do
  case "$(cleangit remote get-url "$r")" in
    "git@github.com:${repo}.git" | "git@github.com:${repo}" | \
    "ssh://git@github.com/${repo}.git" | "ssh://git@github.com/${repo}")
      remote="$r"; break ;;
  esac
done
[ -n "$remote" ] || die "no SSH git remote points at github.com/${repo}; the signing clone must fetch over SSH (git@github.com:${repo}.git)"

draft_release_id() {
  local found
  found="$(gh api --paginate "repos/${repo}/releases?per_page=100" \
    --jq ".[] | select(.tag_name == \"${tag}\") | \"\\(.id) \\(.draft) \\(.prerelease)\"")"
  [ -n "$found" ] || die "no release exists for ${tag}; create it as a draft with its notes first"
  [ "$(printf '%s\n' "$found" | wc -l | tr -d ' ')" = "1" ] || die "more than one release uses ${tag}"
  # shellcheck disable=SC2086
  set -- $found
  [ "$#" = 3 ] && [[ "$1" =~ ^[0-9]+$ ]] || die "could not read the release for ${tag}"
  [ "$2" = "true" ] || die "the release for ${tag} is already published; refusing to replace its assets"
  [ "$3" = "$prerelease" ] || die "the release for ${tag} has prerelease=$3, but the tag says ${prerelease}"
  printf '%s\n' "$1"
}

tag_commit() {
  local ref obj_type obj_sha
  ref="$(gh api "repos/${repo}/git/ref/tags/$1" --jq '"\(.object.type) \(.object.sha)"')" \
    || die "tag $1 does not exist on ${repo}"
  obj_type="${ref%% *}"; obj_sha="${ref#* }"
  if [ "$obj_type" = "tag" ]; then
    ref="$(gh api "repos/${repo}/git/tags/${obj_sha}" --jq '"\(.object.type) \(.object.sha)"')"
    obj_type="${ref%% *}"; obj_sha="${ref#* }"
  fi
  [ "$obj_type" = "commit" ] && [[ "$obj_sha" =~ ^[0-9a-f]{40}$ ]] || die "tag $1 does not point at a commit"
  printf '%s\n' "$obj_sha"
}

check_tag() {
  local obj_sha
  obj_sha="$(tag_commit "$tag")"
  [ "$obj_sha" = "$want_sha" ] || die "tag ${tag} on ${repo} is ${obj_sha}, not ${want_sha}"
}

find_run() {
  local workflow="$1" last="$2" out="$3" id=""
  id="$(printf '%s\n' "$out" | sed -n "s|^https://github.com/${repo}/actions/runs/\([0-9][0-9]*\)$|\1|p" | head -n 1)"
  if [ -z "$id" ]; then
    for _ in $(seq 1 30); do
      sleep 5
      id="$(gh run list -R "$repo" --workflow "$workflow" --event workflow_dispatch --limit 20 \
        --json databaseId,headBranch,headSha,event \
        --jq "[.[] | select(.event == \"workflow_dispatch\" and .headBranch == \"${tag}\" and .headSha == \"${want_sha}\" and .databaseId > ${last})] | sort_by(.databaseId) | .[0].databaseId // empty")"
      [ -n "$id" ] && break
    done
  fi
  [[ "$id" =~ ^[0-9]+$ ]] || die "could not find the ${workflow} run; the draft is left unpublished"
  local seen="" err="" n
  for n in $(seq 1 12); do
    seen="$(gh run view "$id" -R "$repo" --json event,headBranch,headSha --jq '"\(.event) \(.headBranch) \(.headSha)"' 2>"$work/run-view.err")" && [ -n "$seen" ] && break
    err="$(cat "$work/run-view.err")"
    seen=""
    [ "$n" -lt 12 ] && sleep 5
  done
  [ -n "$seen" ] || die "could not read run ${id} after 12 attempts: ${err}"
  [ "$seen" = "workflow_dispatch ${tag} ${want_sha}" ] || die "run ${id} is not the ${workflow} dispatch for ${tag}"
  printf '%s\n' "$id"
}

last_run_id() {
  local id
  id="$(gh run list -R "$repo" --workflow "$1" --event workflow_dispatch --limit 1 --json databaseId --jq '.[0].databaseId // 0')"
  [[ "$id" =~ ^[0-9]+$ ]] || die "could not list $1 runs"
  printf '%s\n' "$id"
}

require_jobs() {
  local id="$1" job conclusion
  shift
  for job in "$@"; do
    conclusion="$(gh run view "$id" -R "$repo" --json jobs --jq ".jobs[] | select(.name == \"${job}\") | .conclusion")"
    [ "$conclusion" = "success" ] || die "job '${job}' in run ${id} concluded '${conclusion}'; the draft is left unpublished"
  done
}

printf '%s\n' "==> Checking ${tag} on ${repo}"
release_id="$(draft_release_id)"
check_tag

published_count() {
  local names n
  names="$(gh api --paginate "repos/${repo}/releases?per_page=100" --jq '.[] | select(.draft == false) | .tag_name')" || return 1
  n="$(printf '%s' "$names" | awk 'NF { c++ } END { print c + 0 }')"
  [[ "$n" =~ ^[0-9]+$ ]] || return 1
  printf '%s\n' "$n"
}
tag_re='^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$'
rec_tag=""; rec_commit=""
if [ -e "$record" ]; then
  private_file "$record"
  [ "$(mode_of "$record")" = "600" ] || die "$record must be mode 600"
  rec_tag="$(awk '$1 == "tag" { print $2 }' "$record")"
  rec_commit="$(awk '$1 == "commit" { print $2 }' "$record")"
  rec_count="$(awk '$1 == "published" { print $2 }' "$record")"
  rec_bundle="$(awk '$1 == "bundle" { print $2 }' "$record")"
  [[ "$rec_tag" =~ $tag_re ]] && [[ "$rec_commit" =~ ^[0-9a-f]{40}$ ]] && [[ "$rec_count" =~ ^[0-9]+$ ]] \
    && [[ "$rec_bundle" =~ ^([0-9a-f]{64}|none)$ ]] \
    || die "$record is not a valid signing record; it needs the lines 'tag vX.Y.Z', 'commit <40-hex sha>', 'published <count>' and 'bundle <sha256 of ${record_bundle}, or none>'"
  [ "$first_release" = false ] || die "--first-release is only for a kit with no signing record; ${record} exists"
  now_count="$(published_count)" || die "could not count the published releases on ${repo}"
  [ "$now_count" -ge "$rec_count" ] \
    || die "GitHub lists ${now_count} published releases, fewer than the ${rec_count} recorded after ${rec_tag}; a release was deleted or unpublished"
  [ "$(tag_commit "$rec_tag")" = "$rec_commit" ] || die "tag ${rec_tag} no longer points at the recorded ${rec_commit}"
  printf '%s\n' "Last release signed with this kit: ${rec_tag} (${rec_commit})"
  if [ "$rec_bundle" != none ]; then
    private_file "$record_bundle"
    [ "$(sha256_of "$record_bundle")" = "$rec_bundle" ] \
      || die "$record_bundle is not the bundle ${record} names; put the keys.bundle published with ${rec_tag} there, or fix the 'bundle' line"
    [ -e "$kit_bundle" ] || die "${rec_tag} shipped a key bundle; put the latest bundle in $kit_bundle"
    # shellcheck disable=SC2086
    "$signer" verify-bundle $root_args --release --covers "$record_bundle" "$kit_bundle" > /dev/null \
      || die "$kit_bundle does not keep every statement of the bundle shipped with ${rec_tag}"
    printf '%s\n' "Key bundle keeps every statement shipped with ${rec_tag}"
  fi
else
  [ "$first_release" = true ] || die "no signing record at ${record}; pass --first-release only for the first release signed with this kit"
  printf '%s\n' "WARNING: --first-release: the review baseline and the key bundle coverage check come from GitHub's" >&2
  printf '%s\n' "WARNING: release list, which anyone with write access can edit. Check both by hand." >&2
  prev_bundle_tag="$(gh api --paginate "repos/${repo}/releases?per_page=100" \
    --jq '.[] | select(.draft == false and any(.assets[]; .name == "keys.bundle")) | "\(.published_at) \(.tag_name)"' \
    | LC_ALL=C sort -r | head -n 1 | awk '{ print $2 }')"
  if [ -n "$prev_bundle_tag" ]; then
    [[ "$prev_bundle_tag" =~ $tag_re ]] || die "unexpected release tag ${prev_bundle_tag}"
    [ -e "$kit_bundle" ] || die "${prev_bundle_tag} shipped keys.bundle; put the latest bundle in $kit_bundle"
    mkdir -p "$work/prev-bundle"
    gh release download "$prev_bundle_tag" -R "$repo" -p keys.bundle -D "$work/prev-bundle"
    # shellcheck disable=SC2086
    "$signer" verify-bundle $root_args --release --covers "$work/prev-bundle/keys.bundle" "$kit_bundle" > /dev/null \
      || die "$kit_bundle does not keep every statement of the keys.bundle published with ${prev_bundle_tag}"
    printf '%s\n' "Key bundle keeps every statement published with ${prev_bundle_tag}"
  fi
fi

cleangit fetch --quiet --no-tags "$remote" "+refs/heads/main:refs/remotes/${remote}/main" || die "could not fetch main from ${remote}"
cleangit cat-file -e "${want_sha}^{commit}" 2> /dev/null || die "${want_sha} is not in ${remote}/main"
cleangit merge-base --is-ancestor "$want_sha" "refs/remotes/${remote}/main" || die "${want_sha} is not on ${repo} main"
if [ -n "$rec_commit" ]; then
  cleangit cat-file -e "${rec_commit}^{commit}" 2> /dev/null || die "the recorded ${rec_commit} (${rec_tag}) is not in this clone"
  cleangit merge-base --is-ancestor "$rec_commit" "$want_sha" || die "${want_sha} does not descend from ${rec_commit}, the last release signed with this kit (${rec_tag})"
fi

printf '%s\n' "==> Checking out ${want_sha}"
src="$work/src"
sgit() { cleangit -C "$src" "$@"; }
cleangit clone --quiet --template= --shared --no-checkout "$git_dir" "$src"
sgit -c advice.detachedHead=false checkout --quiet --detach "$want_sha"
[ "$(sgit rev-parse HEAD)" = "$want_sha" ] || die "checkout is not at ${want_sha}"
[ -z "$(sgit status --porcelain --ignored)" ] || die "checkout is not clean"
sgit ls-files -z > "$work/names"
[ "$(tr -d '\0 -~' < "$work/names" | wc -c | tr -d ' ')" = "0" ] || die "a path at ${want_sha} has a byte outside printable ASCII; rename it"
tracked="$(tr '\0' '\n' < "$work/names" | sort)"
bad="$(grep -iE '^(agent-source-code|docker)/' <<< "$tracked" | grep -vE '^[A-Za-z0-9._/-]+$' || true)"
[ -z "$bad" ] || die "paths under agent-source-code/ and docker/ at ${want_sha} may use only A-Z a-z 0-9 . _ / and -; rename these: $(printf '%s\n' "$bad" | cat -v)"
odd="$(sgit ls-files -s -- agent-source-code | awk '$1 != "100644" && $1 != "100755"' | cut -f2-)"
[ -z "$odd" ] || die "these paths under agent-source-code at ${want_sha} are not regular files (symlinks or submodules): $(printf '%s\n' "$odd" | LC_ALL=C cat -v)"
case_dups="$(awk -F/ '{ p = $1; print p; for (i = 2; i <= NF; i++) { p = p "/" $i; print p } }' <<< "$tracked" \
  | sort -u | tr '[:upper:]' '[:lower:]' | sort | uniq -d)"
[ -z "$case_dups" ] || die "paths at ${want_sha} differ only in case, which a case-insensitive checkout merges: $(printf '%s\n' "$case_dups" | LC_ALL=C cat -v)"
on_disk="$(cd "$src" && find . -path ./.git -prune -o ! -type d -print | sed 's|^\./||' | LC_ALL=C sort)"
[ "$tracked" = "$on_disk" ] || die "the files checked out at ${want_sha} are not exactly the tracked files, with the same case"
for f in agent-source-code/go.mod agent-source-code/go.sum agent-source-code/internal/release/release.go agent-source-code/internal/release/roots.go \
  agent-source-code/internal/release/edgekeys.go agent-source-code/internal/release/previewkeys.go agent-source-code/internal/release/keys.bundle; do
  grep -qxF "$f" <<< "$tracked" || die "${f} is not tracked at ${want_sha} under exactly that name"
done
licence_files=(LICENSE THIRD-PARTY-NOTICES)
if grep -qxF agent-source-code/ee/LICENSE <<< "$tracked"; then licence_files+=(LICENSE-ENTERPRISE); fi
if [ "$repo" = PatchMon/PatchMon ]; then
  for f in LICENSE LICENSE-ENTERPRISE THIRD-PARTY-NOTICES agent-source-code/ee/LICENSE; do
    grep -qxF "$f" <<< "$tracked" || die "${f} is not tracked at ${want_sha}; a public release needs every licence text"
  done
fi
[ -n "$ssg_pin" ] || grep -qxF docker/ssg-release.pin <<< "$tracked" || die "docker/ssg-release.pin is not tracked at ${want_sha} under exactly that name"
attr_files="$(printf '%s\n' "$tracked" | grep -iE '(^|/)\.gitattributes$' || true)"
root_attrs='* text=auto
*.js text eol=lf
*.jsx text eol=lf
*.ts text eol=lf
*.tsx text eol=lf
*.json text eol=lf
*.jsonc text eol=lf
*.md text eol=lf
*.yml text eol=lf
*.yaml text eol=lf
*.toml text eol=lf
*.prisma text eol=lf
*.sql text eol=lf
*.sh text eol=lf
*.bash text eol=lf
*.css text eol=lf
*.html text eol=lf
*.xml text eol=lf
*.svg text eol=lf
*.txt text eol=lf
*.env text eol=lf
*.env.* text eol=lf
*.config.js text eol=lf
*.config.ts text eol=lf
*.png binary
*.jpg binary
*.jpeg binary
*.gif binary
*.ico binary
*.woff binary
*.woff2 binary
*.ttf binary
*.eot binary
*.pdf binary
*.zip binary
*.tar.gz binary
*.gz binary
*.exe binary
*.dll binary
*.so binary
*.dylib binary
*.db binary
*.sqlite binary
*.sqlite3 binary
SHA256SUMS text eol=lf
package-lock.json text eol=lf
yarn.lock text eol=lf
pnpm-lock.yaml text eol=lf'
agent_attrs='* text=auto
*.go text eol=lf
*.mod text eol=lf
*.sum text eol=lf
*.yml text eol=lf
*.yaml text eol=lf
*.json text eol=lf
*.md text eol=lf
*.txt text eol=lf
*.sh text eol=lf
*.bash text eol=lf
Makefile text eol=lf
*.bat text eol=crlf
*.cmd text eol=crlf
*.ps1 text eol=crlf
*.png binary
*.jpg binary
*.jpeg binary
*.gif binary
*.ico binary
*.pdf binary
*.zip binary
*.tar binary
*.gz binary
*.exe binary
*.dll binary
*.so binary
*.dylib binary
*.gitignore text eol=lf
*.gitattributes text eol=lf'
while IFS= read -r f; do
  [ -n "$f" ] || continue
  [ -f "$src/$f" ] && [ ! -L "$src/$f" ] || die "$f at ${want_sha} is not a regular file"
  attr_lines="$(awk '!/^[[:space:]]*(#|$)/ { $1 = $1; print }' "$src/$f")"
  case "$(printf '%s' "$f" | LC_ALL=C tr '[:upper:]' '[:lower:]')" in
    .gitattributes) allowed="$root_attrs" ;;
    agent-source-code/.gitattributes) allowed="$agent_attrs" ;;
    agent-source-code/*) die "$f at ${want_sha} sets attributes inside agent-source-code; only agent-source-code/.gitattributes may, from the list in sign-release.sh" ;;
    *)
      if [ -n "$(grep -Ew 'filter|working-tree-encoding|ident' <<< "$attr_lines" || true)" ]; then
        die "$f at ${want_sha} sets filter, working-tree-encoding or ident, which make the checkout differ from the reviewed text"
      fi
      continue
      ;;
  esac
  while IFS= read -r l; do
    [ -z "$l" ] || grep -qxF -- "$l" <<< "$allowed" \
      || die "$f at ${want_sha} has the attribute line '$(printf '%s' "$l" | LC_ALL=C cat -v)', which sign-release.sh does not allow; checkout attributes can change the bytes built into the agent"
  done <<< "$attr_lines"
done <<< "$attr_files"

go_path="$(dirname "$go_bin"):/usr/bin:/bin"
go_dirs="$(cd "$work" && env -i PATH="$go_path" HOME="$HOME" GOENV=off GOTOOLCHAIN=local "$go_bin" env GOPATH GOMODCACHE)" || die "could not run go env"
mkdir -m 700 "$work/gocache"
build() {
  env -i PATH="$go_path" HOME="$build_home" TMPDIR="${TMPDIR:-/tmp}" \
    GOPATH="$(sed -n 1p <<< "$go_dirs")" GOMODCACHE="$(sed -n 2p <<< "$go_dirs")" GOCACHE="$work/gocache" \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 \
    GOENV=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly GOWORK=off CGO_ENABLED=0 GOFIPS140=off \
    GOPROXY=https://proxy.golang.org,direct GOSUMDB=sum.golang.org GOAMD64=v1 GOARM64=v8.0 GO386=sse2 "$@"
}
want_go="$(cd "$src/agent-source-code" && build "$go_bin" mod edit -json | awk -F'"' '$2 == "Go" { print "go" $4; exit }')" \
  || die "could not read agent-source-code/go.mod at ${want_sha} with go mod edit"
[[ "$want_go" =~ ^go[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || die "could not read the Go version from agent-source-code/go.mod at ${want_sha}"
have_go="$(cd "$work" && build "$go_bin" env GOVERSION)" || die "could not run go env"
[ "$have_go" = "$want_go" ] || die "go on PATH is ${have_go}; the release needs ${want_go} (what CI uses). Put that toolchain first on PATH"
go_line="$(cd "$work" && build "$go_bin" version)" || die "could not run go version"
go_locs="$(cd "$work" && build "$go_bin" env GOROOT GOTOOLDIR)" || die "could not run go env"
go_root="$(sed -n 1p <<< "$go_locs")"
go_tools="$(sed -n 2p <<< "$go_locs")"
[ "$(real_path "$go_root/bin/go")" = "$go_bin" ] || die "${go_bin} is not ${go_root}/bin/go; put the toolchain's own bin directory first on PATH"
[ -f "$go_root/go.env" ] && [ ! -L "$go_root/go.env" ] || die "${go_root}/go.env is missing or not a regular file"
while IFS= read -r l || [ -n "$l" ]; do
  case "$l" in
    "" | "#"* | GOPROXY=https://proxy.golang.org,direct | GOSUMDB=sum.golang.org | GOTOOLCHAIN=auto | GOTOOLCHAIN=local) ;;
    *) die "${go_root}/go.env sets '$(printf '%s' "$l" | LC_ALL=C cat -v)'; build releases with an unmodified Go distribution" ;;
  esac
done < "$go_root/go.env"
env_names=(GOFLAGS GOEXPERIMENT GOPROXY GOSUMDB GONOSUMDB GOINSECURE GOPRIVATE GONOPROXY GOTOOLCHAIN GOFIPS140)
go_env="$(cd "$work" && build "$go_bin" env "${env_names[@]}")" || die "could not run go env"
[ "$go_env" = $'-mod=readonly\n\nhttps://proxy.golang.org,direct\nsum.golang.org\n\n\n\n\nlocal\noff' ] \
  || die "go env ${env_names[*]} is not what the release build sets. It shows:
$(printf '%s\n' "$go_env" | LC_ALL=C cat -v)"
toolchain="go ${go_line#go version }"
for f in "go:$go_root/bin/go" "go.env:$go_root/go.env" "compile:$go_tools/compile" "link:$go_tools/link" "asm:$go_tools/asm"; do
  [ -f "${f#*:}" ] && [ ! -L "${f#*:}" ] || die "${f#*:} is missing or not a regular file"
  toolchain="${toolchain}"$'\n'"${f%%:*}-sha256 $(sha256_of "${f#*:}")"
done
toolchain_quoted="'$(printf '%s' "$toolchain" | awk 'NR > 1 { printf "\x27, \x27" } { printf "%s", $0 }')'"
printf '%s\n' "Toolchain at ${go_root}:"
awk '{ print "  " $0 }' <<< "$toolchain"
(cd "$src/agent-source-code" && build "$go_bin" mod verify > /dev/null) || die "go mod verify failed"
mod_print="$(cd "$src/agent-source-code" && build "$go_bin" mod edit -print)" || die "could not read agent-source-code/go.mod at ${want_sha} with go mod edit"
local_replace="$(awk '{ sub(/\/\/.*/, "") } /=>/ { r = $0; sub(/.*=>[[:space:]]*/, "", r); sub(/[[:space:]]+$/, "", r); n = split(r, f, /[[:space:]]+/); if (n == 1 || f[1] ~ /^"?(\.|\/)/) print }' <<< "$mod_print")"
[ -z "$local_replace" ] || die "agent-source-code/go.mod at ${want_sha} replaces a module with a local directory, which the review shows only as file names: $(printf '%s\n' "$local_replace" | LC_ALL=C cat -v)"

pub="$("$signer" public-key --key-file "$seed_file")"
[[ "$pub" =~ ^[A-Za-z0-9+/]{43}=$ ]] || die "could not derive the public key from the seed"
source_keys() {
  local block line keys="" pkg="$src/agent-source-code/internal/release"
  [ "$(cat "$pkg"/*.go | grep -c "^var $1 = ")" = "1" ] || die "$1 must be declared exactly once in internal/release at ${want_sha}"
  block="$(awk -v v="$1" '$0 == "var " v " = []string{" { f = 1; next } f && /^\}$/ { exit } f' "$pkg/$2")"
  while IFS= read -r line; do
    if [[ "$line" =~ ^[[:space:]]*$ ]] || [[ "$line" =~ ^[[:space:]]*// ]]; then continue; fi
    [[ "$line" =~ ^[[:space:]]*\"([A-Za-z0-9+/]{43}=)\",[[:space:]]*$ ]] || die "unexpected line in $1 at ${want_sha}"
    keys="${keys}${BASH_REMATCH[1]}"$'\n'
  done <<< "$block"
  if [ "${3:-}" = ordered ]; then printf '%s' "$keys"; else printf '%s' "$keys" | LC_ALL=C sort -u; fi
}
key_refs="$(build "$signer" key-refs "$src/agent-source-code" 2>&1)" \
  || die "the key lists are used outside their declaring files at ${want_sha}:
$(printf '%s\n' "$key_refs" | LC_ALL=C cat -v)"
prod_keys="$(source_keys productionKeyList release.go)"
root_keys="$(source_keys rootKeyList roots.go)"
[ -n "$root_keys" ] || die "rootKeyList at ${want_sha} is empty or not in the multi-line form; releases are refused until the root key is in the source"
[ "$root_keys" = "$pinned_roots" ] || die "rootKeyList at ${want_sha} is not exactly the key set in ${root_pin}"
[ "$(source_keys rootKeyList roots.go ordered)" = "$(awk 'NF' "$root_pin")" ] \
  || die "rootKeyList at ${want_sha} does not list the roots in the order of ${root_pin}; the order is the roots' authority, oldest first"
[ "$prod_keys" = "$pinned_keys" ] \
  || die "productionKeyList at ${want_sha} is not exactly the key set in ${keys_pin}"
printf '%s\n' "$pinned_keys" | grep -qxF "$pub" || die "the seed's key ${pub} is not in ${keys_pin}"
embedded_bundle="$src/agent-source-code/internal/release/keys.bundle"
[ -f "$embedded_bundle" ] && [ ! -L "$embedded_bundle" ] || die "agent-source-code/internal/release/keys.bundle is missing at ${want_sha}"
if [ -e "$kit_bundle" ]; then
  cmp -s "$embedded_bundle" "$kit_bundle" || die "agent-source-code/internal/release/keys.bundle at ${want_sha} is not ${kit_bundle}; commit the kit bundle there first"
else
  [ ! -s "$embedded_bundle" ] || die "agent-source-code/internal/release/keys.bundle at ${want_sha} is not empty, but the kit has no keys.bundle"
fi
printf '%s\n' "Signing key ${pub}"

cleangit fetch --quiet --no-tags "$remote" "+refs/tags/v*:refs/tags/v*" || die "could not fetch the release tags from ${remote}"
if [ -n "$rec_commit" ]; then
  review_tag="$rec_tag"
else
  review_tag="$(gh api --paginate "repos/${repo}/releases?per_page=100" \
    --jq '.[] | select(.draft == false) | "\(.published_at) \(.tag_name)"' \
    | LC_ALL=C sort -r | awk -v t="$tag" '$2 != t && $2 ~ /^v[0-9]+\.[0-9]+\.[0-9]+$/ { print $2; exit }')"
fi
review_diff() {
  sgit --no-pager diff --no-color --no-ext-diff --no-textconv --text "$@" | LC_ALL=C cat -v
}
if [ -n "$review_tag" ]; then
  [[ "$review_tag" =~ $tag_re ]] || die "unexpected release tag ${review_tag}"
  if [ -n "$rec_commit" ]; then review_base="$rec_commit"; else review_base="$(tag_commit "$review_tag")"; fi
  sgit cat-file -e "${review_base}^{commit}" 2> /dev/null || die "${review_base} (${review_tag}) is not in this clone; fetch it first"
  sgit merge-base --is-ancestor "$review_base" "$want_sha" \
    || die "the review baseline ${review_tag} (${review_base}) is not an ancestor of ${want_sha}"
  if [ -z "$rec_commit" ]; then
    [ "$(sgit rev-parse "${review_base}:agent-source-code")" != "$(sgit rev-parse "${want_sha}:agent-source-code")" ] \
      || die "agent-source-code at the review baseline ${review_tag} (${review_base}) is the same tree as at ${want_sha}, so the review would show nothing"
  fi
  review_date="$(sgit show -s --format=%cI "$review_base")"
  review_count="$(sgit rev-list --count "${review_base}..${want_sha}" -- agent-source-code)"
else
  review_base="$(sgit hash-object -t tree /dev/null)"
fi
binaries="$(sgit diff --numstat --no-renames "$review_base" "$want_sha" -- agent-source-code \
  | awk -F'\t' '$1 == "-" { print $3 }' \
  | grep -Ev '^agent-source-code/(ee/)?packaging/macos/app/Resources/[A-Za-z0-9_.-]+\.(pdf|png|icns)$' || true)"
[ -z "$binaries" ] || die "binary files changed in agent-source-code since the review baseline, which the review cannot show: $(printf '%s\n' "$binaries" | LC_ALL=C cat -v)"
changed="$(sgit diff --name-only --no-renames --diff-filter=d "$review_base" "$want_sha" -- agent-source-code)"
huge="$(sgit ls-tree -r -l "$want_sha" -- agent-source-code | CHANGED="$changed" awk -F'\t' '
  BEGIN { n = split(ENVIRON["CHANGED"], a, "\n"); for (i = 1; i <= n; i++) c[a[i]] = 1 }
  { split($1, m, " "); if (c[$2] && m[4] + 0 > 1048576) print $2 }')"
[ -z "$huge" ] || die "files over 1 MiB changed in agent-source-code since the review baseline: $(printf '%s\n' "$huge" | LC_ALL=C cat -v)"
# Exempt only the ee/ path: also exempting the old path, as binaries= above does, would let a binary there through unreviewed.
text_changed="$(grep -Ev '^$|^agent-source-code/ee/packaging/macos/app/Resources/[A-Za-z0-9_.-]+\.(pdf|png|icns)$' <<< "$changed" || true)"
if [ -n "$text_changed" ]; then
  [ "$(awk -v c="$want_sha" '{ print c ":" $0 }' <<< "$text_changed" | sgit cat-file --batch-check='%(objecttype)' | LC_ALL=C sort -u)" = blob ] \
    || die "a file changed in agent-source-code since the review baseline is not a blob at ${want_sha}"
  nuls="$(awk -v c="$want_sha" '{ print c ":" $0 }' <<< "$text_changed" | sgit cat-file --batch='%(objecttype)' | tr -dc '\000' | wc -c | tr -d ' ')"
  if [ "$nuls" != 0 ]; then
    while IFS= read -r p; do
      [ "$(sgit cat-file blob "${want_sha}:${p}" | tr -d '\000' | wc -c | tr -d ' ')" = "$(sgit cat-file -s "${want_sha}:${p}")" ] \
        || die "${p} changed in agent-source-code since the review baseline and contains a NUL byte, which the review cannot show"
    done <<< "$text_changed"
    die "a file changed in agent-source-code since the review baseline contains a NUL byte, which the review cannot show"
  fi
fi
review_file="$work/review-${tag}.txt"
{
  if [ -n "$review_tag" ]; then
    range="${review_base}..${want_sha}"
    printf '%s\n' "==> Review baseline: ${review_tag} (${review_base}, committed ${review_date}); signing ${want_sha}"
    commits_change="commits change"
    [ "$review_count" != 1 ] || commits_change="commit changes"
    printf '%s\n' "==> ${review_count} ${commits_change} agent-source-code from ${review_tag} to ${want_sha}"
    [ "$first_release" = false ] || printf '%s\n' "==> --first-release: this baseline is the latest published vX.Y.Z on GitHub; check it is the release you expect"
    printf '%s\n' "==> Toolchain at ${go_root}:"
    awk '{ print "  " $0 }' <<< "$toolchain"
    printf '%s\n' "==> Dependency changes: agent-source-code/go.mod"
    review_diff "$range" -- agent-source-code/go.mod
    printf '%s\n' "==> Dependency changes: module versions added (+), removed (-) or with a changed hash (~) in agent-source-code/go.sum"
    sgit --no-pager diff --no-color --no-ext-diff --no-textconv --text "$range" -- agent-source-code/go.sum \
      | awk '/^[-+][^-+]/ { k = substr($1, 2) " " $2; seen[k] = seen[k] substr($1, 1, 1) }
        END { for (k in seen) { if (index(seen[k], "+") && index(seen[k], "-")) print "~ " k " (hash changed)"; else print substr(seen[k], 1, 1) " " k } }' \
      | LC_ALL=C sort | LC_ALL=C cat -v
    printf '%s\n' "==> Everything else compiled into the agent: agent-source-code/"
    review_diff "$range" -- agent-source-code ':(exclude)agent-source-code/go.mod' ':(exclude)agent-source-code/go.sum'
    printf '%s\n' "==> The rest of the repository (every changed path)"
    review_diff --name-status --no-renames "$range" -- . ':(exclude)agent-source-code'
  else
    printf '%s\n' "==> Toolchain at ${go_root}:"
    awk '{ print "  " $0 }' <<< "$toolchain"
    printf '%s\n' "==> No published vX.Y.Z release (pre-releases are not baselines); review all of agent-source-code/ at ${want_sha} before confirming"
  fi
  printf '%s\n' "==> Shown in full at ${want_sha}: .gitattributes files, .lfsconfig, docker/ssg-release.pin, and the pin and patch of the mas the agents run as root"
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    grep -qxF "$f" <<< "$tracked" || continue
    printf '%s\n' "--- ${f}"
    LC_ALL=C cat -v "$src/$f"
  done <<< "${attr_files}"$'\n'".lfsconfig"$'\n'"docker/ssg-release.pin"$'\n'"agent-source-code/packaging/macos/mas/mas.pin"$'\n'"agent-source-code/packaging/macos/mas/mas-patchmon.patch"
} > "$review_file"
printf '%s\n' "==> The review is in ${review_file} ($(wc -l < "$review_file" | tr -d ' ') lines)"
if [ -t 1 ]; then
  env -i PATH=/usr/bin:/bin TERM="${TERM:-dumb}" LESSSECURE=1 /usr/bin/less "$review_file" || die "could not show ${review_file}"
else
  printf '%s\n' "Read ${review_file} in full before confirming."
fi
printf 'Type the first 12 characters of %s to confirm you read the whole review and to sign it: ' "$want_sha"
read -r answer || die "no confirmation"
[ "$answer" = "${want_sha:0:12}" ] || die "confirmation did not match; nothing signed"

banned="$(grep -Eho '"[A-Za-z0-9+/]{43}="' \
  "$src/agent-source-code/internal/release/edgekeys.go" \
  "$src/agent-source-code/internal/release/previewkeys.go" | tr -d '"')"
[ -n "$banned" ] || die "could not read the edge and preview keys at ${want_sha}"
if [ -e "$kit_bundle" ]; then
  for k in $banned; do
    [ -z "$(awk -v k="$k" '$1 == "endorse" && $3 == k' "$kit_bundle")" ] || die "$kit_bundle endorses an edge or preview key"
  done
fi

targets="linux/amd64 linux/arm64 linux/386 linux/arm freebsd/amd64 freebsd/arm64 freebsd/386 freebsd/arm windows/amd64 windows/arm64 darwin/amd64 darwin/arm64"
darwin_names="patchmon-agent-darwin-amd64 patchmon-agent-darwin-arm64"
mkdir -p "$work/agents" "$work/sigs/agents" "$work/sigs/ssg" "$work/ssg-content" "$work/check"
expected=""
printf '%s\n' "==> Building agents ${version} with ${have_go}"
for target in $targets; do
  goos="${target%/*}"; goarch="${target#*/}"
  suffix=""; [ "$goos" = "windows" ] && suffix=".exe"
  name="patchmon-agent-${goos}-${goarch}${suffix}"
  set -- GOOS="$goos" GOARCH="$goarch"
  [ "$goarch" = "arm" ] && set -- "$@" GOARM=6
  (cd "$src/agent-source-code" && build "$@" "$go_bin" build -trimpath -buildvcs=true \
    -ldflags="-s -w -X patchmon-agent/internal/pkgversion.Version=${version}" \
    -o "$work/agents/$name" ./cmd/patchmon-agent)
  expected="${expected}${name}"$'\n'
done

[ "$(cd "$work/agents" && find . -mindepth 1 | sed "s|^\./||" | LC_ALL=C sort)" = "$(printf '%s' "$expected" | LC_ALL=C sort)" ] \
  || die "the built agents are not exactly the expected set"
[ -z "$(sgit status --porcelain --ignored)" ] || die "the build modified the checkout"

printf '%s\n' "==> Checking the key lists linked into the agent"
mkdir -p "$work/analysis"
(cd "$src/agent-source-code" && build GOOS=linux GOARCH=amd64 "$go_bin" build -trimpath -buildvcs=true \
  -ldflags="-X patchmon-agent/internal/pkgversion.Version=${version}" \
  -o "$work/analysis/patchmon-agent" ./cmd/patchmon-agent)
linked="$("$signer" binary-keys "$work/analysis/patchmon-agent")" || die "could not read the key lists linked into the agent at ${want_sha}"
linked_list() { printf '%s\n' "$linked" | awk -v l="$1" '$1 == l { print $2 }' | LC_ALL=C sort -u; }
[ "$(linked_list production)" = "$pinned_keys" ] || die "the production keys linked into the agent at ${want_sha} are not exactly ${keys_pin}"
[ "$(linked_list root)" = "$pinned_roots" ] || die "the root keys linked into the agent at ${want_sha} are not exactly ${root_pin}"
if printf '%s\n' "$linked" | grep -qxE 'list (edge|preview)'; then die "the agent at ${want_sha} links an edge or preview key list"; fi
[ -z "$(sgit status --porcelain --ignored)" ] || die "the analysis build modified the checkout"
printf '%s\n' "Linked key lists match the pins"

printf '%s\n' "==> Checking the agents"
bins=""
for name in $expected; do
  f="$work/agents/$name"
  [ -f "$f" ] && [ ! -L "$f" ] || die "$name is not a regular file"
  info="$(cd "$work" && build "$go_bin" version -m "$f")" || die "$name has no Go build information"
  has() { printf '%s\n' "$info" | grep -qx $'\tbuild\t'"$1"; }
  if printf '%s\n' "$info" | grep -q $'\tbuild\t-tags='; then die "$name was built with build tags"; fi
  has "vcs.revision=${want_sha}" || die "$name does not record ${want_sha}"
  has "vcs.modified=false" || die "$name was built from a modified tree"
  has "CGO_ENABLED=0" || die "$name was not built with CGO_ENABLED=0"
  has "-trimpath=true" || die "$name was not built with -trimpath"
  case "$name" in
    *-amd64*) has "GOAMD64=v1" || die "$name is not GOAMD64=v1" ;;
    *-386*) has "GO386=sse2" || die "$name is not GO386=sse2" ;;
    *-arm64*) has "GOARM64=v8.0" || die "$name is not GOARM64=v8.0" ;;
    *-arm) has "GOARM=6" || die "$name is not GOARM=6" ;;
  esac
  if printf '%s\n' "$info" | grep -q -e $'\tbuild\tGOEXPERIMENT=' -e $'\tbuild\tGOFIPS140='; then die "$name was built with GOEXPERIMENT or GOFIPS140"; fi
  while IFS= read -r k; do
    grep -aqF "$k" "$f" || die "$name does not contain pinned key $k"
  done <<< "$pinned_keys"$'\n'"$pinned_roots"
  for k in $banned; do
    if grep -aqF "$k" "$f"; then die "$name contains an edge or preview key"; fi
  done
  bins="${bins} ${f}"
done

printf '%s\n' "==> Codesigning the darwin agents on GitHub"
mkdir -p "$work/darwin-local" "$work/darwin-ci" "$work/darwin-cmp"
for name in $darwin_names; do mv "$work/agents/$name" "$work/darwin-local/$name"; done
last="$(last_run_id release-macos.yml)"
out="$(gh workflow run release-macos.yml -R "$repo" --ref "$tag")"
mac_run="$(find_run release-macos.yml "$last" "$out")"
printf '%s\n' "macOS run ${mac_run}"
rc=0
/usr/bin/perl -e '$t = shift; defined($p = fork) or die "fork: $!\n"; if (!$p) { exec @ARGV or die "exec $ARGV[0]: $!\n" } $SIG{ALRM} = sub { kill "TERM", $p; sleep 5; kill "KILL", $p; waitpid $p, 0; exit 124 }; alarm $t; waitpid $p, 0; exit($? & 127 ? 128 + ($? & 127) : $? >> 8)' 3600 "$gh_bin" run watch "$mac_run" -R "$repo" --exit-status > /dev/null || rc=$?
[ "$rc" != 124 ] || die "macOS run ${mac_run} did not finish within 60 minutes; nothing was signed and the draft is untouched. Check the run, then start again"
[ "$rc" = 0 ] || die "macOS run ${mac_run} failed; nothing was signed"
require_jobs "$mac_run" "Build and codesign the darwin agents"
gh run download "$mac_run" -R "$repo" -n darwin-release-agents -D "$work/darwin-ci"
[ "$(cd "$work/darwin-ci" && find . -mindepth 1 | sed "s|^\./||" | LC_ALL=C sort)" = "$(tr ' ' '\n' <<< "$darwin_names" | LC_ALL=C sort)" ] \
  || die "the artefact of macOS run ${mac_run} is not exactly ${darwin_names}"
printf '%s\n' "==> Checking the codesigned darwin agents against the local build"
for name in $darwin_names; do
  f="$work/darwin-ci/$name"
  case "$name" in *-arm64) arch=arm64 ;; *) arch=x86_64 ;; esac
  [ -f "$f" ] && [ ! -L "$f" ] || die "$name from run ${mac_run} is not a regular file"
  /usr/bin/codesign --verify --strict -R "=${darwin_req}" "$f" 2> /dev/null \
    || die "$name from run ${mac_run} fails strict validation or is not signed as net.patchmon.agent by Developer ID team ${apple_team}"
  info="$(/usr/bin/codesign -d --verbose=4 "$f" 2>&1)" || die "could not read the code signature of $name"
  grep -qx "Identifier=net.patchmon.agent" <<< "$info" || die "$name is not signed as net.patchmon.agent"
  grep -qxF "$darwin_team" <<< "$info" || die "$name is not signed by team ${apple_team}"
  grep -qxF "Format=Mach-O thin (${arch})" <<< "$info" || die "$name is not a thin ${arch} Mach-O"
  grep -Eq '^CodeDirectory .* flags=0x[0-9a-f]+\([^)]*runtime' <<< "$info" || die "$name is not signed with the hardened runtime"
  [ "$(grep '^Executable Segment flags=' <<< "$info" || true)" = "Executable Segment flags=0x1" ] \
    || die "$name does not have executable segment flags 0x1"
  ci_runtime="$(sed -n 's/^Runtime Version=//p' <<< "$info")"
  ents="$(/usr/bin/codesign -d --entitlements - "$f" 2> /dev/null)" || die "could not read the entitlements of $name"
  [ -z "$ents" ] || die "$name from run ${mac_run} carries entitlements"
  cp "$f" "$work/darwin-cmp/$name.ci"
  cp "$work/darwin-local/$name" "$work/darwin-cmp/$name.local"
  /usr/bin/codesign --force --options runtime --sign - "$work/darwin-cmp/$name.local" 2> /dev/null || die "could not ad-hoc sign the local $name"
  local_runtime="$(/usr/bin/codesign -d --verbose=4 "$work/darwin-cmp/$name.local" 2>&1 | sed -n 's/^Runtime Version=//p')"
  [ -n "$local_runtime" ] && [ "$ci_runtime" = "$local_runtime" ] \
    || die "$name from run ${mac_run} has runtime version '${ci_runtime}', the local build '${local_runtime}'"
  for c in local ci; do
    /usr/bin/codesign --remove-signature "$work/darwin-cmp/$name.$c" || die "could not remove the code signature from the $c $name"
  done
  "$signer" darwin-compare "$arch" "$f" "$work/darwin-cmp/$name.ci" "$work/darwin-cmp/$name.local" \
    || die "$name from run ${mac_run} differs from the local build of ${want_sha} beyond its code signature"
  cp "$f" "$work/agents/$name"
  printf '%s\n' "${name}: Developer ID ${apple_team}, hardened runtime, no entitlements, same bytes as the local build without the code signature"
done

pkg_name=PatchMonAgent.pkg
printf '%s\n' "==> Checking ${pkg_name} from macOS run ${mac_run}"
mkdir -p "$work/pkg-ci" "$work/pkg"
gh run download "$mac_run" -R "$repo" -n darwin-release-pkg -D "$work/pkg-ci" \
  || die "could not download artefact darwin-release-pkg from macOS run ${mac_run}; nothing was signed"
[ "$(cd "$work/pkg-ci" && find . -mindepth 1 | sed "s|^\./||")" = "$pkg_name" ] \
  || die "the pkg artefact of macOS run ${mac_run} is not exactly ${pkg_name}"
pkg="$work/pkg/$pkg_name"
[ -f "$work/pkg-ci/$pkg_name" ] && [ ! -L "$work/pkg-ci/$pkg_name" ] || die "${pkg_name} from run ${mac_run} is not a regular file"
cp "$work/pkg-ci/$pkg_name" "$pkg"
pkg_sig="$(/usr/sbin/pkgutil --check-signature "$pkg" 2>&1 | sed 's/^[[:space:]]*//')" || die "${pkg_name} from run ${mac_run} fails pkgutil --check-signature"
grep -qx 'Status: signed by a developer certificate issued by Apple for distribution' <<< "$pkg_sig" \
  || die "${pkg_name} is not signed with a Developer ID certificate"
grep -qx 'Notarization: trusted by the Apple notary service' <<< "$pkg_sig" || die "${pkg_name} is not notarised"
grep -q '^Signed with a trusted timestamp on: ' <<< "$pkg_sig" || die "${pkg_name} has no trusted timestamp"
pkg_chain="$(sed -n 's/^\([0-9][0-9]*\)\. /\1 /p' <<< "$pkg_sig")"
[ "$(sed -n 2,3p <<< "$pkg_chain")" = $'2 Developer ID Certification Authority\n3 Apple Root CA' ] && [ "$(wc -l <<< "$pkg_chain" | tr -d ' ')" = 3 ] \
  && [[ "$(head -n 1 <<< "$pkg_chain")" =~ ^1\ Developer\ ID\ Installer:\ .*\ \(${apple_team}\)$ ]] \
  || die "${pkg_name} is not signed by a Developer ID Installer certificate of team ${apple_team}"
/usr/bin/xcrun stapler validate "$pkg" > /dev/null 2>&1 || die "${pkg_name} has no valid stapled notarisation ticket"
pkg_gk="$(/usr/sbin/spctl -a -vv -t install "$pkg" 2>&1)" || die "Gatekeeper rejects ${pkg_name}"
grep -qx 'source=Notarized Developer ID' <<< "$pkg_gk" || die "Gatekeeper does not accept ${pkg_name} as notarised Developer ID (are Gatekeeper assessments disabled?)"
grep -qx "origin=Developer ID Installer: .* (${apple_team})" <<< "$pkg_gk" \
  || die "Gatekeeper does not accept ${pkg_name} as signed by team ${apple_team}"
/usr/sbin/pkgutil --expand-full "$pkg" "$work/pkg/x" > /dev/null || die "could not expand ${pkg_name}"
[ -z "$(find "$work/pkg/x" ! -type f ! -type d)" ] || die "${pkg_name} contains something other than regular files and directories"
agent_pkg="PatchMonAgent-component.pkg"
app_pkg="PatchMonAgentApp-component.pkg"
app_path="${app_pkg}/Payload/PatchMon Agent.app"
pkg_layout="$(printf '%s\n' "${licence_files[@]/#/${agent_pkg}/Payload/}" Distribution Resources Resources/conclusion.txt Resources/readme.txt Resources/welcome.txt \
  "$agent_pkg" "${agent_pkg}/Bom" "${agent_pkg}/PackageInfo" "${agent_pkg}/Payload" "${agent_pkg}/Payload/patchmon-agent" \
  "${agent_pkg}/Payload/mas" "${agent_pkg}/Payload/mas-LICENSE" "${agent_pkg}/Payload/mas-patchmon.patch" \
  "${agent_pkg}/Scripts" "${agent_pkg}/Scripts/postinstall" "${agent_pkg}/Scripts/preinstall" \
  "$app_pkg" "${app_pkg}/Bom" "${app_pkg}/PackageInfo" "${app_pkg}/Payload" "$app_path" | LC_ALL=C sort)"
[ "$(cd "$work/pkg/x" && find . -mindepth 1 -path "./${app_path}/*" -prune -o -print | sed 's|^\./||' | LC_ALL=C sort)" = "$pkg_layout" ] \
  || die "${pkg_name} does not hold exactly the agent component, the app component and the installer texts"
macos_src="$src/agent-source-code/ee/packaging/macos"
for f in scripts/preinstall:"${agent_pkg}/Scripts/preinstall" scripts/postinstall:"${agent_pkg}/Scripts/postinstall" \
  resources/welcome.txt:Resources/welcome.txt resources/readme.txt:Resources/readme.txt resources/conclusion.txt:Resources/conclusion.txt; do
  cmp -s "$macos_src/${f%%:*}" "$work/pkg/x/${f#*:}" || die "${f#*:} in ${pkg_name} is not agent-source-code/ee/packaging/macos/${f%%:*} at ${want_sha}"
done
for f in "${licence_files[@]}"; do
  case "$f" in LICENSE-ENTERPRISE) from=ee/LICENSE ;; *) from="$f" ;; esac
  cmp -s "$src/agent-source-code/${from}" "$work/pkg/x/${agent_pkg}/Payload/${f}" || die "${f} in ${pkg_name} is not agent-source-code/${from} at ${want_sha}"
done
xml_flat() { tr '\n\t' '  ' | sed -E 's/>[[:space:]]+</></g; s/^[[:space:]]+//; s/[[:space:]]+$//'; }
dist_bundles="<pkg-ref id=\"net.patchmon.agent.app.pkg\"><bundle-version><bundle CFBundleShortVersionString=\"${version}\" CFBundleVersion=\"${version%%-*}\" id=\"net.patchmon.agent.app\" path=\"PatchMon Agent.app\"/></bundle-version></pkg-ref><pkg-ref id=\"net.patchmon.agent.pkg\"><bundle-version/></pkg-ref>"
dist_want="$(sed "s/@VERSION@/${version}/g" "$macos_src/distribution.xml" | xml_flat | sed "s|</installer-gui-script>\$|${dist_bundles}</installer-gui-script>|")"
dist_got="$(xml_flat < "$work/pkg/x/Distribution" \
  | sed -E 's/^(<\?xml version="1\.0" encoding="utf-8") standalone="yes"\?>/\1?>/; s/ installKBytes="[0-9]+" updateKBytes="[0-9]+">#/>/g')"
[ "$dist_got" = "$dist_want" ] \
  || die "the Distribution of ${pkg_name} is not agent-source-code/ee/packaging/macos/distribution.xml at ${want_sha} as productbuild writes it"
for c in "${agent_pkg}:net.patchmon.agent.pkg:/usr/local/libexec/patchmon" "${app_pkg}:net.patchmon.agent.app.pkg:/Applications"; do
  IFS=: read -r c_dir c_id c_loc <<< "$c"
  info_line="$(grep -o '<pkg-info [^>]*>' "$work/pkg/x/${c_dir}/PackageInfo")" || die "${c_dir} in ${pkg_name} has no pkg-info"
  for a in "identifier=\"${c_id}\"" "version=\"${version}\"" "install-location=\"${c_loc}\""; do
    grep -qF " ${a}" <<< "$info_line" || die "${c_dir} in ${pkg_name} does not have ${a}"
  done
done
fat="$work/pkg/x/${agent_pkg}/Payload/patchmon-agent"
[ "$(/usr/bin/lipo -archs "$fat" 2> /dev/null | tr ' ' '\n' | awk 'NF' | LC_ALL=C sort | tr '\n' ' ')" = "arm64 x86_64 " ] \
  || die "the agent in ${pkg_name} is not a universal binary of exactly arm64 and x86_64"
for arch in arm64 x86_64; do
  case "$arch" in arm64) name=patchmon-agent-darwin-arm64 ;; *) name=patchmon-agent-darwin-amd64 ;; esac
  /usr/bin/lipo -thin "$arch" -output "$work/pkg/slice-${arch}" "$fat" || die "could not extract the ${arch} slice from the agent in ${pkg_name}"
  cmp -s "$work/pkg/slice-${arch}" "$work/agents/$name" || die "the ${arch} slice of the agent in ${pkg_name} is not exactly the checked ${name}"
done
app="$work/pkg/x/${app_path}"
app_req="identifier \"net.patchmon.agent.app\" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = \"${apple_team}\""
/usr/bin/codesign --verify --deep --strict -R "=${app_req}" "$app" 2> /dev/null \
  || die "PatchMon Agent.app in ${pkg_name} fails strict validation or is not signed as net.patchmon.agent.app by Developer ID team ${apple_team}"
for arch in arm64 x86_64; do
  info="$(/usr/bin/codesign -d --verbose=4 --arch "$arch" "$app" 2>&1)" || die "could not read the ${arch} code signature of PatchMon Agent.app"
  grep -qxF "$darwin_team" <<< "$info" || die "PatchMon Agent.app (${arch}) is not signed by team ${apple_team}"
  grep -Eq '^CodeDirectory .* flags=0x[0-9a-f]+\([^)]*runtime' <<< "$info" || die "PatchMon Agent.app (${arch}) is not signed with the hardened runtime"
done
ents="$(/usr/bin/codesign -d --entitlements - "$app" 2> /dev/null)" || die "could not read the entitlements of PatchMon Agent.app"
[ -z "$ents" ] || die "PatchMon Agent.app in ${pkg_name} carries entitlements"
[ "$(/usr/bin/plutil -extract CFBundleShortVersionString raw -o - "$app/Contents/Info.plist" 2> /dev/null)" = "$version" ] \
  || die "PatchMon Agent.app in ${pkg_name} is not version ${version}"
mas_pin="$src/agent-source-code/packaging/macos/mas/mas.pin"
[ -f "$mas_pin" ] && [ ! -L "$mas_pin" ] || die "agent-source-code/packaging/macos/mas/mas.pin is missing at ${want_sha}"
mas_pin_value() { awk -F= -v k="$1" '$1 == k { print substr($0, length(k) + 2); n++ } END { if (n != 1) exit 1 }' "$mas_pin"; }
mas_version="$(mas_pin_value version)" || die "mas.pin at ${want_sha} must set version exactly once"
mas_commit="$(mas_pin_value commit)" || die "mas.pin at ${want_sha} must set commit exactly once"
mas_license_sha="$(mas_pin_value license_sha256)" || die "mas.pin at ${want_sha} must set license_sha256 exactly once"
mas_patch_sha="$(mas_pin_value patch_sha256)" || die "mas.pin at ${want_sha} must set patch_sha256 exactly once"
[[ "$mas_patch_sha" =~ ^[0-9a-f]{64}$ ]] || die "mas.pin at ${want_sha} must hold patch_sha256=<64 hex>"
[ "$(sha256_of "$src/agent-source-code/packaging/macos/mas/mas-patchmon.patch")" = "$mas_patch_sha" ] || die "mas-patchmon.patch at ${want_sha} does not match mas.pin"
cmp -s "$src/agent-source-code/packaging/macos/mas/mas-patchmon.patch" "$work/pkg/x/${agent_pkg}/Payload/mas-patchmon.patch" \
  || die "mas-patchmon.patch in ${pkg_name} is not agent-source-code/packaging/macos/mas/mas-patchmon.patch at ${want_sha}"
[[ "$mas_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] && [[ "$mas_commit" =~ ^[0-9a-f]{40}$ ]] && [[ "$mas_license_sha" =~ ^[0-9a-f]{64}$ ]] \
  || die "mas.pin at ${want_sha} must hold version=X.Y.Z, commit=<40 hex> and license_sha256=<64 hex>"
[ "$(sed -n 's/^const PatchMonTeamID = "\([A-Z0-9]\{10\}\)"$/\1/p' "$src/agent-source-code/ee/macos/mas.go")" = "$apple_team" ] \
  || die "PatchMonTeamID in ee/macos/mas.go at ${want_sha} is not ${apple_team}, so the agents would refuse the bundled mas"
mas_bin="$work/pkg/x/${agent_pkg}/Payload/mas"
[ "$(sha256_of "$work/pkg/x/${agent_pkg}/Payload/mas-LICENSE")" = "$mas_license_sha" ] || die "mas-LICENSE in ${pkg_name} is not the licence pinned in mas.pin"
[ "$(/usr/bin/lipo -archs "$mas_bin" 2> /dev/null | tr ' ' '\n' | awk 'NF' | LC_ALL=C sort | tr '\n' ' ')" = "arm64 x86_64 " ] \
  || die "mas in ${pkg_name} is not a universal binary of exactly arm64 and x86_64"
mas_req="identifier \"net.patchmon.mas\" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = \"${apple_team}\""
/usr/bin/codesign --verify --strict -R "=${mas_req}" "$mas_bin" 2> /dev/null \
  || die "mas in ${pkg_name} fails strict validation or is not signed as net.patchmon.mas by Developer ID team ${apple_team}"
for arch in arm64 x86_64; do
  info="$(/usr/bin/codesign -d --verbose=4 --arch "$arch" "$mas_bin" 2>&1)" || die "could not read the ${arch} code signature of mas"
  grep -qxF "Identifier=net.patchmon.mas" <<< "$info" || die "mas (${arch}) is not signed as net.patchmon.mas"
  grep -qxF "$darwin_team" <<< "$info" || die "mas (${arch}) is not signed by team ${apple_team}"
  grep -Eq '^CodeDirectory .* flags=0x[0-9a-f]+\([^)]*runtime' <<< "$info" || die "mas (${arch}) is not signed with the hardened runtime"
  grep -q '^Timestamp=' <<< "$info" || die "mas (${arch}) has no secure timestamp"
  /usr/bin/lipo -thin "$arch" -output "$work/pkg/mas-${arch}" "$mas_bin" || die "could not extract the ${arch} slice of mas"
  LC_ALL=C grep -a -q -F "$mas_commit" "$work/pkg/mas-${arch}" || die "mas (${arch}) was not built from commit ${mas_commit}"
  LC_ALL=C grep -a -q -F "does not run the App Store installer fallback" "$work/pkg/mas-${arch}" || die "mas (${arch}) does not carry the patch that disables its installer fallback"
  for denied in /usr/sbin/installer /usr/bin/mdimport; do
    ! LC_ALL=C grep -a -q -F "$denied" "$work/pkg/mas-${arch}" || die "mas (${arch}) still references ${denied}"
  done
done
ents="$(/usr/bin/codesign -d --entitlements - "$mas_bin" 2> /dev/null)" || die "could not read the entitlements of mas"
[ -z "$ents" ] || die "mas in ${pkg_name} carries entitlements"
printf '%s\n' "${pkg_name}: Developer ID Installer ${apple_team}, notarised and stapled, agent is the checked darwin agents, scripts and texts match ${want_sha}, app and mas ${mas_version} signed by ${apple_team} with the hardened runtime"

printf '%s\n' "==> Fetching SCAP content"
if [ -z "$ssg_pin" ]; then
  pin_file="$src/docker/ssg-release.pin"
  [ -f "$pin_file" ] && [ ! -L "$pin_file" ] || die "docker/ssg-release.pin is missing at ${want_sha}"
  ssg_pin="$(awk -F= '$1 == "version" { print $2; exit }' "$pin_file")"
  ssg_pin_sha512="$(awk -F= '$1 == "sha512" { print $2; exit }' "$pin_file")"
  [[ "$ssg_pin" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] && [[ "$ssg_pin_sha512" =~ ^[0-9a-f]{128}$ ]] \
    || die "docker/ssg-release.pin at ${want_sha} must hold version=X.Y.Z and sha512=<128 hex>"
fi
ssg_version="$("$signer" ssg-fetch --version "$ssg_pin" --sha512 "$ssg_pin_sha512" --dest "$work/ssg" | tail -n 1)"
[ "$ssg_version" = "$ssg_pin" ] || die "fetched SCAP content is not ${ssg_pin}"
[ -z "$(find "$work/ssg" -mindepth 1 ! -type f)" ] || die "SCAP content contains something other than regular files"
source_line="$(head -n 1 "$work/ssg/.ssg-source")"
zip_sha="${source_line#"scap-security-guide-${ssg_version}.zip sha256 "}"
[ "$zip_sha" != "$source_line" ] && [[ "$zip_sha" =~ ^[0-9a-f]{64}$ ]] || die "invalid SCAP source record"
printf '%s\n' "SCAP content ${ssg_version}, zip sha256 ${zip_sha}"
cp "$work"/ssg/ssg-*-ds.xml "$work/ssg/.ssg-version" "$work/ssg/.ssg-source" "$work/ssg-content/"

printf '%s\n' "==> Signing"
# shellcheck disable=SC2086
"$signer" sign --key-file "$seed_file" --channel release --version "$version" $bins
"$signer" sign-ssg --key-file "$seed_file" --channel release --version "$ssg_version" "$work"/ssg/ssg-*-ds.xml
"$signer" sign --key-file "$seed_file" --channel release --version "$version" --os darwin --arch pkg "$pkg"
# shellcheck disable=SC2086
"$signer" verify --channel release --key "$pub" $bins "$pkg" "$work"/ssg/ssg-*-ds.xml > /dev/null
printf '%s\n' "Verified every signature against ${pub}"

printf '%s\n' "==> Checking that the server reads ${version} from every agent"
(cd "$src/server-source-code" && build "$go_bin" build -trimpath -buildvcs=false -o "$work/analysis/agent-files" ./cmd/agent-files) \
  || die "could not build the server's agent check at ${want_sha}"
[ -z "$(sgit status --porcelain --ignored)" ] || die "building the server's agent check modified the checkout"
# Server code from the commit runs next to the signing key: deny by default, and never attached to the terminal.
agent_check_profile='(version 1)(deny default)(allow process-exec (literal (param "BIN")))
(allow file-read* (subpath (param "WORK")) (subpath "/usr/lib") (subpath "/System/Library") (subpath "/System/Volumes/Preboot/Cryptexes") (literal "/") (literal "/dev/null") (literal "/dev/urandom"))
(allow file-read-metadata)(allow sysctl-read)'
if ! (cd "$work" && env -i PATH=/usr/bin:/bin /usr/bin/sandbox-exec -D BIN="$work/analysis/agent-files" -D WORK="$work" -p "$agent_check_profile" \
  "$work/analysis/agent-files" "$version" "$work/agents" < /dev/null > "$work/agent-files.txt" 2> "$work/agent-files.err"); then
  head -c 8192 "$work/agent-files.err" | LC_ALL=C cat -v >&2
  die "the server at ${want_sha} does not read ${version} from every signed agent, so those hosts would never update"
fi
served="$(for name in $expected; do printf '%s  %s\n' "$(sha256_of "$work/agents/$name")" "$name"; done | LC_ALL=C sort)"
[ "$(LC_ALL=C sort "$work/agent-files.txt")" = "$served" ] || die "the server at ${want_sha} does not offer exactly the signed agents"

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

printf '%s\n' "==> Uploading to the ${tag} draft"
uploads="$bins $pkg ${pkg}.sig $ssg_archive $sig_archive"
if [ -e "$kit_bundle" ]; then
  cp "$kit_bundle" "$work/keys.bundle"
  uploads="$uploads $work/keys.bundle"
fi
# shellcheck disable=SC2086
gh release upload "$tag" -R "$repo" --clobber $uploads

printf '%s\n' "==> Starting the publish run"
last="$(last_run_id docker.yml)"
out="$(gh workflow run docker.yml -R "$repo" --ref "$tag" -f push=true -f release_publish=true)"
run_id="$(find_run docker.yml "$last" "$out")"
printf '%s\n' "Publish run ${run_id}"
gh run watch "$run_id" -R "$repo" --exit-status > /dev/null || die "publish run ${run_id} failed; the draft is left unpublished"
require_jobs "$run_id" "Fetch the draft release" "Verify the locally signed release" "Smoke-test the release agent" \
  "Build server binaries" "Build release image" "Generate release SBOMs" "Attest release image" "Publish release binaries, checksums and provenance"

want_assets="SHA256SUMS
sbom-source.cdx.json
release-signatures-${tag}.tar.gz
ssg-content-${tag}.tar.gz
${pkg_name}
${pkg_name}.sig"
servers=""
for name in $expected; do
  want_assets="${want_assets}"$'\n'"${name}"$'\n'"${name}.sig"
done
[ -e "$kit_bundle" ] && want_assets="${want_assets}"$'\n'"keys.bundle"
for arch in amd64 arm64 386 arm; do
  servers="${servers} patchmon-server-linux-${arch}"
  want_assets="${want_assets}"$'\n'"patchmon-server-linux-${arch}"
done
check_assets() {
  [ "$(gh api --paginate "repos/${repo}/releases/${release_id}/assets?per_page=100" --jq '.[].name' | LC_ALL=C sort)" \
    = "$(printf '%s\n' "$want_assets" | LC_ALL=C sort)" ] || die "the draft's assets are not exactly the expected set"
}

printf '%s\n' "==> Checking the draft"
[ "$(draft_release_id)" = "$release_id" ] || die "the draft release for ${tag} changed during the run"
check_tag
check_assets
gh release download "$tag" -R "$repo" -D "$work/check" \
  -p 'patchmon-agent-*' -p 'patchmon-server-linux-*' -p SHA256SUMS \
  -p "ssg-content-${tag}.tar.gz" -p "release-signatures-${tag}.tar.gz" -p keys.bundle -p "$pkg_name" -p "${pkg_name}.sig"
sums="$work/check/SHA256SUMS"
[ "$(awk 'END { print NR }' "$sums")" = "17" ] || die "SHA256SUMS does not have exactly 17 lines"
sum_for() {
  local n
  n="$(awk -v f="$1" '$2 == f || $2 == "*" f { c++ } END { print c + 0 }' "$sums")"
  [ "$n" = "1" ] || die "SHA256SUMS lists $1 ${n} times"
  awk -v f="$1" '$2 == f || $2 == "*" f { print $1 }' "$sums"
}
for name in $expected; do
  local_sum="$(sha256_of "$work/agents/$name")"
  [ "$(sha256_of "$work/check/$name")" = "$local_sum" ] || die "the uploaded $name differs from the local build"
  [ "$(sha256_of "$work/check/$name.sig")" = "$(sha256_of "$work/agents/$name.sig")" ] || die "the uploaded $name.sig differs from the local signature"
  [ "$(sum_for "$name")" = "$local_sum" ] || die "SHA256SUMS does not match the local build of $name"
done
for name in $servers; do
  [ "$(sum_for "$name")" = "$(sha256_of "$work/check/$name")" ] || die "the uploaded $name does not match SHA256SUMS"
done
pkg_sum="$(sha256_of "$pkg")"
[ "$(sha256_of "$work/check/$pkg_name")" = "$pkg_sum" ] || die "the uploaded ${pkg_name} differs from the checked one"
[ "$(sha256_of "$work/check/${pkg_name}.sig")" = "$(sha256_of "${pkg}.sig")" ] || die "the uploaded ${pkg_name}.sig differs from the local signature"
[ "$(sum_for "$pkg_name")" = "$pkg_sum" ] || die "SHA256SUMS does not match the checked ${pkg_name}"
checked="ssg-content-${tag}.tar.gz release-signatures-${tag}.tar.gz"
[ -e "$kit_bundle" ] && checked="$checked keys.bundle"
for f in $checked; do
  [ "$(sha256_of "$work/check/$f")" = "$(sha256_of "$work/$f")" ] || die "the uploaded $f differs from the local build"
done

printf '%s\n' "==> Tagging the release image"
mkdir -p "$work/digest"
gh run download "$run_id" -R "$repo" -n release-image-digest -D "$work/digest"
[ -f "$work/digest/digest" ] && [ ! -L "$work/digest/digest" ] || die "run ${run_id} has no image digest"
digest="$(head -n 1 "$work/digest/digest")"
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || die "run ${run_id} recorded an invalid image digest"
printf '%s\n' "Image ${digest}"
last="$(last_run_id release-promote.yml)"
out="$(gh workflow run release-promote.yml -R "$repo" --ref "$tag" -f digest="$digest")"
promote_id="$(find_run release-promote.yml "$last" "$out")"
printf '%s\n' "Promote run ${promote_id}"
gh run watch "$promote_id" -R "$repo" --exit-status > /dev/null || die "promote run ${promote_id} failed; the draft is left unpublished"
require_jobs "$promote_id" "Tag the release image"

printf '%s\n' "==> Publishing ${tag}"
[ "$(draft_release_id)" = "$release_id" ] || die "the draft release for ${tag} changed during the promote run"
check_tag
check_assets
gh api -X PATCH "repos/${repo}/releases/${release_id}" -F draft=false --jq '"Published \(.html_url)"'

final_count="$(published_count)" || die "${tag} is published, but the published releases could not be counted. Write ${record} (mode 600) by hand with the lines 'tag ${tag}', 'commit ${want_sha}', 'published <published release count>', 'bundle <sha256 of ${kit_bundle}, or none>', ${toolchain_quoted}, and copy ${kit_bundle} to ${record_bundle} when the release shipped one"
shipped=none
if [ -e "$kit_bundle" ]; then
  shipped="$(sha256_of "$kit_bundle")"
  bundle_tmp="$(mktemp "$kit/.shipped-release.bundle.XXXXXX")"
  cp "$kit_bundle" "$bundle_tmp"
  chmod 600 "$bundle_tmp"
  [ "$(sha256_of "$bundle_tmp")" = "$shipped" ] || die "could not copy $kit_bundle"
fi
record_tmp="$(mktemp "$kit/.release.record.XXXXXX")"
printf 'tag %s\ncommit %s\npublished %s\nbundle %s\n%s\n' "$tag" "$want_sha" "$final_count" "$shipped" "$toolchain" > "$record_tmp"
chmod 600 "$record_tmp"
by_hand="write ${record} (mode 600) by hand with the lines 'tag ${tag}', 'commit ${want_sha}', 'published ${final_count}', 'bundle ${shipped}', ${toolchain_quoted}"
sync || die "${tag} is published, but the signing record could not be flushed to disk; ${by_hand}, and copy ${kit_bundle} to ${record_bundle} when the bundle line is not none"
if [ "$shipped" != none ]; then
  mv -f "$bundle_tmp" "$record_bundle" \
    || die "${tag} is published, but ${record_bundle} could not be replaced; copy ${kit_bundle} to ${record_bundle} (mode 600) and ${by_hand}"
fi
mv -f "$record_tmp" "$record" \
  || die "${tag} is published, but ${record} could not be replaced, so it still names the release before; ${by_hand}"
sync || die "${tag} is recorded, but the kit directory could not be flushed to disk; check ${record} says 'tag ${tag}' before the next release"
printf '%s\n' "Recorded ${tag} (${want_sha}) in ${record}"
