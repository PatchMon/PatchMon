#!/bin/sh
#
# Builds and signs the mas that PatchMonAgent.pkg installs, from the upstream
# release pinned in mas.pin.
#
#   ./build-mas.sh build <dir>   # unsigned universal <dir>/mas and <dir>/mas-LICENSE; needs no secrets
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
[ "$REPO" = "https://github.com/mas-cli/mas.git" ] || die "mas.pin repo must be https://github.com/mas-cli/mas.git"
printf '%s' "$VERSION" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+' || die "mas.pin version '$VERSION' is not X.Y.Z"
[ "$TAG" = "v$VERSION" ] || die "mas.pin tag must be v$VERSION"
printf '%s' "$COMMIT" | grep -Eqx '[0-9a-f]{40}' || die "mas.pin commit must be a full SHA-1"
for v in "$RESOLVED_SHA" "$LICENSE_SHA"; do
    printf '%s' "$v" | grep -Eqx '[0-9a-f]{64}' || die "mas.pin sha256 values must be 64 hex characters"
done

sha256() { shasum -a 256 "$1" | awk '{ print $1 }'; }

universal() {
    [ "$(lipo -archs "$1" | tr ' ' '\n' | awk 'NF' | LC_ALL=C sort | tr '\n' ' ')" = "arm64 x86_64 " ]
}

replace_line() {
    file="$1"
    [ "$(grep -cxF "$2" "$file")" = "1" ] || die "$file at $TAG does not have exactly one line: $2"
    OLD="$2" NEW="$3" awk '$0 == ENVIRON["OLD"] { if (ENVIRON["NEW"] != "") print ENVIRON["NEW"]; next } { print }' "$file" >"$WORK/patched"
    cp "$WORK/patched" "$file"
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

    # Newer Swift toolchains add warnings that upstream's warnings-as-errors turns into build failures.
    replace_line "$SRC/Package.swift" '	.treatAllWarnings(as: .error),' ''
    # PatchMon does not use this fallback.
    DL="$SRC/Sources/mas/AppStore/AppStoreAction+download.swift"
    replace_line "$DL" \
        '				Ignorable.installerWorkaround' \
        '				MASError.error("The App Store could not install this update and this mas does not run the installer itself; update it in the App Store")'
    replace_line "$DL" '			"/usr/sbin/installer",' '			"/usr/bin/false",'
    # Clean up the temporary files earlier.
    replace_line "$DL" '		action(continuation)' ''
    replace_line "$DL" '		deleteTempFolder(containing: receiptHardLinkURL, fileType: "receipt")' "$(printf '\t\tdeleteTempFolder(containing: receiptHardLinkURL, fileType: "receipt")\n\t\taction(continuation)')"
    [ "$(git -C "$SRC" diff --numstat)" = "$(printf '0\t1\tPackage.swift\n3\t3\tSources/mas/AppStore/AppStoreAction+download.swift')" ] ||
        die "patching mas changed more than the reviewed lines"

    echo "==> Building mas $VERSION (arm64, x86_64)"
    (
        cd "$SRC"
        MAS_DISTRIBUTION=patchmon MAS_DIRTY_INDICATOR='' \
            swift build -c release --arch arm64 --arch x86_64 --only-use-versions-from-resolved-file
    )
    [ "$(git -C "$SRC" status --porcelain --untracked-files=no)" = "$(printf ' M Package.swift\n M Sources/mas/AppStore/AppStoreAction+download.swift')" ] ||
        die "the build changed tracked files in the mas checkout"
    [ "$(sha256 "$SRC/Package.resolved")" = "$RESOLVED_SHA" ] || die "dependency resolution changed Package.resolved"
    BIN="$(cd "$SRC" && swift build -c release --arch arm64 --arch x86_64 --show-bin-path)/mas"
    [ -f "$BIN" ] || die "swift build did not produce $BIN"
    universal "$BIN" || die "mas is not a universal binary of exactly arm64 and x86_64"
    [ "$("$BIN" version)" = "$VERSION" ] || die "the built mas does not report version $VERSION"
    patched "$BIN"

    rm -f "$OUT/mas" "$OUT/mas-LICENSE"
    install -m 0755 "$BIN" "$OUT/mas"
    install -m 0644 "$SRC/LICENSE" "$OUT/mas-LICENSE"
    xattr -c "$OUT/mas" "$OUT/mas-LICENSE"
    echo "==> Built unsigned $OUT/mas ($VERSION, $COMMIT)"
}

patched() {
    for arch in arm64 x86_64; do
        lipo -thin "$arch" -output "$WORK/mas-$arch" "$1" || die "could not extract the $arch slice of $1"
        LC_ALL=C grep -a -q -F "$COMMIT" "$WORK/mas-$arch" || die "$1 ($arch) was not built from $COMMIT"
        LC_ALL=C grep -a -q -F "does not run the installer itself" "$WORK/mas-$arch" || die "$1 ($arch) lacks the installer fallback patch"
        ! LC_ALL=C grep -a -q -F "/usr/sbin/installer" "$WORK/mas-$arch" || die "$1 ($arch) still references /usr/sbin/installer"
    done
}

sign() {
    [ -f "$OUT/mas" ] && [ ! -L "$OUT/mas" ] || die "$OUT/mas is not a regular file"
    [ -f "$OUT/mas-LICENSE" ] && [ ! -L "$OUT/mas-LICENSE" ] || die "$OUT/mas-LICENSE is not a regular file"
    [ "$(sha256 "$OUT/mas-LICENSE")" = "$LICENSE_SHA" ] || die "$OUT/mas-LICENSE does not match mas.pin"
    universal "$OUT/mas" || die "$OUT/mas is not a universal binary of exactly arm64 and x86_64"
    patched "$OUT/mas"
    chmod 0755 "$OUT/mas"
    chmod 0644 "$OUT/mas-LICENSE"
    xattr -c "$OUT/mas" "$OUT/mas-LICENSE"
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
