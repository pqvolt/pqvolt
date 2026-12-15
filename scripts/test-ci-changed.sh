#!/bin/sh
# Fixture test for .github/scripts/ci-changed.sh (rc2 item 27 I): a temp git
# repo with commits; asserts the go/mobile/ci outputs per kind of change.
# Run: scripts/test-ci-changed.sh
set -eu

here=$(cd "$(dirname "$0")" && pwd)
script="$here/../.github/scripts/ci-changed.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

cd "$tmp"
git init -q .
git config user.name t
git config user.email t@example.invalid
git config commit.gpgsign false
mkdir -p cmd pkg/core pkg/mobile mobile/android docs scripts .github/workflows build/pkcs11 internal/cli/testdata
for f in cmd/main.go pkg/core/a.go pkg/mobile/m.go mobile/android/App.kt docs/a.md README.md \
	scripts/x.sh .github/workflows/ci.yml build/pkcs11/build-module.sh go.mod go.sum \
	internal/cli/testdata/g.txt Makefile; do
	echo base >"$f"
done
# A small ci.yml + scripts for .github/scripts/ci-jobmap.sh (the CI script
# map): direct uses, an action, a sourced script, a relative file, a patch
# directory, a script only release.yml uses, a comment that must not count,
# a job ci-only.sh does not know, a deploy/ file a job runs (and the file it
# reads) and one no job uses.
mkdir -p .github/scripts .github/actions/go-setup build/pkcs11/patches deploy/svc deploy/hand
cat >.github/workflows/ci.yml <<'EOF'
name: CI
on: push
jobs:
  gate:
    steps:
      - run: .github/scripts/ci-changed.sh
      - run: .github/scripts/ci-only.sh
  checks:
    steps:
      - run: .github/scripts/test-release-files.sh
      - run: scripts/check-user-facing-names.sh
  go-test:
    steps:
      - uses: ./.github/actions/go-setup
      - run: scripts/go-test-shard.sh rest
  tpm-swtpm:
    steps:
      - run: scripts/swtpm-ci-tests.sh all
      - run: build/pkcs11/build-module.sh "$RUNNER_TEMP/m.so"
      - run: deploy/svc/test.sh
  ios:
    steps:
      # build/pkcs11/build-module.sh and scripts/swtpm-lib.sh are named in a comment only
      - run: scripts/ios-build.sh test
  newjob:
    steps:
      - run: scripts/new-job.sh
EOF
cat >.github/workflows/release.yml <<'EOF'
jobs:
  build:
    steps:
      - run: .github/scripts/release-files.sh
      - run: scripts/release-only.sh
EOF
printf 'runs:\n  steps:\n    - run: .github/scripts/git-mtime.sh\n' >.github/actions/go-setup/action.yml
printf '#!/bin/sh\n"$(dirname "$0")/release-files.sh" --test\n' >.github/scripts/test-release-files.sh
printf '#!/bin/sh\nhere=$(dirname "$0")\n. "$here/swtpm-lib.sh"\n' >scripts/swtpm-ci-tests.sh
printf '#!/bin/sh\nallow="$(dirname "$0")/user-facing-names.allow"\n' >scripts/check-user-facing-names.sh
printf '#!/bin/sh\n. "$SCRIPT_DIR/versions.env"\ncp "$SCRIPT_DIR/patches/"*.c .\n' >build/pkcs11/build-module.sh
printf '#!/bin/sh\n. "$(dirname "$0")/svc.conf"\n' >deploy/svc/test.sh
for f in .github/scripts/ci-changed.sh .github/scripts/ci-only.sh .github/scripts/ci-jobmap.sh .github/scripts/git-mtime.sh \
	.github/scripts/release-files.sh scripts/swtpm-lib.sh scripts/user-facing-names.allow scripts/go-test-shard.sh \
	scripts/ios-build.sh scripts/release-only.sh scripts/new-job.sh build/pkcs11/versions.env build/pkcs11/patches/p.c \
	scripts/test-smoke.sh deploy/svc/svc.conf deploy/hand/versions.env scripts/local-tool.sh; do
	echo base >"$f"
done
git add -A && git commit -qm base
base=$(git rev-parse HEAD)

fail=0
# check NAME "files to change" EVENT EXPECT [HEAVY] [REF_TYPE] [BASE_OVERRIDE]
check() {
	name=$1 files=$2 event=$3 expect=$4 heavy=${5:-false} reftype=${6:-branch} baseov=${7:-}
	git checkout -q "$base" 2>/dev/null
	git checkout -q -B t "$base"
	for f in $files; do
		mkdir -p "$(dirname "$f")"
		echo "change $name" >>"$f"
	done
	git add -A && git commit -qm "$name" --allow-empty
	b=${baseov:-$base}
	[ "$b" != EMPTY ] || b=
	case "$expect" in *jobs=*) ;; *) expect="$expect jobs=" ;; esac
	got=$(EVENT=$event REF_TYPE=$reftype HEAVY=$heavy BASE=$b BEFORE=$b GITHUB_OUTPUT= sh "$script" 2>/dev/null | tr '\n' ' ')
	if [ "$got" = "$expect " ]; then echo "ok   $name"; else echo "FAIL $name: got '$got' want '$expect'"; fail=1; fi
}

