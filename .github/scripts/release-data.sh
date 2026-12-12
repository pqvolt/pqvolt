#!/usr/bin/env bash
# release-data.sh gen BASELINE OUT RELEASE BASE BUILD COMMIT
# release-data.sh retag IN OUT TAG
# release-data.sh check-live BASELINE
#
# release-data.json (rc2, K2 + IC3; spec reports/release-data-spec.md, ledger
# "K2 + IC3 plan"): the curated, signed data that rides next to release.json
# (pinned SSH host keys of GitHub and GitLab, the icon pack list). release.json
# is strict and rc1 installs must keep parsing it, so none of this is in
# release.json, SHA256SUMS or the asset kinds: release-data-unsigned.json is an
# unlisted asset. The signer (deploy/signer) signs it into release-data.json +
# release-data.json.sig (pqvolt release-key sign-data).
#
# gen: BASELINE is the human-reviewed release/release-data.base.json
# (ssh_host_keys + icon_packs). The script
#   - fetches the live host keys and compares them with the baseline (a human
#     looks and updates the baseline in a PR when they differ). Rotation policy
#     (Mac's call): RDATA_ON_MISMATCH=warn (the develop build) prints a
#     ::warning:: and still builds the file FROM THE BASELINE, so a GitHub key
#     rotation never blocks dev builds; the default, fail, refuses. A TAG run
#     does not generate: it promotes the develop file and runs `check-live`
#     (fail mode, no output) so a release is never cut over a rotated key
#     that nobody reviewed. Every baseline host is
#     checked with ssh-keyscan (ed25519, ecdsa, rsa; exact key set), and
#     github.com / ssh.github.com:443 also against api.github.com/meta
#     (.ssh_keys). GitLab publishes its keys in docs only (no API), so the
#     baseline holds them and the scan on the runner is the check;
#   - downloads every icon pack ZIP and checks https, size and sha256;
#   - writes OUT in the canonical form: key order as the spec, 2-space indent,
#     trailing newline, hosts and lists in C order, nothing else.
# Run by the develop build only (dev release and the source of every tag).
#
# check-live: validate BASELINE and compare the live host keys, failing on any
# difference (no output file, no pack download). Used by tag runs.
#
# retag: a tag run promotes the develop build's file: same bytes except the
# "release" field, which the signer requires to be the tag it signs for
# (sign-data --release TAG). IN must say "dev"; OUT is IN with exactly that
# field replaced by TAG (whose version must match build.base). No network.
#
# Fetcher (tests use a fake): $RDATA_FETCH, when set, is run as
#   $RDATA_FETCH meta                  -> api.github.com/meta JSON on stdout
#   $RDATA_FETCH keyscan HOST PORT     -> ssh-keyscan output on stdout
#   $RDATA_FETCH zip URL FILE          -> the ZIP written to FILE
# and any non-zero exit is a failure. Default: curl and ssh-keyscan.
#
# Needs jq. Exit 0 ok, 1 refused/error, 2 usage. Bash 3.2 compatible.
set -euo pipefail
export LC_ALL=C

die() { echo "release-data: $*" >&2; exit 1; }
usage() {
  echo "usage: $0 gen BASELINE OUT RELEASE BASE BUILD COMMIT | $0 check-live BASELINE | $0 retag IN OUT TAG" >&2
  exit 2
}
command -v jq >/dev/null 2>&1 || die "jq is required"

max_file=262144    # 256 KB
max_pack=20971520  # 20 MB (IC2 import cap)
keyre='^(ssh-ed25519|ecdsa-sha2-nistp(256|384|521)|ssh-rsa) [A-Za-z0-9+/]+={0,2}$'

check_release() { # RELEASE BASE
  local release=$1 base=$2
  [[ $base =~ ^[0-9]+(\.[0-9]+)*$ ]] || die "base '$base' is not <N>[.<N>...]"
  if [ "$release" = dev ] || [ "$release" = "v$base" ] || [ "$release" = "v$base-p11" ]; then
    return 0
  fi
  if [[ $release =~ ^v(.*)-rc[1-9][0-9]*$ ]] && [ "${BASH_REMATCH[1]}" = "$base" ]; then return 0; fi
  die "release '$release' is not dev, v$base, v$base-p11 or v$base-rc<M>"
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

fetch() {
  if [ -n "${RDATA_FETCH:-}" ]; then "$RDATA_FETCH" "$@"; return; fi
  local what=$1
  shift
  case "$what" in
    meta)
      local auth=()
      [ -z "${GH_TOKEN:-}" ] || auth=(-H "Authorization: Bearer $GH_TOKEN")
      curl -fsSL --retry 3 --proto '=https' --max-time 60 ${auth[@]+"${auth[@]}"} https://api.github.com/meta ;;
    keyscan)
      local i=0 out
      while [ "$i" -lt 3 ]; do
        out=$(ssh-keyscan -T 15 -t ed25519,ecdsa,rsa -p "$2" "$1" 2>/dev/null || true)
        if [ -n "$out" ]; then printf '%s\n' "$out"; return 0; fi
        i=$((i + 1))
      done
      return 1 ;;
    zip)
      curl -fsSL --retry 3 --proto '=https' --max-time 300 --max-filesize "$max_pack" -o "$2" "$1" ;;
    *) return 1 ;;
  esac
}

