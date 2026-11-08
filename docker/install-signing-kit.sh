#!/bin/bash -p
# Installs the release signing kit from a reviewed commit on main: install-signing-kit.sh [--repo OWNER/REPO] <reviewed-sha>
# Run it from a PatchMon PRO clone; once a kit is installed, only the kit's own copy of this script updates it.
# It shows the kit sources changed since the installed kit (all of them on a first install), then installs on confirmation.
set -euo pipefail
set +x
case "$-" in *p*) ;; *) printf '%s\n' "error: run $0 directly, not through bash, so it starts as /bin/bash -p" >&2; exit 1 ;; esac
die() { printf '%s\n' "error: $*" >&2; exit 1; }
keep_names=(HOME PATH TERM USER LOGNAME TMPDIR SSH_AUTH_SOCK PATCHMON_RELEASE_SIGNING_DIR)
rerun="${PATCHMON_SIGNING_RERUN:-}"
for v in $(compgen -e); do
  case "$v" in
    LD_* | DYLD_*) die "$v is set, which loads code into this shell and every tool it starts; nothing was installed. Run it from a clean login shell without $v" ;;
    BASH_XTRACEFD) die "BASH_XTRACEFD is set, which hands this script's trace to an inherited file descriptor; nothing was installed. Run it from a clean login shell without it" ;;
  esac
  case " ${keep_names[*]} " in
    *" $v "*) ;;
    *) unset "$v" 2> /dev/null || true ;;
  esac
done
env_left="$(/usr/bin/env -0 | /usr/bin/tr '\0\n' '\n?')" || die "could not list the environment"
if [ "$(/usr/bin/grep -cvE "^($(IFS='|'; printf '%s' "${keep_names[*]}")|_)=" <<< "$env_left" || true)" != 0 ]; then
  [ -z "$rerun" ] || die "the environment holds names other than ${keep_names[*]} while PATCHMON_SIGNING_RERUN is set; nothing was installed. If you set PATCHMON_SIGNING_RERUN yourself, unset it and run again"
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
go_on_path="$(command -v go)" || die "go is required"
export PATH=/usr/bin:/bin
for tool in awk shasum sed cut tr wc grep sort readlink dirname basename stat mktemp cp mv; do
  command -v "$tool" > /dev/null || die "$tool is required in /usr/bin or /bin"
done
[ -x /usr/bin/git ] || die "/usr/bin/git is required"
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
if [ -e "$kit" ]; then
  [ -d "$kit" ] && [ ! -L "$kit" ] || die "$kit is not a directory"
  [ "$(owner_of "$kit")" = "$(id -u)" ] || die "$kit must be owned by you"
else
  mkdir -m 700 "$kit"
fi
chmod 700 "$kit"
kit="$(cd "$kit" && pwd -P)"

self="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)/$(basename "${BASH_SOURCE[0]}")"
installed=""
self_in_kit=false
if [ -e "$kit/kit.manifest" ]; then
  private_file "$kit/kit.manifest"
  installed="$(awk '$1 == "commit" { print $2 }' "$kit/kit.manifest")"
  [[ "$installed" =~ ^[0-9a-f]{40}$ ]] || die "$kit/kit.manifest has no valid commit line"
  kit_installer_sum="$(awk '$1 == "sha256" && $2 == "install-signing-kit.sh" { print $3 }' "$kit/kit.manifest")"
  if [ -n "$kit_installer_sum" ]; then
    [ "$self" = "$kit/install-signing-kit.sh" ] \
      || die "a kit is installed in ${kit}; update it with its own installer, ${kit}/install-signing-kit.sh, not ${self}"
    private_file "$self"
    [ "$(sha256_of "$self")" = "$kit_installer_sum" ] || die "$self does not match $kit/kit.manifest"
    self_in_kit=true
  fi
fi

work="$(mktemp -d)"
work="$(cd "$work" && pwd -P)"
stage=""
trap 'rm -rf "$work" ${stage:+"$stage"}' EXIT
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
if [ "$self_in_kit" = false ]; then
  [ "$(sha256_of "$self")" = "$(cleangit cat-file blob "${sha}:docker/install-signing-kit.sh" | shasum -a 256 | awk '{ print $1 }')" ] \
    || die "${self} is not docker/install-signing-kit.sh at ${sha}; with no kit installed, run the installer of the commit you reviewed"
