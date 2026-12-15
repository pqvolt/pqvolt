#!/bin/sh
# Job picker of ci.yml's `gate` job (rc2 item 27 I; absorbs the former
# mobile-changed.sh): prints go=, mobile=, ci=, install= (true|false) and
# appends them to $GITHUB_OUTPUT when set, plus jobs= (a comma list of
# ci.yml job ids a change selects on its own, below).
#
#   go      Go jobs (test/SoftHSM, Go tests matrix, swtpm, tpm2-pkcs11, TPM probe):
#           **/*.go, go.mod, go.sum, testdata/**, .gitattributes. A changed
#           file that matches no rule at all (Makefile, .githooks/**, ...) also
#           sets go.
#   mobile  Android/iOS jobs: mobile/**, pkg/mobile/**, internal/tools/iosfixture/**,
#           scripts/ios-build.sh, scripts/android-emulator-tests.sh, go.mod/go.sum
#           and the repo directories pkg/mobile imports (`go list -deps
#           ./pkg/mobile`, mapped to repo dirs; when go or the list is not
#           available: pkg/core/, pkg/types/, internal/crypto/, internal/vault/).
#   install the installers and their tests (install.sh, install.ps1,
#           scripts/test-install.{sh,ps1}): checks + the `installers` job only.
#   ci      anything under .github/, scripts/, build/ or deploy/: the checks job, plus
#           (user 2026-12-15, after PR #26 touched only wolf build scripts
#           and ran all 43 jobs) exactly the ci.yml jobs that use the file,
#           from .github/scripts/ci-jobmap.sh: derived from ci.yml and the
#           scripts on every run (direct and transitive uses; see its header).
#           - a file used by ci.yml jobs: checks + those jobs (jobs=);
#           - a file used by no ci.yml job, only by other workflows
#             (release.yml, track-releases.yml, ...), and the other
#             workflows themselves: checks only;
#           - a tracked file nothing in CI uses (@none: local dev tools such
#             as setup-hooks.sh, softhsm-test.sh; deploy/signer files, which
#             are deployed by hand; user 2026-12-15 after PR #27 changed only
#             deploy/signer/versions.env and ran 41 jobs): checks only;
#           - fail open (every job): .github/workflows/ci.yml,
#             .github/actions/**, any other file directly under .github/,
#             a file the gate job uses (ci-changed.sh, ci-only.sh,
#             ci-jobmap.sh), a file with no map line (deleted or not
#             tracked), a job id ci-only.sh does not know,
#             and any failure of the derivation.
#           scripts/test-ci-changed.sh checks PR #26's files, the fail-open
#             cases, and that no checks-only file is named by a non-checks
#             job (a second, cruder look than the derivation).
#   jobs    ci.yml job ids selected one by one: from the ci map above, and
#           from test-only changes (user 2026-12-15: "since changed tests dont
#           change released code"): the ONE mobile job that runs the changed
#           test, without the rest of the mobile family (`mobile` stays false
#           for them):
#             mobile/ios/NvoltUITests/**                    ios-ui
#             mobile/ios/NvoltTests/**                      ios (unit tests)
#             mobile/android/app/src/androidTest/**         android-emulator
#             mobile/android/app/src/{test,testDev}/**      android (unit tests)
#             mobile/android/app/src/sharedTest/**          android + android-emulator
#                                                          (build.gradle.kts adds it
#                                                          to both source sets)
#             pkg/mobile/*_test.go and pkg/mobile's TEST-ONLY deps   forgejo, gitlab
#                                                          (they run pkg/mobile's tests)
#           Go test code: a *_test.go file sets go (every Go job, all OS/arch
#           legs: a test file can be OS-specific through its suffix or build
#           tags) but never mobile, even inside a package pkg/mobile imports:
#           test files are not compiled into the apps (gomobile bind) or the
#           CLI. pkg/mobile's own *_test.go also sets jobs=forgejo,gitlab;
#           go-test (`rest`) runs the rest of them. testdata/** keeps the rules
#           above (a fixture can be read by the apps' tests too).
#           Test helper packages (non-_test.go files): internal/hsmtest,
#           internal/sshtest and internal/testhome are imported by _test.go
#           files only (`go list -f '{{.Imports}}' ./...` with the tag sets
#           pkcs11, "pkcs11 tpm", tpm_static, integration and GOOS
#           linux/windows/darwin/android/ios, checked 2026-12-15), so they are
#           not in `go list -deps ./pkg/mobile` and set go only; the ones in
#           pkg/mobile's TEST binary (`go list -test -deps` minus `go list
#           -deps`: internal/testhome, internal/testguard; fallback when go
#           is missing: that pair) also set jobs=forgejo,gitlab.
#           internal/mobiletest is NOT test-only: pkg/mobile and
#           internal/tools/iosfixture import it from non-test code, so it is a
#           mobile dependency like any other (same for internal/testguard, which
#           internal/keyprovider imports: go). Anything else under mobile/
#           (NvoltDeviceTests, project.yml, the app sources) stays mobile.
# docs/** and *.md alone set nothing (ci.yml's paths-ignore skips those runs).
#
# Everything is true (fail open) for tags and workflow_dispatch, for a
# branch's first push, and when the diff cannot be computed. A ready
# (non-draft) PR runs what its changed paths select, with the heavy jobs
# allowed (HEAVY only decides that, in ci-only.sh; user ruling 2026-12-13).
#
# Range: push = BEFORE..HEAD. pull_request (every action) = BASE...AFTER, the
# whole PR (AFTER, not HEAD, because HEAD is GitHub's merge commit and would
# pull in base-branch changes). Not only the pushed commits: develop requires
# checks on the PR head and a skipped job counts as passed, so a docs-only
# push on top of failing code must still run the code's jobs.
#
# Env: EVENT (github.event_name), ACTION (github.event.action), REF_TYPE
#      (github.ref_type), BASE (pull_request.base.sha), BEFORE
#      (github.event.before: push and pull_request synchronize), AFTER
#      (pull_request.head.sha). HEAVY is accepted and ignored.
# Needs the history of both ends (actions/checkout fetch-depth: 0).
#
# CI_CHANGED_CLASSIFY=1 ci-changed.sh FILE...: print "FILE: <flags>" for each
# FILE and exit (scripts/test-ci-changed.sh uses it on the real tree).
set -u

