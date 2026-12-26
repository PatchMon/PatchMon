#!/bin/sh
#
# Builds agent-source-code/ee/packaging/macos/build/PatchMonAgent.pkg.
#
#   VERSION=2.1.0 ./build-pkg.sh
#   VERSION=2.1.0 SKIP_APP=1 ./build-pkg.sh
#   VERSION=2.1.0 SKIP_MAS=1 ./build-pkg.sh      # without the bundled mas (packaging/macos/mas/build-mas.sh)
#   VERSION=2.1.0 PREBUILT_MAS_DIR=dir ./build-pkg.sh  # signs dir/mas from `packaging/macos/mas/build-mas.sh build dir` instead of building it
#   VERSION=2.1.0 \
#     SIGN_APP_IDENTITY="Developer ID Application: Example Ltd (TEAMID)" \
#     SIGN_INSTALLER_IDENTITY="Developer ID Installer: Example Ltd (TEAMID)" \
#     NOTARY_PROFILE=patchmon-notary ./build-pkg.sh
#   VERSION=2.1.0 BINARIES_ONLY=1 ./build-pkg.sh   # signed per-arch binaries in agent-source-code/build/ only
#   VERSION=2.1.0 PREBUILT_DIR=dir ./build-pkg.sh  # joins dir/patchmon-agent-darwin-{arm64,amd64} as signed, without rebuilding or re-signing
#
# Notarisation also accepts an App Store Connect API key instead of a keychain
# profile: NOTARY_KEY (path to .p8), NOTARY_KEY_ID, NOTARY_ISSUER.

set -eu

die() {
    printf 'build-pkg: %s\n' "$*" >&2
    exit 1
}

MACOS_DIR=$(cd "$(dirname "$0")" && pwd)
AGENT_DIR=$(cd "$MACOS_DIR/../../.." && pwd)
OUT_DIR="$MACOS_DIR/build"
OUT_PKG="$OUT_DIR/PatchMonAgent.pkg"
APP_NAME="PatchMon Agent.app"
PKG_ID="net.patchmon.agent.pkg"
APP_PKG_ID="net.patchmon.agent.app.pkg"
BIN_ID="net.patchmon.agent"

VERSION="${VERSION:-}"
SIGN_APP_IDENTITY="${SIGN_APP_IDENTITY:-}"
SIGN_INSTALLER_IDENTITY="${SIGN_INSTALLER_IDENTITY:-}"
NOTARY_PROFILE="${NOTARY_PROFILE:-}"
NOTARY_KEY="${NOTARY_KEY:-}"
NOTARY_KEY_ID="${NOTARY_KEY_ID:-}"
NOTARY_ISSUER="${NOTARY_ISSUER:-}"
SKIP_APP="${SKIP_APP:-0}"
SKIP_MAS="${SKIP_MAS:-0}"
BINARIES_ONLY="${BINARIES_ONLY:-0}"
PREBUILT_DIR="${PREBUILT_DIR:-}"
PREBUILT_MAS_DIR="${PREBUILT_MAS_DIR:-}"

[ "$(uname -s)" = "Darwin" ] || die "must run on macOS (needs lipo, codesign, pkgbuild, productbuild)"
[ -n "$VERSION" ] || die "VERSION is required, e.g. VERSION=2.1.0"
printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?(\+[0-9A-Za-z.]+)?$' ||
    die "VERSION '$VERSION' is not semver"

NOTARISE=0
if [ -n "$NOTARY_PROFILE" ] || [ -n "$NOTARY_KEY" ]; then
    NOTARISE=1
    [ -n "$SIGN_APP_IDENTITY" ] || die "notarisation needs SIGN_APP_IDENTITY"
    [ -n "$SIGN_INSTALLER_IDENTITY" ] || die "notarisation needs SIGN_INSTALLER_IDENTITY"
    if [ -z "$NOTARY_PROFILE" ]; then
        [ -f "$NOTARY_KEY" ] || die "NOTARY_KEY '$NOTARY_KEY' does not exist"
        [ -n "$NOTARY_KEY_ID" ] && [ -n "$NOTARY_ISSUER" ] || die "NOTARY_KEY needs NOTARY_KEY_ID and NOTARY_ISSUER"
    fi
fi

if [ -n "$PREBUILT_DIR" ]; then
    [ "$BINARIES_ONLY" != "1" ] || die "PREBUILT_DIR and BINARIES_ONLY cannot be combined"
    [ -d "$PREBUILT_DIR" ] || die "PREBUILT_DIR '$PREBUILT_DIR' is not a directory"
    BUILD_TOOLS=""
else
    BUILD_TOOLS="go make"
fi
if [ "$SKIP_MAS" != "1" ] && [ "$BINARIES_ONLY" != "1" ] && [ -z "$PREBUILT_MAS_DIR" ]; then
    BUILD_TOOLS="$BUILD_TOOLS git swift"