# ---- retag ------------------------------------------------------------
if [ "${1:-}" = retag ]; then
  [ "$#" -eq 4 ] || usage
  in=$2 out=$3 tag=$4
  [ -f "$in" ] || die "$in not found"
  [ ! -e "$out" ] || die "$out already exists"
  jq -e '.schema == 1 and .release == "dev"' "$in" >/dev/null 2>&1 || die "$in is not a schema-1 release-data file of the dev build"
  [ "$tag" != dev ] || die "retag to dev is pointless"
  base=$(jq -r '.build.base' "$in")
  check_release "$tag" "$base"
  n=$(grep -c '^  "release": "dev",$' "$in" || true)
  [ "$n" = 1 ] || die "$in does not have exactly one canonical release line"
  tmp="$out.tmp"
  sed "s|^  \"release\": \"dev\",\$|  \"release\": \"$tag\",|" "$in" >"$tmp"
  sed "s|^  \"release\": \"$tag\",\$|  \"release\": \"dev\",|" "$tmp" | cmp -s - "$in" || { rm -f "$tmp"; die "retag changed more than the release line"; }
  mv "$tmp" "$out"
  echo "release-data: $out is $in for $tag"
  exit 0
fi

# ---- gen --------------------------------------------------------------
mode=${1:-}
case "$mode" in
  gen) [ "$#" -eq 7 ] || usage
    base_file=$2 out=$3 release=$4 base=$5 build=$6 commit=$7
    [ ! -e "$out" ] || die "$out already exists"
    [[ $build =~ ^[1-9][0-9]{0,8}$ ]] || die "build '$build' is not a positive number"
    [[ $commit =~ ^[0-9a-f]{40}$ ]] || die "commit '$commit' is not a full 40-hex commit"
    check_release "$release" "$base" ;;
  check-live) [ "$#" -eq 2 ] || usage
    base_file=$2 ;;
  *) usage ;;
esac
on_mismatch=${RDATA_ON_MISMATCH:-fail}
[ "$mode" = check-live ] && on_mismatch=fail
case "$on_mismatch" in fail | warn) ;; *) die "RDATA_ON_MISMATCH must be fail or warn" ;; esac
[ -f "$base_file" ] || die "baseline $base_file not found"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/release-data.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

[ "$(wc -c <"$base_file" | tr -d ' ')" -le "$max_file" ] || die "baseline is larger than $max_file bytes"
jq -e . "$base_file" >/dev/null 2>&1 || die "baseline is not valid JSON"

# Shape and limits (strict: refuse, no repair). Strings are printable ASCII
# without " \ < > & so the canonical text needs no escaping (Go's encoder would
# escape < > & and a hand-written one must agree).
if ! jq -e --arg keyre "$keyre" --argjson maxpack "$max_pack" '
  def plain: type == "string" and test("^[ -~]+$") and (test("[\"\\\\<>&]") | not);
  def https: plain and test("^https://[A-Za-z0-9._~:/?#@!$()*+,;=%-]+$");
  (keys | all(. == "schema" or . == "ssh_host_keys" or . == "icon_packs")) and
  (.schema == null or .schema == 1) and
  (.ssh_host_keys | type == "object" and length >= 1 and length <= 16) and
  (.ssh_host_keys | to_entries | all(
     (.key | test("^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$")) and
     (.value | type == "array" and length >= 1 and length <= 8 and all(type == "string" and test($keyre)) and (unique | length) == length))) and
  (.icon_packs | type == "array" and length <= 50) and
  (.icon_packs | all(
     type == "object" and
     (keys == ["homepage","licence","name","sha256","size","url","uuid","version"]) and
     (.uuid | type == "string" and test("^[A-Za-z0-9-]{1,64}$")) and
     (.name | plain and length <= 80) and
     (.version | type == "number" and . == floor and . >= 1 and . <= 1000000) and
     (.homepage | https and length <= 200) and
     (.licence | type == "string" and test("^[A-Za-z0-9.+-]{1,40}$")) and
     (.url | https and length <= 300) and
     (.sha256 | type == "string" and test("^[0-9a-f]{64}$")) and
     (.size | type == "number" and . == floor and . >= 1 and . <= $maxpack))) and
  ([.icon_packs[].uuid] | (unique | length) == length)
' "$base_file" >/dev/null 2>&1; then
  die "baseline $base_file does not match the release-data schema (hosts, key forms, limits, pack fields, https, sha256)"
fi

# ---- live host keys ---------------------------------------------------
want_for() { # HOST -> its baseline keys, sorted, one per line
  jq -r --arg h "$1" '.ssh_host_keys[$h][]' "$base_file" | sort -u
}
diff_msg() { # WHAT HAVE WANT
  echo "release-data: $1 differ from the baseline $base_file:" >&2
  echo "  only in the live data:" >&2
  comm -23 "$2" "$3" | sed 's/^/    /' >&2
  echo "  only in the baseline:" >&2
  comm -13 "$2" "$3" | sed 's/^/    /' >&2
  echo "release-data: a human must look (host key rotation or tampering); if it is a real rotation, update the baseline in a PR" >&2
}

