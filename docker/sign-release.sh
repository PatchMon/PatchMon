#!/usr/bin/env bash
# Signs a PatchMon PRO release locally and starts the image build: docker/sign-release.sh vX.Y.Z
# Seed: PATCHMON_RELEASE_SEED_FILE (default ~/.patchmon-release-signing/agent-release.seed).
set -euo pipefail
set +x

die() { echo "error: $*" >&2; exit 1; }

tag="${1:-}"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "usage: $0 vX.Y.Z"
version="${tag#v}"
seed_file="${PATCHMON_RELEASE_SEED_FILE:-$HOME/.patchmon-release-signing/agent-release.seed}"

command -v gh > /dev/null || die "gh is required"
command -v go > /dev/null || die "go is required"
[ -f "$seed_file" ] && [ ! -L "$seed_file" ] || die "signing seed not found at $seed_file"
if [ "$(uname -s)" = "Darwin" ]; then
  seed_mode="$(stat -f %Lp "$seed_file")"; seed_owner="$(stat -f %u "$seed_file")"
else
  seed_mode="$(stat -c %a "$seed_file")"; seed_owner="$(stat -c %u "$seed_file")"
fi
[ "$seed_mode" = "600" ] && [ "$seed_owner" = "$(id -u)" ] || die "$seed_file must be mode 600 and owned by you"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

commit="$(gh api "repos/{owner}/{repo}/commits/${tag}" --jq .sha)"
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || die "could not resolve ${tag} to a commit"
if [ "$(git -C "$root" rev-parse HEAD)" != "$commit" ]; then
  echo "warning: this checkout is not at ${tag}; the signer and ProductionKeys come from this checkout" >&2
fi

echo "==> Building the signer"
(cd "$root/agent-source-code" && CGO_ENABLED=0 go build -buildvcs=false -o "$work/patchmon-sign" ./cmd/patchmon-sign)

echo "==> Downloading the release candidate for ${tag}"
mkdir -p "$work/in" "$work/ssg" "$work/sigs/agents" "$work/sigs/ssg"
gh release download "$tag" -D "$work/in" \
  -p 'patchmon-agent-linux-*' -p 'patchmon-agent-freebsd-*' -p 'patchmon-agent-windows-*' \
  -p "ssg-content-${tag}.tar.gz"
rm -f "$work"/in/*.sig

echo "==> Checking the agents without running them"
bins=()
for f in "$work"/in/patchmon-agent-*; do
  name="$(basename "$f")"
  [[ "$name" =~ ^patchmon-agent-[a-z0-9]+-[a-z0-9]+(\.exe)?$ ]] || die "unexpected file $name"
  info="$(go version -m "$f")" || die "$name has no Go build information"
  if grep -q $'\tbuild\t-tags=' <<< "$info"; then die "$name was built with build tags"; fi
  grep -q $'\tbuild\t-ldflags=.*pkgversion\\.Version='"${version}"'[ "]' <<< "$info" || die "$name does not carry version ${version}"
  rev="$(awk -F'\t' '$2 == "build" && $3 ~ /^vcs\.revision=/ { sub(/^vcs\.revision=/, "", $3); print $3 }' <<< "$info")"
  [ "$rev" = "$commit" ] || die "$name was built from '${rev}', not ${commit}"
  bins+=("$f")
done
[ "${#bins[@]}" -eq 10 ] || die "expected 10 agent binaries, found ${#bins[@]}"

echo "==> Checking the SCAP content"
archive="$work/in/ssg-content-${tag}.tar.gz"
if tar -tzf "$archive" | grep -Evx '\./|\./ssg-[a-z0-9]+-ds\.xml|\./\.ssg-version|\./\.ssg-source'; then
  die "unexpected entries in the SCAP content archive"
fi
tar -xzf "$archive" -C "$work/ssg"
ssg_version="$(cat "$work/ssg/.ssg-version")"
[[ "$ssg_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "invalid SCAP content version '$ssg_version'"
cat "$work/ssg/.ssg-source" 2> /dev/null || true

echo "==> Signing ${tag} (agents) and SCAP content ${ssg_version}"
PATCHMON_AGENT_SIGNING_KEY="$(< "$seed_file")" "$work/patchmon-sign" sign --channel release --version "$version" "${bins[@]}"
PATCHMON_AGENT_SIGNING_KEY="$(< "$seed_file")" "$work/patchmon-sign" sign-ssg --channel release --version "$ssg_version" "$work"/ssg/ssg-*-ds.xml

echo "==> Verifying against the production keys"
"$work/patchmon-sign" verify --channel release --production "${bins[@]}" "$work"/ssg/ssg-*-ds.xml

cp "$work"/in/*.sig "$work/sigs/agents/"
cp "$work"/ssg/*.sig "$work/sigs/ssg/"
tar -czf "$work/release-signatures-${tag}.tar.gz" -C "$work/sigs" agents ssg

echo "==> Uploading signatures and starting the release build"
gh release upload "$tag" --clobber "$work/release-signatures-${tag}.tar.gz"
gh workflow run docker.yml --ref "$tag" -f push=true -f release_publish=true
echo "Started. Watch it with: gh run list --workflow docker.yml --limit 3"
