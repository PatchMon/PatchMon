#!/bin/sh
#
# Builds and signs the mas that PatchMonAgent.pkg installs, from the upstream
# release pinned in mas.pin.
#
#   ./build-mas.sh build <dir>   # unsigned universal <dir>/mas, mas-LICENSE and mas-patchmon.patch; needs no secrets
#   ./build-mas.sh sign <dir>    # signs <dir>/mas as net.patchmon.mas (ad-hoc without SIGN_APP_IDENTITY)
#   SIGN_APP_IDENTITY="Developer ID Application: Example Ltd (TEAMID)" ./build-mas.sh sign <dir>

set -eu

die() {
    printf 'build-mas: %s\n' "$*" >&2
    exit 1
}

MAS_DIR=$(cd "$(dirname "$0")" && pwd)
AGENT_DIR=$(cd "$MAS_DIR/../../.." && pwd)
PIN="$MAS_DIR/mas.pin"
MAS_ID="net.patchmon.mas"
MODE="${1:-}"
OUT="${2:-}"
SIGN_APP_IDENTITY="${SIGN_APP_IDENTITY:-}"

case "$MODE" in
    build | sign) ;;
    *) die "usage: build-mas.sh build|sign <directory>" ;;
esac
[ -n "$OUT" ] || die "usage: build-mas.sh build|sign <directory>"
[ "$(uname -s)" = "Darwin" ] || die "must run on macOS"
for tool in git swift lipo codesign shasum xattr awk; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool not found"
done

pin() {
    v=$(awk -F= -v k="$1" '$1 == k { print substr($0, length(k) + 2); n++ } END { if (n != 1) exit 1 }' "$PIN") ||
        die "mas.pin must set $1 exactly once"
    printf '%s' "$v"
}
REPO=$(pin repo)
VERSION=$(pin version)
TAG=$(pin tag)
COMMIT=$(pin commit)
RESOLVED_SHA=$(pin package_resolved_sha256)
LICENSE_SHA=$(pin license_sha256)
PATCH_SHA=$(pin patch_sha256)
PATCH="$MAS_DIR/mas-patchmon.patch"
MARKER="does not run the App Store installer fallback"
PATCHED_STATUS="$(printf ' M Package.swift\n M Sources/mas/AppStore/AppStoreAction+download.swift\n M Sources/mas/AppStore/AppStoreAction.swift\n M Sources/mas/Models/InstalledApp.swift')"
PRIVILEGE_FILES="$(printf '%s\n' Commands/MAS.Uninstall.swift Utilities/Processes/Group.swift Utilities/Processes/Process.swift Utilities/Processes/ProcessInfo.swift Utilities/Processes/Sudo.swift Utilities/Processes/User.swift Utilities/Processes/UserAndGroup.swift)"
[ "$REPO" = "https://github.com/mas-cli/mas.git" ] || die "mas.pin repo must be https://github.com/mas-cli/mas.git"
printf '%s' "$VERSION" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+' || die "mas.pin version '$VERSION' is not X.Y.Z"
[ "$TAG" = "v$VERSION" ] || die "mas.pin tag must be v$VERSION"
printf '%s' "$COMMIT" | grep -Eqx '[0-9a-f]{40}' || die "mas.pin commit must be a full SHA-1"
for v in "$RESOLVED_SHA" "$LICENSE_SHA" "$PATCH_SHA"; do
    printf '%s' "$v" | grep -Eqx '[0-9a-f]{64}' || die "mas.pin sha256 values must be 64 hex characters"
done

sha256() { shasum -a 256 "$1" | awk '{ print $1 }'; }

universal() {
    [ "$(lipo -archs "$1" | tr ' ' '\n' | awk 'NF' | LC_ALL=C sort | tr '\n' ' ')" = "arm64 x86_64 " ]
}

