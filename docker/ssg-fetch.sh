#!/bin/sh
# Downloads the ComplianceAsCode datastreams into DEST and writes DEST/.ssg-version.
# Usage: ssg-fetch.sh DEST [VERSION [SHA512]]   (latest release when VERSION is empty)
set -eu

dest="$1"
ver="${2:-}"
pin_sha512="${3:-}"

fetch() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$1" -o "$2"
    else
        wget -q "$1" -O "$2"
    fi
}

digest() {
    if command -v "sha${1}sum" >/dev/null 2>&1; then
        "sha${1}sum" "$2" | cut -d' ' -f1
    else
        shasum -a "$1" "$2" | cut -d' ' -f1
    fi
}

if [ -z "$ver" ]; then
    api="$(mktemp)"
    fetch https://api.github.com/repos/ComplianceAsCode/content/releases/latest "$api"
    ver="$(sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' "$api" | head -n 1)"
    rm -f "$api"
    echo "Resolved latest SSG version from GitHub API: ${ver}" >&2
else
    echo "Using pinned SSG version: ${ver}" >&2
fi
if ! printf '%s\n' "$ver" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+'; then
    echo "ERROR: SSG version '${ver}' is not MAJOR.MINOR.PATCH (the GitHub API may be rate-limited). Pass SSG_VERSION=x.y.z to pin." >&2
    exit 1
fi

work="$(mktemp -d)"
zip="scap-security-guide-${ver}.zip"
base="https://github.com/ComplianceAsCode/content/releases/download/v${ver}"
fetch "${base}/${zip}" "$work/$zip"
fetch "${base}/${zip}.sha512" "$work/$zip.sha512"
want="$(cut -d' ' -f1 "$work/$zip.sha512")"
got="$(digest 512 "$work/$zip")"
if [ -z "$want" ] || [ "$want" != "$got" ]; then
    echo "ERROR: ${zip} does not match the sha512 ComplianceAsCode published" >&2
    rm -rf "$work"
    exit 1
fi
if [ -n "$pin_sha512" ] && [ "$pin_sha512" != "$got" ]; then
    echo "ERROR: ${zip} does not match the pinned sha512" >&2
    rm -rf "$work"
    exit 1
fi
zip_sha256="$(digest 256 "$work/$zip")"
echo "SSG ${zip} sha256 ${zip_sha256} (upstream sha512 verified)" >&2

mkdir -p "$work/extract" "$dest"
unzip -q "$work/$zip" -d "$work/extract"
if [ -n "$(find "$work/extract" ! -type f ! -type d)" ]; then
    echo "ERROR: ${zip} contains links or other non-regular files" >&2
    rm -rf "$work"
    exit 1
fi
find "$work/extract" -type f -name 'ssg-*-ds.xml' -exec cp -P {} "$dest/" \;
printf '%s\n' "$ver" > "$dest/.ssg-version"
printf '%s sha256 %s\n' "$zip" "$zip_sha256" > "$dest/.ssg-source"
rm -rf "$work"
echo "$ver"
