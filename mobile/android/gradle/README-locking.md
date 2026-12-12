# Gradle dependency locking (mobile/android)

Two files pin the Android build's dependencies. Both are committed and both must change together
with any dependency, plugin or Gradle bump.

| File | Says | Failure when out of date |
|---|---|---|
| `app/gradle.lockfile`, `buildscript-gradle.lockfile`, `settings-gradle.lockfile` | WHICH versions (the full transitive tree, per configuration) | `LockMode.STRICT`: a resolution that differs from the lock state fails the build, CI included |
| `gradle/verification-metadata.xml` | WHICH BYTES (sha256 of every artifact) | Gradle refuses an artifact that is not listed or whose hash differs |

Locking is switched on in `build.gradle.kts` (`dependencyLocking { lockAllConfigurations() }` with
`LockMode.STRICT` for all projects, `activateDependencyLocking()` for the build script's plugin
classpath) and in `settings.gradle.kts` (settings classpath, empty today). The lockfiles also let
Aikido SCA see the transitive tree.

What a lock does and does not catch: raising a requested version above its lock fails the build
(`Could not resolve ...` / lock state out of date); a new dependency, a new configuration or a
removed one fails too. Lowering a requested version is silently held at the locked one, so a
downgrade shows up only as a diff when the locks are regenerated.

## Bump procedure (version change, plugin change, Gradle change, or a Dependabot security PR)

1. Make the change (`app/build.gradle.kts`, `build.gradle.kts`, `gradle-wrapper.properties`).
2. Build the gomobile .aar as `ci.yml` does (`gomobile bind -target android -androidapi 33 -o X ./pkg/mobile`),
   then run, in the background (a few minutes), with JDK 21 and `ANDROID_HOME` set:
   `mobile/android/scripts/write-locks.sh X`
   It runs `resolveAndLockAll assembleDebug assembleDebugAndroidTest assembleRelease --write-locks`
   and then the CI tasks with `--write-verification-metadata sha256`.
3. Review `git diff`: only the intended versions moved in the lockfiles; `verification-metadata.xml`
   gained `<component>` entries but no existing sha256 changed (a changed hash of an existing
   version is a red flag, not a routine update).
4. Commit the lockfiles and the metadata together with the bump.

Without step 2 CI fails on purpose (the STRICT check).

## Dependabot security PRs

Dependabot version updates for Gradle are off (`open-pull-requests-limit: 0` in `.github/dependabot.yml`);
Dependabot security updates still open PRs. Dependabot may update `gradle.lockfile` files in its PR
(not confirmed here until the first security PR arrives) but does NOT touch `verification-metadata.xml`.
Treat a Dependabot Gradle PR as incomplete: check out its branch, run step 2 above, push the result
to the PR branch. CI fails until that is done.

## Not covered

Robolectric downloads its android-all and `nativeruntime-dist-compat` jars into `~/.m2` at test time
(not through Gradle, so neither lock nor verification metadata see them); CI caches them
(`ci.yml`, "Cache Robolectric runtime jars"). The gomobile .aar is built in CI from this repo's own sources.
