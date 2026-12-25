#!/usr/bin/env bash
# =============================================================================
# Build the PatchMon server Docker image locally.
#
# The git tag is the single source of truth for the version. Nothing in the
# repo declares one, so the version has to be passed into the image build.
# This script works it out for you and passes it through as a build arg.
#
# The image no longer compiles anything: it copies prebuilt binaries out of
# agents-prebuilt/ and server-prebuilt/, both gitignored. This script produces
# them, which is why a plain `docker build` on a clean checkout will not work.
#
# Usage:
#   ./docker/build.sh                      # version from the nearest git tag
#   ./docker/build.sh --version 2.0.1      # pin a version (useful for testing
#                                          # the auto-update path)
#   ./docker/build.sh --tag mytag          # image tag (default: local)
#   ./docker/build.sh --skip-agents        # reuse whatever is in agents-prebuilt/
#
# Test signing: PATCHMON_AGENT_SIGNING_KEY (base64 seed) signs every staged
# agent binary into agents-prebuilt/*.sig, and stages and signs the SCAP
# datastreams the image ships in ssg-prebuilt/ (SSG_VERSION, latest when unset).
# PATCHMON_AGENT_SIGNING_CHANNEL is edge or preview (default edge) and builds the
# agents with the matching tag. Releases are only signed by the installed
# signing kit (docker/install-signing-kit.sh), never by this script.
# PATCHMON_AGENT_TRUSTED_KEY (base64 public key) builds the agents with the
# devkey tag and that key as an extra trusted key, for e2e builds only.
# PATCHMON_AGENT_TRUSTED_ROOT_KEY (base64 public key) builds with the devkey tag and adds a
# test root key for key bundles, and PATCHMON_KEY_BUNDLE stages that bundle as agents-prebuilt/keys.bundle.
# =============================================================================

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SIGNING_CHANNEL="${PATCHMON_AGENT_SIGNING_CHANNEL:-edge}"
AGENT_EDGE_KEYS=0
AGENT_PREVIEW_KEYS=0
case "$SIGNING_CHANNEL" in
  release)
    echo "error: PATCHMON_AGENT_SIGNING_CHANNEL=release is not supported here; releases are signed only by ~/.patchmon-release-signing/sign-release.sh" >&2
    exit 1 ;;
  edge) AGENT_EDGE_KEYS=1 ;;
  preview) AGENT_PREVIEW_KEYS=1 ;;
  *) echo "error: PATCHMON_AGENT_SIGNING_CHANNEL must be edge or preview" >&2; exit 1 ;;
esac
cd "$ROOT"

VERSION=""
IMAGE_TAG="local"
SKIP_AGENTS="false"

die() { echo "error: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:-}"; shift 2 ;;
    --tag)     IMAGE_TAG="${2:-}"; shift 2 ;;
    --skip-agents) SKIP_AGENTS="true"; shift ;;
    -h|--help) sed -n '2,/^# =====/p' "${BASH_SOURCE[0]}" | sed '1d;$d'; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done

# `--abbrev=0` gives the bare nearest tag (v2.0.2), not v2.0.2-60-gABC. A
# suffix is read as a pre-release, so v2.0.2-60-gABC sorts just below 2.0.2 and
# the instance would believe it is behind the current release, offering an
# update that can never satisfy it.
#
# Local builds always produce a bare release version. The only deliberate
# pre-release is the one CI mints for edge images, in
# .github/actions/release-context.
if [ -z "$VERSION" ]; then
  VERSION="$(git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//' || true)"
fi

if [ -z "$VERSION" ]; then
  die "could not determine a version. Either this clone has no tags, or it is
  shallow so there is no history for 'git describe' to walk back through.
  Fetching tags alone does not fix a shallow clone. Run:
      git fetch --unshallow --tags
  or pass a version explicitly:
      ./docker/build.sh --version 2.0.3"
fi