T="go=true mobile=true ci=true install=true"
check go-only "cmd/main.go" pull_request "go=true mobile=false ci=false install=false"
check go-mod "go.mod" pull_request "go=true mobile=true ci=false install=false"
check wolf-build "build/pkcs11/build-module.sh" push "go=false mobile=false ci=true install=false jobs=tpm-swtpm"
check testdata "internal/cli/testdata/g.txt" pull_request "go=true mobile=false ci=false install=false"
check mobile-only "mobile/android/App.kt" pull_request "go=false mobile=true ci=false install=false"
check mobile-deps "pkg/core/a.go" pull_request "go=true mobile=true ci=false install=false"
check pkg-mobile "pkg/mobile/m.go" push "go=true mobile=true ci=false install=false"
check docs-only "docs/a.md README.md" pull_request "go=false mobile=false ci=false install=false"
check unknown-file "Makefile" pull_request "go=true mobile=false ci=false install=false"
check workflow "$(printf '.github/workflows/ci.yml')" pull_request "$T"
check script "scripts/x.sh" push "go=false mobile=false ci=true install=false"
check ios-script "scripts/ios-build.sh" pull_request "go=false mobile=false ci=true install=false jobs=ios"
check unknown-range "cmd/main.go" pull_request "$T" false branch EMPTY
check unknown-range-zero "mobile/android/App.kt" push "$T" false branch 0000000000000000000000000000000000000000
check bad-range "cmd/main.go" pull_request "$T" false branch deadbeefdeadbeefdeadbeefdeadbeefdeadbeef
check dispatch "docs/a.md" workflow_dispatch "$T"
check tag "docs/a.md" push "$T" true tag
# A ready PR (HEAVY=true) runs what its paths select (user ruling 2026-12-13).
check ready-pr-docs "docs/a.md" pull_request "go=false mobile=false ci=false install=false" true
check ready-pr-go "cmd/main.go" pull_request "go=true mobile=false ci=false install=false" true
# Installers: checks + the installers job only.
check install-ps1 "install.ps1" pull_request "go=false mobile=false ci=false install=true"
check install-sh-and-tests "install.sh scripts/test-install.sh scripts/test-install.ps1" pull_request "go=false mobile=false ci=false install=true" true
# Files only the checks job runs: checks alone.
check release-workflow ".github/workflows/release.yml" pull_request "go=false mobile=false ci=true install=false" true
check release-script ".github/scripts/release-files.sh .github/scripts/test-release-files.sh" pull_request "go=false mobile=false ci=true install=false"
check names-check "scripts/check-user-facing-names.sh scripts/user-facing-names.allow" pull_request "go=false mobile=false ci=true install=false"
check install-plus-release "install.ps1 .github/scripts/release-files.sh README.md" pull_request "go=false mobile=false ci=true install=true"
# Fail open: ci.yml, the actions, the gate scripts, unlisted scripts.
check go-setup-action ".github/actions/go-setup/action.yml" pull_request "$T"
check gate-script ".github/scripts/ci-only.sh" pull_request "$T"
check gate-jobmap ".github/scripts/ci-jobmap.sh" pull_request "$T"
# CI script map (2026-12-15): only the jobs that use a script.
C="go=false mobile=false ci=true install=false"
check map-direct "scripts/swtpm-ci-tests.sh" pull_request "$C jobs=tpm-swtpm"
check map-sourced "scripts/swtpm-lib.sh" pull_request "$C jobs=tpm-swtpm"
check map-relative-env "build/pkcs11/versions.env" pull_request "$C jobs=tpm-swtpm"
check map-patch-dir "build/pkcs11/patches/p.c" pull_request "$C jobs=tpm-swtpm"
check map-comment-not-counted "build/pkcs11/build-module.sh scripts/swtpm-lib.sh" pull_request "$C jobs=tpm-swtpm"
check map-through-action ".github/scripts/git-mtime.sh" pull_request "$C jobs=go-test"
check map-checks-and-job "scripts/go-test-shard.sh scripts/swtpm-ci-tests.sh .github/scripts/test-release-files.sh" pull_request "$C jobs=go-test,tpm-swtpm"
check map-release-only "scripts/release-only.sh" pull_request "$C"
# A tracked file nothing in CI uses (local tool, hand-deployed): checks only
# (user 2026-12-15, PR #27). A file with no map line still fails open
# (real-unknown below).
check map-unused-script "scripts/local-tool.sh" pull_request "$C"
check map-new-unused-script "scripts/new-tool.sh" pull_request "$C"
check map-deploy-unused "deploy/hand/versions.env" pull_request "$C"
check map-deploy-used "deploy/svc/test.sh" pull_request "$C jobs=tpm-swtpm"
check map-deploy-sourced "deploy/svc/svc.conf" pull_request "$C jobs=tpm-swtpm"
check map-unknown-job "scripts/new-job.sh" pull_request "$T"
check map-plus-go "scripts/swtpm-ci-tests.sh cmd/main.go" pull_request "go=true mobile=false ci=true install=false jobs=tpm-swtpm"
check map-other-github-file ".github/dependabot.yml" pull_request "$T"
check smoke-script "scripts/test-smoke.sh" pull_request "$C"
check install-plus-ci-yml "install.ps1 .github/workflows/ci.yml" pull_request "$T"

# Test-only changes (user 2026-12-15, "since changed tests dont change
# released code"): only the jobs that run the test. go is not available in
# this temp repo (its go.mod is not a module), so the fallback dependency
# lists apply: pkg/core/ is a pkg/mobile dependency, internal/testhome/ a
# test-only dependency of pkg/mobile's tests.
G="go=true mobile=false ci=false install=false"
check test-go-windows "internal/pkcs11/discover_allowlist_windows_test.go" pull_request "$G" true
check test-go-in-mobile-dep "pkg/core/a_test.go" pull_request "$G" true
check code-go-in-mobile-dep "pkg/core/a.go" pull_request "go=true mobile=true ci=false install=false" true
check test-go-plus-code "pkg/core/a_test.go cmd/main.go" pull_request "$G"
check test-go-plus-dep-code "pkg/core/a_test.go pkg/core/a.go" pull_request "go=true mobile=true ci=false install=false"
check test-pkg-mobile "pkg/mobile/m_test.go" pull_request "$G jobs=forgejo,gitlab" true
check test-helper-mobile "internal/testhome/home.go" pull_request "$G jobs=forgejo,gitlab" true
check test-helper-go "internal/hsmtest/hsm.go internal/sshtest/agent.go" pull_request "$G" true
check test-ios-ui "mobile/ios/NvoltUITests/RealCoreUITests.swift" pull_request "go=false mobile=false ci=false install=false jobs=ios-ui" true
check test-ios-unit "mobile/ios/NvoltTests/AppLockTests.swift" pull_request "go=false mobile=false ci=false install=false jobs=ios" true
check test-ios-both "mobile/ios/NvoltTests/A.swift mobile/ios/NvoltUITests/B.swift mobile/ios/NvoltUITests/C.swift" pull_request "go=false mobile=false ci=false install=false jobs=ios,ios-ui" true
check test-android-instrumented "mobile/android/app/src/androidTest/java/A.kt" pull_request "go=false mobile=false ci=false install=false jobs=android-emulator" true
check test-android-unit "mobile/android/app/src/test/java/A.kt mobile/android/app/src/testDev/java/B.kt" pull_request "go=false mobile=false ci=false install=false jobs=android" true
check test-android-shared "mobile/android/app/src/sharedTest/java/A.kt" pull_request "go=false mobile=false ci=false install=false jobs=android,android-emulator" true
check test-ios-ui-plus-app "mobile/ios/NvoltUITests/A.swift mobile/ios/Nvolt/App.swift" pull_request "go=false mobile=true ci=false install=false jobs=ios-ui" true
check test-device-tests-stay-mobile "mobile/ios/NvoltDeviceTests/A.swift" pull_request "go=false mobile=true ci=false install=false" true
check test-project-yml-stays-mobile "mobile/ios/project.yml" pull_request "go=false mobile=true ci=false install=false" true
check testdata-go-keeps-rules "pkg/mobile/testdata/x_test.go" pull_request "go=true mobile=true ci=false install=false" true
check test-go-tag "internal/pkcs11/a_test.go" push "$T" true tag
check test-go-dispatch "internal/pkcs11/a_test.go" workflow_dispatch "$T"