fi
if [ -n "$PREBUILT_MAS_DIR" ]; then
    [ "$SKIP_MAS" != "1" ] || die "PREBUILT_MAS_DIR and SKIP_MAS cannot be combined"
    [ -d "$PREBUILT_MAS_DIR" ] || die "PREBUILT_MAS_DIR '$PREBUILT_MAS_DIR' is not a directory"
fi
for tool in $BUILD_TOOLS lipo codesign pkgbuild pkgutil productbuild plutil ditto xattr perl; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool not found"
done

WORK=$(mktemp -d "${TMPDIR:-/tmp}/patchmon-pkg.XXXXXX")
trap 'rm -rf "$WORK"' EXIT
trap 'exit 130' INT TERM

sign_binary() {
    if [ -n "$SIGN_APP_IDENTITY" ]; then
        codesign --force --options runtime --timestamp --identifier "$BIN_ID" --sign "$SIGN_APP_IDENTITY" "$1"
    else
        codesign --force --identifier "$BIN_ID" --sign - "$1"
    fi
    codesign --verify --strict "$1"
}

BIN="$WORK/patchmon-agent"
if [ -n "$PREBUILT_DIR" ]; then
    echo "==> Joining the signed binaries in $PREBUILT_DIR"
    for arch in arm64 amd64; do
        [ -f "$PREBUILT_DIR/patchmon-agent-darwin-$arch" ] || die "$PREBUILT_DIR/patchmon-agent-darwin-$arch is missing"
        codesign --verify --strict "$PREBUILT_DIR/patchmon-agent-darwin-$arch"
    done
    # Not re-signed: docker/sign-release.sh requires each slice to be byte-identical to the released per-arch binary.
    lipo -create -output "$BIN" \
        "$PREBUILT_DIR/patchmon-agent-darwin-arm64" \
        "$PREBUILT_DIR/patchmon-agent-darwin-amd64"
    lipo -info "$BIN"
    codesign --verify --strict "$BIN"
else
    if [ -n "$SIGN_APP_IDENTITY" ]; then
        echo "==> Signing agent binaries with Developer ID"
    else
        echo "==> Ad-hoc signing agent binaries (no SIGN_APP_IDENTITY)"
    fi

    echo "==> Building darwin agent binaries ($VERSION)"
    make -C "$AGENT_DIR" build-darwin VERSION="$VERSION"
    # The per-arch binaries are what self-update serves, so they carry the same
    # identity as the universal one in the pkg.
    for arch in arm64 amd64; do
        sign_binary "$AGENT_DIR/build/patchmon-agent-darwin-$arch"
    done
    if [ "$BINARIES_ONLY" = "1" ]; then
        echo "==> BINARIES_ONLY=1: signed binaries in $AGENT_DIR/build"
        exit 0
    fi

    lipo -create -output "$BIN" \
        "$AGENT_DIR/build/patchmon-agent-darwin-arm64" \
        "$AGENT_DIR/build/patchmon-agent-darwin-amd64"
    lipo -info "$BIN"
    sign_binary "$BIN"
fi

mkdir -p "$OUT_DIR" "$WORK/pkgs"

# Each component's payload root is a directory we own. A root of / would
# record /usr/local and /Applications in the BOM and Installer would reset
# their ownership and modes on every install.
AGENT_ROOT="$WORK/agent-root"
mkdir -p "$AGENT_ROOT"
chmod 0755 "$AGENT_ROOT"
install -m 0755 "$BIN" "$AGENT_ROOT/patchmon-agent"
install -m 0644 "$AGENT_DIR/LICENSE" "$AGENT_ROOT/LICENSE"
install -m 0644 "$AGENT_DIR/THIRD-PARTY-NOTICES" "$AGENT_ROOT/THIRD-PARTY-NOTICES"
if [ -f "$AGENT_DIR/ee/LICENSE" ]; then
    install -m 0644 "$AGENT_DIR/ee/LICENSE" "$AGENT_ROOT/LICENSE-ENTERPRISE"
fi
if [ "$SKIP_MAS" = "1" ]; then
    echo "==> SKIP_MAS=1: building without mas"
else
    if [ -n "$PREBUILT_MAS_DIR" ]; then
        mkdir -p "$WORK/mas"
        cp "$PREBUILT_MAS_DIR/mas" "$PREBUILT_MAS_DIR/mas-LICENSE" "$PREBUILT_MAS_DIR/mas-patchmon.patch" "$WORK/mas/"
    else
        "$AGENT_DIR/packaging/macos/mas/build-mas.sh" build "$WORK/mas"
    fi
    SIGN_APP_IDENTITY="$SIGN_APP_IDENTITY" "$AGENT_DIR/packaging/macos/mas/build-mas.sh" sign "$WORK/mas"
    install -m 0755 "$WORK/mas/mas" "$AGENT_ROOT/mas"
    install -m 0644 "$WORK/mas/mas-LICENSE" "$AGENT_ROOT/mas-LICENSE"
    install -m 0644 "$WORK/mas/mas-patchmon.patch" "$AGENT_ROOT/mas-patchmon.patch"