mismatch() { # WHAT HAVE WANT: fail, or (warn mode) annotate and go on with the baseline
  diff_msg "$@"
  if [ "$on_mismatch" = fail ]; then exit 1; fi
  echo "::warning::release-data: $1 differ from the baseline; building from the BASELINE (a tag run will refuse until a human updates it)"
}

fetch meta >"$tmp/meta.json" || die "cannot fetch api.github.com/meta"
jq -r '.ssh_keys // empty | .[]' "$tmp/meta.json" | sort -u >"$tmp/gh-meta.txt" || die "api.github.com/meta is not valid JSON"
[ -s "$tmp/gh-meta.txt" ] || die "api.github.com/meta has no ssh_keys"

hosts=$(jq -r '.ssh_host_keys | keys[]' "$base_file")
seen_github=0
while IFS= read -r h; do
  [ -n "$h" ] || continue
  host=${h%%:*}
  port=22
  case "$h" in *:*) port=${h##*:} ;; esac
  want_for "$h" >"$tmp/want.txt"
  if ! fetch keyscan "$host" "$port" >"$tmp/scan.raw" 2>/dev/null; then
    die "ssh-keyscan of $h failed"
  fi
  # ssh-keyscan lines: "host type base64"; comments start with #.
  awk '!/^#/ && NF >= 3 {print $2 " " $3}' "$tmp/scan.raw" | sort -u >"$tmp/scan.txt"
  [ -s "$tmp/scan.txt" ] || die "ssh-keyscan of $h returned no keys"
  if ! cmp -s "$tmp/scan.txt" "$tmp/want.txt"; then
    mismatch "the host keys of $h (ssh-keyscan)" "$tmp/scan.txt" "$tmp/want.txt"
  fi
  case "$host" in
    github.com | ssh.github.com)
      seen_github=1
      if ! cmp -s "$tmp/gh-meta.txt" "$tmp/want.txt"; then
        mismatch "the host keys of $h (api.github.com/meta)" "$tmp/gh-meta.txt" "$tmp/want.txt"
      fi ;;
  esac
done <<EOH
$hosts
EOH
[ "$seen_github" = 1 ] || die "the baseline lists no GitHub host; refusing (the meta cross-check would not run)"

if [ "$mode" = check-live ]; then
  echo "release-data: live host keys match the baseline $base_file"
  exit 0
fi

# ---- icon packs -------------------------------------------------------
np=$(jq '.icon_packs | length' "$base_file")
i=0
while [ "$i" -lt "$np" ]; do
  jq -r --argjson i "$i" '.icon_packs[$i] | [.uuid, .url, .sha256, (.size | tostring)] | join(" ")' "$base_file" >"$tmp/pack.txt"
  read -r uuid url sum size <"$tmp/pack.txt"
  fetch zip "$url" "$tmp/pack.zip" || die "icon pack $uuid: download of $url failed"
  got=$(wc -c <"$tmp/pack.zip" | tr -d ' ')
  [ "$got" = "$size" ] || die "icon pack $uuid: $url is $got bytes, the baseline says $size"
  gsum=$(sha256 "$tmp/pack.zip")
  [ "$gsum" = "$sum" ] || die "icon pack $uuid: $url has sha256 $gsum, the baseline says $sum"
  rm -f "$tmp/pack.zip"
  i=$((i + 1))
done

# ---- canonical output ---------------------------------------------------
jq -j --arg release "$release" --arg base "$base" --argjson n "$build" --arg commit "$commit" '
  def s: @json;
  . as $d |
  "{\n  \"schema\": 1,\n  \"release\": \($release | s),\n" +
  "  \"build\": {\"base\": \($base | s), \"n\": \($n), \"commit\": \($commit | s)},\n" +
  "  \"ssh_host_keys\": {\n" +
  ([$d.ssh_host_keys | keys[] as $h | "    \($h | s): [\n" + ($d.ssh_host_keys[$h] | sort | map("      " + s) | join(",\n")) + "\n    ]"] | join(",\n")) +
  "\n  },\n" +
  (if ($d.icon_packs | length) == 0 then "  \"icon_packs\": []\n" else
    "  \"icon_packs\": [\n" +
    ([$d.icon_packs | sort_by(.uuid)[] |
      "    {\"uuid\": \(.uuid | s), \"name\": \(.name | s), \"version\": \(.version), \"homepage\": \(.homepage | s), \"licence\": \(.licence | s), \"url\": \(.url | s), \"sha256\": \(.sha256 | s), \"size\": \(.size)}"] | join(",\n")) +
    "\n  ]\n" end) +
  "}\n"' "$base_file" >"$tmp/out.json"
jq -e . "$tmp/out.json" >/dev/null || die "internal error: output is not JSON"
[ "$(wc -c <"$tmp/out.json" | tr -d ' ')" -le "$max_file" ] || die "output is larger than $max_file bytes"
mv "$tmp/out.json" "$out"
echo "release-data: wrote $out for $release (live host keys match the baseline, $np icon packs checked)"
