#!/usr/bin/env bash
# Coverage gate: total >= 75%, and >= 90% for internal/mcrypto and
# internal/platform/sqlite. Coverage is measured per package (each package
# counts only its own tests), the conservative measure.
set -euo pipefail
cd "$(dirname "$0")/.."

PROFILE="${COVERPROFILE:-coverage.out}"
OUT="$(CGO_ENABLED=0 go test -count=1 -coverprofile="$PROFILE" ./...)"
echo "$OUT" | grep -v 'no test files'

total="$(go tool cover -func="$PROFILE" | awk '/^total:/ {sub("%", "", $3); print $3}')"
pkg() { echo "$OUT" | awk -v p="$1" '$2 == p { for (i = 1; i <= NF; i++) if ($i ~ /%$/) { sub("%", "", $i); print $i } }'; }
mcrypto="$(pkg github.com/Abhinav-DROID-NG/MSG/internal/mcrypto)"
sqlite="$(pkg github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite)"

echo
echo "total coverage:           ${total}% (gate 75%)"
echo "internal/mcrypto:         ${mcrypto}% (gate 90%)"
echo "internal/platform/sqlite: ${sqlite}% (gate 90%)"

fail=0
awk -v v="$total" 'BEGIN { exit !(v >= 75) }' || { echo "FAIL: total coverage below 75%"; fail=1; }
awk -v v="$mcrypto" 'BEGIN { exit !(v >= 90) }' || { echo "FAIL: mcrypto coverage below 90%"; fail=1; }
awk -v v="$sqlite" 'BEGIN { exit !(v >= 90) }' || { echo "FAIL: platform/sqlite coverage below 90%"; fail=1; }
exit "$fail"
