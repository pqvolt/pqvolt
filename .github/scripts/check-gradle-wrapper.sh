#!/usr/bin/env bash
# check-gradle-wrapper.sh [ANDROID_DIR]  (default mobile/android)
#
# R-L5r wrapper validation: gradle-wrapper.jar runs on every build, so it must
# be the officially published one. WRAPPER_JAR_SHA256 is Gradle's published
# wrapper checksum (https://gradle.org/release-checksums/, the same jar for the
# 8.x/9.x lines checked 2026-12-12) and gradle-wrapper.properties must carry a
# distributionSha256Sum. A wrapper bump changes the pin here in the same commit.
# Exit 0 ok, 1 refused. Bash 3.2 compatible.
set -euo pipefail
WRAPPER_JAR_SHA256=621008afc4f5d59357fcf06ffa644dd5aade5e091bdc363742710445f73cdaf8
dir=${1:-mobile/android}
jar="$dir/gradle/wrapper/gradle-wrapper.jar"
props="$dir/gradle/wrapper/gradle-wrapper.properties"
die() { echo "check-gradle-wrapper: $*" >&2; exit 1; }
[ -f "$jar" ] || die "$jar missing"
got=$( (sha256sum "$jar" 2>/dev/null || shasum -a 256 "$jar") | cut -d' ' -f1)
[ "$got" = "$WRAPPER_JAR_SHA256" ] || die "$jar sha256 $got is not the pinned official wrapper checksum"
grep -Eq '^distributionSha256Sum=[0-9a-f]{64}$' "$props" || die "$props has no distributionSha256Sum"
grep -Eq '^distributionUrl=https\\://services\.gradle\.org/' "$props" || die "$props distributionUrl is not services.gradle.org"
echo "check-gradle-wrapper: ok"