if ! printf '%s' "$VERSION" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+$'; then
  die "version '$VERSION' is not MAJOR.MINOR.PATCH. Local builds must pass a bare
  release version; edge pre-releases like 2.0.3-rc.61 are minted by CI only."
fi

echo "==> Version: $VERSION"

# Darwin binaries must be code-signed for self-update, which needs a Mac.
ON_DARWIN="false"
[ "$(uname -s)" = "Darwin" ] && ON_DARWIN="true"

# The server image bundles agent binaries from agents-prebuilt/ (gitignored).
if [ "$SKIP_AGENTS" = "true" ]; then
  echo "==> Skipping agent build"
else
  echo "==> Building agent binaries"
  agent_targets=(build-linux build-freebsd build-windows)
  [ "$ON_DARWIN" = "true" ] && agent_targets+=(build-darwin)
  make -C agent-source-code "${agent_targets[@]}" VERSION="$VERSION" AGENT_TRUSTED_KEY="${PATCHMON_AGENT_TRUSTED_KEY:-}" AGENT_TRUSTED_ROOT_KEY="${PATCHMON_AGENT_TRUSTED_ROOT_KEY:-}" AGENT_EDGE_KEYS="$AGENT_EDGE_KEYS" AGENT_PREVIEW_KEYS="$AGENT_PREVIEW_KEYS"
  if [ "$ON_DARWIN" = "true" ]; then
    for f in agent-source-code/build/patchmon-agent-darwin-arm64 agent-source-code/build/patchmon-agent-darwin-amd64; do
      if [ -n "${SIGN_APP_IDENTITY:-}" ]; then
        codesign --force --options runtime --timestamp --identifier net.patchmon.agent --sign "$SIGN_APP_IDENTITY" "$f"
      else
        codesign --force --identifier net.patchmon.agent --sign - "$f"
      fi
    done
  fi
fi

mkdir -p agents-prebuilt
rm -f agents-prebuilt/PatchMonAgent.pkg
shopt -s nullglob
if [ "$ON_DARWIN" = "true" ]; then
  agent_bins=(agent-source-code/build/patchmon-agent-*)
else
  echo "warning: not on macOS, so the image carries no darwin agent binaries" >&2
  rm -f agents-prebuilt/patchmon-agent-darwin-*
  agent_bins=()
  for f in agent-source-code/build/patchmon-agent-*; do
    case "$f" in *-darwin-*) ;; *) agent_bins+=("$f") ;; esac
  done