# pull_request: every push compares the WHOLE PR (BASE...AFTER), so a docs-only
# push on top of code still runs the code's jobs (develop's required checks;
# a skipped job counts as passed). PR = base -> code commit -> docs commit.
sync() {
	name=$1 action=$2 after=$3 expect=$4
	case "$expect" in *jobs=*) ;; *) expect="$expect jobs=" ;; esac
	got=$(EVENT=pull_request ACTION=$action REF_TYPE=branch HEAVY=true BASE=$base BEFORE=$code AFTER=$after GITHUB_OUTPUT= sh "$script" 2>/dev/null | tr '\n' ' ')
	if [ "$got" = "$expect " ]; then echo "ok   $name"; else echo "FAIL $name: got '$got' want '$expect'"; fail=1; fi
}
git checkout -q -B pr "$base"
echo code >>cmd/main.go && git add -A && git commit -qm code && code=$(git rev-parse HEAD)
echo doc >>docs/a.md && git add -A && git commit -qm doc && doc=$(git rev-parse HEAD)
sync sync-docs-on-code-pr synchronize "$doc" "go=true mobile=false ci=false install=false"
sync opened-whole-pr opened "$doc" "go=true mobile=false ci=false install=false"
sync ready-for-review ready_for_review "$doc" "go=true mobile=false ci=false install=false"
# HEAD is GitHub's merge commit: a base-branch change in it must not count.
echo merged >>mobile/android/App.kt && git add -A && git commit -qm fake-merge
sync sync-ignores-merge-head synchronize "$doc" "go=true mobile=false ci=false install=false"
got=$(EVENT=pull_request ACTION=synchronize HEAVY=true BASE= AFTER=$doc GITHUB_OUTPUT= sh "$script" 2>/dev/null | tr '\n' ' ')
if [ "$got" = "$T jobs= " ]; then echo "ok   no-base-fails-open"; else echo "FAIL no-base-fails-open: got '$got'"; fail=1; fi

# The map fails (ci.yml without a gate job): every helper file runs everything.
git checkout -q -B nogate "$base"
sed -i.bak 's/^  gate:$/  notgate:/' .github/workflows/ci.yml && rm -f .github/workflows/ci.yml.bak
git add -A && git commit -qm nogate
got=$(CI_CHANGED_CLASSIFY=1 sh "$script" scripts/swtpm-ci-tests.sh .github/scripts/release-files.sh)
if [ "$got" = "scripts/swtpm-ci-tests.sh: ci all
.github/scripts/release-files.sh: ci all" ]; then echo "ok   map-broken-fails-open"; else echo "FAIL map-broken-fails-open: $got"; fail=1; fi
if sh "$here/../.github/scripts/ci-jobmap.sh" >/dev/null 2>&1; then echo "FAIL jobmap-no-gate-exit"; fail=1; else echo "ok   jobmap-no-gate-exit"; fi

# GITHUB_OUTPUT is appended to when set.
git checkout -q -B t "$base"
echo x >>cmd/main.go && git add -A && git commit -qm out
EVENT=pull_request BASE=$base HEAVY=false GITHUB_OUTPUT="$tmp/out" sh "$script" >/dev/null 2>&1
if [ "$(tr '\n' ' ' <"$tmp/out")" = "go=true mobile=false ci=false install=false jobs= " ]; then echo "ok   github-output"; else echo "FAIL github-output"; fail=1; fi

# Drift guard on the real tree (user ruling 2026-12-13, "option 3"): a file
# ci-changed.sh treats as CHECKS-ONLY must not be named by any job of ci.yml
# except `checks`, by .github/actions/**, or by a script some other job
# uses (the ci map, a second and cruder look: any basename match). Comment
# lines do not count; testdata files are covered by their test-*.sh. Not
# scanned: ci-changed.sh, ci-jobmap.sh and this test (they name every class).
# One exemption: `--signer-workflow .../release.yml` (windows-tpm-probe checks
# the attestation of an artifact release.yml built earlier; it never runs it).
repo=$(cd "$here/.." && pwd)
nonchecks="$tmp/nonchecks.txt"
{
	awk '/^  [A-Za-z0-9_-]+:$/ { job = $1 } job != "checks:" { print }' "$repo/.github/workflows/ci.yml"
	git -C "$repo" ls-files .github/actions | while IFS= read -r a; do cat "$repo/$a"; done
} | grep -v '^[[:space:]]*#' | grep -v -- '--signer-workflow' >"$nonchecks"
classes=$(cd "$repo" && git ls-files .github scripts build deploy | CI_CHANGED_CLASSIFY=1 xargs sh "$script")
echo "$classes" | sed -n -e 's/: ci all$//p' -e 's/: ci j:.*$//p' | while IFS= read -r f; do
	case "$f" in .github/workflows/ci.yml | .github/scripts/ci-changed.sh | .github/scripts/ci-jobmap.sh | scripts/test-ci-changed.sh) continue ;; esac
	grep -v '^[[:space:]]*#' "$repo/$f" | grep -v -- '--signer-workflow' >>"$nonchecks" 2>/dev/null || true
