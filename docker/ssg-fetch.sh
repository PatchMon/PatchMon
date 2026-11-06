#!/bin/sh
# Downloads the ComplianceAsCode datastreams into DEST and writes DEST/.ssg-version.
# Usage: ssg-fetch.sh DEST [VERSION]   (latest release when VERSION is empty)
set -eu

dest="$1"
ver="${2:-}"

fetch() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$1" -o "$2"
    else
        wget -q "$1" -O "$2"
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
if [ -z "$ver" ] || [ "$ver" = "null" ]; then
    echo "ERROR: Could not resolve SSG version (GitHub API may be rate-limited). Pass SSG_VERSION=x.y.z to pin." >&2
    exit 1
fi

work="$(mktemp -d)"
fetch "https://github.com/ComplianceAsCode/content/releases/download/v${ver}/scap-security-guide-${ver}.zip" "$work/ssg.zip"
mkdir -p "$work/extract" "$dest"
unzip -q "$work/ssg.zip" -d "$work/extract"
find "$work/extract" -name 'ssg-*-ds.xml' -exec cp {} "$dest/" \;
printf '%s\n' "$ver" > "$dest/.ssg-version"
rm -rf "$work"
echo "$ver"
