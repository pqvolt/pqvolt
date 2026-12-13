#!/bin/sh
# Regenerates the Gradle dependency lockfiles (app/gradle.lockfile, buildscript-gradle.lockfile,
# settings-gradle.lockfile) after a dependency, plugin or Gradle bump, and adds any new artifact
# to gradle/verification-metadata.xml (sha256). Procedure and background: gradle/README-locking.md.
#
# Usage: mobile/android/scripts/write-locks.sh /path/to/nvoltcore.aar
#   (the gomobile .aar, built as in ci.yml: gomobile bind -target android -androidapi 33 -o X ./pkg/mobile)
# Needs: JAVA_HOME (JDK 21), ANDROID_HOME. Takes a few minutes; run it in the background.
#
# After it: review `git diff` of the lockfiles (only the intended versions moved?) and of
# verification-metadata.xml (new <component> entries only; a CHANGED sha256 of an existing
# version is a red flag, not a routine update), then commit both together with the bump.
set -eu
aar=${1:?usage: write-locks.sh /path/to/nvoltcore.aar}
[ -f "$aar" ] || { echo "write-locks: $aar not found" >&2; exit 2; }
: "${JAVA_HOME:?JAVA_HOME must point at a JDK 21}"
here=$(cd "$(dirname "$0")" && pwd)
cd "$here/.."

# 1. Locks: resolveAndLockAll resolves every resolvable configuration, the assemble tasks
#    create and resolve the ones AGP adds lazily (e.g. androidApis). A failing task stops
#    Gradle before it writes the locks, so no tests here.
./gradlew --no-daemon -Pnvolt.aar="$aar" -Pnvolt.unsigned=true \
  resolveAndLockAll assembleDebug assembleDebugAndroidTest assembleRelease --write-locks

# 2. Verification metadata: the CI task set plus lint (as when it was generated), so the
#    artifacts of the test and lint classpaths are recorded too. Test failures do not matter
#    here (--continue); the metadata is written for what was resolved.
./gradlew --no-daemon --continue -Pnvolt.aar="$aar" -Pnvolt.unsigned=true \
  assembleDebug assembleDebugAndroidTest assembleRelease testDebugUnitTest testDevUnitTest lintDebug \
  --write-verification-metadata sha256 || true
echo "write-locks: done; review git diff of the lockfiles and gradle/verification-metadata.xml"
