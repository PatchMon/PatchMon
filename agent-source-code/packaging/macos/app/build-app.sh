#!/bin/bash
set -euo pipefail

APP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${APP_OUT_DIR:-$(cd "$APP_DIR/.." && pwd)/build}"
VERSION="${VERSION:-0.0.0}"
APP_NAME="PatchMon Agent"
BUNDLE="$OUT_DIR/$APP_NAME.app"

cd "$APP_DIR"
swift build -c release --arch arm64 --arch x86_64 --product PatchMonAgent
BIN_DIR="$(swift build -c release --arch arm64 --arch x86_64 --show-bin-path)"

rm -rf "$BUNDLE"
mkdir -p "$BUNDLE/Contents/MacOS" "$BUNDLE/Contents/Resources"
cp "$BIN_DIR/PatchMonAgent" "$BUNDLE/Contents/MacOS/$APP_NAME"
cp Resources/Info.plist "$BUNDLE/Contents/Info.plist"
cp Resources/MenuBarLogo.pdf "$BUNDLE/Contents/Resources/"
plutil -replace CFBundleShortVersionString -string "$VERSION" "$BUNDLE/Contents/Info.plist"
plutil -replace CFBundleVersion -string "${VERSION%%[-+]*}" "$BUNDLE/Contents/Info.plist"
plutil -lint "$BUNDLE/Contents/Info.plist" >/dev/null

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
swift make-icon.swift Resources/AppLogo.pdf "$WORK/icon.png"
ICONSET="$WORK/AppIcon.iconset"
mkdir "$ICONSET"
for size in 16 32 128 256 512; do
    sips -z "$size" "$size" "$WORK/icon.png" --out "$ICONSET/icon_${size}x${size}.png" >/dev/null
    double=$((size * 2))
    sips -z "$double" "$double" "$WORK/icon.png" --out "$ICONSET/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET" -o "$BUNDLE/Contents/Resources/AppIcon.icns"

if [[ -n "${SIGN_APP_IDENTITY:-}" ]]; then
    codesign --force --options runtime --timestamp --sign "$SIGN_APP_IDENTITY" "$BUNDLE"
else
    codesign --force --sign - "$BUNDLE"
fi
codesign --verify --strict "$BUNDLE"

echo "$BUNDLE"
