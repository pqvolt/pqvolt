// Dependency locking (rc2 B follow-up, ledger "Gradle lockfiles"): every resolvable
// configuration of every project is locked in STRICT mode, and so is the build script's
// plugin classpath. Resolution that differs from a lockfile (a version moved, a
// dependency added or dropped without regenerating) FAILS the build, in CI too.
// The lockfiles say WHICH versions (incl. transitive ones); gradle/verification-metadata.xml
// says WHICH BYTES. Bump procedure: mobile/android/gradle/README-locking.md.
buildscript {
    configurations.classpath {
        resolutionStrategy.activateDependencyLocking()
    }
}

plugins {
    id("com.android.application") version "8.13.2" apply false
    id("org.jetbrains.kotlin.android") version "2.4.21" apply false
    id("org.jetbrains.kotlin.plugin.compose") version "2.4.21" apply false
}

allprojects {
    dependencyLocking {
        lockAllConfigurations()
        lockMode.set(LockMode.STRICT)
    }

    // Writes the lockfiles for EVERY resolvable configuration, not just the ones a particular
    // task list happens to resolve (--write-locks alone locks only what the build resolved,
    // and STRICT then fails on any configuration that has no lock state):
    //   ./gradlew -Pnvolt.aar=... resolveAndLockAll --write-locks
    val allConfigurations = configurations
    tasks.register("resolveAndLockAll") {
        notCompatibleWithConfigurationCache("resolves configurations at execution time")
        doFirst {
            require(gradle.startParameter.isWriteDependencyLocks) { "run with --write-locks" }
        }
        doLast {
            // Graph only (no artifact selection): that is what locking records, and artifact
            // views of some Android-internal configurations are ambiguous by design.
            allConfigurations.filter { it.isCanBeResolved }.forEach { it.incoming.resolutionResult.rootComponent.get() }
        }
    }
}
