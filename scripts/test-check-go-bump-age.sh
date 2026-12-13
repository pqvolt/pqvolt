#!/usr/bin/env bash
# Fixture test for check-go-bump-age.sh: a file:// "proxy" directory, a fixed clock,
# a temp git repo for --go-mod-diff. No network. Also runs under /bin/bash 3.2.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
s="$here/check-go-bump-age.sh"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
pass=0 fail=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
bad() { fail=$((fail + 1)); echo "FAIL $*"; }

p="$tmp/proxy"
info() { # MODULE(escaped) VERSION TIME
  mkdir -p "$p/$1/@v"; printf '{"Version":"%s","Time":"%s"}\n' "$2" "$3" > "$p/$1/@v/$2.info"
}
info example.com/old v1.2.0 2026-11-01T10:00:00Z                 # 41 days
info example.com/edge v1.0.0 2026-12-05T12:00:00Z                # exactly 7 days
info example.com/young v1.3.0 2026-12-10T09:00:00.123456789Z     # 2 days, fractional seconds
info github.com/!burnt!sushi/toml v1.5.0 2026-10-01T00:00:00Z    # mixed-case path
mkdir -p "$p/example.com/garbage/@v"; echo '{"Version":"v1.0.0"}' > "$p/example.com/garbage/@v/v1.0.0.info"
export GOPROXY_BASE="file://$p" CHECK_GO_BUMP_NOW=2026-12-12T12:00:00Z

run() { # WANTED_RC WANTED_TEXT NAME ARGS...
  local want=$1 text=$2 name=$3 rc=0 out; shift 3
  out=$("$s" "$@" 2>&1) || rc=$?
  if [ "$rc" = "$want" ] && grep -qF -- "$text" <<<"$out"; then ok "$name"; else bad "$name (rc=$rc want=$want out: $out)"; fi
}
run 0 "41 day"          "old version passes"            example.com/old@v1.2.0
run 0 "7 day"           "exactly 7 days passes"         example.com/edge@v1.0.0
run 1 "only 2 day"      "young version refused"         example.com/young@v1.3.0
run 0 "allowed because it fixes GO-2026-7052" "--security lets a young one through" --security GO-2026-7052 example.com/young@v1.3.0
run 1 "only 2 day"      "one young among old refused"   example.com/old@v1.2.0 example.com/young@v1.3.0
run 0 "41 day"          "--min-days 30"                 --min-days 30 example.com/old@v1.2.0
run 1 "minimum 60"      "--min-days 60 refuses"         --min-days 60 example.com/old@v1.2.0
run 0 "day(s) old"      "mixed-case module path"        github.com/BurntSushi/toml@v1.5.0
run 1 "could not read"  "unknown version refused"       example.com/old@v9.9.9
run 1 "no usable Time"  "info without Time refused"     example.com/garbage@v1.0.0
run 1 "not MODULE@vX"   "bad spec refused"              example.com/old
run 1 "not MODULE@vX"   "option-like spec refused"      'example.com/old@v1;rm'
run 2 "GO-2026-7052"    "bad --security id"             --security yes example.com/old@v1.2.0
run 2 "unknown option"  "unknown option"                --bogus
run 2 "usage"           "no arguments"

# --go-mod-diff: only added requirements are checked.
r="$tmp/repo"; mkdir -p "$r"; cd "$r"
git init -q; git config user.email t@t; git config user.name t
printf 'module x\n\ngo 1.26\n\nrequire (\n\texample.com/old v1.1.0\n\texample.com/edge v0.9.0\n)\n' > go.mod
git add go.mod; git commit -qm base
printf 'module x\n\ngo 1.26\n\nrequire (\n\texample.com/old v1.2.0\n\texample.com/edge v1.0.0\n)\n' > go.mod
run 0 "example.com/edge@v1.0.0" "go.mod diff, all old enough" --go-mod-diff HEAD
printf 'module x\n\ngo 1.26\n\nrequire (\n\texample.com/old v1.2.0\n\texample.com/young v1.3.0 // indirect\n)\n' > go.mod
run 1 "example.com/young@v1.3.0" "go.mod diff with a young bump" --go-mod-diff HEAD
git checkout -q go.mod
run 0 "no changed requirements" "go.mod diff without changes" --go-mod-diff HEAD

echo "$pass passed, $fail failed"
[ "$fail" = 0 ]
