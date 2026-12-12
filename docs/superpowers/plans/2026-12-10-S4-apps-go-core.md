# S4: Signed vaults, apps' Go core (pkg/mobile) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** the gomobile `Client` that both apps use reads and writes signed vaults with the same S2 rules as the CLI: trust store in the app data directory, the vault ID pinned from the QR link (never from the repo) or after a show-and-ask, signing keys opened in the same `Unlock` as the master key (no extra Face ID / fingerprint prompt) and wiped with it, signed Put / Grant (with vouch) / Rewrap / Revoke / Join, verified Reveal and listings, and the signed vectors runnable on the phones. Unsigned vaults behave exactly as in 1.0.25.3.

**Architecture:** `pkg/mobile` gets one file per concern: `signed.go` (open + trust + status), `signedops.go` (signed variants called from the existing exported methods), `signedvectors.go`. Existing exported methods keep their gomobile signatures; new information goes into new methods or additive JSON fields, so S5 can be built against a stable API and old app code keeps compiling. The unlocked entry (`unlocked` in mobile.go) gains the signing key, wiped by `Lock`, `dropRepoKeys`, `dropKey` exactly like the master key.

**Tech Stack:** Go, go-git v5, gomobile; S1/S2 packages; `pkg/core/link` with `vault` (S3 Task 15).

**Spec:** `docs/superpowers/specs/2026-12-08-signed-vault-design.md` sections 5 (first contact: QR carries the vault ID; show-and-ask), 6, 7 (phones: no extra prompts). Ledger: "User ruling ... keep go core and apps as similar as we can"; "25.3 on the Mac" item c (content root `.nvolt/.nvolt/` or `.nvolt/`, sign paths relative to it).

Depends on: S1, S2, S3 Task 15 (link `vault` parameter), S0 Task 3 (checked fetch in `syncPull`). This is plan S4 of S1–S5.

## Global Constraints

- Unsigned vaults: no change in behaviour or JSON output (new JSON fields are additive and have their zero value on unsigned vaults); existing tests in `pkg/mobile` pass unchanged.
- Trust store path: `<dataDir>/trust/<trust.FileName(location)>`, `location = trust.LocationKey(repo URL, "#.nvolt" for kind project else "", "")` (the same location string as the CLI for the same remote, so a phone and a laptop pin the same thing).
- The vault ID is pinned only from: (a) the QR link's `vault` parameter at `AddRepoWithVault`, checked against the clone's genesis; (b) `TrustVault` after the app showed the vault ID and member list and the user confirmed. Never silently from repo content (spec 5).
- No extra biometric prompt (spec 7, anti-goal): the signing seed is unwrapped inside `Unlock` with the same `ClassicalKey` and the ML-KEM key from the one `Sealer.Unseal`; `Join` signs with the fresh signing seed it just created. Android's classical key has no auth requirement and the sealer needs one biometric per unseal (`StrongBoxSealer` `setUserAuthenticationParameters(0, AUTH_BIOMETRIC_STRONG)`); iOS reuses the one `LAContext` (`KeychainSealer`, `HWIdentity.loadForUnlock`). Test `TestUnlockSignedOneUnseal` counts sealer calls.
- Delete stays unsigned and needs no unlock (spec non-goal: deletion is not detected; it is visible and recoverable in git).
- Error texts: the S2 `signed vault: …` texts pass through unchanged (S5 classifies by the prefix `signed vault:` and the substring `not trusted yet`). New texts (exact):
  - `signed vault: the QR code's vault ID (<short>) does not match this repository's vault (<short>): not added`
  - `signed vault: confirm the vault ID first` (any operation on an unpinned signed vault; wraps `vaultops.ErrNotPinned`)
  - `signed vault: this device's signing key is not available: unlock again` (signer missing although the env is unlocked: e.g. an unlock made before a Sync that switched the vault)
