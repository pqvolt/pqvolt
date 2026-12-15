#!/usr/bin/env bash
# wolf-pins.sh VERSIONS_ENV WOLFSSL_TAG WOLFTPM_TAG WOLFPKCS11_TAG
#
# Rewrites build/pkcs11/versions.env for a wolf pin bump (track-releases.yml,
# wolf-track job): each component's tag, the commit it points to and that
# commit's git tree (M2 of the rc1 review, 25.3: build/pkcs11/clone-pinned.sh
# refuses a clone whose HEAD^{tree} is another tree and warns on another
# commit with the same tree), and FORK_BUILD + 1 (a pin bump is a
# release-worthy fork change).
#   - a tag that does not change keeps its pinned commit and tree;
#   - a new tag's commit comes from `git ls-remote` of the upstream repo (an
#     annotated tag: the commit it peels to); exactly one 40-hex commit or
#     the script fails and nothing is written. Its tree comes from a shallow
#     `git clone --depth 1 --no-checkout --branch TAG` into a temp dir (git
#     ls-remote cannot give trees; nothing is checked out, built or run); the
#     clone's HEAD must be that commit.
# Tags must look like tags ([A-Za-z0-9][A-Za-z0-9._-]{0,63}: the API result
# is untrusted input, and this file feeds a build script).
# WOLF_GIT_BASE overrides https://github.com/wolfSSL (fixture tests).
# Exit 0 ok, 1 error, 2 usage. Bash 3.2 compatible.
set -euo pipefail
export LC_ALL=C

if [ "$#" -ne 4 ]; then
  echo "usage: $0 VERSIONS_ENV WOLFSSL_TAG WOLFTPM_TAG WOLFPKCS11_TAG" >&2
  exit 2
