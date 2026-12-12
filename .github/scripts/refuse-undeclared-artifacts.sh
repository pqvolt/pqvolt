#!/usr/bin/env bash
# refuse-undeclared-artifacts.sh RUN_ID MODE
#
# release.yml's attest job downloads by pattern and attests what it finds, so an
# artifact that no declared job of this workflow uploads (a compromised
# dependency or a self-hosted job could add one) must fail the run instead of
# being laundered into an attestation (R-M2r, rc1 review M2 rest). Exit 1 when
# run RUN_ID has any artifact whose name is not on the allowlist of MODE:
#   develop   CLI binaries (pqvolt-<os>-..., nvolt-<os>-...), the Secure Enclave
#             helper (pqvolt-se-darwin-...), TPM modules (wolfpkcs11-...),
#             smoke records (smoke-<target>), release-data-unsigned.json (rc2:
#             the attest job's curated data, the tags' promotion source). No app files: a develop push
#             builds no apps.
#   dispatch  develop's list plus pqvolt-android-unsigned.apk and pqvolt-ios.ipa
#             (a manual run on another branch builds the apps).
#   tag       pqvolt-android-unsigned.apk, pqvolt-ios.ipa and smoke-<target>
#             only (a tag run builds the apps; its CLI comes from develop).
#
# Env: ATTEST_REPO (owner/name), GH_TOKEN (actions: read). Needs gh.
# Exit 0 ok, 1 refused/error, 2 usage. Bash 3.2 compatible.
set -euo pipefail
export LC_ALL=C

if [ "$#" -ne 2 ] || [ -z "$1" ]; then
  echo "usage: $0 RUN_ID develop|dispatch|tag" >&2
  exit 2
fi
run=$1 mode=$2
case "$mode" in develop | dispatch | tag) ;; *)
  echo "usage: $0 RUN_ID develop|dispatch|tag" >&2
  exit 2
  ;;
esac
repo=${ATTEST_REPO:?ATTEST_REPO is not set}
die() { echo "refuse-undeclared-artifacts: $*" >&2; exit 1; }
[[ $run =~ ^[0-9]+$ ]] || die "run id '$run' is not a number"

names=$(gh api --paginate "repos/$repo/actions/runs/$run/artifacts?per_page=100" --jq '.artifacts[].name') ||
  die "cannot list the artifacts of run $run"

allowed() { # NAME: 0 when declared for $mode
  local n=$1
  [[ $n =~ ^smoke-[a-z0-9-]+$ ]] && return 0
  [ "$mode" = develop ] && [ "$n" = release-data-unsigned.json ] && return 0
  if [ "$mode" != develop ]; then
    case "$n" in pqvolt-android-unsigned.apk | pqvolt-ios.ipa) return 0 ;; esac
  fi
  if [ "$mode" != tag ]; then
    [[ $n =~ ^(pqvolt|nvolt)-(linux|darwin|windows)-[A-Za-z0-9._-]+$ ]] && return 0
    [[ $n =~ ^pqvolt-se-darwin-[A-Za-z0-9._-]+$ ]] && return 0
    [[ $n =~ ^wolfpkcs11-[A-Za-z0-9._-]+$ ]] && return 0
  fi
  return 1
}
bad="" count=0
while IFS= read -r n; do
  [ -n "$n" ] || continue
  count=$((count + 1))
  allowed "$n" || bad="$bad $n"
done <<EON
$names
EON
[ -z "$bad" ] || die "run $run ($mode) has artifacts no job of this workflow declares:$bad"
echo "refuse-undeclared-artifacts: run $run ($mode): $count artifacts, all declared"
