#!/usr/bin/env bash
# Fixture test for check-gradle-wrapper.sh. Run from the repo root.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
s="$here/check-gradle-wrapper.sh"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
fail=0
t() { local want=$1 d=$2 rc=0; "$BASH" "$s" "$d" >/dev/null 2>&1 || rc=$?; if [ "$rc" = "$want" ]; then echo "ok   $3"; else echo "FAIL $3 (rc $rc)"; fail=1; fi; }
t 0 "$root/mobile/android" "the committed wrapper passes"
mkdir -p "$tmp/a/gradle/wrapper"; cp "$root"/mobile/android/gradle/wrapper/* "$tmp/a/gradle/wrapper/"
printf 'x' >>"$tmp/a/gradle/wrapper/gradle-wrapper.jar"
t 1 "$tmp/a" "a changed jar is refused"
mkdir -p "$tmp/b/gradle/wrapper"; cp "$root"/mobile/android/gradle/wrapper/* "$tmp/b/gradle/wrapper/"
grep -v '^distributionSha256Sum' "$root/mobile/android/gradle/wrapper/gradle-wrapper.properties" >"$tmp/b/gradle/wrapper/gradle-wrapper.properties"
t 1 "$tmp/b" "missing distributionSha256Sum is refused"
t 1 "$tmp/none" "missing jar is refused"
[ "$fail" = 0 ]
