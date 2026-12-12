#!/usr/bin/env bash
# wolf-bump-gate.sh: decide whether ONE wolf release may be proposed as a pin bump
# (track-releases.yml; ledger "Supply chain: Aikido + minimum release age" and
# "Dependabot security updates only", 2026-12-12).
#
# usage: wolf-bump-gate.sh NOTES_FILE PUBLISHED_AT [NOW]
#   NOTES_FILE    the release notes (untrusted text, only parsed by wolf-vulns.sh)
#   PUBLISHED_AT  release publish time, ISO 8601 UTC "YYYY-MM-DDTHH:MM:SSZ" (gh publishedAt)
#   NOW           same format; default: the current time (test hook)
#
# Rule (strict, no exceptions): a bump is proposed only when the notes carry the
# security flag (a "Vulnerabilities" section that names a CVE id, see wolf-vulns.sh)
# AND the release is at least WOLF_MIN_AGE_DAYS (default 7) old. Everything else
# is left to a human: a non-security bump is made by hand, a young security
# release is picked up by a later daily run.
#
# Exit 0 = eligible ("eligible: ..." on stdout), 1 = not eligible ("skip: reason"
# on stdout), 2 = usage or unreadable input (never eligible).
# Bash 3.2 safe (macOS): the time is parsed with jq, not date.
set -euo pipefail

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
  echo "usage: $0 NOTES_FILE PUBLISHED_AT [NOW]" >&2
  exit 2
fi
notes=$1 published=$2 now=${3:-}
min_days=${WOLF_MIN_AGE_DAYS:-7}
case $min_days in '' | *[!0-9]*) echo "wolf-bump-gate: bad WOLF_MIN_AGE_DAYS" >&2; exit 2 ;; esac
[ -f "$notes" ] || { echo "wolf-bump-gate: no notes file" >&2; exit 2; }
iso='^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$'
[[ $published =~ $iso ]] || { echo "wolf-bump-gate: bad PUBLISHED_AT '$published'" >&2; exit 2; }
if [ -n "$now" ]; then
  [[ $now =~ $iso ]] || { echo "wolf-bump-gate: bad NOW" >&2; exit 2; }
fi

here=$(cd "$(dirname "$0")" && pwd)
vulns=$("$here/wolf-vulns.sh" "$notes" || true)
if [ -z "$vulns" ]; then
  echo "skip: release notes carry no security flag (no Vulnerabilities section with a CVE id); bump by hand if wanted"
  exit 1
fi

pub_epoch=$(jq -rn --arg d "$published" '$d | fromdateiso8601')
if [ -n "$now" ]; then
  now_epoch=$(jq -rn --arg d "$now" '$d | fromdateiso8601')
else
  now_epoch=$(date -u +%s)
fi
age_days=$(( (now_epoch - pub_epoch) / 86400 ))
if [ "$age_days" -lt "$min_days" ]; then
  echo "skip: security release is only $age_days day(s) old (minimum $min_days); a later run picks it up"
  exit 1
fi
echo "eligible: security flag set, $age_days day(s) old"