done
n=0 drift=0
for f in $(echo "$classes" | sed -n 's/: ci$//p'); do
	case "$f" in */testdata/*) continue ;; esac
	n=$((n + 1))
	name=$(basename "$f")
	case "$f" in deploy/*) name=${f#deploy/} ;; esac # basenames there are generic (test.sh, curl)
	if grep -qF "$name" "$nonchecks"; then
		echo "FAIL drift: CHECKS-ONLY $f is named outside the checks job:"
		grep -nF "$name" "$nonchecks" | head -3
		drift=1 fail=1
	fi
done
if [ "$drift" = 1 ]; then :; elif [ "$n" -gt 10 ]; then echo "ok   drift ($n CHECKS-ONLY files, none named outside checks)"; else echo "FAIL drift: only $n CHECKS-ONLY files found (classify broken?)"; fail=1; fi

# The CI script map on the real tree. PR #26 (wolf tree pin) changed only
# these files and, failing open, ran all 43 jobs. Now: checks + tpm-swtpm
# (the only ci.yml job that builds the wolf module, build-module.sh). Not
# tpm2-pkcs11 (the tpm2-pkcs11 project's module, scripts/tpm2pkcs11-ci-tests.sh)
# and not windows-tpm-probe (it downloads the released dev module and checks
# its attestation; this run's build scripts do not touch it); no Go job
# embeds the module (tpm_embed is release.yml's), and no mobile or macOS job.
pr26=".github/scripts/release-files.sh .github/scripts/test-release-files.sh .github/scripts/test-wolf-pins.sh
.github/scripts/wolf-pins.sh .github/workflows/track-releases.yml SECURITY.md build/pkcs11/README.md
build/pkcs11/build-module.sh build/pkcs11/clone-pinned.sh build/pkcs11/test-clone-pinned.sh
build/pkcs11/versions.env scripts/swtpm-test.sh"
# shellcheck disable=SC2086 # file list
flags=$(cd "$repo" && CI_CHANGED_CLASSIFY=1 sh "$script" $pr26 | sed 's/^[^:]*://' | tr ' ' '\n' | sed '/^$/d' | sort -u | tr '\n' ' ')
if [ "$flags" = "ci j:tpm-swtpm " ]; then echo "ok   real-pr26 (checks + tpm-swtpm)"; else echo "FAIL real-pr26: flags '$flags', want 'ci j:tpm-swtpm '"; fail=1; fi
real() { # real NAME FILE WANT: the flags of FILE on the real tree
	got=$(cd "$repo" && CI_CHANGED_CLASSIFY=1 sh "$script" "$2" | sed 's/^[^:]*: //')
	if [ "$got" = "$3" ]; then echo "ok   real-$1"; else echo "FAIL real-$1: $2: got '$got' want '$3'"; fail=1; fi
}
real ci-yml .github/workflows/ci.yml "ci all"
real gate-changed .github/scripts/ci-changed.sh "ci all"
real gate-jobmap .github/scripts/ci-jobmap.sh "ci all"
real action .github/actions/go-setup/action.yml "ci all"
real unknown scripts/no-such-tool.sh "ci all"
real release-only .github/scripts/release-json.sh "ci"
# PR #27 changed only this file and ran 41 jobs; no ci.yml job deploys or
# runs the signer (deployed by hand; checks scans its files for names and
# test-signed-apk.sh compares a function with signer.sh).
real pr27 deploy/signer/versions.env "ci"
real signer-test deploy/signer/test.sh "ci"
real signer-apk deploy/signer/tests/fixtures/fake-unsigned.apk "ci"
real setup-hooks scripts/setup-hooks.sh "ci"
real softhsm-test scripts/softhsm-test.sh "ci"
real tpm2pkcs11-test scripts/tpm2pkcs11-test.sh "ci"
real android-release scripts/android-release.sh "ci"
real other-workflow .github/workflows/release.yml "ci"
real swtpm-sourced scripts/swtpm-test.sh "ci j:tpm-swtpm"
real ios-build scripts/ios-build.sh "ci j:ios j:ios-ui"
real forgejo scripts/forgejo-test.sh "ci j:forgejo"
real emulator scripts/android-emulator-tests.sh "ci j:android-emulator"
# known_jobs in ci-changed.sh = the job ids of ci.yml but gate (a new job
# must be known to ci-only.sh, or its scripts would select nothing).
want=$(awk '/^jobs:/ { j = 1; next } j && /^  [A-Za-z0-9_-]+:[ \t]*$/ { sub(/^  /, ""); sub(/:.*/, ""); if ($0 != "gate") print }' "$repo/.github/workflows/ci.yml" | sort | tr '\n' ' ')
have=$(sed -n 's/^known_jobs=" \(.*\) "$/\1/p' "$script" | tr ' ' '\n' | sort | tr '\n' ' ')
if [ -n "$want" ] && [ "$want" = "$have" ]; then echo "ok   known-jobs"; else echo "FAIL known-jobs: ci.yml '$want', ci-changed.sh '$have'"; fail=1; fi
for j in $have; do
	if grep -q "\*,$j,\*)" "$here/../.github/scripts/ci-only.sh"; then echo "ok   only-knows-$j"; else echo "FAIL only-knows-$j: ci-only.sh does not map JOBS=$j"; fail=1; fi
done