fi
env_file=$1
die() { echo "wolf-pins: $*" >&2; exit 1; }
[ -f "$env_file" ] || die "$env_file not found"
base=${WOLF_GIT_BASE:-https://github.com/wolfSSL}

# The current pins (sourced in a function so nothing else leaks in).
WOLFSSL_TAG="" WOLFSSL_COMMIT="" WOLFSSL_TREE="" WOLFTPM_TAG="" WOLFTPM_COMMIT="" WOLFTPM_TREE=""
WOLFPKCS11_TAG="" WOLFPKCS11_COMMIT="" WOLFPKCS11_TREE="" FORK_BUILD=""
# shellcheck source=/dev/null
source "$env_file"
[[ ${FORK_BUILD:-} =~ ^[0-9]+$ ]] || die "FORK_BUILD '${FORK_BUILD:-}' in $env_file is not a number"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# pin_of NAME REPO OLD_TAG OLD_COMMIT OLD_TREE NEW_TAG: prints "COMMIT TREE" to pin.
pin_of() {
  local name=$1 repo=$2 old_tag=$3 old_commit=$4 old_tree=$5 tag=$6 refs peeled plain head tree
  [[ $tag =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]] || die "$name: '$tag' does not look like a tag"
  if [ "$tag" = "$old_tag" ]; then
    [[ $old_commit =~ ^[0-9a-f]{40}$ ]] || die "$name: $env_file pins no commit for $old_tag"
    [[ $old_tree =~ ^[0-9a-f]{40}$ ]] || die "$name: $env_file pins no tree for $old_tag"
    echo "$old_commit $old_tree"
    return
  fi
  refs=$(git ls-remote "$base/$repo.git" "refs/tags/$tag" "refs/tags/$tag^{}") || die "$name: git ls-remote $base/$repo.git failed"
  peeled=$(awk -v r="refs/tags/$tag^{}" '$2 == r {print $1}' <<<"$refs")
  plain=$(awk -v r="refs/tags/$tag" '$2 == r {print $1}' <<<"$refs")
  local c=${peeled:-$plain}
  [[ $c =~ ^[0-9a-f]{40}$ ]] || die "$name: tag $tag not found (or not one commit) in $base/$repo.git"
  git clone -q --depth 1 --no-checkout --branch "$tag" "$base/$repo.git" "$work/$repo" >&2 ||
    die "$name: git clone --depth 1 --branch $tag $base/$repo.git failed"
  head=$(git -C "$work/$repo" rev-parse HEAD)
  tree=$(git -C "$work/$repo" rev-parse 'HEAD^{tree}')
  [ "$head" = "$c" ] || die "$name: tag $tag cloned at $head, but git ls-remote said $c (the tag moved meanwhile?)"
  [[ $tree =~ ^[0-9a-f]{40}$ ]] || die "$name: no tree for $tag"
  echo "$c $tree"
}

pin=$(pin_of wolfSSL wolfssl "$WOLFSSL_TAG" "$WOLFSSL_COMMIT" "$WOLFSSL_TREE" "$2")
ssl=${pin% *} ssl_tree=${pin#* }
pin=$(pin_of wolfTPM wolfTPM "$WOLFTPM_TAG" "$WOLFTPM_COMMIT" "$WOLFTPM_TREE" "$3")
tpm=${pin% *} tpm_tree=${pin#* }
pin=$(pin_of wolfPKCS11 wolfPKCS11 "$WOLFPKCS11_TAG" "$WOLFPKCS11_COMMIT" "$WOLFPKCS11_TREE" "$4")
p11=${pin% *} p11_tree=${pin#* }
fb=$((FORK_BUILD + 1))

tmp="$env_file.tmp"
{
  echo "# Pinned upstream versions for the wolfSSL / wolfTPM / wolfPKCS11 build"
  echo "# (bump deliberately; these are the tested set)."
  echo "#"
  echo "# Sourced by build/pkcs11/build-module.sh. Kept as a standalone file so a"
  echo "# version bump is a one-line change here instead of an edit to the script,"
  echo "# and so .github/workflows/track-releases.yml can detect + PR bumps"
  echo "# automatically. Each tag is pinned by its git tree (the reviewed sources)"
  echo "# and its commit (provenance; M2 of the rc1 review, 25.3): build-module.sh"
  echo "# (clone-pinned.sh) refuses a clone whose HEAD^{tree} is another tree, and"
  echo "# only warns when the tag moved to another commit with the same tree. Tag,"
  echo "# commit and tree change together: .github/scripts/wolf-pins.sh writes all"
  echo "# three (commit from git ls-remote, tree from a shallow clone of the tag)."
  printf 'WOLFSSL_TAG=%s\nWOLFSSL_COMMIT=%s\nWOLFSSL_TREE=%s\n' "$2" "$ssl" "$ssl_tree"
  printf 'WOLFTPM_TAG=%s\nWOLFTPM_COMMIT=%s\nWOLFTPM_TREE=%s\n' "$3" "$tpm" "$tpm_tree"
  printf 'WOLFPKCS11_TAG=%s\n' "$4"
  if [ "$p11" = 6e390720415bcd7e7f29b298039f69db71b7d813 ]; then
    # Kept for as long as this exact pin stays (dropped by the next bump).
    echo "# Tree unchanged from the reviewed dbf5bd478d08c6bb783e4b9f93820087a91b6aab"
    echo "# (upstream history rewrite 2026-12: the tag was re-pointed, same sources)."
  fi
  printf 'WOLFPKCS11_COMMIT=%s\nWOLFPKCS11_TREE=%s\n' "$p11" "$p11_tree"
  echo ""
  echo "# FORK_BUILD (N) is the fork's build number on the CURRENT upstream base, used by"
  echo "# the release version scheme v<upstream X.Y.Z>.<N>-<channel> (see"
  echo "# .github/workflows/release.yml). Bump it for each release-worthy fork change"
  echo "# (the wolf-track job bumps it automatically when it bumps a wolf pin above);"
  echo "# reset to 1 when rebasing onto a new upstream X.Y.Z."
  printf 'FORK_BUILD=%s\n' "$fb"
} >"$tmp"
mv "$tmp" "$env_file"
echo "wolf-pins: wolfSSL $2 ($ssl tree $ssl_tree), wolfTPM $3 ($tpm tree $tpm_tree), wolfPKCS11 $4 ($p11 tree $p11_tree), FORK_BUILD $FORK_BUILD -> $fb"