fi

base=""
if [ -n "$installed" ]; then
  if cleangit cat-file -e "${installed}^{commit}" 2> /dev/null; then
    base="$installed"
    if ! cleangit merge-base --is-ancestor "$installed" "$sha"; then
      [ "$allow_downgrade" = true ] || die "${sha} is not a descendant of the installed kit ${installed}; pass --allow-downgrade to install it anyway"
      printf '%s\n' "warning: installing ${sha}, which is not a descendant of the installed kit ${installed}" >&2
    fi
  else
    [ "$allow_downgrade" = true ] || die "the installed kit ${installed} is not in this clone, so there is nothing to compare ${sha} with; pass --allow-downgrade to review every kit source instead"
    printf '%s\n' "warning: the installed kit ${installed} is not in this clone; showing every kit source at ${sha}" >&2
  fi
fi

src="$work/src"
sgit() { cleangit -C "$src" "$@"; }
cleangit clone --quiet --template= --shared --no-checkout "$git_dir" "$src"
sgit -c advice.detachedHead=false checkout --quiet --detach "$sha"
[ "$(sgit rev-parse HEAD)" = "$sha" ] || die "checkout is not at ${sha}"
[ -z "$(sgit status --porcelain --ignored)" ] || die "checkout is not clean"
[ "$(sgit ls-files -z | LC_ALL=C tr -d '\0 -~' | wc -c | tr -d ' ')" = "0" ] \
  || die "a path at ${sha} has a byte outside printable ASCII; rename it"
sign_pkgs="agent-source-code/cmd/patchmon-sign agent-source-code/internal/release agent-source-code/internal/pkgversion"
review_paths="${sign_pkgs} agent-source-code/go.mod agent-source-code/go.sum docker/sign-release.sh docker/install-signing-kit.sh"
kit_re='^(agent-source-code/(cmd/patchmon-sign|internal/release|internal/pkgversion)(/.*)?|agent-source-code/go\.(mod|sum)|docker/(sign-release|install-signing-kit)\.sh)$'
# shellcheck disable=SC2086
listing="$(sgit ls-files -s -z -- $review_paths | tr '\0' '\n')"
[ -n "$listing" ] || die "the signing kit sources are missing at ${sha}"
odd="$(awk '$1 != "100644" && $1 != "100755"' <<< "$listing")"
[ -z "$odd" ] || die "these signing kit sources at ${sha} are not regular files: $(printf '%s\n' "$odd" | cut -f2- | LC_ALL=C cat -v)"
paths="$(cut -f2- <<< "$listing")"
while IFS= read -r p; do
  [ -f "$src/$p" ] && [ ! -L "$src/$p" ] || die "$p at ${sha} is not a regular file"
done <<< "$paths"
[ "$(sgit hash-object --no-filters --stdin-paths <<< "$paths")" = "$(awk '{ print $2 }' <<< "$listing")" ] \
  || die "the checkout of ${sha} differs from the committed bytes; a .gitattributes rule changes the signing kit sources on checkout"
kinds="$(grep -vxE 'agent-source-code/(cmd/patchmon-sign|internal/release|internal/pkgversion)/.*\.go|agent-source-code/internal/release/keys\.bundle|agent-source-code/go\.(mod|sum)|docker/(sign-release|install-signing-kit)\.sh' <<< "$paths" || true)"
[ -z "$kinds" ] || die "the signing kit packages may hold only .go files and internal/release/keys.bundle; these at ${sha} are other files: $(printf '%s\n' "$kinds" | LC_ALL=C cat -v)"
attrs="$(sgit check-attr -a --stdin <<< "$paths" | grep -vE ': (text: (set|auto)|eol: lf)$' || true)"
[ -z "$attrs" ] || die "a .gitattributes rule at ${sha} sets attributes other than text and eol=lf on the signing kit sources: $(printf '%s\n' "$attrs" | LC_ALL=C cat -v)"
while IFS= read -r p; do
  [ "$p" != agent-source-code/internal/release/keys.bundle ] || continue
  [ "$(sgit cat-file blob "${sha}:${p}" | tr -d '\000' | wc -c | tr -d ' ')" = "$(sgit cat-file -s "${sha}:${p}")" ] \
    || die "${p} at ${sha} contains a NUL byte, which the review cannot show"