# .github/scripts/ci-only.sh (the `only` dispatch input): checkonly NAME "ENV..." EXPECTED-SUBSTRING
only="$here/../.github/scripts/ci-only.sh"
checkonly() {
	name=$1 envs=$2 want=$3
	# shellcheck disable=SC2086
	got=$(env -i PATH="$PATH" $envs sh "$only" 2>&1 | tr '\n' ' ')
	case "$got" in
	*"$want"*) echo "ok   only-$name" ;;
	*) echo "FAIL only-$name: got '$got' want '*$want*'"; fail=1 ;;
	esac
}
NOGO="run_checks=false run_unit=false run_softhsm=false run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=false"
NOMOB="run_android=false run_ios=false run_emulator=false run_ios_ui=false"
ALLON='run_checks=true run_unit=true run_softhsm=true run_build_tags=true run_native=true run_swtpm=true run_tpm2=true run_probe=true run_android=true run_ios=false run_emulator=true run_ios_ui=true test_variants=["software","pkcs11"] native_os=["windows-latest","windows-11-arm","ubuntu-24.04-arm","macos-latest"] probe_os=["windows-latest","windows-11-arm"] swtpm_runners=["ubuntu-latest","ubuntu-24.04-arm"]'
D="EVENT=workflow_dispatch GO=true MOBILE=true HEAVY=true"
checkonly dispatch-default "$D" "$ALLON"
checkonly dispatch-all "$D ONLY=all" "$ALLON"
checkonly all-in-list "$D ONLY=fast,all" "$ALLON"
checkonly pr-ready "EVENT=pull_request GO=true MOBILE=true HEAVY=true ONLY=fast" "$ALLON"
checkonly pr-light-ignores-only "EVENT=pull_request GO=true MOBILE=false HEAVY=false ONLY=android" "run_checks=true run_unit=true run_softhsm=true run_build_tags=true run_native=false run_swtpm=true run_tpm2=true run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=[\"software\",\"pkcs11\"]"
checkonly pr-light-swtpm "EVENT=pull_request GO=true MOBILE=false HEAVY=false" 'swtpm_runners=["ubuntu-latest"]'
checkonly fast "$D ONLY=fast" "run_checks=true run_unit=true run_softhsm=true run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=false $NOMOB"
checkonly fast-build-tags "$D ONLY=fast,build-tags" "run_checks=true run_unit=true run_softhsm=true run_build_tags=true run_native=false"
checkonly native-windows "$D ONLY=native-windows" 'run_native=true run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=["software"] native_os=["windows-latest","windows-11-arm"]'
checkonly native-macos "$D ONLY=native-macos" 'native_os=["macos-latest"]'
checkonly native-linux-arm "$D ONLY=native-linux-arm" 'native_os=["ubuntu-24.04-arm"]'
checkonly native "$D ONLY=native" 'run_native=true run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=["software"] native_os=["windows-latest","windows-11-arm","ubuntu-24.04-arm","macos-latest"]'
checkonly native-mix "$D ONLY=native-macos,native-windows" 'native_os=["windows-latest","windows-11-arm","macos-latest"]'
checkonly tpm-probe-only "$D ONLY=tpm-probe" "run_checks=false run_unit=false run_softhsm=false run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=true run_android=false"
checkonly swtpm "$D ONLY=swtpm" "run_swtpm=true run_tpm2=false"
checkonly tpm2 "$D ONLY=tpm2" "run_swtpm=false run_tpm2=true"
checkonly android "$D ONLY=android" "run_android=true run_ios=false run_emulator=false run_ios_ui=false"
checkonly android-emulator "$D ONLY=android-emulator" "run_android=false run_ios=false run_emulator=true run_ios_ui=false"
checkonly ios "$D ONLY=ios" "run_android=false run_ios=true run_emulator=false run_ios_ui=false"
checkonly ios-ui "$D ONLY=ios-ui" "run_android=false run_ios=false run_emulator=false run_ios_ui=true"
checkonly go "$D ONLY=go" "run_checks=true run_unit=true run_softhsm=true run_build_tags=true run_native=true run_swtpm=true run_tpm2=true run_probe=true $NOMOB"
checkonly mobile "$D ONLY=mobile" "$NOGO run_android=true run_ios=false run_emulator=true run_ios_ui=true"
checkonly checks "$D ONLY=checks" "run_checks=true run_unit=false run_softhsm=false run_build_tags=false"
checkonly unit "$D ONLY=unit" 'run_checks=false run_unit=true run_softhsm=false run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=["software"]'
checkonly softhsm "$D ONLY=softhsm" 'run_checks=false run_unit=false run_softhsm=true run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=["pkcs11"]'
checkonly unit-softhsm "$D ONLY=unit,softhsm" 'run_checks=false run_unit=true run_softhsm=true run_build_tags=false'
checkonly unit-softhsm-variants "$D ONLY=unit,softhsm" 'test_variants=["software","pkcs11"] native_os'
checkonly mobile-variants "$D ONLY=mobile" 'test_variants=["software"]'
# forgejo (pkg/mobile against a Forgejo container): with the mobile jobs, its own group, in the mobile family.
checkonly forgejo-pr-mobile "EVENT=pull_request GO=false MOBILE=true HEAVY=false" "run_forgejo=true"
checkonly forgejo-pr-go-only "EVENT=pull_request GO=true MOBILE=false HEAVY=true" "run_forgejo=false"
checkonly forgejo-dispatch-all "$D" "run_forgejo=true"
checkonly forgejo-only "$D ONLY=forgejo" "$NOGO run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=[\"software\"]"
checkonly forgejo-only-runs "$D ONLY=forgejo" "run_forgejo=true"
checkonly forgejo-mobile "$D ONLY=mobile" "run_forgejo=true"
checkonly forgejo-not-go "$D ONLY=go" "run_forgejo=false"
checkonly forgejo-not-android "$D ONLY=android" "run_forgejo=false"
# gitlab (pkg/mobile against gitlab.com): same gating as forgejo, its own group.
checkonly gitlab-pr-mobile "EVENT=pull_request GO=false MOBILE=true HEAVY=false" "run_forgejo=true run_gitlab=true"
checkonly gitlab-pr-go-only "EVENT=pull_request GO=true MOBILE=false HEAVY=true" "run_forgejo=false run_gitlab=false"
checkonly gitlab-push-docs "EVENT=push GO=false MOBILE=false HEAVY=false" "run_gitlab=false"
checkonly gitlab-tag "EVENT=push GO=true MOBILE=true HEAVY=true" "run_gitlab=true"
checkonly gitlab-dispatch-all "$D" "run_forgejo=true run_gitlab=true"
checkonly gitlab-only "$D ONLY=gitlab" "$NOGO run_android=false run_ios=false run_emulator=false run_ios_ui=false"
checkonly gitlab-only-runs "$D ONLY=gitlab" "run_forgejo=false run_gitlab=true"
checkonly forgejo-only-not-gitlab "$D ONLY=forgejo" "run_forgejo=true run_gitlab=false"
checkonly gitlab-mobile "$D ONLY=mobile" "run_forgejo=true run_gitlab=true"
checkonly gitlab-not-go "$D ONLY=go" "run_gitlab=false"
# PC runner labels (vanlid/github-runners pc/): NOW fixed, PC_RUNNER_SEEN relative to it.
P="EVENT=pull_request GO=true MOBILE=true HEAVY=true NOW=1000000 REPO=pqvolt/pqvolt"
PCON="PC_RUNNER=on PC_RUNNER_SEEN=999700 PC_RUNNER_OS=linux,windows"
checkonly pc-off "$P" 'native_os=["windows-latest","windows-11-arm","ubuntu-24.04-arm","macos-latest"] probe_os=["windows-latest","windows-11-arm"] swtpm_runners=["ubuntu-latest","ubuntu-24.04-arm"] linux_runner=ubuntu-latest'
checkonly pc-on "$P $PCON HEAD_REPO=pqvolt/pqvolt" 'native_os=["vanlid-pc-windows","windows-11-arm","ubuntu-24.04-arm","macos-latest"] probe_os=["vanlid-pc-windows","windows-11-arm"] swtpm_runners=["vanlid-pc-linux","ubuntu-24.04-arm"] linux_runner=vanlid-pc-linux'
checkonly pc-on-push "EVENT=push GO=true MOBILE=true HEAVY=false NOW=1000000 REPO=pqvolt/pqvolt $PCON" 'swtpm_runners=["vanlid-pc-linux"] linux_runner=vanlid-pc-linux'
checkonly pc-linux-only "$P PC_RUNNER=on PC_RUNNER_SEEN=999700 PC_RUNNER_OS=linux" 'probe_os=["windows-latest","windows-11-arm"] swtpm_runners=["vanlid-pc-linux","ubuntu-24.04-arm"] linux_runner=vanlid-pc-linux'
checkonly pc-fork-pr "$P $PCON HEAD_REPO=someone/nvolt-pkcs11" 'probe_os=["windows-latest","windows-11-arm"] swtpm_runners=["ubuntu-latest","ubuntu-24.04-arm"] linux_runner=ubuntu-latest'
checkonly pc-stale "$P PC_RUNNER=on PC_RUNNER_SEEN=999000 PC_RUNNER_OS=linux,windows" 'linux_runner=ubuntu-latest'
checkonly pc-switched-off "$P PC_RUNNER=off PC_RUNNER_SEEN=999700 PC_RUNNER_OS=linux,windows" 'linux_runner=ubuntu-latest'
checkonly pc-bad-seen "$P PC_RUNNER=on PC_RUNNER_SEEN=99x PC_RUNNER_OS=linux" 'linux_runner=ubuntu-latest'
checkonly pc-future-seen "$P PC_RUNNER=on PC_RUNNER_SEEN=9999999 PC_RUNNER_OS=linux" 'linux_runner=ubuntu-latest'
# Mac runner label (vanlid/github-runners mac/), same clock.
MACON="MAC_RUNNER=on MAC_RUNNER_SEEN=999700"
checkonly mac-off "$P" 'native_os=["windows-latest","windows-11-arm","ubuntu-24.04-arm","macos-latest"] probe_os=["windows-latest","windows-11-arm"] swtpm_runners=["ubuntu-latest","ubuntu-24.04-arm"] linux_runner=ubuntu-latest mac_runner=macos-latest'
checkonly mac-on "$P $MACON HEAD_REPO=pqvolt/pqvolt" 'native_os=["windows-latest","windows-11-arm","ubuntu-24.04-arm","vanlid-mac"] probe_os=["windows-latest","windows-11-arm"] swtpm_runners=["ubuntu-latest","ubuntu-24.04-arm"] linux_runner=ubuntu-latest mac_runner=vanlid-mac'
checkonly mac-on-push "EVENT=push GO=true MOBILE=true HEAVY=true NOW=1000000 REPO=pqvolt/pqvolt $MACON" 'mac_runner=vanlid-mac'
checkonly dependabot-hosted "$P $MACON $PCON HEAD_REPO=pqvolt/pqvolt ACTOR=dependabot[bot]" 'linux_runner=ubuntu-latest mac_runner=macos-latest'
checkonly mac-pc-on "$P $MACON $PCON HEAD_REPO=pqvolt/pqvolt" 'native_os=["vanlid-pc-windows","windows-11-arm","ubuntu-24.04-arm","vanlid-mac"] probe_os=["vanlid-pc-windows","windows-11-arm"] swtpm_runners=["vanlid-pc-linux","ubuntu-24.04-arm"] linux_runner=vanlid-pc-linux mac_runner=vanlid-mac'
checkonly mac-on-pc-stale "$P $MACON PC_RUNNER=on PC_RUNNER_SEEN=999000 PC_RUNNER_OS=linux HEAD_REPO=pqvolt/pqvolt" 'linux_runner=ubuntu-latest mac_runner=vanlid-mac'
checkonly mac-native-macos "EVENT=workflow_dispatch ONLY=native-macos NOW=1000000 REPO=pqvolt/pqvolt $MACON" 'run_native=true run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=["software"] native_os=["vanlid-mac"]'
checkonly mac-fork-pr "$P $MACON HEAD_REPO=someone/nvolt-pkcs11" 'mac_runner=macos-latest'
checkonly mac-stale "$P MAC_RUNNER=on MAC_RUNNER_SEEN=999000" 'mac_runner=macos-latest'
checkonly mac-switched-off "$P MAC_RUNNER=off MAC_RUNNER_SEEN=999700" 'mac_runner=macos-latest'
checkonly mac-no-seen "$P MAC_RUNNER=on" 'mac_runner=macos-latest'
checkonly mac-bad-seen "$P MAC_RUNNER=on MAC_RUNNER_SEEN=-5" 'mac_runner=macos-latest'
checkonly mac-future-seen "$P MAC_RUNNER=on MAC_RUNNER_SEEN=9999999" 'mac_runner=macos-latest'
# install / ci (user ruling 2026-12-13, "option 3"): checks alone, or checks + installers.
checkonly ci-only-checks "EVENT=pull_request GO=false MOBILE=false CI=true INSTALL=false HEAVY=true" "run_checks=true run_unit=false run_softhsm=false run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false"
checkonly ci-only-no-installers "EVENT=pull_request GO=false MOBILE=false CI=true INSTALL=false HEAVY=true" "run_gitlab=false run_installers=false"
checkonly install-only "EVENT=pull_request GO=false MOBILE=false CI=false INSTALL=true HEAVY=true" "run_checks=true run_unit=false run_softhsm=false run_build_tags=false run_native=false"
checkonly install-only-runs "EVENT=pull_request GO=false MOBILE=false CI=false INSTALL=true HEAVY=true" 'run_forgejo=false run_gitlab=false run_installers=true install_os=["windows-latest","windows-11-arm"]'
checkonly nothing "EVENT=pull_request GO=false MOBILE=false CI=false INSTALL=false HEAVY=true" "run_checks=false"
checkonly go-no-installers "EVENT=pull_request GO=true MOBILE=false CI=false INSTALL=false HEAVY=true" "run_installers=false"
checkonly install-unset-follows-go "EVENT=push GO=true MOBILE=true HEAVY=true" "run_installers=true"
checkonly install-dispatch-all "$D INSTALL=true" "run_installers=true"
checkonly install-group "$D ONLY=install" "run_checks=false run_unit=false"
checkonly install-group-runs "$D ONLY=install" "run_installers=true"
checkonly install-not-go "$D ONLY=go" "run_installers=false"
checkonly install-pc "$P $PCON HEAD_REPO=pqvolt/pqvolt INSTALL=true" 'install_os=["vanlid-pc-windows","windows-11-arm"]'
checkonly unknown "$D ONLY=fast,bogus" "unknown group 'bogus'"
checkonly injection "$D ONLY=fast;id" "invalid group name"
checkonly empty-item "$D ONLY=fast,,ios" "invalid group name"
# Test-only changes (JOBS from ci-changed.sh): that one mobile job.
M="EVENT=pull_request GO=false MOBILE=false CI=false INSTALL=false HEAVY=true"
checkonly mt-ios-ui "$M JOBS=ios-ui" "run_android=false run_ios=false run_emulator=false run_ios_ui=true"
checkonly mt-ios-ui-no-forgejo "$M JOBS=ios-ui" "run_forgejo=false run_gitlab=false"
checkonly mt-ios-ui-light "EVENT=pull_request GO=false MOBILE=false HEAVY=false JOBS=ios-ui" "run_ios_ui=false"
checkonly mt-ios "$M JOBS=ios" "run_android=false run_ios=true run_emulator=false run_ios_ui=false"
checkonly mt-android "$M JOBS=android" "run_android=true run_ios=false run_emulator=false run_ios_ui=false"
checkonly mt-android-shared "$M JOBS=android,android-emulator" "run_android=true run_ios=false run_emulator=true run_ios_ui=false"
checkonly mt-pkg-mobile-test "EVENT=pull_request GO=true MOBILE=false HEAVY=true JOBS=forgejo,gitlab" "run_android=false run_ios=false run_emulator=false run_ios_ui=false"
checkonly mt-pkg-mobile-test-runs "EVENT=pull_request GO=true MOBILE=false HEAVY=true JOBS=forgejo,gitlab" "run_forgejo=true run_gitlab=true"
checkonly mt-none "$M" "run_checks=false run_unit=false run_softhsm=false run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false"
checkonly mt-garbage "$M JOBS=bogus,ios-uix" "run_android=false run_ios=false run_emulator=false run_ios_ui=false"
# Jobs from the CI script map (CI=true: checks runs too).
MC="EVENT=pull_request GO=false MOBILE=false CI=true INSTALL=false HEAVY=true"
checkonly map-pr26 "$MC JOBS=tpm-swtpm" "run_checks=true run_unit=false run_softhsm=false run_build_tags=false run_native=false run_swtpm=true run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false"
checkonly map-pr26-rest "$MC JOBS=tpm-swtpm" "run_forgejo=false run_gitlab=false run_installers=false"
checkonly map-go-test "$MC JOBS=go-test" 'run_checks=true run_unit=true run_softhsm=true run_build_tags=false run_native=false run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false test_variants=["software","pkcs11"]'
checkonly map-native-probe-heavy "$MC JOBS=test-native,windows-tpm-probe,tpm2-pkcs11,build-tags,installers" "run_checks=true run_unit=false run_softhsm=false run_build_tags=true run_native=true run_swtpm=false run_tpm2=true run_probe=true"
checkonly map-native-probe-heavy-installers "$MC JOBS=test-native,windows-tpm-probe,tpm2-pkcs11,build-tags,installers" "run_installers=true"
checkonly map-native-probe-light "EVENT=push GO=false MOBILE=false CI=true INSTALL=false HEAVY=false JOBS=test-native,windows-tpm-probe,android-emulator,ios-ui" "run_native=false run_swtpm=false run_tpm2=false run_probe=false run_android=false run_ios=false run_emulator=false run_ios_ui=false"
checkonly map-native-all-os "$MC JOBS=test-native" '"os":"windows-11-arm","part":"rest"'
# macOS work per run (2026-12-15): test-native on macOS is one job, part
# darwin (scripts/go-darwin-pkgs.sh); every other OS runs rest + 1/3..3/3.
# The whole macOS suite only on workflow_dispatch with macos_full=true.
NR='{"os":"windows-latest","part":"rest"},{"os":"windows-latest","part":"1/3"},{"os":"windows-latest","part":"2/3"},{"os":"windows-latest","part":"3/3"},{"os":"windows-11-arm","part":"rest"},{"os":"windows-11-arm","part":"1/3"},{"os":"windows-11-arm","part":"2/3"},{"os":"windows-11-arm","part":"3/3"},{"os":"ubuntu-24.04-arm","part":"rest"},{"os":"ubuntu-24.04-arm","part":"1/3"},{"os":"ubuntu-24.04-arm","part":"2/3"},{"os":"ubuntu-24.04-arm","part":"3/3"}'
checkonly native-matrix-pr "$P" "native_matrix=[$NR,{\"os\":\"macos-latest\",\"part\":\"darwin\"}]"
checkonly native-matrix-pr-mac "$P $MACON HEAD_REPO=pqvolt/pqvolt" "native_matrix=[$NR,{\"os\":\"vanlid-mac\",\"part\":\"darwin\"}]"
checkonly native-matrix-tag "EVENT=push REF_TYPE=tag GO=true MOBILE=true HEAVY=true" "native_matrix=[$NR,{\"os\":\"macos-latest\",\"part\":\"darwin\"}]"
checkonly native-matrix-dispatch "$D" "native_matrix=[$NR,{\"os\":\"macos-latest\",\"part\":\"darwin\"}]"
checkonly native-matrix-dispatch-full "$D MACOS_FULL=true" "native_matrix=[$NR,{\"os\":\"macos-latest\",\"part\":\"rest\"},{\"os\":\"macos-latest\",\"part\":\"1/3\"},{\"os\":\"macos-latest\",\"part\":\"2/3\"},{\"os\":\"macos-latest\",\"part\":\"3/3\"}]"
checkonly native-matrix-dispatch-full-mac "$D MACOS_FULL=true NOW=1000000 REPO=pqvolt/pqvolt $MACON" "{\"os\":\"vanlid-mac\",\"part\":\"rest\"},{\"os\":\"vanlid-mac\",\"part\":\"1/3\"},{\"os\":\"vanlid-mac\",\"part\":\"2/3\"},{\"os\":\"vanlid-mac\",\"part\":\"3/3\"}]"
checkonly native-matrix-full-ignored-on-pr "$P MACOS_FULL=true" "native_matrix=[$NR,{\"os\":\"macos-latest\",\"part\":\"darwin\"}]"
checkonly native-matrix-macos-only "$D ONLY=native-macos" 'native_matrix=[{"os":"macos-latest","part":"darwin"}]'
checkonly native-matrix-macos-only-full "$D ONLY=native-macos MACOS_FULL=true" 'native_matrix=[{"os":"macos-latest","part":"rest"},{"os":"macos-latest","part":"1/3"},{"os":"macos-latest","part":"2/3"},{"os":"macos-latest","part":"3/3"}]'
checkonly native-matrix-windows-only "$D ONLY=native-windows" 'native_matrix=[{"os":"windows-latest","part":"rest"},{"os":"windows-latest","part":"1/3"},{"os":"windows-latest","part":"2/3"},{"os":"windows-latest","part":"3/3"},{"os":"windows-11-arm","part":"rest"},{"os":"windows-11-arm","part":"1/3"},{"os":"windows-11-arm","part":"2/3"},{"os":"windows-11-arm","part":"3/3"}]'
checkonly native-matrix-pc "$P $PCON HEAD_REPO=pqvolt/pqvolt" '{"os":"vanlid-pc-windows","part":"rest"}'
# The shard parts of every non-darwin OS are rest + 1/N..N/N (what
# go-test-shard.sh check-matrix proves for the static `part:` lists).
parts=$(env -i PATH="$PATH" EVENT=workflow_dispatch GO=true MOBILE=true HEAVY=true sh "$only" | sed -n 's/^native_matrix=//p' |
	tr '{' '\n' | sed -n 's/.*"os":"windows-latest","part":"\([^"]*\)".*/\1/p' | tr '\n' ',')
