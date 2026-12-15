#!/usr/bin/env bash
# clone-pinned.sh: clone_pinned, sourced by build-module.sh (M2 of the rc1
# review; 25.3: the gate is the git TREE). Each wolf tag is pinned by its
# tree (the reviewed source content) and its commit (provenance): changed
# upstream sources stop the build, while a tag re-pointed at another commit
# with the same tree (an upstream history rewrite, same bytes) only warns.
#
#   clone_pinned NAME URL TAG COMMIT TREE DIR
#
# Shallow-clones TAG of URL into DIR, then requires `git rev-parse HEAD^{tree}`
# to be exactly TREE. TREE and COMMIT must be 40 lowercase hex (from
# versions.env; .github/scripts/wolf-pins.sh writes them with the tag);
# missing or malformed: refused before cloning. Tree mismatch: an error
# naming both trees, exit 1. HEAD != COMMIT with the pinned tree: a
# ::warning:: on stderr, the build goes on with HEAD.
# Exports <NAME uppercased>_BUILT_COMMIT and <NAME uppercased>_BUILT_TREE
# (e.g. WOLFPKCS11_BUILT_COMMIT): what was actually built.
# Test: build/pkcs11/test-clone-pinned.sh. Bash 3.2 compatible.

clone_pinned() {
  local name=$1 url=$2 tag=$3 commit=$4 tree=$5 dir=$6 head head_tree var
  [[ $name =~ ^[A-Za-z][A-Za-z0-9]*$ ]] || { echo "clone_pinned: bad component name '$name'" >&2; exit 1; }
  if [[ ! $tree =~ ^[0-9a-f]{40}$ ]]; then
    echo "clone_pinned: $name: pinned tree '$tree' is not 40 lowercase hex (versions.env needs ${name}'s tree next to its tag: git rev-parse <commit>^{tree}); refusing to build" >&2
    exit 1
  fi
  if [[ ! $commit =~ ^[0-9a-f]{40}$ ]]; then
    echo "clone_pinned: $name: pinned commit '$commit' is not 40 lowercase hex (versions.env needs ${name}'s commit next to its tag); refusing to build" >&2
    exit 1
  fi
  # Checked explicitly: callers may run this where set -e does not apply.
  git clone --depth 1 --branch "$tag" "$url" "$dir" >&2 ||
    { echo "clone_pinned: $name: git clone of $tag from $url failed; refusing to build" >&2; exit 1; }
  if ! head=$(git -C "$dir" rev-parse HEAD) || ! head_tree=$(git -C "$dir" rev-parse 'HEAD^{tree}'); then
    echo "clone_pinned: $name: cannot read HEAD of the $tag clone; refusing to build" >&2
    exit 1
  fi
  if [ "$head_tree" != "$tree" ]; then
    echo "clone_pinned: $name $tag is at $head with tree $head_tree, but versions.env pins tree $tree: the upstream sources changed or are not the reviewed ones; refusing to build" >&2
    exit 1
  fi
  if [ "$head" != "$commit" ]; then
    echo "::warning title=clone_pinned::$name $tag is at commit $head, not the pinned $commit, but has the pinned tree $tree (the tag moved, same sources); building $head" >&2
  else
    echo "clone_pinned: $name $tag at $commit, tree $tree (pinned)" >&2
  fi
  var=$(printf '%s' "$name" | tr '[:lower:]' '[:upper:]')
  export "${var}_BUILT_COMMIT=$head" "${var}_BUILT_TREE=$head_tree"
}
