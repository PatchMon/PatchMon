#!/usr/bin/env bash
# Installs the release signing kit from a reviewed commit on main: docker/install-signing-kit.sh [--repo OWNER/REPO] <reviewed-sha>
# Run it from a PatchMon PRO clone. It shows what changed since the installed kit (or the last release tag), asks you to
# confirm, then builds patchmon-sign and copies sign-release.sh from that commit into the kit directory.
set -euo pipefail
set +x
unset GH_HOST GH_REPO GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN
for v in $(compgen -e); do
  case "$v" in GIT_*) unset "$v" ;; esac
done

die() { echo "error: $*" >&2; exit 1; }
case ":${PATH:-}:" in *::*) die "PATH has an empty entry, which runs commands from the current directory; remove it" ;; esac
IFS=: read -r -a path_dirs <<< "$PATH"
for d in "${path_dirs[@]}"; do
  case "$d" in /*) ;; *) die "PATH entry '${d}' is not absolute; remove it" ;; esac
done

usage="usage: $0 [--repo OWNER/REPO] [--allow-downgrade] <reviewed-sha>"
repo="PatchMon/PatchMon"
allow_downgrade=false
while [ $# -gt 0 ]; do
  case "$1" in
    --repo) [ $# -ge 2 ] || die "$usage"; repo="$2"; shift 2 ;;
    --allow-downgrade) allow_downgrade=true; shift ;;
    -*) die "$usage" ;;
    *) break ;;
  esac
done
[ $# -eq 1 ] || die "$usage"
sha="$1"
[[ "$sha" =~ ^[0-9a-f]{40}$ ]] || die "the reviewed commit must be a full 40-character sha"
[[ "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || die "--repo must be OWNER/REPO"
kit="${PATCHMON_RELEASE_SIGNING_DIR:-$HOME/.patchmon-release-signing}"
for tool in go awk shasum; do
  command -v "$tool" > /dev/null || die "$tool is required"
done
[ -x /usr/bin/git ] || die "/usr/bin/git is required"

if [ "$(uname -s)" = "Darwin" ]; then
  owner_of() { stat -f %u "$1"; }
else
  owner_of() { stat -c %u "$1"; }
fi
if [ -e "$kit" ]; then
  [ -d "$kit" ] && [ ! -L "$kit" ] || die "$kit is not a directory"
  [ "$(owner_of "$kit")" = "$(id -u)" ] || die "$kit must be owned by you"
else
  mkdir -m 700 "$kit"
fi
chmod 700 "$kit"

work="$(mktemp -d)"
work="$(cd "$work" && pwd -P)"
trap 'rm -rf "$work"' EXIT
build_home="$work/home"
mkdir -m 700 "$build_home"
cleangit() {
  env -i PATH=/usr/bin:/bin HOME="$build_home" ${SSH_AUTH_SOCK:+SSH_AUTH_SOCK="$SSH_AUTH_SOCK"} \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 /usr/bin/git -c core.attributesFile=/dev/null "$@"
}

git_dir="$(cleangit rev-parse --path-format=absolute --git-common-dir 2> /dev/null)" || die "run this from a PatchMon PRO clone"
remote=""
for r in $(cleangit remote); do
  case "$(cleangit remote get-url "$r")" in
    "git@github.com:${repo}.git" | "git@github.com:${repo}" | \
    "ssh://git@github.com/${repo}.git" | "ssh://git@github.com/${repo}")
      remote="$r"; break ;;
  esac
done
[ -n "$remote" ] || die "no SSH git remote points at github.com/${repo}; the kit must be fetched over SSH (git@github.com:${repo}.git)"
cleangit fetch --quiet --no-tags "$remote" "+refs/heads/main:refs/remotes/${remote}/main" || die "could not fetch main from ${remote}"
cleangit cat-file -e "${sha}^{commit}" 2> /dev/null || die "${sha} is not in ${remote}/main"
cleangit merge-base --is-ancestor "$sha" "refs/remotes/${remote}/main" || die "${sha} is not on ${repo} main"

installed=""
if [ -f "$kit/kit.manifest" ] && [ ! -L "$kit/kit.manifest" ]; then
  installed="$(awk '$1 == "commit" { print $2 }' "$kit/kit.manifest")"
  [[ "$installed" =~ ^[0-9a-f]{40}$ ]] || installed=""
fi
base=""
if [ -n "$installed" ] && cleangit cat-file -e "${installed}^{commit}" 2> /dev/null; then
  base="$installed"
  if ! cleangit merge-base --is-ancestor "$installed" "$sha"; then
    [ "$allow_downgrade" = true ] || die "${sha} is not a descendant of the installed kit ${installed}; pass --allow-downgrade to install it anyway"
    echo "warning: installing ${sha}, which is not a descendant of the installed kit ${installed}" >&2
  fi
else
  cleangit fetch --quiet --no-tags "$remote" "+refs/tags/v*:refs/tags/v*" || die "could not fetch the release tags from ${remote}"
  base="$(cleangit describe --tags --abbrev=0 --match 'v*' "$sha" 2> /dev/null || true)"
fi
review_paths="agent-source-code/cmd/patchmon-sign agent-source-code/internal/release agent-source-code/internal/pkgversion agent-source-code/go.mod agent-source-code/go.sum docker/sign-release.sh"
if [ -n "$base" ]; then
  echo "==> Changes to the signing kit sources from ${base} to ${sha}"
  # shellcheck disable=SC2086
  cleangit --no-pager diff --no-color --no-ext-diff --no-textconv --text "${base}..${sha}" -- $review_paths | LC_ALL=C cat -v
else
  echo "==> No installed kit or release tag to compare with; review these sources at ${sha}: ${review_paths}"
fi
printf 'Type the first 12 characters of %s to install it: ' "$sha"
read -r answer || die "no confirmation"
[ "$answer" = "${sha:0:12}" ] || die "confirmation did not match; nothing installed"

src="$work/src"
sgit() { cleangit -C "$src" "$@"; }
cleangit clone --quiet --template= --shared --no-checkout "$git_dir" "$src"
sgit -c advice.detachedHead=false checkout --quiet --detach "$sha"
[ "$(sgit rev-parse HEAD)" = "$sha" ] || die "checkout is not at ${sha}"
[ -z "$(sgit status --porcelain --ignored)" ] || die "checkout is not clean"

want_go="go$(awk '$1 == "go" { print $2; exit }' "$src/agent-source-code/go.mod")"
build() {
  env -i PATH="$PATH" HOME="$HOME" TMPDIR="${TMPDIR:-/tmp}" GOENV=off GOTOOLCHAIN=local GOFLAGS= GOWORK=off CGO_ENABLED=0 "$@"
}
have_go="$(cd "$src/agent-source-code" && build go env GOVERSION)"
[ "$have_go" = "$want_go" ] || die "go on PATH is ${have_go}; ${sha} needs ${want_go}. Put that toolchain first on PATH"
(cd "$src/agent-source-code" && build go mod verify > /dev/null) || die "go mod verify failed"
(cd "$src/agent-source-code" && build go build -trimpath -buildvcs=true -o "$work/patchmon-sign" ./cmd/patchmon-sign)
[ -z "$(sgit status --porcelain --ignored)" ] || die "the build modified the checkout"
cp "$src/docker/sign-release.sh" "$work/sign-release.sh"
chmod 700 "$work/patchmon-sign" "$work/sign-release.sh"

sign_sum="$(shasum -a 256 "$work/patchmon-sign" | awk '{ print $1 }')"
script_sum="$(shasum -a 256 "$work/sign-release.sh" | awk '{ print $1 }')"
{
  echo "commit ${sha}"
  echo "go ${have_go}"
  echo "sha256 patchmon-sign ${sign_sum}"
  echo "sha256 sign-release.sh ${script_sum}"
} > "$work/kit.manifest"
chmod 600 "$work/kit.manifest"

mv -f "$work/patchmon-sign" "$kit/patchmon-sign"
mv -f "$work/sign-release.sh" "$kit/sign-release.sh"
mv -f "$work/kit.manifest" "$kit/kit.manifest"
echo "Installed the signing kit from ${sha} (${have_go}) into ${kit}"
cat "$kit/kit.manifest"

pin_from_source() {
  local var="$1" pin="$kit/$2"
  [ -e "$pin" ] && return 0
  awk -v v="$var" '$0 == "var " v " = []string{" { f = 1; next } f && /^\}$/ { exit } f' \
    "$src/agent-source-code/internal/release/$3" \
    | sed -n 's/^[[:space:]]*"\([A-Za-z0-9+/]\{43\}=\)",[[:space:]]*$/\1/p' > "$pin"
  chmod 600 "$pin"
  echo "Wrote ${pin} from ${var} at ${sha}; check it lists exactly the keys you hold:"
  cat "$pin"
  [ -s "$pin" ] || echo "warning: ${pin} is empty, so sign-release.sh refuses to run until it lists the key"
}
pin_from_source productionKeyList production-keys.pin release.go
pin_from_source rootKeyList root-keys.pin roots.go