if [ "$parts" = "rest,1/3,2/3,3/3," ]; then echo "ok   only-native-parts"; else echo "FAIL only-native-parts: $parts"; fail=1; fi
# iOS UI matrix: iPad only for tags and workflow_dispatch; when ios is
# selected too, the iPhone leg runs the unit tests (unit=true) and the ios
# job is off (the Mac runs one job at a time).
PH='{"sim":"iPhone 17","unit":true}'
PHNU='{"sim":"iPhone 17","unit":false}'
PAD='{"sim":"iPad Air 11-inch (M3)","unit":false}'
for a in opened synchronize reopened ready_for_review; do
	checkonly "ipad-pr-$a" "$P ACTION=$a" "ios_ui_matrix=[$PH]"
done
checkonly merged-pr-no-ios-job "$P" "run_ios=false run_emulator=true run_ios_ui=true"
checkonly ipad-tag "EVENT=push REF_TYPE=tag GO=true MOBILE=true HEAVY=true" "ios_ui_matrix=[$PH,$PAD]"
checkonly ipad-push-branch "EVENT=push REF_TYPE=branch GO=true MOBILE=true HEAVY=false" "ios_ui_matrix=[$PHNU]"
checkonly light-push-ios-job "EVENT=push REF_TYPE=branch GO=true MOBILE=true HEAVY=false" "run_ios=true run_emulator=false run_ios_ui=false"
checkonly ipad-dispatch "$D" "ios_ui_matrix=[$PH,$PAD]"
checkonly ipad-dispatch-ios-ui "$D ONLY=ios-ui" "ios_ui_matrix=[$PHNU,$PAD]"
checkonly dispatch-ios-only "$D ONLY=ios" "run_ios=true run_emulator=false run_ios_ui=false"
checkonly dispatch-ios-and-ui "$D ONLY=ios,ios-ui" "run_ios=false run_emulator=false run_ios_ui=true"
checkonly dispatch-ios-and-ui-matrix "$D ONLY=ios,ios-ui" "ios_ui_matrix=[$PH,$PAD]"
checkonly mt-ios-ui-matrix "$M JOBS=ios-ui" "ios_ui_matrix=[$PHNU]"
checkonly mt-ios-and-ui "$M JOBS=ios,ios-ui" "run_ios=false run_emulator=false run_ios_ui=true"
checkonly mt-ios-and-ui-matrix "$M JOBS=ios,ios-ui" "ios_ui_matrix=[$PH]"

exit $fail