zero=0000000000000000000000000000000000000000
range=
case "${EVENT:-}" in
pull_request)
	# The whole PR, every push: develop's ruleset requires checks on the PR
	# head, and a skipped job counts as passed. Comparing only the pushed
	# commits would let a docs-only push on top of failing code skip them.
	if [ -n "${BASE:-}" ] && [ -n "${AFTER:-}" ]; then
		range="$BASE...$AFTER"
	elif [ -n "${BASE:-}" ]; then
		range="$BASE...HEAD"
	fi
	;;
push)
	if [ "${REF_TYPE:-}" != tag ] && [ -n "${BEFORE:-}" ] && [ "${BEFORE:-}" != "$zero" ]; then
		range="$BEFORE..HEAD"
	fi
	;;
esac

# The ci.yml job ids ci-only.sh can select one by one (every job but gate;
# scripts/test-ci-changed.sh proves this list is ci.yml's).
known_jobs=" checks go-test build-tags installers test-native tpm-swtpm windows-tpm-probe tpm2-pkcs11 forgejo gitlab android ios android-emulator ios-ui "
here_dir=$(cd "$(dirname "$0")" && pwd)
jobmap= jobmap_state=
# load_jobmap: run ci-jobmap.sh once, in this shell (classify runs in
# subshells, which would each run it again).
load_jobmap() {
	[ -z "$jobmap_state" ] || return 0
	if jobmap=$(sh "$here_dir/ci-jobmap.sh" 2>/dev/null) && [ -n "$jobmap" ]; then
		jobmap_state=ok
	else
		jobmap_state=failed
	fi
}
# helper_flags FILE: the flags of a file under scripts/, .github/scripts/,
# build/, deploy/ (from ci-jobmap.sh; any failure there = every job).
helper_flags() {
	load_jobmap
	[ "$jobmap_state" = ok ] || { echo "ci all"; return 0; }
	line=$(printf '%s\n' "$jobmap" | awk -F '\t' -v f="$1" '$1 == f { print $2; exit }')
	case "$line" in
	'' | @all) echo "ci all"; return 0 ;;
	@other | @none) echo ci; return 0 ;;
	esac
	hout=ci
	for j in $line; do
		[ "$j" != checks ] || continue # ci runs checks already
		case "$known_jobs" in
		*" $j "*) hout="$hout j:$j" ;;
		*) echo "ci all"; return 0 ;;
		esac
	done
	echo "$hout"
}

