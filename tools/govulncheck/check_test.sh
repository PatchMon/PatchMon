#!/usr/bin/env bash
# shellcheck disable=SC2329
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail=0

finding() { printf '{"finding":{"osv":"%s","trace":[{"module":"m","function":%s}]}}\n' "$1" "$2"; }
allowed_and_another() {
	finding GO-2026-6810 '"ParseSigned"'
	finding GO-2099-0001 '"Parse"'
}
printf 'GO-2026-6810 2027-01-31 upstream fix pending; mitigated\n' >"$tmp/allow.txt"

expect() {
	local name=$1 want=$2 today=$3
	shift 3
	"$@" >"$tmp/stream.json"
	if GOVULNCHECK_JSON="$tmp/stream.json" GOVULNCHECK_ALLOW_FILE="$tmp/allow.txt" GOVULNCHECK_TODAY="$today" \
		"$here/check.sh" . >"$tmp/out" 2>&1; then got=pass; else got=fail; fi
	if [[ $got == "$want" ]]; then echo "ok   $name"; else echo "FAIL $name: got $got"; cat "$tmp/out"; fail=1; fi
}

expect "an allowed finding passes" pass 2026-12-18 finding GO-2026-6810 '"ParseSigned"'
expect "a different called finding still fails" fail 2026-12-18 allowed_and_another
expect "an allowed finding fails after its expiry" fail 2027-02-01 finding GO-2026-6810 '"ParseSigned"'
expect "the expiry day itself still passes" pass 2027-01-31 finding GO-2026-6810 '"ParseSigned"'
expect "an imported but not called finding passes" pass 2026-12-18 finding GO-2099-0002 null
expect "no findings pass" pass 2026-12-18 true
printf 'GO-2026-6810 2027-1-31 badly dated\n' >"$tmp/allow.txt"
expect "an expiry not written YYYY-MM-DD fails" fail 2026-12-18 finding GO-2026-6810 '"ParseSigned"'
exit $fail
