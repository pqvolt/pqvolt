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
now=2026-12-12T12:00:00Z
expect "security, 8 days old"        0 "eligible" -- "$fx/security.md" 2026-12-04T12:00:00Z "$now"
expect "security, exactly 7 days"    0 "eligible" -- "$fx/security.md" 2026-12-05T12:00:00Z "$now"
expect "security, 6 days 23 hours"   1 "only 6 day" -- "$fx/security.md" 2026-12-05T13:00:00Z "$now"
expect "security, brand new"         1 "only 0 day" -- "$fx/security.md" 2026-12-12T11:00:00Z "$now"
expect "old but no security flag"    1 "no security flag" -- "$fx/plain.md" 2026-01-01T00:00:00Z "$now"
expect "Vulnerabilities without CVE" 1 "no security flag" -- "$fx/no-cve.md" 2026-01-01T00:00:00Z "$now"
expect "bad date refused"            2 "bad PUBLISHED_AT" -- "$fx/security.md" yesterday "$now"
expect "missing notes refused"       2 "no notes file" -- "$fx/nope.md" 2026-01-01T00:00:00Z "$now"
expect "no args"                     2 "usage" --
rc=0; WOLF_MIN_AGE_DAYS=30 "$g" "$fx/security.md" 2026-12-04T12:00:00Z "$now" >/dev/null || rc=$?
[ "$rc" = 1 ] && ok "WOLF_MIN_AGE_DAYS=30 raises the bar" || bad "min age env (rc=$rc)"
rc=0; WOLF_MIN_AGE_DAYS=x "$g" "$fx/security.md" 2026-12-04T12:00:00Z "$now" >/dev/null 2>&1 || rc=$?
[ "$rc" = 2 ] && ok "bad WOLF_MIN_AGE_DAYS refused" || bad "bad env (rc=$rc)"
# Live clock: a release from the year 2000 is old enough.
"$g" "$fx/security.md" 2000-01-01T00:00:00Z >/dev/null && ok "real clock" || bad "real clock"
# The workflow must use the gate.
grep -q 'wolf-bump-gate.sh' "$here/../workflows/track-releases.yml" && ok "track-releases.yml calls the gate" || bad "workflow does not call the gate"
echo "$pass passed, $fail failed"
[ "$fail" = 0 ]