# classify FILE: the flags FILE sets (space separated; empty for docs).
classify() {
	f=$1 out=
	case "$f" in
	docs/* | *.md) return 0 ;;
	install.sh | install.ps1 | scripts/test-install.sh | scripts/test-install.ps1)
		echo install
		return 0
		;;
	esac
	case "$f" in
	.github/workflows/ci.yml | .github/actions/* | .github/scripts/ci-changed.sh | .github/scripts/ci-only.sh | .github/scripts/ci-jobmap.sh)
		echo "ci all"
		return 0
		;;
	.github/workflows/*) echo ci; return 0 ;;
	scripts/* | .github/scripts/* | build/* | deploy/*) helper_flags "$f"; return 0 ;;
	.github/*) echo "ci all"; return 0 ;;
	esac
	# Test-only files (header, jobs). testdata keeps the rules below.
	case "$f" in
	mobile/ios/NvoltUITests/*) echo j:ios-ui; return 0 ;;
	mobile/ios/NvoltTests/*) echo j:ios; return 0 ;;
	mobile/android/app/src/androidTest/*) echo j:android-emulator; return 0 ;;
	mobile/android/app/src/test/* | mobile/android/app/src/testDev/*) echo j:android; return 0 ;;
	mobile/android/app/src/sharedTest/*) echo j:android j:android-emulator; return 0 ;;
	testdata/* | */testdata/* | mobile/*) ;;
	pkg/mobile/*_test.go) echo go j:forgejo j:gitlab; return 0 ;;
	*_test.go) echo go; return 0 ;;
	esac
	known=false
	for d in $testdeps; do
		case "$f" in "$d"*) out="$out j:forgejo j:gitlab" ;; esac
	done
	case "$f" in
	mobile/* | pkg/mobile/* | internal/tools/iosfixture/* | go.mod | go.sum)
		out="$out mobile" known=true ;;
	esac
	for d in $deps; do
		case "$f" in "$d"*) out="$out mobile" known=true ;; esac
	done
	case "$f" in
	*.go | go.mod | go.sum | testdata/* | */testdata/* | .gitattributes)
		out="$out go" known=true ;;
	esac
	[ "$known" = true ] || out="$out go"
	echo $out
}

# Repo directories pkg/mobile imports, as a prefix list.
root=$(git rev-parse --show-toplevel 2>/dev/null)
deps=
if [ -n "$root" ] && [ -f "$root/go.mod" ] && command -v go >/dev/null 2>&1; then
	deps=$(cd "$root" && go list -deps -f '{{if not .Standard}}{{.Dir}}{{end}}' ./pkg/mobile 2>/dev/null |
		sed -n "s|^$root/||p" | sed 's|$|/|')
fi
[ -n "$deps" ] || deps='pkg/core/
pkg/types/
internal/crypto/
internal/vault/'
# Repo directories only pkg/mobile's TEST binary adds (test helpers).
testdeps=
if [ -n "$root" ] && [ -f "$root/go.mod" ] && command -v go >/dev/null 2>&1; then
	tall=$(cd "$root" && go list -test -deps -f '{{if not .Standard}}{{.Dir}}{{end}}' ./pkg/mobile 2>/dev/null |
		sed -n "s|^$root/||p" | sed 's|$|/|' | sort -u)
	if [ -n "$tall" ]; then
		testdeps=$(printf '%s\n' "$tall" | while IFS= read -r d; do
			case "
$deps
" in *"
$d
"*) ;; *) echo "$d" ;; esac
		done)
	fi
fi
[ -n "$testdeps" ] || testdeps='internal/testhome/
internal/testguard/'
load_jobmap

if [ "${CI_CHANGED_CLASSIFY:-}" = 1 ]; then
	for f in "$@"; do
		echo "$f: $(classify "$f")"
	done
	exit 0
fi

go=true mobile=true ci=true install=true jobs=
if [ -n "$range" ] && [ "$range" != "...HEAD" ] &&
	files=$(git diff --name-only "$range" 2>/dev/null); then
	go=false mobile=false ci=false install=false all=false
	oldifs=$IFS
	IFS='
'
	for f in $files; do
		IFS=$oldifs
		for flag in $(classify "$f"); do
			case "$flag" in
			go) go=true ;;
			mobile) mobile=true ;;
			ci) ci=true ;;
			install) install=true ;;
			all) all=true ;;
			j:*)
				case ",$jobs," in *",${flag#j:},"*) ;; *) jobs="$jobs${jobs:+,}${flag#j:}" ;; esac
				;;
			esac
		done
		IFS='
'
	done
	IFS=$oldifs
	if [ "$all" = true ]; then go=true mobile=true install=true; fi
fi

for kv in go=$go mobile=$mobile ci=$ci install=$install jobs=$jobs; do
	echo "$kv"
	if [ -n "${GITHUB_OUTPUT:-}" ]; then echo "$kv" >>"$GITHUB_OUTPUT"; fi
done
