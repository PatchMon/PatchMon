#!/usr/bin/env bash
# Usage: check.sh <module dir>. Fails on any called vulnerability not in allow.txt or past its expiry.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
allow=${GOVULNCHECK_ALLOW_FILE:-$here/allow.txt}
today=${GOVULNCHECK_TODAY:-$(date -u +%F)}
dir=${1:?usage: check.sh <module dir>}

if [[ -n ${GOVULNCHECK_JSON:-} ]]; then
	json=$(cat "$GOVULNCHECK_JSON")
else
	json=$(cd "$dir" && govulncheck -json ./...)
fi

called=$(jq -r 'select(.finding) | select(.finding.trace[0].function != null) | .finding.osv' <<<"$json" | sort -u)
if bad=$(awk '!/^#/ && NF > 0 && $2 !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]$/' "$allow") && [[ -n $bad ]]; then
	echo "govulncheck: $allow has an entry without a YYYY-MM-DD expiry: $bad" >&2
	exit 1
fi
allowed=$(awk -v today="$today" '!/^#/ && NF >= 2 && $2 >= today { print $1 }' "$allow" | sort -u)
blocking=$(comm -23 <(printf '%s\n' "$called" | sed '/^$/d') <(printf '%s\n' "$allowed" | sed '/^$/d'))

for id in $(comm -12 <(printf '%s\n' "$called" | sed '/^$/d') <(printf '%s\n' "$allowed" | sed '/^$/d')); do
	echo "govulncheck $dir: $id allowed until $(awk -v id="$id" '$1 == id { print $2 }' "$allow") ($(awk -v id="$id" '$1 == id { $1 = ""; $2 = ""; sub(/^  /, ""); print }' "$allow"))"
done
if [[ -n $blocking ]]; then
	echo "govulncheck $dir: vulnerabilities called by this code:"
	while read -r id; do echo "  $id"; done <<<"$blocking"
	if [[ -z ${GOVULNCHECK_JSON:-} ]]; then
		(cd "$dir" && govulncheck ./...) || true
	fi
	exit 1
fi
echo "govulncheck $dir: no blocking vulnerabilities"