build() {
    mkdir -p "$OUT"
    SRC="$WORK/src"
    echo "==> Fetching mas $TAG"
    git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$TAG" "$REPO" "$SRC"
    [ "$(git -C "$SRC" rev-parse "refs/tags/$TAG^{commit}")" = "$COMMIT" ] || die "tag $TAG does not resolve to $COMMIT"
    [ "$(git -C "$SRC" rev-parse 'HEAD^{commit}')" = "$COMMIT" ] || die "the checkout is not $COMMIT"
    [ -z "$(git -C "$SRC" status --porcelain)" ] || die "the mas checkout is not clean"
    [ "$(sha256 "$SRC/Package.resolved")" = "$RESOLVED_SHA" ] || die "Package.resolved at $TAG does not match mas.pin"
    [ "$(sha256 "$SRC/LICENSE")" = "$LICENSE_SHA" ] || die "LICENSE at $TAG does not match mas.pin"

    [ "$(sha256 "$PATCH")" = "$PATCH_SHA" ] || die "mas-patchmon.patch does not match mas.pin"
    git -C "$SRC" apply --check "$PATCH" || die "mas-patchmon.patch does not apply cleanly to $COMMIT"
    git -C "$SRC" apply "$PATCH"
    [ "$(git -C "$SRC" status --porcelain --untracked-files=no)" = "$PATCHED_STATUS" ] || die "mas-patchmon.patch changed unexpected files"
    set +e
    grep -rnF -e '/usr/sbin/installer' -e '/usr/bin/mdimport' -e 'itemReplacementDirectory' -e 'linkItem' -e 'Ignorable' "$SRC/Sources"
    rc=$?
    set -e
    [ "$rc" = 1 ] || die "the patched source still has the installer fallback or auto-indexing (grep exit $rc)"
    found=$(cd "$SRC/Sources/mas" && grep -rlE 'seteuid|setegid|setuid|setgid|asEffectiveUID|set\(effective|posix_spawn|Process\(\)|"/(usr|bin|sbin)/' .) ||
        die "could not search the patched source for privilege changes"
    found=$(printf '%s\n' "$found" | sed 's|^\./||' | LC_ALL=C sort)
    [ "$found" = "$PRIVILEGE_FILES" ] || die "the patched source changes privileges or spawns processes outside the reviewed files: $found"
    grep -qF "$MARKER" "$SRC/Sources/mas/AppStore/AppStoreAction+download.swift" || die "the patched source lacks the fallback refusal"

    echo "==> Building mas $VERSION (arm64, x86_64)"
    swift --version
    for arch in arm64 x86_64; do
        (
            cd "$SRC"
            MAS_DISTRIBUTION=patchmon MAS_DIRTY_INDICATOR='' \
                swift build -c release --build-system native --arch "$arch" --scratch-path ".build-$arch" --only-use-versions-from-resolved-file
        )
        slice="$(cd "$SRC" && swift build -c release --build-system native --arch "$arch" --scratch-path ".build-$arch" --show-bin-path)/mas"
        [ -f "$slice" ] || die "swift build did not produce $slice"
        [ "$(lipo -archs "$slice")" = "$arch" ] || die "$slice is not a single $arch binary"
        cp "$slice" "$WORK/mas-build-$arch"
    done
    [ "$(git -C "$SRC" status --porcelain --untracked-files=no)" = "$PATCHED_STATUS" ] ||
        die "the build changed tracked files in the mas checkout"
    [ "$(sha256 "$SRC/Package.resolved")" = "$RESOLVED_SHA" ] || die "dependency resolution changed Package.resolved"
    BIN="$WORK/mas-universal"
    lipo -create -output "$BIN" "$WORK/mas-build-arm64" "$WORK/mas-build-x86_64"
    universal "$BIN" || die "mas is not a universal binary of exactly arm64 and x86_64"
    [ "$("$BIN" version)" = "$VERSION" ] || die "the built mas does not report version $VERSION"
    patched "$BIN"

    rm -f "$OUT/mas" "$OUT/mas-LICENSE" "$OUT/mas-patchmon.patch"
    install -m 0755 "$BIN" "$OUT/mas"
    install -m 0644 "$SRC/LICENSE" "$OUT/mas-LICENSE"
    install -m 0644 "$PATCH" "$OUT/mas-patchmon.patch"
    xattr -c "$OUT/mas" "$OUT/mas-LICENSE" "$OUT/mas-patchmon.patch"
    echo "==> Built unsigned $OUT/mas ($VERSION, $COMMIT)"
}