done <<< "$paths"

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
  || die "could not read agent-source-code/go.mod at ${sha} with go mod edit"
[[ "$want_go" =~ ^go[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || die "could not read the Go version from agent-source-code/go.mod at ${sha}"
have_go="$(cd "$work" && build "$go_bin" env GOVERSION)" || die "could not run go env"
[ "$have_go" = "$want_go" ] || die "go on PATH is ${have_go}; ${sha} needs ${want_go}. Put that toolchain first on PATH"
go_root="$(cd "$work" && build "$go_bin" env GOROOT)" || die "could not run go env"
[ "$(real_path "$go_root/bin/go")" = "$go_bin" ] || die "${go_bin} is not ${go_root}/bin/go; put the toolchain's own bin directory first on PATH"
[ -f "$go_root/go.env" ] && [ ! -L "$go_root/go.env" ] || die "${go_root}/go.env is missing or not a regular file"
while IFS= read -r l || [ -n "$l" ]; do
  case "$l" in
    "" | "#"* | GOPROXY=https://proxy.golang.org,direct | GOSUMDB=sum.golang.org | GOTOOLCHAIN=auto | GOTOOLCHAIN=local) ;;
    *) die "${go_root}/go.env sets '$(printf '%s' "$l" | LC_ALL=C cat -v)'; build the kit with an unmodified Go distribution" ;;
  esac
done < "$go_root/go.env"
env_names=(GOFLAGS GOEXPERIMENT GOPROXY GOSUMDB GONOSUMDB GOINSECURE GOPRIVATE GONOPROXY GOTOOLCHAIN GOFIPS140)
go_env="$(cd "$work" && build "$go_bin" env "${env_names[@]}")" || die "could not run go env"
[ "$go_env" = $'-mod=readonly\n\nhttps://proxy.golang.org,direct\nsum.golang.org\n\n\n\n\nlocal\noff' ] \
  || die "go env ${env_names[*]} is not what the kit build sets. It shows:
$(printf '%s\n' "$go_env" | LC_ALL=C cat -v)"
(cd "$src/agent-source-code" && build "$go_bin" mod verify > /dev/null) || die "go mod verify failed"
deps="$(cd "$src/agent-source-code" && build "$go_bin" list -deps \
  -f '{{if not .Standard}}{{if .Module}}{{.Module.Main}}{{else}}none{{end}} {{.Dir}}{{end}}' ./cmd/patchmon-sign)" \
  || die "could not list the packages patchmon-sign is built from"
outside=""
while read -r main dir; do
  [ -n "$main$dir" ] || continue
  ok=false
  if [ "$main" = true ]; then
    for p in $sign_pkgs; do
      case "$dir" in "$src/$p" | "$src/$p"/*) ok=true ;; esac
    done
  fi
  [ "$ok" = true ] || outside="${outside}${dir}"$'\n'
done <<< "$deps"
[ -z "$outside" ] || die "patchmon-sign at ${sha} is built from packages outside the reviewed kit sources (${sign_pkgs}): $(printf '%s\n' "${outside//$src\//}" | LC_ALL=C cat -v)"

review_file="$work/review-kit.txt"
{
  if [ -n "$base" ]; then
    printf '%s\n' "==> Changes to the signing kit sources from the installed kit ${base} to ${sha}"
    all_changed="$(sgit diff --name-only --no-renames "$base" "$sha")" || die "could not list the files changed from ${base} to ${sha}"
    kit_changed="$(grep -E "$kit_re" <<< "$all_changed" || true)"
    if [ -z "$kit_changed" ]; then
      printf '%s\n' "==> No signing kit source changed from ${base} to ${sha}"
    else
      # shellcheck disable=SC2086
      sgit --no-pager diff --no-color --no-ext-diff --no-textconv --text --no-renames "${base}..${sha}" -- $review_paths > "$work/kit.diff"
      [ "$(grep '^diff --git ' "$work/kit.diff" | LC_ALL=C sort || true)" = "$(awk '{ print "diff --git a/" $0 " b/" $0 }' <<< "$kit_changed" | LC_ALL=C sort)" ] \
        || die "the review of ${base} to ${sha} does not show every changed signing kit source; nothing was installed"
      LC_ALL=C cat -v "$work/kit.diff"
    fi
  else
    printf '%s\n' "==> No installed kit to compare with; every signing kit source at ${sha}"
    while IFS= read -r p; do
      printf '%s\n' "--- ${p}"
      LC_ALL=C cat -v "$src/$p"
    done <<< "$paths"
  fi
} > "$review_file"
if [ -t 1 ] && [ -x /usr/bin/less ]; then
  env -i PATH=/usr/bin:/bin TERM="${TERM:-dumb}" LESSSECURE=1 /usr/bin/less "$review_file" || die "could not show ${review_file}"
else
  cat "$review_file"
fi
printf 'Type the first 12 characters of %s to install it: ' "$sha"
read -r answer || die "no confirmation"
[ "$answer" = "${sha:0:12}" ] || die "confirmation did not match; nothing installed"

(cd "$src/agent-source-code" && build "$go_bin" build -trimpath -buildvcs=true -o "$work/patchmon-sign" ./cmd/patchmon-sign)
[ -z "$(sgit status --porcelain --ignored)" ] || die "the build modified the checkout"
cp "$src/docker/sign-release.sh" "$work/sign-release.sh"
cp "$src/docker/install-signing-kit.sh" "$work/install-signing-kit.sh"
chmod 700 "$work/patchmon-sign" "$work/sign-release.sh" "$work/install-signing-kit.sh"

{
  printf '%s\n' "commit ${sha}"
  printf '%s\n' "go ${have_go}"
  printf '%s\n' "sha256 patchmon-sign $(sha256_of "$work/patchmon-sign")"
  printf '%s\n' "sha256 sign-release.sh $(sha256_of "$work/sign-release.sh")"
  printf '%s\n' "sha256 install-signing-kit.sh $(sha256_of "$work/install-signing-kit.sh")"
} > "$work/kit.manifest"
chmod 600 "$work/kit.manifest"

stage="$(mktemp -d "$kit/.install.XXXXXX")"
cp -p "$work/patchmon-sign" "$work/sign-release.sh" "$work/install-signing-kit.sh" "$work/kit.manifest" "$stage/"
mv -f "$stage/patchmon-sign" "$kit/patchmon-sign"
mv -f "$stage/sign-release.sh" "$kit/sign-release.sh"
mv -f "$stage/install-signing-kit.sh" "$kit/install-signing-kit.sh"
mv -f "$stage/kit.manifest" "$kit/kit.manifest"
printf '%s\n' "Installed the signing kit from ${sha} (${have_go}, ${go_bin}) into ${kit}"
cat "$kit/kit.manifest"

pin_from_source() {
  local var="$1" pin="$kit/$2"
  [ -e "$pin" ] && return 0
  awk -v v="$var" '$0 == "var " v " = []string{" { f = 1; next } f && /^\}$/ { exit } f' \
    "$src/agent-source-code/internal/release/$3" \
    | sed -n 's/^[[:space:]]*"\([A-Za-z0-9+/]\{43\}=\)",[[:space:]]*$/\1/p' > "$pin"
  chmod 600 "$pin"
  printf '%s\n' "Wrote ${pin} from ${var} at ${sha}; check it lists exactly the keys you hold:"
  cat "$pin"
  [ -s "$pin" ] || printf '%s\n' "warning: ${pin} is empty, so sign-release.sh refuses to run until it lists the key"
}
pin_from_source productionKeyList production-keys.pin release.go
pin_from_source rootKeyList root-keys.pin roots.go
