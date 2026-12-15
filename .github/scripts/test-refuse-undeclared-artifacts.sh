#!/usr/bin/env bash
# Fixture test for .github/scripts/refuse-undeclared-artifacts.sh with a fake
# gh (no network). Run: .github/scripts/test-refuse-undeclared-artifacts.sh
# (also under /bin/bash 3.2).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
script="$here/refuse-undeclared-artifacts.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pass=0 fail=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
bad() { fail=$((fail + 1)); echo "FAIL $*"; }

mkdir -p "$tmp/bin"
cat >"$tmp/bin/gh" <<'G'
#!/usr/bin/env bash
set -eu
[ "$1 $2" = "api --paginate" ] || exit 9
[ -z "${FAKE_FAIL:-}" ] || { echo "HTTP 500" >&2; exit 1; }
printf '%s' "${FAKE_NAMES:-}" | tr ' ' '\n'
G
chmod +x "$tmp/bin/gh"
export PATH="$tmp/bin:$PATH" ATTEST_REPO=pqvolt/pqvolt

run_case() { # DESC MODE WANT(0|1) [env...]
  local desc=$1 mode=$2 want=$3; shift 3
  local rc=0
  env "$@" "$BASH" "$script" 42 "$mode" >"$tmp/log" 2>&1 || rc=$?
  if [ "$rc" = "$want" ]; then ok "$desc"; else bad "$desc (exit $rc)"; cat "$tmp/log"; fi
}
cli="pqvolt-linux-amd64 pqvolt-windows-arm64.exe pqvolt-darwin-arm64 pqvolt-linux-arm64-tpm-static pqvolt-se-darwin-arm64 wolfpkcs11-tpm-linux-amd64.so wolfpkcs11-tpm-windows-arm64-debug.dll nvolt-windows-amd64.exe smoke-linux-amd64 smoke-darwin-arm64"
apps="pqvolt-android-unsigned.apk pqvolt-ios.ipa"
run_case "develop: CLI, modules, smoke" develop 0 FAKE_NAMES="$cli"
run_case "develop: no artifacts" develop 0 FAKE_NAMES=""
run_case "develop: release-data-unsigned.json (rc2 curated data)" develop 0 FAKE_NAMES="$cli release-data-unsigned.json"
run_case "dispatch: release-data-unsigned.json is refused (only develop generates it)" dispatch 1 FAKE_NAMES="$cli release-data-unsigned.json"
run_case "tag: release-data-unsigned.json is refused (a tag promotes it, never uploads)" tag 1 FAKE_NAMES="$apps release-data-unsigned.json"
run_case "develop: another release-data-* name is refused" develop 1 FAKE_NAMES="$cli release-data.json"
run_case "develop: an app file is refused" develop 1 FAKE_NAMES="$cli pqvolt-ios.ipa"
run_case "dispatch: CLI plus apps" dispatch 0 FAKE_NAMES="$cli $apps"
run_case "tag: apps and smoke only" tag 0 FAKE_NAMES="$apps smoke-linux-amd64"
run_case "tag: a CLI binary is refused" tag 1 FAKE_NAMES="$apps pqvolt-linux-amd64"
run_case "tag: a module is refused" tag 1 FAKE_NAMES="$apps wolfpkcs11-tpm-linux-amd64.so"
for m in develop dispatch tag; do
  run_case "$m: an unknown artifact is refused" "$m" 1 FAKE_NAMES="smoke-linux-amd64 extra-payload"
  run_case "$m: a lookalike prefix is refused" "$m" 1 FAKE_NAMES="pqvolt-evil"
  run_case "$m: listing fails: refused" "$m" 1 FAKE_FAIL=1
done
FAKE_NAMES="smoke-linux-amd64 extra-payload" "$BASH" "$script" 42 develop >"$tmp/log" 2>&1 || true
if grep -q "extra-payload" "$tmp/log"; then ok "the refusal names the artifact"; else bad "refusal text"; fi
rc=0; "$BASH" "$script" 42 bogus >/dev/null 2>&1 || rc=$?
if [ "$rc" = 2 ]; then ok "unknown mode exits 2"; else bad "mode exit $rc"; fi
rc=0; "$BASH" "$script" '42;x' develop >/dev/null 2>&1 || rc=$?
if [ "$rc" = 1 ]; then ok "run id '42;x' refused"; else bad "run id exit $rc"; fi

# R-M2r (2026-12-15): the self-hosted Mac may run the darwin-arm64 SMOKE of a develop run, nothing else.
# smoke_mac_runner is used by that one matrix entry only; every other job keeps mac_runner (hosted on develop).
wf="$here/../workflows/release.yml"
if [ -f "$wf" ]; then
  n=$(grep -c 'needs\.version\.outputs\.smoke_mac_runner' "$wf" || true)
  if [ "$n" = 1 ] && grep -B2 'needs\.version\.outputs\.smoke_mac_runner' "$wf" | grep -q 'R-M2r exception: smoke only'; then
    ok "smoke_mac_runner is used once, by the smoke matrix entry"
  else bad "smoke_mac_runner used $n times in release.yml (want exactly the darwin-arm64 smoke entry)"; fi
  if grep -A3 'target: darwin-arm64' "$wf" | grep -q 'runs_on: .*outputs\.mac_runner'; then
    bad "the darwin-arm64 smoke entry still uses mac_runner"
  else ok "the darwin-arm64 smoke entry does not use mac_runner"; fi
fi

echo "refuse-undeclared-artifacts tests: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
