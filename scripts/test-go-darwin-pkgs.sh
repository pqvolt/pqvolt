#!/usr/bin/env bash
# Fixture test for scripts/go-darwin-pkgs.sh (the macOS leg's Go package
# selection, CI speed 2026-12-15): a temp git repo with files that do and do
# not count as darwin code, the partial-package rule and its guard, `run`
# against a fake go that logs its arguments, and the selection on the real
# tree (the darwin packages are in, the plain ones out).
# Run: scripts/test-go-darwin-pkgs.sh
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
sel="$here/go-darwin-pkgs.sh"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/test-go-darwin-pkgs.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }

fx="$tmp/repo"
mkdir -p "$fx"
cd "$fx"
git init -q .
w() { mkdir -p "$(dirname "$1")"; printf '%s\n' "$2" >"$1"; }
w suffix/k_darwin.go 'package suffix'
w suffixtest/k_darwin_test.go 'package suffixtest'
w arch/k_darwin_arm64.go 'package arch'
w tag/k.go $'//go:build darwin && !ios\n\npackage tag'
w unixtag/k.go $'//go:build unix\n\npackage unixtag'
w notlinux/k.go $'//go:build !windows\n\npackage notlinux'
w goos/k.go $'package goos\n\nimport "runtime"\n\nvar mac = runtime.GOOS == "darwin"'
w comment/k.go $'package comment\n\n// darwin only in a comment, no string literal'
w word/k.go $'//go:build mydarwin\n\npackage word'
w plain/k.go 'package plain'
w plain/testdata/k_darwin.go 'package ignored'
w mobile/x/k_darwin.go 'package ignored'
w pathpkg/k.go 'package pathpkg'
w big/forget.go $'package big\n\nvar m = "darwin"'
w big/forget_test.go $'package big\n\nimport "testing"\n\nfunc TestForgetMac(t *testing.T) { _ = "darwin" }\nfunc TestForgetOther(t *testing.T) {}'
w big/other_test.go $'package big\n\nimport "testing"\n\nfunc TestUnrelated(t *testing.T) {}'
w big/update_test.go $'package big\n\nimport "testing"\n\nfunc TestUpdatePaths(t *testing.T) {}\nfunc ExampleUpdate() {}\nfunc helper() {}'
git add -A
git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false commit -qm fx

export GO_DARWIN_ROOT="$fx" GO_DARWIN_PATH_PKGS="pathpkg" GO_DARWIN_PARTIAL_PKGS="big" GO_DARWIN_PARTIAL_FILES="big/update_test.go"
got=$("$sel" list)
want=$(printf '%s\n' './arch' './big	^(ExampleUpdate|TestForgetMac|TestForgetOther|TestUpdatePaths)$' './goos' './pathpkg' './suffix' './suffixtest' './tag' './unixtag')
if [ "$got" = "$want" ]; then ok list-fixture; else bad "list-fixture: got
$got
want
$want"; fi
for p in plain notlinux comment word mobile/x; do
	if printf '%s\n' "$got" | grep -q "^\./$p\b"; then bad "list-excludes-$p"; else ok "list-excludes-$p"; fi
done

# Guard: darwin code in a partial package without a darwin test fails.
w big/lonely.go $'package big\n\nvar l = "darwin"'
git add -A && git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false commit -qm lonely
if out=$("$sel" list 2>&1); then bad "guard-lonely: passed: $out"; else
	case "$out" in *"big/lonely.go has darwin code"*) ok guard-lonely ;; *) bad "guard-lonely: $out" ;; esac
fi
git rm -q big/lonely.go && git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false commit -qm unlonely

# A missing PARTIAL_FILES entry or PATH_PKGS directory fails, never shrinks silently.
if GO_DARWIN_PARTIAL_FILES="big/gone_test.go" "$sel" list >/dev/null 2>&1; then bad missing-partial-file; else ok missing-partial-file; fi
if GO_DARWIN_PATH_PKGS="nosuchdir" "$sel" list >/dev/null 2>&1; then bad missing-path-pkg; else ok missing-path-pkg; fi
if "$sel" bogus >/dev/null 2>&1; then bad usage; else ok usage; fi

# run: one go test for the whole packages, one -run go test per partial
# package, tags and flags passed through; a failing go test fails the run.
mkdir -p "$tmp/bin"
cat >"$tmp/bin/go" <<'EOF'
#!/bin/sh
echo "$*" >>"$FAKE_GO_LOG"
case "$*" in *"${FAKE_GO_FAIL:-@none@}"*) exit 1 ;; esac
EOF
chmod +x "$tmp/bin/go"
export FAKE_GO_LOG="$tmp/go.log"
: >"$FAKE_GO_LOG"
PATH="$tmp/bin:$PATH" GO_TEST_TAGS=pkcs11 "$sel" run -count=1 -vet=off >/dev/null
want=$(printf '%s\n' 'test -tags pkcs11 -count=1 -vet=off ./arch ./goos ./pathpkg ./suffix ./suffixtest ./tag ./unixtag' \
	'test -tags pkcs11 -count=1 -vet=off -run ^(ExampleUpdate|TestForgetMac|TestForgetOther|TestUpdatePaths)$ ./big')
if [ "$(cat "$FAKE_GO_LOG")" = "$want" ]; then ok run-args; else bad "run-args: $(cat "$FAKE_GO_LOG")"; fi
if PATH="$tmp/bin:$PATH" FAKE_GO_FAIL=./big "$sel" run >/dev/null 2>&1; then bad run-partial-failure; else ok run-partial-failure; fi
if PATH="$tmp/bin:$PATH" FAKE_GO_FAIL=./arch "$sel" run >/dev/null 2>&1; then bad run-whole-failure; else ok run-whole-failure; fi
unset GO_DARWIN_ROOT GO_DARWIN_PATH_PKGS GO_DARWIN_PARTIAL_PKGS GO_DARWIN_PARTIAL_FILES

# The real tree: the darwin packages and PATH_PKGS are in, plain ones out,
# internal/cli runs a subset that includes its darwin and self-update tests.
real=$("$sel" list)
for p in internal/keyprovider internal/libtrust internal/pkcs11 internal/selfupdate internal/vault; do
	if printf '%s\n' "$real" | grep -qx "\./$p"; then ok "real-has-$p"; else bad "real-has-$p: $real"; fi
done
for p in pkg/core/vaultops internal/git internal/crypto pkg/core/hybrid; do
	if printf '%s\n' "$real" | grep -q "^\./$p"; then bad "real-excludes-$p"; else ok "real-excludes-$p"; fi
done
cli=$(printf '%s\n' "$real" | sed -n 's|^\./internal/cli	||p')
for t in TestForgetKeychainItem TestSelfUpdate; do
	case "$cli" in *"$t"*) ok "real-cli-has-$t" ;; *) bad "real-cli-has-$t: $cli" ;; esac
done
n=$(printf '%s' "$cli" | awk -F'|' '{print NF}')
if [ "$n" -ge 10 ] && [ "$n" -le 120 ]; then ok "real-cli-subset ($n tests)"; else bad "real-cli-subset: $n tests"; fi

exit $fail
