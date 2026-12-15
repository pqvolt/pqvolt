#!/usr/bin/env bash
# wolf-bump-gate.sh: decide whether ONE wolf release may be proposed as a pin bump
# (track-releases.yml; ledger "Dependabot security updates only", 2026-12-12, and
# the ruling "open at once, like Dependabot": no minimum release age).
#
# usage: wolf-bump-gate.sh NOTES_FILE
#   NOTES_FILE    the release notes (untrusted text, only parsed by wolf-vulns.sh)
#
# Rule: a bump is proposed only when the notes carry the security flag (a
# "Vulnerabilities" section that names a CVE id, see wolf-vulns.sh), and then at
# once, with no waiting time. Everything else is left to a human: a non-security
# bump is made by hand.
#
# Exit 0 = eligible ("eligible: ..." on stdout), 1 = not eligible ("skip: reason"
# on stdout), 2 = usage or unreadable input (never eligible).
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 NOTES_FILE" >&2
  exit 2
fi
notes=$1
[ -f "$notes" ] || { echo "wolf-bump-gate: no notes file" >&2; exit 2; }

here=$(cd "$(dirname "$0")" && pwd)
vulns=$("$here/wolf-vulns.sh" "$notes" || true)
if [ -z "$vulns" ]; then
  echo "skip: release notes carry no security flag (no Vulnerabilities section with a CVE id); bump by hand if wanted"
  exit 1
fi
echo "eligible: security flag set, bump PR opens at once"
