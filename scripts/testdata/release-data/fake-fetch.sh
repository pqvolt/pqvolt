#!/usr/bin/env bash
# Fake fetcher for scripts/test-release-data.sh: answers from $FAKE_DIR, never the network.
set -eu
d=${FAKE_DIR:?}
case "$1" in
  meta) cat "$d/meta.json" ;;
  keyscan) cat "$d/scan-$2-$3.txt" ;;
  zip) cp "$d/$(basename "$2")" "$3" ;;
  *) exit 9 ;;
esac
