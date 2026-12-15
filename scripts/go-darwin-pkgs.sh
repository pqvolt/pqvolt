#!/usr/bin/env bash
# go-darwin-pkgs.sh: the Go tests the macOS leg of ci.yml's test-native runs
# (CI speed 2026-12-15, user: cut the amount of macOS work per run). Linux and
# Windows run the whole suite; macOS runs ONE job with only the packages that
# have darwin-specific code, darwin branches, or are path/filesystem
# sensitive. The list is derived from the tree on every run, so it cannot rot.
#
#   scripts/go-darwin-pkgs.sh list            the selection, one per line:
#                                             "./pkg" or "./pkg<TAB>^(TestA|...)$"
#   scripts/go-darwin-pkgs.sh run [go test flags]   go test the selection
#
# A tracked .go file (not under testdata/ or mobile/) is DARWIN when any of:
#   R1  its name ends in _darwin.go, _darwin_<arch>.go or the _test.go forms;
#   R2  a //go:build line names darwin or unix (unix includes darwin: syscall
#       structs such as Statfs_t differ between darwin and linux);
#   R3  it contains the string literal "darwin" (runtime.GOOS == "darwin",
#       GOOS switches, darwin release asset names).
# Its directory is selected. Plus PATH_PKGS, always selected: packages whose
# code resolves, compares or refuses paths, where macOS differs from Linux
# (t.TempDir() is under /var, a symlink to /private/var: commit d8d73fe,
# TestCheckBinaryDir; case-insensitive APFS by default).
#
# PARTIAL_PKGS (the slow internal/cli, ~170-190 s of serial tests) run only
# the Test/Example/Fuzz functions of their DARWIN _test.go files and of the
# files in PARTIAL_FILES. Guard: every DARWIN non-test file X.go of a partial
# package must have a DARWIN X_test.go, or the script fails (a darwin branch
# whose test does not run on macOS would otherwise go unnoticed).
#
# Env: GO_TEST_TAGS  build tags for `run` (as scripts/go-test-shard.sh)
#      GO_DARWIN_ROOT  tree to scan (default: this repo; tests use a fixture)
#      GO_DARWIN_PATH_PKGS, GO_DARWIN_PARTIAL_PKGS, GO_DARWIN_PARTIAL_FILES
#                    override the three lists below (fixture tests only)
# Runs on macOS: bash 3.2 and BSD tools (no \b in grep -E, no mapfile).
# Tested by scripts/test-go-darwin-pkgs.sh.
set -euo pipefail

# Path-sensitive packages (always on macOS): library allowlist and binary
# folder checks (libtrust), module autodetection and the embedded-module
# directory (pkcs11), self-update replacing files next to the binary
# (selfupdate), symlink refusal in the vault and the work tree (vault).
PATH_PKGS=${GO_DARWIN_PATH_PKGS-"internal/libtrust internal/pkcs11 internal/selfupdate internal/vault"}
PARTIAL_PKGS=${GO_DARWIN_PARTIAL_PKGS-"internal/cli"}
# internal/cli's self-update tests (they replace pqvolt and its companions
# in a temp dir, so they are path sensitive).
PARTIAL_FILES=${GO_DARWIN_PARTIAL_FILES-"internal/cli/self_update_test.go internal/cli/self_update_real_test.go"}

root=${GO_DARWIN_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}
tags=()
if [ -n "${GO_TEST_TAGS:-}" ]; then tags=(-tags "$GO_TEST_TAGS"); fi

usage() {
	sed -n '2,/^set -e/p' "$0" | sed -e '/^set -e/d' -e 's/^# \{0,1\}//' >&2
	exit 2
}

# DARWIN files, one path per line, sorted.
darwin_files() {
	(cd "$root" && git ls-files '*.go') | grep -vE '(^|/)testdata/|^mobile/' | while IFS= read -r f; do
		case "$f" in
		*_darwin.go | *_darwin_test.go | *_darwin_*.go) echo "$f"; continue ;;
		esac
		if grep -qE '^//go:build(.*[^A-Za-z0-9_])?(darwin|unix)([^A-Za-z0-9_]|$)' "$root/$f" || grep -qF '"darwin"' "$root/$f"; then
			echo "$f"
		fi
	done | LC_ALL=C sort
}

is_partial() { case " $PARTIAL_PKGS " in *" $1 "*) return 0 ;; esac; return 1; }

select_list() {
	local files dirs d f names extra
	files=$(darwin_files) || return 1
	[ -n "$files" ] || { echo "go-darwin-pkgs: no darwin files found (scan broken?)" >&2; return 1; }
	dirs=$({ printf '%s\n' "$files" | xargs -n1 dirname; printf '%s\n' $PATH_PKGS; } | LC_ALL=C sort -u)
	for d in $dirs; do
		if ! is_partial "$d"; then
			[ -d "$root/$d" ] || { echo "go-darwin-pkgs: PATH_PKGS entry $d is not a directory" >&2; return 1; }
			printf './%s\n' "$d"
			continue
		fi
		# Guard: DARWIN code in a partial package needs a DARWIN test next to it.
		for f in $(printf '%s\n' "$files" | grep -E "^$d/[^/]+\.go$" | grep -v '_test\.go$' || true); do
			if ! printf '%s\n' "$files" | grep -qxF "${f%.go}_test.go"; then
				echo "go-darwin-pkgs: $f has darwin code but ${f%.go}_test.go is missing or names no darwin case" >&2
				return 1
			fi
		done
		extra=
		for f in $PARTIAL_FILES; do case "$f" in "$d"/*) extra="$extra $f" ;; esac; done
		names=$({
			printf '%s\n' "$files" | grep -E "^$d/[^/]+_test\.go$" || true
			for f in $extra; do echo "$f"; done
		} | LC_ALL=C sort -u | while IFS= read -r f; do
			[ -f "$root/$f" ] || { echo "go-darwin-pkgs: PARTIAL_FILES entry $f is missing" >&2; exit 1; }
			sed -nE 's/^func ((Test|Example|Fuzz)[A-Za-z0-9_]*)\(.*/\1/p' "$root/$f"
		done | LC_ALL=C sort -u) || return 1
		[ -n "$names" ] || continue
		printf './%s\t^(%s)$\n' "$d" "$(printf '%s\n' "$names" | paste -sd '|' -)"
	done
}

mode=${1:-}
[ $# -gt 0 ] && shift
case "$mode" in
list)
	select_list
	;;
run)
	sel=$(select_list) || exit 1
	whole=() status=0
	while IFS=$'\t' read -r p re; do
		[ -n "$p" ] || continue
		if [ -z "$re" ]; then whole+=("$p"); fi
	done <<<"$sel"
	echo "go-darwin-pkgs: ${#whole[@]} whole packages:${whole[@]+ ${whole[*]}}"
	cd "$root"
	if [ ${#whole[@]} -gt 0 ]; then go test ${tags[@]+"${tags[@]}"} "$@" "${whole[@]}" || status=1; fi
	while IFS=$'\t' read -r p re; do
		[ -n "$re" ] || continue
		echo "go-darwin-pkgs: $p, $(printf '%s' "$re" | awk -F'|' '{print NF}') tests"
		go test ${tags[@]+"${tags[@]}"} "$@" -run "$re" "$p" || status=1
	done <<<"$sel"
	exit $status
	;;
*) usage ;;
esac