patched() {
    for arch in arm64 x86_64; do
        lipo -thin "$arch" -output "$WORK/mas-$arch" "$1" || die "could not extract the $arch slice of $1"
        LC_ALL=C grep -a -q -F "$COMMIT" "$WORK/mas-$arch" || die "$1 ($arch) was not built from $COMMIT"
        LC_ALL=C grep -a -q -F "$MARKER" "$WORK/mas-$arch" || die "$1 ($arch) lacks the installer fallback patch"
        for denied in /usr/sbin/installer /usr/bin/mdimport; do
            ! LC_ALL=C grep -a -q -F "$denied" "$WORK/mas-$arch" || die "$1 ($arch) still references $denied"
        done
    done
}

sign() {
    [ -f "$OUT/mas" ] && [ ! -L "$OUT/mas" ] || die "$OUT/mas is not a regular file"
    [ -f "$OUT/mas-LICENSE" ] && [ ! -L "$OUT/mas-LICENSE" ] || die "$OUT/mas-LICENSE is not a regular file"
    [ "$(sha256 "$OUT/mas-LICENSE")" = "$LICENSE_SHA" ] || die "$OUT/mas-LICENSE does not match mas.pin"
    [ -f "$OUT/mas-patchmon.patch" ] && [ ! -L "$OUT/mas-patchmon.patch" ] || die "$OUT/mas-patchmon.patch is not a regular file"
    [ "$(sha256 "$OUT/mas-patchmon.patch")" = "$PATCH_SHA" ] || die "$OUT/mas-patchmon.patch does not match mas.pin"
    universal "$OUT/mas" || die "$OUT/mas is not a universal binary of exactly arm64 and x86_64"
    patched "$OUT/mas"
    chmod 0755 "$OUT/mas"
    chmod 0644 "$OUT/mas-LICENSE" "$OUT/mas-patchmon.patch"
    xattr -c "$OUT/mas" "$OUT/mas-LICENSE" "$OUT/mas-patchmon.patch"
    if [ -n "$SIGN_APP_IDENTITY" ]; then
        TEAM=$(printf '%s' "$SIGN_APP_IDENTITY" | sed -n 's/^Developer ID Application: .* (\([A-Z0-9]\{10\}\))$/\1/p')
        PINNED_TEAM=$(sed -n 's/^const PatchMonTeamID = "\([A-Z0-9]\{10\}\)"$/\1/p' "$AGENT_DIR/internal/macos/mas.go")
        [ -n "$TEAM" ] || die "SIGN_APP_IDENTITY is not a Developer ID Application identity"
        [ "$TEAM" = "$PINNED_TEAM" ] || die "signing team $TEAM is not PatchMonTeamID ($PINNED_TEAM) in internal/macos/mas.go, so the agent would refuse this mas"
        echo "==> Signing mas with Developer ID ($TEAM)"
        codesign --force --options runtime --timestamp --identifier "$MAS_ID" --sign "$SIGN_APP_IDENTITY" "$OUT/mas"
        REQ="identifier \"$MAS_ID\" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = \"$TEAM\""
        codesign --verify --strict -R "=$REQ" "$OUT/mas"
    else
        echo "==> Ad-hoc signing mas (no SIGN_APP_IDENTITY); the agent will refuse it"
        codesign --force --options runtime --identifier "$MAS_ID" --sign - "$OUT/mas"
        codesign --verify --strict "$OUT/mas"
    fi
    shasum -a 256 "$OUT/mas"
}

WORK=$(mktemp -d "${TMPDIR:-/tmp}/patchmon-mas.XXXXXX")
trap 'rm -rf "$WORK"' EXIT
trap 'exit 130' INT TERM
"$MODE"
