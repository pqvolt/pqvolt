#!/usr/bin/env bash
# Fixture test for wolf-bump-gate.sh (no network). Run under /bin/bash 3.2 too.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
g="$here/wolf-bump-gate.sh" fx="$here/testdata/wolf-gate"
pass=0 fail=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
bad() { fail=$((fail + 1)); echo "FAIL $*"; }
# expect NAME WANTED_EXIT WANTED_TEXT -- ARGS...
expect() {
  local name=$1 want=$2 text=$3 rc=0 out; shift 4
  out=$("$g" "$@" 2>&1) || rc=$?
  if [ "$rc" = "$want" ] && grep -qF -- "$text" <<<"$out"; then ok "$name"; else bad "$name (rc=$rc want=$want, out: $out)"; fi
}
expect "security flag, any age"      0 "eligible" -- "$fx/security.md"
expect "no security flag"            1 "no security flag" -- "$fx/plain.md"
expect "Vulnerabilities without CVE" 1 "no security flag" -- "$fx/no-cve.md"
expect "missing notes refused"       2 "no notes file" -- "$fx/nope.md"
expect "no args"                     2 "usage" --
expect "extra args refused"          2 "usage" -- "$fx/security.md" 2026-12-05T12:00:00Z
# The workflow must use the gate.
grep -q 'wolf-bump-gate.sh' "$here/../workflows/track-releases.yml" && ok "track-releases.yml calls the gate" || bad "workflow does not call the gate"
echo "$pass passed, $fail failed"
[ "$fail" = 0 ]