- gomobile: exported methods only use `string`, `bool`, `int`, `[]byte`, `error` and the existing interfaces.

## Review Focus

1. Pin sources: only `AddRepoWithVault` (matching genesis) and `TrustVault` (explicit) pin; `AddRepo` + any other call never pins (`TestAddRepoDoesNotPin`, `TestNoOperationPinsImplicitly`).
2. Signing key lifetime: stored only in the unlocked entry; `Lock`, background lock, `dropRepoKeys` (sync that changed the key, `AcceptRewrite`, `DiscardLocal`) and `dropKey` clear it (`TestLockWipesSigner`).
3. A Sync that pulls an opt-in, a removal of this device or a forged change must not leave usable state: opt-in → `ErrNotPinned` and keys dropped; removal of this device → its operations fail with the removal text; forged files → never used (`TestSyncPullsOptIn`, `TestSyncForgedSecretNotUsed`).
4. `Grant` writes a vouch only after the app called `GrantInfo` and the user confirmed (the Go API cannot tell, so `Grant` takes `allowVouch bool`; `false` refuses non-members).
5. The `.nvolt/.nvolt/` vs `.nvolt/` content root: logical paths identical for both layouts (`TestSignedPathsBothLayouts`).

---

### Task 1: Signed vectors on the phones

**Files:**
- Create: `pkg/mobile/signedvectors.go`
- Test: `pkg/mobile/signedvectors_test.go`

**Interfaces:**
- Consumes: `sigvectors.Check(raw []byte) error`, `sigvectors.CheckDir(dir string) (int, error)` (S1/S2).
- Produces: `func (c *Client) RunSignedVectors(dirOrJSON string) (string, error)`: same input forms as `RunVectors` (a directory, one JSON object, or a JSON array); returns `ok <n>`. `RunVectors` is unchanged (it never sees `signed/`).
- [ ] **Step 1: Write the failing tests**: `TestRunSignedVectorsDir` (`../../testdata/vectors/signed` → `ok 8`), `TestRunSignedVectorsJSONArray`, `TestRunSignedVectorsRejectsTampered`, `TestRunVectorsUnchanged` (`../../testdata/vectors` → `ok 13`).
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'SignedVectors|RunVectorsUnchanged' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -run Vectors -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/signedvectors.go pkg/mobile/signedvectors_test.go
git commit -m "feat(mobile): RunSignedVectors for the apps' vector tests"
```

### Task 2: Trust store, vault status, pinning (add from QR, show-and-ask)

**Files:**
- Create: `pkg/mobile/signed.go`
- Modify: `pkg/mobile/repo.go` (`repoEntry` gains `VaultID string `json:"vault_id,omitempty"`` = the ID expected from the QR until pinned; `AddRepo(url string)` unchanged; new `AddRepoWithVault`)
- Modify: `pkg/mobile/naming.go` (`ParseLink` JSON gains `"vault_id"`; S3 Task 15 already changed `link.Link`)
- Test: `pkg/mobile/signed_test.go` (fixtures `setupSignedOrg(t)` / `setupSignedProject(t, nested bool)` next to `setupOrg` in `mobile_test.go`; the laptop side uses S2 `InitSigned` directly)

**Interfaces:**
- Produces:
  - `func (c *Client) AddRepoWithVault(url, vaultID string) (string, error)`: `vaultID == ""` → same as `AddRepo`. Else `sign.CheckVaultID`, clone, read genesis: unsigned repo or another ID → remove the clone, error (mismatch text above; unsigned: `signed vault: the QR code names a signed vault but this repository is not signed: not added`); match → pin.
  - `func (c *Client) VaultStatus(repoID string) (string, error)`: JSON
    `{"signed": bool, "vault_id": "", "short": "", "pinned": bool, "switched": bool, "members": [{"id": "", "status": "member|pending|not-member|removed|unverified", "signing_fp": ""}]}`; `switched` = true when the repo was added unsigned and is signed now (opt-in seen; S5 picks the sheet header). Unsigned repo → `{"signed": false, ...}` with empty fields.
  - `func (c *Client) TrustVault(repoID, vaultID, machineID string) error`: the user confirmed; `vaultID` must equal the found ID (`ErrVaultIDMismatch` otherwise); pins; if `machineID` is a pending member of this vault (opt-in, S2 Task 13) and its machine file has no `signing` block, publishes its self-signed machine file (fresh signing seed wrapped to the device's public keys from its machine file; no unseal) and pushes it with message `pqvolt: publish signing key of <id>`; the local wrapped-seed copy goes to `<dataDir>/sig/<machineID>.json`.
  - internal `func (c *Client) signedFor(repoID, project string) (*vaultops.Signed, error)`: `nil, nil` for unsigned after `CheckNotDowngraded`; `ErrNotPinned` → the "confirm the vault ID first" text.
- [ ] **Step 1: Write the failing tests**: `TestAddRepoWithVaultPins`, `TestAddRepoWithVaultMismatch` (repo dir removed, repo not listed), `TestAddRepoWithVaultUnsignedRepo`, `TestAddRepoDoesNotPin` (then `VaultStatus.pinned == false`, `ListKeys` → confirm-first error), `TestVaultStatusMembers`, `TestTrustVaultWrongID`, `TestTrustVaultPublishesPendingSigningKey`, `TestSignedPathsBothLayouts` (project vault with `.nvolt/.nvolt/` and with `.nvolt/`: same logical paths verify), `TestParseLinkVaultID`, `TestUnsignedRepoStatus`.
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'AddRepoWithVault|AddRepoDoesNotPin|VaultStatus|TrustVault|SignedPaths|ParseLinkVaultID|UnsignedRepoStatus' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/signed.go pkg/mobile/repo.go pkg/mobile/naming.go pkg/mobile/signed_test.go pkg/mobile/mobile_test.go
git commit -m "feat(mobile): trust store, vault status, pin from QR or after confirmation"
```

