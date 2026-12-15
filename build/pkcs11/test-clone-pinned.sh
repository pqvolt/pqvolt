#!/usr/bin/env bash
# Fixture test for build/pkcs11/clone-pinned.sh: a local git repo with tags
# (lightweight and annotated), no network. Run: build/pkcs11/test-clone-pinned.sh
# (also under /bin/bash 3.2).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pass=0 fail=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
bad() { fail=$((fail + 1)); echo "FAIL $*"; }

up="$tmp/upstream"
git init -q "$up"
g() { git -C "$up" -c user.name=t -c user.email=t@t "$@"; }
echo one >"$up/f"; g add f; g commit -q -m one
c1=$(g rev-parse HEAD) t1=$(g rev-parse 'HEAD^{tree}')
g tag v1
g tag -a -m annotated v1-annotated
# Same tree, another commit (an upstream history rewrite re-pointing a tag).
c1b=$(g commit-tree -m "one, rewritten" "$t1")
g tag moved "$c1b"
g tag -a -m annotated moved-annotated "$c1b"
echo two >"$up/f"; g commit -q -am two
c2=$(g rev-parse HEAD) t2=$(g rev-parse 'HEAD^{tree}')
g tag v2
[ "$t1" != "$t2" ] && [ "$c1" != "$c1b" ] || { echo "fixture broken"; exit 1; }

# run DESC WANT(0|1) TAG COMMIT TREE: clone_pinned in a subshell (it exits on
# error); a success also prints the exported DEMO_BUILT_COMMIT/_TREE.
run() {
  local desc=$1 want=$2 rc=0
  rm -rf "$tmp/out"
  (
    # shellcheck source=build/pkcs11/clone-pinned.sh
    source "$here/clone-pinned.sh"
    clone_pinned demo "file://$up" "$3" "$4" "$5" "$tmp/out"
    echo "built $DEMO_BUILT_COMMIT $DEMO_BUILT_TREE"
  ) >"$tmp/log" 2>&1 || rc=$?
  if [ "$want" = 0 ] && [ "$rc" = 0 ]; then ok "$desc"
  elif [ "$want" = 1 ] && [ "$rc" = 1 ]; then ok "$desc"
  else bad "$desc (exit $rc)"; cat "$tmp/log"; fi
}
warned() { grep -q '^::warning title=clone_pinned::' "$tmp/log"; }

run "commit and tree match" 0 v1 "$c1" "$t1"
if ! warned && grep -q "built $c1 $t1" "$tmp/log"; then ok "no warning, exports the built commit and tree"; else bad "match output"; cat "$tmp/log"; fi
run "annotated tag at its pinned commit and tree" 0 v1-annotated "$c1" "$t1"
if ! warned; then ok "annotated: no warning"; else bad "annotated warned"; fi

run "tag moved to another commit with the same tree builds" 0 moved "$c1" "$t1"
if warned && grep -q "at commit $c1b, not the pinned $c1" "$tmp/log"; then ok "the moved tag warns naming both commits"; else bad "moved-tag warning"; cat "$tmp/log"; fi
if grep -q "built $c1b $t1" "$tmp/log"; then ok "exports the commit actually built (HEAD), not the pin"; else bad "built commit"; cat "$tmp/log"; fi
run "annotated tag moved, same tree builds" 0 moved-annotated "$c1" "$t1"

run "same tag, different tree is refused" 1 v2 "$c2" "$t1"
if grep -q "with tree $t2, but versions.env pins tree $t1" "$tmp/log"; then ok "the refusal names both trees"; else bad "refusal text"; cat "$tmp/log"; fi
run "tag moved to a different tree is refused (pinned commit and tree of v1)" 1 v2 "$c1" "$t1"
run "no tree pinned" 1 v1 "$c1" ""
if grep -q "pinned tree '' is not 40 lowercase hex" "$tmp/log" && [ ! -d "$tmp/out" ]; then ok "missing tree: clear message, nothing cloned"; else bad "missing-tree text"; cat "$tmp/log"; fi
run "short tree" 1 v1 "$c1" "${t1:0:12}"
run "uppercase tree" 1 v1 "$c1" "$(printf '%s' "$t1" | tr 'a-f' 'A-F')"
run "the commit given as the tree" 1 v1 "$c1" "$c1"
run "no commit pinned" 1 v1 "" "$t1"
run "short commit" 1 v1 "${c1:0:12}" "$t1"
run "uppercase commit" 1 v1 "$(printf '%s' "$c1" | tr 'a-f' 'A-F')" "$t1"
run "unknown tag" 1 v9 "$c1" "$t1"

# versions.env carries a commit and a tree for every tag, and build-module.sh clones
# every wolf component through clone_pinned (never a bare git clone).
root=$(cd "$here/../.." && pwd)
pins_ok() {
  # shellcheck source=/dev/null
  source "$root/build/pkcs11/versions.env"
  local v t c r
  for v in WOLFSSL WOLFTPM WOLFPKCS11; do
    t="${v}_TAG" c="${v}_COMMIT" r="${v}_TREE"
    [[ -n "${!t:-}" && "${!c:-}" =~ ^[0-9a-f]{40}$ && "${!r:-}" =~ ^[0-9a-f]{40}$ ]] || return 1
  done
}
if (pins_ok); then ok "versions.env pins a commit and a tree next to each tag"; else bad "versions.env lacks a commit or tree"; fi
# build-module.sh's fallback set is the same as versions.env.
fallback=$(grep -E '^WOLF[A-Z0-9]+_(TAG|COMMIT|TREE)=' "$root/build/pkcs11/build-module.sh")
pinned=$(grep -E '^WOLF[A-Z0-9]+_(TAG|COMMIT|TREE)=' "$root/build/pkcs11/versions.env")
if [ "$fallback" = "$pinned" ]; then ok "build-module.sh fallback pins = versions.env"; else bad "build-module.sh fallback pins differ"; fi
# shellcheck disable=SC2016 # literal $VAR names in the pattern
n=$(grep -cE 'clone_pinned wolf[A-Za-z0-9]+ [^ ]+ "\$(WOLF[A-Z0-9]+)_TAG" "\$\1_COMMIT" "\$\1_TREE" ' "$root/build/pkcs11/build-module.sh" || true)
if [ "$n" -ge 6 ]; then ok "every clone_pinned call passes the component's tag, commit and tree"; else bad "$n clone_pinned calls pass tag/commit/tree"; fi
if grep -nE '^[[:space:]]*git clone' "$root/build/pkcs11/build-module.sh" >/dev/null; then
  bad "build-module.sh has a bare git clone"; grep -nE '^[[:space:]]*git clone' "$root/build/pkcs11/build-module.sh"
else ok "build-module.sh clones only through clone_pinned"; fi
n=$(grep -c 'clone_pinned ' "$root/build/pkcs11/build-module.sh" || true)
if [ "$n" -ge 6 ]; then ok "six clone_pinned calls (3 components x 2 build paths)"; else bad "$n clone_pinned calls"; fi

echo "clone-pinned tests: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
