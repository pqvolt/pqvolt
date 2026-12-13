#!/bin/sh
# Job picker of ci.yml's `gate` job (rc2 item 27 I; absorbs the former
# mobile-changed.sh): prints go=, mobile=, ci=, install= (true|false) and
# appends them to $GITHUB_OUTPUT when set.
#
#   go      Go jobs (test/SoftHSM, Go tests matrix, swtpm, tpm2-pkcs11, TPM probe):
#           **/*.go, go.mod, go.sum, build/pkcs11/** (wolf build scripts and
#           patches), testdata/**, .gitattributes. A changed file that matches
#           no rule at all (Makefile, deploy/**, ...) also sets go.
#   mobile  Android/iOS jobs: mobile/**, pkg/mobile/**, internal/tools/iosfixture/**,
#           scripts/ios-build.sh, scripts/android-emulator-tests.sh, go.mod/go.sum
#           and the repo directories pkg/mobile imports (`go list -deps
#           ./pkg/mobile`, mapped to repo dirs; when go or the list is not
#           available: pkg/core/, pkg/types/, internal/crypto/, internal/vault/).
#   install the installers and their tests (install.sh, install.ps1,
#           scripts/test-install.{sh,ps1}): checks + the `installers` job only.
#   ci      anything under .github/ or scripts/. Two kinds (user ruling
#           2026-12-13, "option 3"):
#           - CHECKS-ONLY files (checks_only below): run by the checks job and
#             by nothing else in ci.yml (release-side scripts and their
#             fixture tests, the other workflows). Only `checks` runs.
#           - every other file there (ci.yml, .github/actions/**, scripts a
#             job runs, anything not listed): fail open, go, mobile and
#             install are true too (every job runs).
#           scripts/test-ci-changed.sh proves that no CHECKS-ONLY file is
#             named by a non-checks job of ci.yml, by .github/actions/** or by
#             a fail-open script.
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

# checks_only FILE: true for a file only the checks job exercises.
checks_only() {
	case "$1" in
	.github/workflows/ci.yml) return 1 ;;
	.github/workflows/*) return 0 ;;
	.github/scripts/release-*.sh | .github/scripts/refuse-*.sh | .github/scripts/promote-*.sh) return 0 ;;
	.github/scripts/eol-watch.sh | .github/scripts/signed-apk.sh | .github/scripts/check-gradle-wrapper.sh) return 0 ;;
	.github/scripts/wolf-*.sh | .github/scripts/rerun-not-acquired.sh | .github/scripts/testdata/*) return 0 ;;
	.github/scripts/test-*.sh) return 0 ;;
	scripts/check-user-facing-names.sh | scripts/user-facing-names.allow | scripts/test-check-user-facing-names.sh) return 0 ;;
	scripts/check-release-assets.sh | scripts/test-check-release-assets.sh | scripts/release-data.sh | scripts/test-release-data.sh) return 0 ;;
	esac
	return 1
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
	.github/* | scripts/*)
		if checks_only "$f"; then echo ci; else echo "ci all"; fi
		return 0
		;;
	esac
	known=false
	case "$f" in
	mobile/* | pkg/mobile/* | internal/tools/iosfixture/* | go.mod | go.sum)
		out="$out mobile" known=true ;;
	esac
	for d in $deps; do
		case "$f" in "$d"*) out="$out mobile" known=true ;; esac
	done
	case "$f" in
	*.go | go.mod | go.sum | build/pkcs11/* | testdata/* | */testdata/* | .gitattributes)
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

if [ "${CI_CHANGED_CLASSIFY:-}" = 1 ]; then
	for f in "$@"; do
		echo "$f: $(classify "$f")"
	done
	exit 0
fi

go=true mobile=true ci=true install=true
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
			esac
		done
		IFS='
'
	done
	IFS=$oldifs
	if [ "$all" = true ]; then go=true mobile=true install=true; fi
fi

for kv in go=$go mobile=$mobile ci=$ci install=$install; do
	echo "$kv"
	if [ -n "${GITHUB_OUTPUT:-}" ]; then echo "$kv" >>"$GITHUB_OUTPUT"; fi
done
