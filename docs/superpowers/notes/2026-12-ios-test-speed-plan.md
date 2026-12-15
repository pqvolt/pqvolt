# iOS test speed plan (2026-12-15)

Goal (user, 2026-12-15): cut how much macOS/iOS work a CI run does, wherever it runs. The Mac
runner (vanlid-mac) runs one job at a time, and hosted macOS runners queue as well, so every macOS
job-minute is a wall-clock minute. This note is the plan for the biggest remaining lever, the
XCUITests. No Swift was changed for it yet (no Xcode on the machine that wrote it).

All numbers come from CI run 49591841129 (head d8d73fe, PR #25), read from the job and step
timestamps and the xcodebuild logs through the GitHub API. They are measured, not estimated, unless
the text says "estimate".

## Where the macOS time goes today

On vanlid-mac the macOS jobs of that run ran one after another, 16:39:30 to 17:50:13 (70.7 min of
wall clock):

| Job | Runner time | Of which |
|---|---:|---|
| iOS app (gomobile bind, simulator unit tests) | 307 s | go-setup 96 s, warm layer 24 s, bind 36 s, build 43 s, NvoltTests 67 s |
| iOS UI tests (iPhone 17) | 1281 s | build 14 s, 62 tests (3 skipped) 1198 s, rest 69 s |
| iOS UI tests (iPad Air 11-inch (M3)) | 1355 s | tests 1143 s |
| Go tests on vanlid-mac (rest, 1/3, 2/3, 3/3) | 270 + 325 + 291 + 301 = 1187 s | two passes (software, pkcs11) per shard |
| Total | 4130 s = 68.8 min | |

The UI tests run serially (UI_TEST_WORKERS=1 on vanlid-mac, the VM's memory).

## What branch feat/25.3-ci-mobile-speed already changes

1. iPad leg only for tags and workflow_dispatch (ci-only.sh, `ios_ui_matrix`). iPhone on every run.
2. macOS Go tests: one job with the darwin and path-sensitive packages (`scripts/go-darwin-pkgs.sh`)
   instead of the whole suite in four jobs. Linux and Windows keep the whole suite; the whole macOS
   suite only with `gh workflow run ci.yml -f macos_full=true`.
3. When both `ios` and `ios-ui` are selected, the iPhone UI leg also runs NvoltTests (its
   build-for-testing already builds both bundles) and the `ios` job is skipped.
4. Test-only changes select only the job that runs them (ci-changed.sh `mobile_test`): a change in
   mobile/ios/NvoltUITests runs ios-ui only, NvoltTests runs ios only, a `*_test.go` never runs the
   mobile jobs.

## The 59 XCUITests

62 test methods in mobile/ios/NvoltUITests; the 3 ScreenshotTests skip in CI, so 59 run. Times are
the measured iPhone 17 / iPad Air seconds of run 49591841129.

KEEP = needs the real app process (launch, background and foreground, the app-lock cover, the
gomobile real core end to end, the system pasteboard or window hierarchy). MOVE = screen behaviour
or layout that a ViewInspector test (state, text, buttons, sheets) or a swift-snapshot-testing image
(layout, iPad sizes) in the existing NvoltTests target can cover against the same FakeVaultClient.
The "NvoltTests today" column names the existing unit test file of the same area, where the model
logic is already partly covered; the move adds the screen-level assertions.

### NvoltUITests.swift (fake client, 34 tests)

| Test | What it checks | iPhone s | iPad s | Class | NvoltTests today |
|---|---|---:|---:|---|---|
| testNavigatesRepoToKeys | repo, project, env, key list navigation | 13.7 | 11.8 | KEEP (launch + navigation smoke) | AppModelTests |
| testAddShowsEstimateAndRepoShowsSize | add field shows estimate and free space; repo shows size | 12.2 | 13.0 | MOVE | SpaceTests |
| testAddSecretButtonInList | visible "Add secret" button opens the add screen (missed on iPad) | 17.7 | 19.1 | MOVE + iPad snapshot | AppGapsTests |
| testSyncShowsSummary | Sync shows Go's SyncMessage | 14.6 | 11.0 | MOVE | AccessSyncTests |
| testToolbarSyncAndPushBelowRepo | Sync in the toolbar below the repo, Push only with a local change | 26.8 | 28.5 | MOVE (snapshot for the toolbar) | AccessSyncTests |
| testGrantScreenShowsAccess | grant list order, refused reasons, granted greyed, v1 re-wrap | 24.3 | 28.7 | MOVE | AccessSyncTests |
| testRevokeWithRotation | multi-select, confirm sheet with rotation on, revoke + push | 27.4 | 22.4 | MOVE | RevokeAboutTests |
| testRevokeWithoutRotationShowsPending | plain warning, then "Rotation pending" banner | 31.3 | 30.3 | MOVE | RevokeAboutTests |
| testAboutAndLicense | attribution, repo link, license text | 21.3 | 15.0 | MOVE | RevokeAboutTests |
| testRevealRequiresUnlock | reveal unlocks; background locks and clears | 19.7 | 20.7 | MOVE (the background part is kept by RealCore testRevealOnRealCoreAndLockOnBackground) | LifecycleTests |
| testCopyExpiresFromClipboard | value on the system pasteboard, gone after the expiry | 20.0 | 20.6 | KEEP (system pasteboard) | |
| testJoinShowsMachineId | name prefilled with prefix + device word, machine ID | 12.6 | 12.8 | MOVE (inject the device idiom; iPad snapshot) | OnboardingTests |
| testJoinNameIsEditableAndValidated | name validation, Join disabled, ID from the edited name | 15.9 | 16.3 | MOVE | OnboardingTests |
| testScanQRConfirmAddsRepo | fake scan, confirm sheet, token never shown, repo added | 15.1 | 15.4 | MOVE | RepoTokenTests |
| testScanBadQRFromSettingsChangesNothing | bad QR: message, nothing added | 11.0 | 11.4 | MOVE | RepoTokenTests |
| testTokenErrorPointsToSettings | token error message opens Settings | 13.4 | 10.1 | MOVE | RepoTokenTests |
| testEditFillsNewValueAndHideClearsIt | Edit fills New value; Hide and Lock drop the draft | 26.0 | 26.7 | MOVE | EditQRTests |
| testEditDraftClearedOnAutoHideAndBackground | auto-hide timer and real background drop the draft | 35.7 | 25.9 | KEEP (real background, a secret on screen) | EditQRTests |
| testShowQRTokenToggleDefaultsOff | QR repo only by default, toggle warning, off on reopen | 18.2 | 18.3 | MOVE | EditQRTests |
| testShowQRTokenRefusedWithoutScreenshotHiding | no screenshot-hiding layer (launch flag): token QR not drawn | 13.1 | 13.1 | MOVE (the flag is a fake; logic branch) | EditQRTests |
| testSheetUsableAfterBackground | after background, the cover window is gone and the sheet works | 15.9 | 16.9 | KEEP (real window hierarchy + background) | LifecycleTests |
| testShowQRTokenNeedsFaceID | cancelled confirmation keeps the QR repo only | 11.6 | 12.0 | MOVE | EditQRTests |
| testShowQRWithoutTokenStaysRepoOnly | no stored token: toggle off and says why | 13.7 | 12.8 | MOVE | EditQRTests |
| testApproveByScanMatchGrants | machine QR scan matches, Grant grants | 21.0 | 26.3 | MOVE | MachineQRTests |
| testApproveByScanMismatchRefuses | other code: only Close, nothing granted | 23.5 | 24.7 | MOVE | MachineQRTests |
| testMachineQRShowsOwnCode | own QR and code | 8.9 | 9.1 | MOVE | MachineQRTests |
| testRemoveRepo | Remove repo asks, repo gone | 14.3 | 15.1 | MOVE | RemoveRepoTests |
| testNewEnvironmentCreatesAndOpensKeys | name rule, create, push, key list opens | 33.4 | 21.4 | MOVE (real core: testNewEnvironmentAndImportOnRealCore) | AppGapsTests |
| testNewProjectShowsSavedName | name shown as Go saves it | 18.4 | 20.6 | MOVE | AppGapsTests |
| testRotateNowResolvesPending | "Rotate key now" clears the banner | 30.0 | 30.9 | MOVE | AppGapsTests |
| testRotateKeyAsksFirst | Rotate key asks first | 27.4 | 17.2 | MOVE | AppGapsTests |
| testRemoveMachineEverywhere | Remove machine sheet, rotation on, machine gone | 16.9 | 17.1 | MOVE | AppGapsTests |
| testImportDotEnv | paste, Check lists names, Import writes | 24.7 | 24.0 | MOVE (real core covers import) | AppGapsTests |
| testCopyDotEnv | warning first, then expiring copy, value never on screen | 17.3 | 16.0 | MOVE (expiry kept by testCopyExpiresFromClipboard) | AppGapsTests |

### RealCoreUITests.swift (gomobile real core, fixture vault, 7 tests): all KEEP

| Test | What it checks | iPhone s | iPad s |
|---|---|---:|---:|
| testRevealOnRealCoreAndLockOnBackground | Go Unlock + Reveal, background locks (Go Lock), reveal unlocks again | 23.5 | 25.7 |
| testLockButtonOnRealCore | Lock zeroes the key in Go | 15.8 | 16.1 |
| testRewrittenHistoryReviewAndAcceptOnRealCore | history rewritten: review, cancel, accept, vault still decrypts | 37.7 | 38.1 |
| testNewEnvironmentAndImportOnRealCore | New environment pushed to the file:// vault, Import .env | 33.2 | 33.9 |
| testSignedVaultTrustAndPut | signed vault: trust the vault ID, unlock, verified reveal, signed put, push | 39.0 | 40.6 |
| testSignedVouchAndGrantWithTheCodeOnRealCore | vouch and grant with the v2 machine code, push | 33.0 | 31.0 |
| testSignedNewEnvironmentImportRotateOnRealCore | signed vault: new env, import, copy .env, rotate, push | 49.7 | 46.5 |

### AppLockUITests.swift (4 tests)

| Test | What it checks | iPhone s | iPad s | Class |
|---|---|---:|---:|---|
| testOffByDefault | no cover at launch; toggle off in Settings | 17.1 | 8.5 | MOVE (default + settings toggle; AppLockTests) |
| testOnUnlocksAtStart | automatic prompt at launch, list not covered | 9.1 | 6.0 | KEEP (launch + cover) |
| testCancelKeepsLocked | cancelled prompt keeps the cover, no name on screen | 11.0 | 11.5 | KEEP (launch + cover) |
| testEnableCancelledStaysOff | enabling with a cancelled prompt stays off and says why | 14.1 | 11.4 | MOVE (AppLockTests) |

### RewriteUITests.swift (fake, 4 tests): all MOVE

The real core end to end stays in testRewrittenHistoryReviewAndAcceptOnRealCore; RewriteTests in
NvoltTests has the model.

| Test | What it checks | iPhone s | iPad s |
|---|---|---:|---:|
| testRewrittenSyncOffersReviewNotDiscard | banner offers Review, not Discard | 9.5 | 9.8 |
| testReviewListsDroppedCommitAndDiscardCount | sheet lists the dropped commit and the count | 14.9 | 15.3 |
| testCancelClosesReviewWithoutChange | Cancel changes nothing | 22.6 | 22.6 |
| testAcceptFollowsRewrittenHistory | Accept follows the remote | 24.0 | 18.9 |

### SignedUITests.swift (fake, 7 tests): all MOVE

The real core end to end stays in the three RealCore signed tests; SignedClientTests,
VaultTrustTests and UnverifiedTests in NvoltTests have the model.

| Test | What it checks | iPhone s | iPad s |
|---|---|---:|---:|
| testScanQRWithVaultIDAddsWithoutSheet | QR with vault ID pins without a sheet | 11.4 | 11.3 |
| testManualAddShowsTrustSheet | manual add shows the trust sheet | 13.8 | 15.1 |
| testUnpinnedRepoOffersReviewVaultID | unpinned repo offers Review vault ID | 25.5 | 19.6 |
| testUnverifiedKeyIsMarked | unverified key is marked | 17.3 | 18.0 |
| testGrantNonMemberAsksBeforeVouching | grant of a non-member asks before vouching | 20.3 | 21.5 |
| testScanMatchThenVouchAndGrant | matching scan, vouch dialog says the scan covered the key | 23.0 | 26.3 |
| testVouchPendingMachine | a pending machine can be vouched for | 17.8 | 19.0 |

### UpdateUITests.swift (fake checker, 3 tests): all MOVE (UpdateTests)

| Test | What it checks | iPhone s | iPad s |
|---|---|---:|---:|
| testUpToDate | "up to date" | 15.0 | 13.7 |
| testUpdateAvailableSaysReinstallWithSideloadly | update text names Sideloadly | 17.7 | 15.0 |
| testCheckFailureIsShown | check failure shown | 15.0 | 12.2 |

### ScreenshotTests.swift (3 tests)

testScreens, testJoinSettingsLicense, testQRSheet: skipped in CI (0.1-0.3 s), opt-in for the store
screenshots. Not counted in the 59; leave as they are.

### Result

KEEP: 13 tests (testNavigatesRepoToKeys, testCopyExpiresFromClipboard,
testEditDraftClearedOnAutoHideAndBackground, testSheetUsableAfterBackground, testOnUnlocksAtStart,
testCancelKeepsLocked and the 7 RealCore tests). MOVE: 46 tests.

KEEP time on the iPhone: 13.7 + 20.0 + 35.7 + 15.9 + 9.1 + 11.0 = 105.4 s, plus RealCore 23.5 + 15.8
+ 37.7 + 33.2 + 39.0 + 33.0 + 49.7 = 231.9 s, together 337.3 s (from 1198 s).

## iPad layout coverage

The iPad leg exists for layout (the toolbar "+" that was missed on the iPad, the device word
"ipad"). After the move, cover it per run in NvoltTests with swift-snapshot-testing images at iPad
sizes (for example `.image(layout: .device(config: .iPadPro11))` and an iPad split width) next to an
iPhone size, for the screens whose layout differs: repo list, key list (the Add secret button), Join,
Settings, Grant list, the Show QR sheet. The 13 kept XCUITests keep running on the real iPad
simulator for tags and workflow_dispatch.

Snapshot caveat: reference images depend on the simulator OS and its rendering; pin the simulator
(the tests already use "iPhone 17" / "iPad Air 11-inch (M3)") and re-record on an Xcode or iOS bump.

## Trade-off: ViewInspector

ViewInspector reads SwiftUI's internal view tree by reflection. It is not an Apple API, so a new
Xcode or iOS SDK can break it until the library catches up. Keep the moved tests on public behaviour (identifiers, texts, button actions), pin the
package version, and accept that an Xcode bump may need a ViewInspector bump. If it lags, the moved
tests fail to compile or find views; the 13 XCUITests and the RealCore end to end tests still
guard the app meanwhile. swift-snapshot-testing uses public UIKit rendering and is not affected the
same way.

## macOS runner-minutes per run

Per ready PR run with mobile and Go changes (the case of run 49591841129), vanlid-mac, one job at a
time, so runner time is wall time. Steps 1-3 are on branch feat/25.3-ci-mobile-speed; step 4 is this
plan.

| After | ios | iPhone UI | iPad UI | macOS Go | Total | Arithmetic |
|---|---:|---:|---:|---:|---:|---|
| Today (measured) | 307 | 1281 | 1355 | 1187 | 4130 s = 68.8 min | 307 + 1281 + 1355 + 1187 |
| 1. iPad on tags/dispatch only | 307 | 1281 | 0 | 1187 | 2775 s = 46.3 min | 4130 - 1355 |
| 2. macOS Go darwin subset (estimate) | 307 | 1281 | 0 | ~280 | ~1868 s = 31.1 min | 2775 - 1187 + 280 |
| 3. ios merged into the iPhone leg | 0 | ~1353 | 0 | ~280 | ~1633 s = 27.2 min | 1868 - 307 + 72 |
| 4. 46 XCUITests moved (this plan, estimate) | 0 | ~522 | 0 | ~280 | ~802 s = 13.4 min | iPhone: 337 kept + 69 overhead + 14 build + 72 unit tests + ~30 moved unit tests |

Notes on the estimates:

- Step 2: the darwin selection (8 packages, internal/cli limited to 37 of its 329 tests) took 61 s
  per pass on a Linux laptop. On vanlid-mac the slowest selected package, pkg/mobile, took 63 s in
  the rest job, and the cli shard 1/3 ran about 110 tests in about 147 s, so about 50 s for 37 tests.
  Per pass about 115 s, two passes 230 s, plus about 20 s setup and the 29 s release-flag smoke:
  about 280 s. The first run on the new GOCACHE key (native-darwin) compiles from cold and is
  slower.
- Step 3: the iPhone leg adds NvoltTests (67 s test execution in the ios job, plus a 5 s settle in
  ios-build.sh) and drops the ios job's own 307 s.
- Step 4: the 46 moved tests become NvoltTests tests that run in-process without launching the app;
  about 30 s for all of them is a guess until they exist.
- Tags and workflow_dispatch also run the iPad leg: 1355 s today, about 337 + 69 + 14 = 420 s after
  step 4 (no unit tests on the iPad leg).
- More UI test workers (UI_TEST_WORKERS > 1 on vanlid-mac) would cut the 337 s further, but each
  cloned simulator needs about 1.5-2 GB more VM memory; the VM lives in vanlid/github-runners and is
  not changed here.