fi
xattr -cr "$AGENT_ROOT"

SCRIPTS="$WORK/scripts"
mkdir -p "$SCRIPTS"
install -m 0755 "$MACOS_DIR/scripts/preinstall" "$SCRIPTS/preinstall"
install -m 0755 "$MACOS_DIR/scripts/postinstall" "$SCRIPTS/postinstall"

echo "==> pkgbuild $PKG_ID"
pkgbuild \
    --root "$AGENT_ROOT" \
    --scripts "$SCRIPTS" \
    --identifier "$PKG_ID" \
    --version "$VERSION" \
    --install-location /usr/local/libexec/patchmon \
    --ownership recommended \
    "$WORK/pkgs/PatchMonAgent-component.pkg"

sed "s/@VERSION@/$VERSION/g" "$MACOS_DIR/distribution.xml" >"$WORK/distribution.xml"

if [ "$SKIP_APP" = "1" ]; then
    echo "==> SKIP_APP=1: building without the menu-bar app"
    sed -i '' "/$APP_PKG_ID/d" "$WORK/distribution.xml"
else
    echo "==> Building $APP_NAME"
    VERSION="$VERSION" SIGN_APP_IDENTITY="$SIGN_APP_IDENTITY" "$MACOS_DIR/app/build-app.sh"
    [ -d "$OUT_DIR/$APP_NAME" ] || die "app/build-app.sh did not produce $OUT_DIR/$APP_NAME"
    codesign --verify --deep --strict "$OUT_DIR/$APP_NAME"
    ditto "$OUT_DIR/$APP_NAME" "$WORK/$APP_NAME"
    xattr -cr "$WORK/$APP_NAME"

    echo "==> pkgbuild $APP_PKG_ID"
    pkgbuild \
        --component "$WORK/$APP_NAME" \
        --identifier "$APP_PKG_ID" \
        --version "$VERSION" \
        --install-location /Applications \
        --ownership recommended \
        "$WORK/app-component.pkg"

    # --component cannot take a component plist, so disable bundle relocation
    # and version checking in PackageInfo directly.
    pkgutil --expand "$WORK/app-component.pkg" "$WORK/app-expanded"
    perl -0pi -e 's#<relocate>.*?</relocate>#<relocate/>#s; s#<bundle-version>.*?</bundle-version>#<bundle-version/>#s' \
        "$WORK/app-expanded/PackageInfo"
    pkgutil --flatten "$WORK/app-expanded" "$WORK/pkgs/PatchMonAgentApp-component.pkg"
fi

echo "==> productbuild"
rm -f "$OUT_PKG"
if [ -n "$SIGN_INSTALLER_IDENTITY" ]; then
    productbuild \
        --distribution "$WORK/distribution.xml" \
        --resources "$MACOS_DIR/resources" \
        --package-path "$WORK/pkgs" \
        --sign "$SIGN_INSTALLER_IDENTITY" \
        --timestamp \
        "$OUT_PKG"
else
    productbuild \
        --distribution "$WORK/distribution.xml" \
        --resources "$MACOS_DIR/resources" \
        --package-path "$WORK/pkgs" \
        "$OUT_PKG"
fi

if [ "$NOTARISE" = "1" ]; then
    echo "==> Notarising (this can take several minutes)"
    if [ -n "$NOTARY_PROFILE" ]; then
        set -- --keychain-profile "$NOTARY_PROFILE"
    else
        set -- --key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER"
    fi
    RESULT="$WORK/notary.json"
    xcrun notarytool submit "$OUT_PKG" "$@" --wait --output-format json >"$RESULT" || true
    if ! grep -q '"status" *: *"Accepted"' "$RESULT"; then
        cat "$RESULT" >&2
        SUBMISSION_ID=$(plutil -extract id raw -o - "$RESULT" 2>/dev/null || true)
        [ -n "$SUBMISSION_ID" ] && xcrun notarytool log "$SUBMISSION_ID" "$@" >&2 || true
        die "notarisation was not accepted"
    fi
    xcrun stapler staple "$OUT_PKG"
    xcrun stapler validate "$OUT_PKG"
    spctl -a -vv -t install "$OUT_PKG"
fi

if [ -n "$SIGN_INSTALLER_IDENTITY" ]; then
    pkgutil --check-signature "$OUT_PKG"
fi

echo "==> Built $OUT_PKG"
shasum -a 256 "$OUT_PKG"
