#!/usr/bin/env bash
# check-go-bump-age.sh: refuse a Go module version that is younger than 7 days
# (supply-chain minimum release age; ledger "Supply chain: Aikido + minimum release age",
# 2026-12-12). For HAND-MADE Go bumps: Dependabot version updates for Go are off, so
# `go get` / `go get -u` are the only way a new module version enters go.mod.
#
# usage:
#   scripts/check-go-bump-age.sh MODULE@VERSION [MODULE@VERSION...]
#   scripts/check-go-bump-age.sh --go-mod-diff GITREF       # every requirement changed in go.mod vs GITREF
#   scripts/check-go-bump-age.sh --security GO-YYYY-NNNN ... # the bump fixes this govulncheck finding: no age limit
#   options: --min-days N (default 7)
#
# The age is the Time of https://proxy.golang.org/<module>/@v/<version>.info (the
# release time the proxy recorded), not the age of the tag in git.
# Exit 0 = all versions old enough (or the --security exception, which is printed),
# 1 = at least one version too young or its age could not be read (a failed lookup
# never looks like "old enough"), 2 = usage error.
#
# --security: only for a version that fixes a finding of `govulncheck ./...` (the
# finding id is required and printed, so the commit message can quote it). The script
# cannot verify the claim: run govulncheck before and after the bump.
#
# Test hooks: GOPROXY_BASE (default https://proxy.golang.org; a file:// directory works),
# CHECK_GO_BUMP_NOW (YYYY-MM-DDTHH:MM:SSZ). Bash 3.2 safe (macOS).
set -euo pipefail

usage() { sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//' >&2; exit 2; }

min_days=7 security="" diffref="" specs=()
while [ "$#" -gt 0 ]; do
  case $1 in
    --min-days) [ "$#" -ge 2 ] || usage; min_days=$2; shift 2 ;;
    --security) [ "$#" -ge 2 ] || usage; security=$2; shift 2 ;;
    --go-mod-diff) [ "$#" -ge 2 ] || usage; diffref=$2; shift 2 ;;
    -h | --help) usage ;;
    -*) echo "check-go-bump-age: unknown option $1" >&2; usage ;;
    *) specs+=("$1"); shift ;;
  esac
done
case $min_days in '' | *[!0-9]*) echo "check-go-bump-age: bad --min-days" >&2; exit 2 ;; esac
if [ -n "$security" ] && ! [[ $security =~ ^GO-[0-9]{4}-[0-9]{4,}$ ]]; then
  echo "check-go-bump-age: --security needs a govulncheck id like GO-2026-7052" >&2; exit 2
fi
if [ -n "$diffref" ]; then
  # Added requirement lines of go.mod: "+<tab>module version [// indirect]".
  # A "-" line is the old version; only "+" lines are checked.
  while IFS= read -r line; do
    specs+=("$(awk '{print $1 "@" $2}' <<<"$line")")
  done < <(git diff -U0 "$diffref" -- go.mod \
    | sed -n -E 's/^\+[[:space:]]+([^[:space:]]+)[[:space:]]+(v[0-9][^[:space:]]*).*/\1 \2/p')
fi
if [ "${#specs[@]}" -eq 0 ]; then
  [ -n "$diffref" ] && { echo "check-go-bump-age: no changed requirements in go.mod vs $diffref"; exit 0; }
  usage
fi

proxy=${GOPROXY_BASE:-https://proxy.golang.org}
if [ -n "${CHECK_GO_BUMP_NOW:-}" ]; then
  now=$(jq -rn --arg d "$CHECK_GO_BUMP_NOW" '$d | fromdateiso8601')
else
  now=$(date -u +%s)
fi

# Module path escaping of the proxy protocol: each uppercase letter becomes "!" + lowercase.
escape_portable() { # bash 3.2 / BSD sed safe
  local s=$1 out="" c i
  for ((i = 0; i < ${#s}; i++)); do
    c=${s:i:1}
    case $c in [A-Z]) out="$out!$(printf '%s' "$c" | tr 'A-Z' 'a-z')" ;; *) out="$out$c" ;; esac
  done
  printf '%s' "$out"
}

bad=0
for spec in "${specs[@]}"; do
  mod=${spec%@*} ver=${spec##*@}
  if [ "$mod" = "$spec" ] || ! [[ $mod =~ ^[A-Za-z0-9._~/-]+$ ]] || ! [[ $ver =~ ^v[0-9][A-Za-z0-9.+_-]*$ ]]; then
    echo "REFUSED $spec: not MODULE@vX.Y.Z" >&2; bad=1; continue
  fi
  url="$proxy/$(escape_portable "$mod")/@v/$ver.info"
  if ! info=$(curl -fsS --retry 2 --max-time 30 "$url" 2>/dev/null); then
    echo "REFUSED $spec: could not read $url (a failed lookup is not 'old enough')" >&2; bad=1; continue
  fi
  t=$(jq -r '.Time // empty' <<<"$info" 2>/dev/null || true)
  # Drop fractional seconds before parsing: 2026-12-10T09:00:00.123Z -> 2026-12-10T09:00:00Z
  t=$(sed -E 's/\.[0-9]+Z$/Z/' <<<"$t")
  if ! [[ $t =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]]; then
    echo "REFUSED $spec: no usable Time in $url" >&2; bad=1; continue
  fi
  age=$(( (now - $(jq -rn --arg d "$t" '$d | fromdateiso8601')) / 86400 ))
  if [ "$age" -ge "$min_days" ]; then
    echo "ok       $spec: $age day(s) old (released $t)"
  elif [ -n "$security" ]; then
    echo "ok       $spec: only $age day(s) old (released $t), allowed because it fixes $security"
  else
    echo "REFUSED $spec: only $age day(s) old (released $t, minimum $min_days). Wait, or pass --security GO-YYYY-NNNN if it fixes a govulncheck finding." >&2
    bad=1
  fi
done
exit "$bad"
