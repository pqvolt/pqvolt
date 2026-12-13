#!/usr/bin/env bash
# Fixture test for .github/scripts/release-data.sh (rc2, K2 + IC3) with a fake
# fetcher: no network. A fixed baseline + live data gives the golden
# release-data-unsigned.json; any difference of the live host keys, a bad
# pack download or a malformed baseline fails; retag only changes the release
# field. Run: scripts/test-release-data.sh (also under /bin/bash 3.2).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
script="$root/.github/scripts/release-data.sh"
fx="$here/testdata/release-data"
golden="$fx/release-data-unsigned.golden.json"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
command -v jq >/dev/null || { echo "test-release-data: jq is required" >&2; exit 1; }

pass=0 fail=0
ok() { pass=$((pass + 1)); echo "ok   $*"; }
bad() { fail=$((fail + 1)); echo "FAIL $*"; }
check() { local d=$1; shift; if "$@"; then ok "$d"; else bad "$d"; fi; }

commit=5b1e9b1c0ffee0000000000000000000000000aa
export RDATA_FETCH="$fx/fake-fetch.sh"
n=0
# fresh: a scratch copy of the live data (FAKE_DIR) and baseline per case
fresh() { n=$((n + 1)); d="$tmp/c$n"; mkdir -p "$d"; cp "$fx"/*.txt "$fx"/*.zip "$fx/meta.json" "$d/"; cp "$fx/baseline.json" "$d/base.json"; }
gen() { # DIR OUTNAME RELEASE BASE BUILD (FAKE_DIR=DIR)
  FAKE_DIR=$1 "$BASH" "$script" gen "$1/base.json" "$1/$2" "$3" "$4" "$5" "$commit"
}
refuse() { # DESC DIR [RELEASE]: gen must fail and leave no output
  local d=$2 rc=0
  gen "$d" out.json "${3:-v1.0.25.3-rc2}" 1.0.25.3 812 >"$d/log" 2>&1 || rc=$?
  if [ "$rc" = 1 ] && [ ! -e "$d/out.json" ]; then ok "$1"; else bad "$1 (exit $rc)"; cat "$d/log"; fi
}

fresh
gen "$d" out.json v1.0.25.3-rc2 1.0.25.3 812 >/dev/null
check "rc2 gives the golden release-data-unsigned.json" cmp -s "$golden" "$d/out.json"
if ! cmp -s "$golden" "$d/out.json"; then diff -u "$golden" "$d/out.json" || true; fi
gen "$d" out2.json v1.0.25.3-rc2 1.0.25.3 812 >/dev/null
check "two runs are byte-identical (deterministic)" cmp -s "$d/out.json" "$d/out2.json"
check "output is valid JSON" jq -e . "$d/out.json" >/dev/null
check "output ends with one newline" test "$(tail -c 2 "$d/out.json" | od -An -c | tr -d ' ')" = '}\n'
check "no field of release.json (no assets/channel)" test "$(jq -r '[.assets, .channel] | map(select(. != null)) | length' "$d/out.json")" = 0
check "top-level order is schema, release, build, ssh_host_keys, icon_packs" \
  test "$(jq -c 'keys_unsorted' "$d/out.json")" = '["schema","release","build","ssh_host_keys","icon_packs"]'

# canonical order does not depend on the baseline's order
fresh
jq '.icon_packs |= reverse | .ssh_host_keys |= with_entries(.value |= reverse)' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
gen "$d" out.json v1.0.25.3-rc2 1.0.25.3 812 >/dev/null
check "baseline order does not change the output (C-order lists)" cmp -s "$golden" "$d/out.json"

fresh
gen "$d" out.json dev 1.0.25.3 812 >/dev/null
check "dev release says release dev" test "$(jq -r .release "$d/out.json")" = dev
fresh; refuse "a tag of another base is refused" "$d" v1.0.25.4-rc1
fresh; refuse "a free-form release name is refused" "$d" nightly

# live host keys differ from the baseline
fresh
sed 's/EXAMPLERSA0003/EXAMPLERSA9999/' "$d/meta.json" >"$d/m" && mv "$d/m" "$d/meta.json"
refuse "GitHub meta with a changed key fails" "$d"
check "the message names meta and the baseline PR" grep -q 'api.github.com/meta.*baseline\|update the baseline in a PR' "$d/log"
fresh
jq '.ssh_keys += ["ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINEWKEYNEWKEYNEWKEYNEWKEYNEWKEY0000"]' "$d/meta.json" >"$d/m" && mv "$d/m" "$d/meta.json"
refuse "GitHub meta with an extra key fails" "$d"
fresh
sed 's/GITLABEXAMPLEGITLAB/ROTATEDEXAMPLEGITLAB/' "$d/scan-gitlab.com-22.txt" >"$d/m" && mv "$d/m" "$d/scan-gitlab.com-22.txt"
refuse "gitlab.com scan with another key fails" "$d"
fresh
sed -n '1,2p' "$d/scan-github.com-22.txt" >"$d/m" && mv "$d/m" "$d/scan-github.com-22.txt"
refuse "github.com scan missing a key fails" "$d"
fresh
rm "$d/scan-altssh.gitlab.com-443.txt"
refuse "a failed scan fails" "$d"
fresh
printf '# only a comment\n' >"$d/scan-gitlab.com-22.txt"
refuse "a scan with no keys fails" "$d"
fresh
printf '{"ssh_keys": []}\n' >"$d/meta.json"
refuse "meta without ssh_keys fails" "$d"
fresh
printf 'not json' >"$d/meta.json"
refuse "meta that is not JSON fails" "$d"
fresh
jq 'del(.ssh_host_keys["github.com"], .ssh_host_keys["ssh.github.com:443"])' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "a baseline without a GitHub host fails (no cross-check)" "$d"

# icon packs
fresh
printf 'tampered' >"$d/one.zip"
refuse "a pack with another size/sha256 fails" "$d"
fresh
printf 'zip ONE' >"$d/one.zip"
refuse "a pack with the same size but another sha256 fails" "$d"
fresh
rm "$d/two.zip"
refuse "a failed pack download fails" "$d"

# baseline shape
fresh
jq '.icon_packs[0].url |= sub("https"; "http")' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "an http pack URL is refused" "$d"
fresh
jq '.extra = 1' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "an unknown top-level field is refused" "$d"
fresh
jq '.icon_packs[0].extra = 1' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "an unknown pack field is refused" "$d"
fresh
jq '.icon_packs[0].sha256 |= ascii_upcase' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "an upper-case sha256 is refused" "$d"
fresh
jq '.icon_packs[0].size = 20971521' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "a pack over the 20 MB cap is refused" "$d"
fresh
jq '.icon_packs[1].uuid = .icon_packs[0].uuid' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "a duplicate uuid is refused" "$d"
fresh
jq '.icon_packs[0].name = "A&B"' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "a name with & (Go would escape it) is refused" "$d"
fresh
jq '.ssh_host_keys["GitHub.com"] = .ssh_host_keys["github.com"]' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "an upper-case host is refused" "$d"
fresh
jq '.ssh_host_keys["github.com"] += ["ssh-dss AAAAB3NzaC1kc3MAAACBAEXAMPLE"]' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "a key of another type is refused" "$d"
fresh
jq '.ssh_host_keys["github.com"] |= map(. + " comment")' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "a key with a comment is refused" "$d"
fresh
jq '.icon_packs = [range(0;51) as $i | .icon_packs[0] | .uuid = "p\($i)"]' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
refuse "more than 50 packs are refused" "$d"
fresh
printf '{' >"$d/base.json"
refuse "a baseline that is not JSON is refused" "$d"
fresh
jq '.icon_packs = []' "$d/base.json" >"$d/b2" && mv "$d/b2" "$d/base.json"
gen "$d" out.json v1.0.25.3-rc2 1.0.25.3 812 >/dev/null
check "no packs gives an empty icon_packs list" test "$(jq -c .icon_packs "$d/out.json")" = '[]'

# usage and arguments
fresh
rc=0; "$BASH" "$script" >/dev/null 2>&1 || rc=$?
check "no arguments exits 2" test "$rc" = 2
rc=0; gen "$d" out.json v1.0.25.3-rc2 1.0.25.3 0 >/dev/null 2>&1 || rc=$?
check "build 0 is refused" test "$rc" = 1
rc=0; FAKE_DIR=$d "$BASH" "$script" gen "$d/base.json" "$d/o.json" v1.0.25.3-rc2 1.0.25.3 812 abc >/dev/null 2>&1 || rc=$?
check "a short commit is refused" test "$rc" = 1
gen "$d" out.json dev 1.0.25.3 812 >/dev/null
rc=0; gen "$d" out.json dev 1.0.25.3 812 >/dev/null 2>&1 || rc=$?
check "an existing output file is never overwritten" test "$rc" = 1

# retag: the develop file becomes the tag's file, nothing else changes
fresh
gen "$d" dev.json dev 1.0.25.3 812 >/dev/null
"$BASH" "$script" retag "$d/dev.json" "$d/tag.json" v1.0.25.3-rc2 >/dev/null
check "retag of the dev file is the golden rc2 file" cmp -s "$golden" "$d/tag.json"
rc=0; "$BASH" "$script" retag "$d/tag.json" "$d/again.json" v1.0.25.3-rc3 >/dev/null 2>&1 || rc=$?
check "retag of a non-dev file is refused" test "$rc" = 1
rc=0; "$BASH" "$script" retag "$d/dev.json" "$d/x.json" v1.0.25.4-rc1 >/dev/null 2>&1 || rc=$?
check "retag to a tag of another base is refused" test "$rc" = 1 -a ! -e "$d/x.json"
rc=0; "$BASH" "$script" retag "$d/dev.json" "$d/tag.json" v1.0.25.3-rc2 >/dev/null 2>&1 || rc=$?
check "retag never overwrites" test "$rc" = 1
sed 's/^  "schema": 1,$/  "schema": 2,/' "$d/dev.json" >"$d/dev2.json"
rc=0; "$BASH" "$script" retag "$d/dev2.json" "$d/y.json" v1.0.25.3-rc2 >/dev/null 2>&1 || rc=$?
check "retag of another schema is refused" test "$rc" = 1
rc=0; "$BASH" "$script" retag "$d/dev.json" "$d/z.json" 'v1.0.25.3-rc2","x' >/dev/null 2>&1 || rc=$?
check "retag to a tag with JSON characters is refused" test "$rc" = 1

# rotation policy (Mac's call): develop warns and builds FROM THE BASELINE; a tag run's
# check-live (and gen without warn mode) refuses.
fresh
sed 's/GITLABEXAMPLEGITLAB/ROTATEDEXAMPLEGITLAB/' "$d/scan-gitlab.com-22.txt" >"$d/m" && mv "$d/m" "$d/scan-gitlab.com-22.txt"
rc=0; FAKE_DIR=$d RDATA_ON_MISMATCH=warn "$BASH" "$script" gen "$d/base.json" "$d/w.json" dev 1.0.25.3 812 "$commit" >"$d/log" 2>&1 || rc=$?
check "warn mode builds despite a rotated key" test "$rc" = 0
check "warn mode annotates with ::warning::" grep -q '^::warning::release-data: the host keys of gitlab.com' "$d/log"
check "the warn-mode file is built from the BASELINE (old key)" grep -q 'GITLABEXAMPLEGITLAB' "$d/w.json"
check "the warn-mode file has no rotated key" test "$(grep -c ROTATED "$d/w.json")" = 0
rc=0; FAKE_DIR=$d "$BASH" "$script" check-live "$d/base.json" >"$d/log" 2>&1 || rc=$?
check "check-live refuses a rotated key" test "$rc" = 1
rc=0; FAKE_DIR=$d RDATA_ON_MISMATCH=warn "$BASH" "$script" check-live "$d/base.json" >"$d/log" 2>&1 || rc=$?
check "check-live ignores warn mode" test "$rc" = 1
rc=0; FAKE_DIR=$d RDATA_ON_MISMATCH=maybe "$BASH" "$script" gen "$d/base.json" "$d/w2.json" dev 1.0.25.3 812 "$commit" >/dev/null 2>&1 || rc=$?
check "an unknown RDATA_ON_MISMATCH is refused" test "$rc" = 1
fresh
rc=0; FAKE_DIR=$d "$BASH" "$script" check-live "$d/base.json" >"$d/log" 2>&1 || rc=$?
check "check-live passes when the live keys match" test "$rc" = 0
fresh
rm "$d/scan-gitlab.com-22.txt"
rc=0; FAKE_DIR=$d RDATA_ON_MISMATCH=warn "$BASH" "$script" gen "$d/base.json" "$d/w3.json" dev 1.0.25.3 812 "$commit" >/dev/null 2>&1 || rc=$?
check "warn mode does not hide a failed scan" test "$rc" = 1
rc=0; "$BASH" "$script" check-live >/dev/null 2>&1 || rc=$?
check "check-live without a baseline exits 2" test "$rc" = 2

# the REAL pqvolt: the file gen writes is byte-identical to what sign-data --from
# writes (Go's Marshal is the authority for the layout), and retag keeps it.
if command -v go >/dev/null 2>&1; then
  r="$tmp/real"; mkdir -p "$r"
  if (cd "$root" && CGO_ENABLED=0 go build -o "$r/pqvolt" ./cmd/pqvolt) >"$r/build.log" 2>&1; then
    "$r/pqvolt" release-key generate --out "$r/key" >/dev/null 2>&1
    # live data served from the REAL baseline (valid keys), plus one pack
    cp "$root/release/release-data.base.json" "$r/base0.json"
    printf 'zip real' >"$r/real.zip"
    psha=$(shasum -a 256 "$r/real.zip" | cut -d' ' -f1)
    jq --arg sha "$psha" '.icon_packs = [{"uuid": "0b7e3f1a-1111-4222-8333-444455556666", "name": "Real pack", "version": 2, "homepage": "https://example.org/p", "licence": "CC0-1.0", "url": "https://example.org/real.zip", "sha256": $sha, "size": 8}]' "$r/base0.json" >"$r/base.json"
    jq -r '.ssh_host_keys["github.com"][]' "$r/base.json" | jq -R . | jq -s '{ssh_keys: .}' >"$r/meta.json"
    jq -r '.ssh_host_keys | to_entries[] | .key as $h | .value[] | "\($h)\t\(.)"' "$r/base.json" | while IFS="$(printf '\t')" read -r h k; do
      case "$h" in *:*) host=${h%%:*} port=${h##*:} ;; *) host=$h port=22 ;; esac
      printf '%s %s\n' "$host" "$k" >>"$r/scan-$host-$port.txt"
    done
    FAKE_DIR=$r "$BASH" "$script" gen "$r/base.json" "$r/dev.json" dev 1.0.25.3 812 "$commit" >"$r/log" 2>&1 || { cat "$r/log"; bad "gen against the real baseline"; }
    "$r/pqvolt" release-key sign-data --key "$r/key" --release dev --from "$r/dev.json" "$r/signed.json" >/dev/null 2>"$r/err" || { cat "$r/err"; bad "sign-data accepts the generated file"; }
    check "gen output is byte-identical to sign-data --from output (dev)" cmp -s "$r/dev.json" "$r/signed.json"
    if ! cmp -s "$r/dev.json" "$r/signed.json"; then diff "$r/dev.json" "$r/signed.json" | head -20 || true; fi
    check "sign-data wrote the signature" test -s "$r/signed.json.sig"
    "$BASH" "$script" retag "$r/dev.json" "$r/tag.json" v1.0.25.3-rc2 >/dev/null
    "$r/pqvolt" release-key sign-data --key "$r/key" --release v1.0.25.3-rc2 --from "$r/tag.json" "$r/signed-tag.json" >/dev/null 2>"$r/err" || { cat "$r/err"; bad "sign-data accepts the retagged file"; }
    check "the retagged file is byte-identical to sign-data's output (tag)" cmp -s "$r/tag.json" "$r/signed-tag.json"
    "$r/pqvolt" release-key verify-data --key "$r/key" "$r/signed-tag.json" >/dev/null 2>&1 && ok "verify-data --key accepts it" || bad "verify-data"
  else
    cat "$r/build.log"; bad "go build ./cmd/pqvolt"
  fi
else
  echo "skip real-binary interop test: go is not available"
fi

# wiring: release.yml keeps release-data-unsigned.json out of release.json/SHA256SUMS
wf="$root/.github/workflows/release.yml"
check "release.yml runs release-data.sh gen in the attest job" grep -q 'release-data.sh gen' "$wf"
check "release.yml retags for tags" grep -q 'release-data.sh retag' "$wf"

echo "release-data tests: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