fi
if [ ${#agent_bins[@]} -eq 0 ]; then
  die "agents-prebuilt/ has nothing to copy and no agents were built.
  Run without --skip-agents, or build them with:
      make -C agent-source-code build-linux build-freebsd build-windows build-darwin"
fi
cp -f "${agent_bins[@]}" agents-prebuilt/
echo "==> Staged ${#agent_bins[@]} agent binaries"
rm -f agents-prebuilt/*.sig agents-prebuilt/keys.bundle
if [ -n "${PATCHMON_KEY_BUNDLE:-}" ]; then
  [ -f "$PATCHMON_KEY_BUNDLE" ] && [ ! -L "$PATCHMON_KEY_BUNDLE" ] || die "PATCHMON_KEY_BUNDLE is not a regular file"
  cp "$PATCHMON_KEY_BUNDLE" agents-prebuilt/keys.bundle
  echo "==> Staged key bundle $PATCHMON_KEY_BUNDLE"
fi
find ssg-prebuilt -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
if [ -n "${PATCHMON_AGENT_SIGNING_KEY:-}" ]; then
  echo "==> Signing agent binaries"
  sign_tool="$ROOT/agent-source-code/build/patchmon-sign"
  (cd agent-source-code && CGO_ENABLED=0 go build -buildvcs=false -o "$sign_tool" ./cmd/patchmon-sign)
  sign_bins=()
  for f in agents-prebuilt/patchmon-agent-*; do
    case "$f" in *.sig) ;; *) sign_bins+=("$f") ;; esac
  done
  "$sign_tool" sign --channel "$SIGNING_CHANNEL" --version "$VERSION" "${sign_bins[@]}"
  echo "==> Staging and signing SCAP content"
  SSG_VERSION="$(sh docker/ssg-fetch.sh ssg-prebuilt "${SSG_VERSION:-}" | tail -n 1)"
  "$sign_tool" sign-ssg --channel "$SIGNING_CHANNEL" --version "$SSG_VERSION" ssg-prebuilt/ssg-*-ds.xml
else
  echo "warning: PATCHMON_AGENT_SIGNING_KEY is not set, so the agent binaries are unsigned." >&2
  echo "  Agents running as the patchmon user refuse unsigned updates." >&2
fi
macos_pkg=agent-source-code/ee/packaging/macos/build/PatchMonAgent.pkg
if [ -f "$macos_pkg" ]; then
  pkg_version=""
  if command -v xar >/dev/null 2>&1; then
    pkg_tmp="$(mktemp -d)"
    if xar -xf "$macos_pkg" -C "$pkg_tmp" Distribution 2>/dev/null; then
      pkg_version="$(sed -n 's/.*<pkg-ref id="net.patchmon.agent.pkg" version="\([^"]*\)".*/\1/p' "$pkg_tmp/Distribution" | head -n 1)"
    fi
    rm -rf "$pkg_tmp"
  fi
  if [ "$pkg_version" = "$VERSION" ]; then
    cp -f "$macos_pkg" agents-prebuilt/
    echo "==> Staged PatchMonAgent.pkg ($pkg_version)"
  else
    echo "warning: skipping $macos_pkg: its version '${pkg_version:-unknown}' is not $VERSION." >&2
    echo "  Rebuild it with: VERSION=$VERSION agent-source-code/ee/packaging/macos/build-pkg.sh" >&2
  fi
fi

echo "==> Building frontend for embed"
# --include-workspace-root is load-bearing. `npm ci` wipes node_modules and then
# reinstalls only what it is told to, so without it the root devDependencies are
# dropped, taking lefthook and biome with them. The visible symptom is a
# pre-commit hook that stops running and reports "Can't find lefthook in PATH",
# silently, on every commit after a local image build.
npm ci --workspace=frontend --include=dev --include-workspace-root
npm run build --workspace=frontend
# Cleared first: Vite emits content-hashed filenames, so copying into an
# existing dist/ accumulates every past build and embeds them all.
rm -rf server-source-code/cmd/server/static/frontend/dist
mkdir -p server-source-code/cmd/server/static/frontend
cp -r frontend/dist server-source-code/cmd/server/static/frontend/

# The image copies these in rather than compiling; both platforms it supports
# are built so `docker build --platform` works either way. Community counts are
# left out, so a local image shows the compiled-in defaults.
echo "==> Building server binaries for embed"
mkdir -p server-prebuilt
for arch in amd64 arm64; do
  ( cd server-source-code && \
    GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go build -buildvcs=false \
      -ldflags="-s -w -X github.com/PatchMon/PatchMon/server-source-code/internal/config.DefaultVersion=${VERSION}" \
      -o "../server-prebuilt/patchmon-server-linux-${arch}" ./cmd/server )
  echo "    linux/${arch}"
done

echo "==> Building image patchmon-server:${IMAGE_TAG}"
ssg_build_args=()
[ -n "${SSG_VERSION:-}" ] && ssg_build_args=(--build-arg "SSG_VERSION=$SSG_VERSION")
docker build \
  ${ssg_build_args[@]+"${ssg_build_args[@]}"} \
  -f docker/server.Dockerfile \
  -t "patchmon-server:${IMAGE_TAG}" \
  .

echo ""
echo "Built patchmon-server:${IMAGE_TAG} reporting version ${VERSION}"