### Task 3: Join a signed vault

**Files:**
- Modify: `pkg/mobile/repo.go` (`Join(repoID, machineID, hostname string, ck ClassicalKey, s Sealer) ([]byte, error)`)
- Test: `pkg/mobile/signed_join_test.go`

**Interfaces:**
- Signed vault (must be pinned, else the confirm-first error before anything is created): after the ML-KEM seed, generates the signing seed, `members.NewSigningInfo` (wrapped to `ck.PublicDER()` + the fresh encapsulation key), self-signs the machine file with the fresh signing key (no extra prompt: nothing is unsealed), writes `<dataDir>/sig/<machineID>.json`, pushes the machine file (and, on the half-join recovery path, replaces both the pq block and the signing block). Return value unchanged (the sealed ML-KEM blob).
- [ ] **Step 1: Write the failing tests**: `TestJoinSignedSelfSigned` (the laptop's `OpenSigned` sees the phone as `not-member` with a valid self-signed file; a laptop `Grant` vouches it), `TestJoinSignedNeedsPin`, `TestJoinSignedHalfJoinRecovery`, `TestJoinUnsignedUnchanged`.
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'JoinSigned|JoinUnsigned' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -run Join -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/repo.go pkg/mobile/signed_join_test.go
git commit -m "feat(mobile): join a signed vault with a self-signed machine file"
```

### Task 4: Unlock opens the signing key (same prompt), Lock wipes it

**Files:**
- Modify: `pkg/mobile/mobile.go` (`unlocked` gains `signer *sign.PrivateKey`; `Lock`, `dropRepoKeys`, `dropKey`, `storeKey` wipe/replace it with the master key; new `func (c *Client) signerFor(repoID, project, env string) (vaultops.Signer, error)` returning a copy-safe handle that fails after `Lock`)
- Modify: `pkg/mobile/repo.go` (`Unlock(repoID, project, environment, machineID string, ck ClassicalKey, s Sealer, sealedBlob []byte) error`)
- Test: `pkg/mobile/signed_unlock_test.go`

**Interfaces:**
- Signed vault: `Signed.Unwrap` (verified wrap, key ID check) instead of `v.Unwrap`; then `keyprovider`-equivalent in Go: local `<dataDir>/sig/<machineID>.json` or the machine file's `signing.wrapped_seed` → `members.OpenSigningSeed(m, ck, pq)` with the same `ck` and the `pq` key already derived from the one unsealed seed; stores both. A missing signing block (pending member before `TrustVault` published it) → unlock succeeds for reading, writes fail with the pending text. Unsigned vault: unchanged.
- Mac's call: the signer is kept per unlocked environment entry (each `Unlock` opens it again from the wrapped seed; no repo-wide key that outlives the environments).
- [ ] **Step 1: Write the failing tests**: `TestUnlockSignedOneUnseal` (counting test `Sealer`: exactly one `Unseal` call; counting `ClassicalKey`: two `Recover` calls, which need no prompt), `TestUnlockSignedVerifiesWrap` (a wrap with a forged `env_sig` → error naming the wrap path), `TestLockWipesSigner` (after `Lock`, a held handle's `Sign` fails), `TestDropRepoKeysWipesSigner`, `TestUnlockUnsignedUnchanged`.
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'UnlockSigned|LockWipes|DropRepoKeysWipes|UnlockUnsigned' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/mobile.go pkg/mobile/repo.go pkg/mobile/signed_unlock_test.go
git commit -m "feat(mobile): unlock opens the signing key with the master key; lock wipes both"
```

### Task 5: Verified reads and listings

**Files:**
- Modify: `pkg/mobile/repo.go` (`Reveal`, `ListMachines`), `pkg/mobile/access.go` (`ListAccess`)
- Create: `pkg/mobile/signedops.go` (`ListKeysStatus`)
- Test: `pkg/mobile/signed_read_test.go`

**Interfaces:**
- `Reveal`: signed → `Signed.RevealSecret` (S2 texts: unverified, stale key).
- `func (c *Client) ListKeysStatus(repoID, project, environment string) (string, error)`: JSON `[{"name": "", "verified": bool, "problem": ""}]` (spec 6: listing screens show "unverified" instead of failing the list; no master key needed: member signatures and the env signature are checked with public keys). `ListKeys` unchanged.
- `ListMachines` JSON entries gain `"status"` (`member|pending|not-member|removed|unverified`, `""` in unsigned vaults) and `"problem"`. `ListAccess` entries gain `"member_status"`; `can_grant` is false for `removed` and `unverified`.
- [ ] **Step 1: Write the failing tests**: `TestRevealSignedForgedRefused`, `TestRevealStaleKeyMessage`, `TestListKeysStatusMarksUnverified` (one forged file among three), `TestListMachinesStatus`, `TestListAccessMemberStatus`, `TestListingsUnsignedUnchanged` (JSON byte-equal to 1.0.25.3 output for an unsigned fixture, modulo the new empty fields being absent: use `omitempty` for both new fields).
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'RevealSigned|RevealStale|ListKeysStatus|ListMachinesStatus|ListAccessMember|ListingsUnsigned' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/repo.go pkg/mobile/access.go pkg/mobile/signedops.go pkg/mobile/signed_read_test.go
git commit -m "feat(mobile): verified reveal, key and machine listings with verification status"
```

### Task 6: Signed Put, Grant (with vouch), Vouch, Rewrap

**Files:**
- Modify: `pkg/mobile/repo.go` (`Put`, `Grant`), `pkg/mobile/access.go` (`Rewrap`)
- Modify: `pkg/mobile/signedops.go` (`GrantInfo`, `GrantSigned`, `Vouch`)
- Test: `pkg/mobile/signed_write_test.go`

**Interfaces:**
- `Put`: signed → `Signed.PutSecret` with the unlocked signer; writes through `vaultops.Apply(Changes{Writes})`.
- `func (c *Client) GrantInfo(repoID, machineID string) (string, error)`: JSON `{"id", "hostname", "status", "needs_vouch": bool, "readmit": bool, "signing_fp", "public_key_fp", "pq_fp"}` for the app's confirmation (no unlock needed).
- `Grant(repoID, project, environment, machineID string) error` keeps its signature and refuses to vouch (members and pending members only; non-member → the S2 "not a member" text): old app code can never vouch by accident.
- `func (c *Client) GrantSigned(repoID, project, environment, machineID string, allowVouch bool) error`: `allowVouch` after the user confirmed `GrantInfo` (Review Focus 4). A removed machine is refused (re-admission is CLI-only in 25.4, Mac's call; the app shows the CLI command).
- `func (c *Client) Vouch(repoID, machineID string) error`: needs any unlocked environment of the repo (for the signer) else `errLocked`; writes `PrepareVouch` (pending members after an opt-in).
- `Rewrap`: signed → `Signed` wrap path with `CheckTarget`.
- [ ] **Step 1: Write the failing tests**: `TestPutSigned` (laptop verifies and reads the value after Push/pull), `TestPutSignedOneUnseal` (Unlock + three Puts → one `Unseal`), `TestGrantRefusesVouch`, `TestGrantSignedVouches`, `TestGrantSignedRefusesSwappedKey`, `TestGrantSignedRemovedRefused`, `TestVouchPendingMember`, `TestRewrapSigned`, `TestPutUnsignedUnchanged`.
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'PutSigned|GrantRefusesVouch|GrantSigned|VouchPending|RewrapSigned|PutUnsigned' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/repo.go pkg/mobile/access.go pkg/mobile/signedops.go pkg/mobile/signed_write_test.go
git commit -m "feat(mobile): signed put, grant with explicit vouch, vouch, rewrap"
```

### Task 7: Signed Revoke and rotation-pending

**Files:**
- Modify: `pkg/mobile/revoke.go` (`Revoke(repoID, project, environment, machineIDsJSON string, rotate bool) error`, `RotationPending(repoID, project, environment string) (string, error)`)
- Test: `pkg/mobile/signed_revoke_test.go`

**Interfaces:**
- `rotate=true`: `Signed.PrepareRevoke` (handover signed by the old env key, holders checked), `Apply`, keep the env unlocked with the new key and the same signer (as today). `rotate=false`: deletes the wraps and writes `rotation-pending/<env>.json` (`Signed.PendingWrite`, needs the unlocked master key: unchanged requirement). `RotationPending` reads the verified per-env file; JSON shape unchanged.
- [ ] **Step 1: Write the failing tests**: `TestRevokeSignedRotate` (laptop accepts the new key through the handover), `TestRevokeSignedNoRotatePending`, `TestRotationPendingSignedUnverifiedFile` (forged pending file → error, not an empty list), `TestRevokeUnsignedUnchanged` (existing `revoke_test.go` untouched).
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'RevokeSigned|RotationPendingSigned|RevokeUnsigned' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/revoke.go pkg/mobile/signed_revoke_test.go
git commit -m "feat(mobile): signed revoke with key handover and per-environment rotation-pending"
```

### Task 8: Sync with trust: opt-in seen, removals remembered, forged changes

**Files:**
- Modify: `pkg/mobile/git.go` (`syncPull(repoID string)`: after a successful pull of a signed vault, `Signed.Commit(trustPath)`; `vaultPath(p string)` recognises `members/`, `keyinfo/<env>.json`, `rotation-pending/<env>.json` for the summary), `pkg/mobile/syncsummary.go` (summary counts `members` changes as `machines`)
- Test: `pkg/mobile/signed_sync_test.go`

**Interfaces:**
- Pull that turns an unsigned repo into a signed one (opt-in) → `Sync` returns the confirm-first error after pulling (files are pulled; nothing is used until `TrustVault`); `VaultStatus.switched == true`; every unlocked key of the repo is dropped.
- Pull with a removal of a machine → remembered in the trust store (`trust.Store.Removals`) even if a later branch drops the file.
- Pull with a key change of an environment this device has unlocked → keys of that repo dropped (as `TestRemoteRotationDropsKey` does today), and a forked change → `ErrEnvFork` text from `Sync`.
- Forged files are pulled (git cannot refuse them) but never used: the next operation that needs one fails with its path.
- [ ] **Step 1: Write the failing tests**: `TestSyncPullsOptIn`, `TestSyncRemembersRemoval` (laptop removes machine X; phone syncs; laptop's history is rewritten without the record and accepted on the phone via S0 accept; X still refused), `TestSyncForgedSecretNotUsed`, `TestSyncEnvForkRefused`, `TestSyncSummarySignedPaths`, `TestSyncUnsignedUnchanged`.
- [ ] **Step 2: Run** `go test ./pkg/mobile/ -run 'SyncPullsOptIn|SyncRemembers|SyncForged|SyncEnvFork|SyncSummarySigned|SyncUnsigned' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/mobile/ -v` — expected: PASS (including S0's `TestSyncRefusesForcePush` and the existing sync tests).
- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/git.go pkg/mobile/syncsummary.go pkg/mobile/signed_sync_test.go
git commit -m "feat(mobile): sync updates the trust store; opt-in needs confirmation"
```

### Task 9: gomobile build check and ledger

**Files:**
- Modify: `docs/superpowers/notes/2026-12-rulings-and-ledger.md` (S4 done, hashes, exported API list for S5)

- [ ] **Step 1:** `go vet ./pkg/mobile/ && go test ./pkg/mobile/... ./pkg/core/...` — expected: PASS.
- [ ] **Step 2:** gomobile bind for both platforms (`scripts/ios-build.sh bind` → `mobile/ios/build/NvoltCore.xcframework`; `gomobile bind -target android -androidapi 33 -o ~/dev/work/out/nvoltcore.aar ./pkg/mobile` as in `mobile/android/app/build.gradle.kts`), only when no other job is using the Mac's simulators/emulators: circl must build for android arm64/x86_64 and ios arm64/simulator (pure-Go fallback where it has no assembly). Expected: both bindings build; the exported names `RunSignedVectors`, `AddRepoWithVault`, `VaultStatus`, `TrustVault`, `ListKeysStatus`, `GrantInfo`, `GrantSigned`, `Vouch` appear in the generated headers / classes.
- [ ] **Step 3: Commit**
```bash
git add docs/superpowers/notes/2026-12-rulings-and-ledger.md
git commit -m "docs: S4 apps' Go core for signed vaults; ledger"
```

---

## Mac's calls in this plan (reversible)

- New exported methods (`AddRepoWithVault`, `VaultStatus`, `TrustVault`, `ListKeysStatus`, `GrantInfo`, `GrantSigned`, `Vouch`) instead of changing existing signatures; old `Grant` never vouches.
- Signer kept per unlocked environment entry.
- Re-admission is CLI-only in 25.4 (the app shows `pqvolt machine grant <id> --readmit`).
- A pending member's device publishes its signing key inside `TrustVault`.

## What S4 leaves for S5

Screens and flows in both apps: QR add with vault ID, the trust sheet (first contact / switched), unverified markers, grant confirmation with vouch, Vouch action for pending machines, new error classifications, the app vector tests for `testdata/vectors/signed`, prompt-count checks on devices, the 25.4 device round.

## Open questions for the user

1. **Apps and the opt-in.** The apps cannot switch a vault to signed (as `vault policy` today: out of scope for the apps, ledger "app gaps"), but they can confirm a switch made elsewhere and vouch for pending machines. Keep it that way for 25.4?
