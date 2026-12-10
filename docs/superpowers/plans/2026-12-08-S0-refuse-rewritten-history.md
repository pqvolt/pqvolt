# S0: Refuse rewritten history — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** pqvolt's own clones (CLI global mode, the apps) refuse a remote branch that no longer contains what they already pulled (force push, reset, rewind), instead of silently following it.

**Architecture:** each clone keeps a high-water mark, a git ref `refs/pqvolt/remote-seen/<branch>` holding the last remote head it accepted. Every fetch is checked: the new remote head must be the mark or a descendant of it. On a refusal nothing is pulled and the mark stays, so retrying refuses again. An explicit accept step moves the mark, the same in the CLI and the apps (user: "I think cli and app should be the sme so if cli has vault accept-rewrite, then apps should allow the same"): CLI `pqvolt vault accept-rewrite`, apps a "Review rewrite" action on the error banner. Both show the commits that disappeared and the local changes that will be discarded, ask for confirmation, then follow the new history.

**Tech Stack:** Go; git CLI via `os/exec` (internal/git); go-git v5 (pkg/mobile).

**Spec:** `docs/superpowers/specs/2026-12-08-signed-vault-design.md`, section "Related change, done FIRST". Ledger: "User ruling (rewritten history): "3 sure"".

This is plan S0. Signing follows in plans S1–S5 (see "Next plans" at the end).

## Global Constraints

- Applies to pqvolt's own clones: CLI global (org) mode, and the apps' clones (org and project vaults; the apps run git for both). CLI project vaults are untouched (pqvolt runs no git there).
- The mark ref name is `refs/pqvolt/remote-seen/<branch short name>`, the same in the CLI and the apps.
- Error prefix `history rewritten` (Go sentinel `ErrHistoryRewritten` in internal/git, `errHistoryRewritten` in pkg/mobile). It must NOT wrap `errSyncConflict`: the apps offer "Discard local changes" for conflicts, and that must not become a one-tap way to accept a rewrite.
- Never force-push (unchanged).
- An existing clone without the mark initializes it from its remote-tracking ref as it was BEFORE the fetch (what it last saw), so existing installs are protected from the first run.
- CLI and apps behave the same: same check, same status content (branch, seen head, remote head, dropped commits, local unpushed changes), same accept semantics (refuses if the remote moved again since the status; discards local unpushed changes, which the confirmation names).
- A local commit ahead of an unchanged remote (crash between commit and push, `TestSyncSummaryLocalCommitAhead`) stays allowed: the rule compares remote with the mark, not with HEAD.

## Review Focus

1. Mark missing + rewrite already on the remote at the first run after upgrading: must refuse (mark from the pre-fetch tracking ref). Test in Task 1 and Task 3.
2. Refusal must be sticky: the fetch updates `refs/remotes/origin/<b>`, so a second sync must still refuse. Tests in Task 1 and Task 3.
3. A remote that only moved forward with several commits, including merge commits, must pass. Test in Task 1 (merge commit).
4. `DiscardLocal` on the phone must not bypass the check (it fetches and hard-resets today). Test in Task 3.
5. The push-race retry loop (`CommitAndPush` → `pullAndPush` → `Pull`) must refuse a rewrite that lands between attempts, and roll back like any other failure. Test in Task 1.

---

### Task 1: CLI fetch check and mark (internal/git)

**Files:**
- Create: `internal/git/rewrite.go`
- Modify: `internal/git/git.go:34-42` (`Pull`)
- Test: `internal/git/rewrite_test.go` (uses `newRaceFixture`, `run`, `out`, `write` from `pushrace_test.go` / `git_test.go`)

**Interfaces:**
- Produces:
  - `var ErrHistoryRewritten = errors.New("history rewritten")`
  - `func FetchChecked(repoPath string) (remoteHead string, err error)`: resolves the upstream (`git rev-parse --symbolic-full-name @{u}`, e.g. `refs/remotes/origin/main`), reads the mark (or, if missing, the upstream ref before fetching, and writes it as the mark), runs `git fetch -q`, then requires mark == new head or `git merge-base --is-ancestor <mark> <new>`. Returns the new remote head hash. Does not move the mark.
  - `func MarkSeen(repoPath, hash string) error` (`git update-ref refs/pqvolt/remote-seen/<branch> <hash>`)
  - `Pull(repoPath)` becomes: `FetchChecked`, then `git rebase -q <remoteHead>` (replaces `git pull --rebase`; same effect, but on exactly the checked commit), then `MarkSeen(remoteHead)`.
- Error text (exact):
  `history rewritten: the remote branch <branch> no longer contains commit <first 7 of mark> that this machine already pulled (force push or reset); nothing was pulled. If the rewrite was intended, review and accept it with 'pqvolt vault accept-rewrite'`

- [ ] **Step 1: Write the failing tests** in `internal/git/rewrite_test.go`:
  - `TestSafePullFastForwardMovesMark`: `f.otherPush` twice; `SafePull(f.a)` ok; `out(f.a, "rev-parse", "refs/pqvolt/remote-seen/main") == out(f.bare, "rev-parse", "HEAD")`.
  - `TestSafePullAcceptsMergeCommit`: b makes a branch, commits, merges it into main with `--no-ff`, pushes; `SafePull(f.a)` ok.
  - `TestSafePullRefusesForcePush`: `SafePull(f.a)` (mark set); in b: `commit --amend -m rewritten` of the seed commit, `push -q --force origin HEAD`; `err := SafePull(f.a)`: `errors.Is(err, ErrHistoryRewritten)`, `strings.HasPrefix(err.Error(), "history rewritten")`; a's `HEAD` unchanged; a second `SafePull(f.a)` returns `ErrHistoryRewritten` again.
  - `TestSafePullRefusesRewind`: `f.otherPush`; `SafePull(f.a)`; b `reset --hard HEAD~1`, `push --force`; `SafePull(f.a)` returns `ErrHistoryRewritten`.
  - `TestSafePullMarkFromExistingClone`: no `SafePull` before the rewrite (a has no mark ref); b force-pushes an amended seed; `SafePull(f.a)` returns `ErrHistoryRewritten`; `out(f.a, "rev-parse", "refs/pqvolt/remote-seen/main")` equals a's original `HEAD`.
  - `TestCommitAndPushRefusesRewrittenRemote`: `SafePull(f.a)`; b force-pushes an amended seed; a writes `app/prod/k2`; `CommitAndPush(f.a, "x", "app")` returns an error `errors.Is(err, ErrHistoryRewritten)`; `assertCleanAt(t, f.a, <a's HEAD before>)`-style check that the commit was rolled back (reuse `assertCleanAt` only if its semantics fit; otherwise assert `HEAD` unchanged and `git status --porcelain` shows `app/prod/k2` as untracked/modified as after other failures).

- [ ] **Step 2: Run them to verify they fail**
  Run: `go test ./internal/git -run 'TestSafePull|TestCommitAndPushRefuses' -v`
  Expected: the `Refuses`/`Mark` tests FAIL (no error, or `ErrHistoryRewritten` undefined — compile error first).

- [ ] **Step 3: Implement `rewrite.go` and change `Pull`** as in Interfaces. `rebase -q <hash>` keeps today's behaviour for local commits; the existing `rebaseInProgress`/abort handling in `pullAndPush` and `SafePull`'s conflict check stay unchanged. An empty remote (no upstream yet) keeps today's early return in `SafePull`/`pullAndPush` (they call `HasRemoteBranches` first).

- [ ] **Step 4: Run the package tests**
  Run: `go test ./internal/git/... -v`
  Expected: all PASS, including the existing push-race tests.

- [ ] **Step 5: Commit**
```bash
git add internal/git/rewrite.go internal/git/rewrite_test.go internal/git/git.go
git commit -m "fix(git): refuse a rewritten remote history (high-water mark ref)"
```

### Task 2: CLI `pqvolt vault accept-rewrite`

**Files:**
- Modify: `internal/git/rewrite.go`
- Create: `internal/cli/vault_accept_rewrite.go`
- Modify: `internal/cli/vault.go:406-408` (register the command)
- Test: `internal/git/rewrite_test.go`, `internal/cli/vault_accept_rewrite_test.go` (uses `newOrgUpgradeFixture`, `chdirProject`, `captureStdout`, `gitRun`, `runSync`)

**Interfaces:**
- Consumes: `FetchChecked`, `MarkSeen`, `ErrHistoryRewritten`, `HasUncommittedChanges`, `HasUnpushedCommits` (internal/git).
- Produces:
  - `type RewriteInfo struct { Rewritten bool; Branch, Seen, Remote string; Dropped []string; LocalChanges int }` (`Dropped`: `git log --format='%h %s' <Remote>..<Seen>`, the commits this machine had that the remote no longer has; `LocalChanges`: changed files in the worktree plus files in unpushed commits)
  - `func RewriteStatus(repoPath string) (RewriteInfo, error)`: fetch (unchecked), compare with the mark; no state change except the fetch.
  - `func AcceptRewrite(repoPath, expectRemote string) error`: refuses if the remote head is no longer `expectRemote` ("the remote moved again; run the command again"); else `git reset --hard <expectRemote>`, `git clean -fd`, and `MarkSeen(expectRemote)` (local unpushed changes are discarded, as in the apps).
  - CLI: `pqvolt vault accept-rewrite [--yes]`, `func runVaultAcceptRewrite(yes bool) error`. Global mode only; in a project vault: `project vaults follow your own git; there is nothing to accept`. Not rewritten: prints `history not rewritten; nothing to accept` and exits 0. Otherwise prints the branch, the seen and remote heads, the dropped commits and (if any) `N local changes not pushed will be discarded`, asks `Accept the rewritten history? [y/N]` (same prompt style as `confirmLocalAdopt`, internal/cli/sealed_seed.go:80) unless `--yes`, then `AcceptRewrite`.

- [ ] **Step 1: Write the failing tests**
  - git: `TestAcceptRewrite`: after a refused `SafePull` (force-pushed amended seed), `RewriteStatus(f.a)` has `len(Dropped) == 1` and `Dropped[0]` ends with `seed`; `AcceptRewrite(f.a, info.Remote)` ok; `HEAD == info.Remote`; `SafePull(f.a)` ok.
  - git: `TestAcceptRewriteStaleAndLocalChanges`: with an uncommitted file, `RewriteStatus(...).LocalChanges == 1`; `AcceptRewrite` with `expectRemote` = an old hash → error containing `moved again`, mark and file unchanged; with the right hash → ok and the file is gone.
  - cli: `TestVaultAcceptRewriteOrgVault`: fixture; a second clone of `bare` amends and force-pushes; `runSync(...)` returns an error with `errors.Is(err, git.ErrHistoryRewritten)`; `runVaultAcceptRewrite(true)` ok; `runSync(...)` ok.

- [ ] **Step 2: Run to verify they fail**
  Run: `go test ./internal/git ./internal/cli -run 'AcceptRewrite' -v`
  Expected: FAIL (undefined functions).

- [ ] **Step 3: Implement** `RewriteStatus`, `AcceptRewrite`, the command file and its registration next to `vaultVerifyCmd`.

- [ ] **Step 4: Run tests**
  Run: `go test ./internal/git/... ./internal/cli/... -run 'AcceptRewrite|Sync' -v`
  Expected: PASS.

- [ ] **Step 5: Commit**
```bash
git add internal/git/rewrite.go internal/git/rewrite_test.go internal/cli/vault_accept_rewrite.go internal/cli/vault_accept_rewrite_test.go internal/cli/vault.go
git commit -m "feat(cli): vault accept-rewrite for an intended history rewrite"
```

### Task 3: Apps' Go core (pkg/mobile)

**Files:**
- Create: `pkg/mobile/rewrite.go`
- Modify: `pkg/mobile/git.go:281-325` (`syncPull`), `pkg/mobile/git.go:57-90` (`DiscardLocal`)
- Test: `pkg/mobile/rewrite_test.go` (uses `setupOrg`, `newRemote`, `seedVault`, `laptop` from `mobile_test.go`; force pushes made with the `git` CLI on the bare dir `strings.TrimPrefix(e.url, "file://")`, as `TestPushRejectedKeepsChanges` does; call `skipFileRemotesOnWindows(t)`)

**Interfaces:**
- Produces:
  - `var errHistoryRewritten = errors.New("history rewritten")`
  - `func seenRef(g *gitRepo) plumbing.ReferenceName` → `refs/pqvolt/remote-seen/<g.branch.Short()>`
  - `func (c *Client) checkedFetch(g *gitRepo) (*object.Commit, error)`: same rule as Task 1 with go-git (`Storer.Reference`, `Storer.SetReference`, `(*object.Commit).IsAncestor`); returns the remote head commit (nil when the remote branch does not exist yet). Does not move the mark.
  - `func setSeen(g *gitRepo, h plumbing.Hash) error`
  - Exported for the apps (gomobile types):
    - `func (c *Client) RewriteStatus(repoID string) (string, error)`: JSON `{"rewritten": bool, "branch", "seen", "remote": <hex>, "dropped": ["<7 hex> <subject>", ...], "local_changes": int}`; subjects through `commitSubject`; same meaning as the CLI's `RewriteInfo`.
    - `func (c *Client) AcceptRewrite(repoID, expectRemote string) error`: same semantics as the CLI (refuse if moved again; hard reset + clean to the remote head; drop the repo's unlocked keys as `DiscardLocal` does; set the mark).
- `syncPull` calls `checkedFetch` instead of `fetch` and calls `setSeen(remC.Hash)` on every successful return (also when nothing was pulled). `DiscardLocal` likewise, `setSeen` after its reset.
- Error text (exact): `history rewritten: the remote branch <branch> no longer contains commit <first 7 of mark> that this device already pulled (force push or reset); nothing was pulled. If the rewrite was intended, tap Review rewrite.`

- [ ] **Step 1: Write the failing tests** in `pkg/mobile/rewrite_test.go`:
  - `TestSyncRefusesForcePush`: `setupOrg(t, true)`; laptop `Put` + `Push`; phone `Sync` ok; a CLI clone of the bare amends the last commit and force-pushes; phone `Sync` returns an error with `errors.Is(err, errHistoryRewritten)`, `!errors.Is(err, errSyncConflict)`, prefix `history rewritten`; a second `Sync` refuses again; the phone still reveals the laptop's value.
  - `TestSyncRefusesRewind`: as above but the clone does `reset --hard HEAD~1` + force push.
  - `TestSyncMarkFromExistingClone`: delete the phone's `refs/pqvolt/remote-seen/<branch>` ref before the rewrite; `Sync` still refuses.
  - `TestDiscardLocalRefusesRewrite`: after a force push, `DiscardLocal` returns `errHistoryRewritten` and the worktree is unchanged.
  - `TestRewriteStatusAndAccept`: after a refused `Sync`, `RewriteStatus` JSON has `rewritten: true`, one dropped entry, `local_changes` counting a phone `Put` made before; `AcceptRewrite(id, <old hash>)` → error containing `moved again`; `AcceptRewrite(id, remote)` ok; `Sync` ok; the phone's local `Put` is gone; the environment is locked again.
  - `TestSyncSummaryLocalCommitAhead` (existing) still passes unchanged.

- [ ] **Step 2: Run to verify they fail**
  Run: `go test ./pkg/mobile -run 'Refuses|MarkFrom|RewriteStatus' -v`
  Expected: FAIL.

- [ ] **Step 3: Implement** `rewrite.go` (check, mark, `RewriteStatus`, `AcceptRewrite`), wire the check into `syncPull` and `DiscardLocal`. The existing "unrelated histories" branch stays (a clone without any mark and unrelated histories).

- [ ] **Step 4: Run the package**
  Run: `go test ./pkg/mobile/... -v`
  Expected: all PASS (including `TestSyncConflict`, `TestSyncSummary*`, `TestRemoteRotationDropsKey`).

- [ ] **Step 5: Commit**
```bash
git add pkg/mobile/rewrite.go pkg/mobile/rewrite_test.go pkg/mobile/git.go
git commit -m "fix(mobile): refuse a rewritten remote history in the apps' clones"
```

### Task 4: iOS "Review rewrite"

**Files:**
- Modify: `mobile/ios/Nvolt/Client/VaultClient.swift` (protocol + `VaultErrorText.rewritten = "history rewritten"` + `struct RewriteInfo: Decodable`), `mobile/ios/Nvolt/Client/GoVaultClient.swift`, `mobile/ios/Nvolt/Client/FakeVaultClient.swift`, `mobile/ios/Nvolt/AppModel.swift` (`UIMessage.Kind.rewritten(repo:)`, `classify`, `UnavailableClient`), `mobile/ios/Nvolt/UI/MessageBanner.swift`
- Test: `mobile/ios/NvoltTests/RewriteTests.swift`

**Interfaces:**
- Consumes: Go `RewriteStatus`, `AcceptRewrite` (Task 3; gomobile names `rewriteStatus`, `acceptRewrite`).
- Produces: `VaultClient.rewriteStatus(_ repoID: String) async throws -> RewriteInfo`, `VaultClient.acceptRewrite(_ repoID: String, expectRemote: String) async throws`; `AppModel.pendingRewrite: (repo: String, info: RewriteInfo)?`, `AppModel.reviewRewrite(_ repo: String) async`, `AppModel.acceptRewrite() async`, `AppModel.cancelRewrite()`.
- UI: a `.rewritten` banner gets a "Review rewrite" button (`accessibilityIdentifier("reviewRewriteButton")`). It loads the status and shows a sheet: branch, the dropped commits, "N local changes not pushed will be discarded" when N > 0, and the buttons "Accept rewritten history" (destructive, `acceptRewriteButton`) and "Cancel". After accepting: repo reloaded, info banner `Now following the rewritten history of <branch>`. The fake client gets a seam to report a rewritten repo (`FakeVaultClient.rewrite(repoID:)`).

- [ ] **Step 1: Write the failing tests** (`RewriteTests`, fake client): a sync error with text `history rewritten: ...` classifies as `.rewritten(repo:)`, not `.conflict`; `reviewRewrite` fills `pendingRewrite` with the fake's dropped commits; `acceptRewrite` calls the client with the status' `remote`, clears `pendingRewrite`, shows the info message; `cancelRewrite` changes nothing.
- [ ] **Step 2: Run on the Mac:** `scripts/ios-build.sh test` — expected: the new tests FAIL.
- [ ] **Step 3: Implement** as in Interfaces.
- [ ] **Step 4: Run** `scripts/ios-build.sh test` — expected: PASS (all unit tests).
- [ ] **Step 5: Commit**
```bash
git add mobile/ios
git commit -m "feat(ios): review and accept a rewritten vault history"
```

### Task 5: Android "Review rewrite"

**Files:**
- Modify: `mobile/android/app/src/main/java/dev/vanlid/pqvolt/vault/VaultClient.kt` (interface, `const val REWRITTEN = "history rewritten"`, `data class RewriteInfo`, Go-backed implementation), `.../AppState.kt` (`UiMessage.Kind.REWRITTEN`, `classify`, `reviewRewrite`, `acceptRewrite`, `cancelRewrite`, `pendingRewrite`), `.../ui/Common.kt` (`MessageBanner` action + confirm dialog), `mobile/android/app/src/sharedTest/java/dev/vanlid/pqvolt/ui/Fakes.kt` (`FakeVaultClient`)
- Test: `mobile/android/app/src/test/java/dev/vanlid/pqvolt/ui/FlowsTest.kt` (new cases)

**Interfaces:**
- Consumes: Go `rewriteStatus`, `acceptRewrite` (Task 3).
- Produces: `VaultClient.rewriteStatus(repoId: String): RewriteInfo`, `VaultClient.acceptRewrite(repoId: String, expectRemote: String)`; same AppState flow and texts as iOS (Task 4): "Review rewrite", dialog with dropped commits and the discard count, "Accept rewritten history" / "Cancel", info `Now following the rewritten history of <branch>`.

- [ ] **Step 1: Write the failing tests** in `FlowsTest`: the same four cases as Task 4 Step 1.
- [ ] **Step 2: Run** `cd mobile/android && ./gradlew testDebugUnitTest --tests '*FlowsTest*'` — expected: FAIL.
- [ ] **Step 3: Implement** as in Interfaces.
- [ ] **Step 4: Run** `./gradlew testDebugUnitTest` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add mobile/android
git commit -m "feat(android): review and accept a rewritten vault history"
```

### Task 6: Docs and ledger

**Files:**
- Modify: `README.md` (command table next to `pqvolt vault verify`, line ~332: add `pqvolt vault accept-rewrite`; one paragraph: what a refusal means, when to accept, the apps' "Review rewrite")
- Modify: `docs/superpowers/notes/2026-12-rulings-and-ledger.md` (S0 done, with the commit hashes)

- [ ] **Step 1:** Write the README entry and paragraph.
- [ ] **Step 2:** Run `go test ./...` — expected: PASS (Windows-only and hardware tests skip as today).
- [ ] **Step 3: Commit**
```bash
git add README.md docs/superpowers/notes/2026-12-rulings-and-ledger.md
git commit -m "docs: refuse rewritten history, vault accept-rewrite, Review rewrite"
```

---

## Next plans (signed vaults; one plan each, written after S0 is reviewed)

Spec: `docs/superpowers/specs/2026-12-08-signed-vault-design.md`.

- **S1 core primitives (pkg/core):** hybrid signatures (Ed25519 + ML-DSA-65 via circl), signing seed self-wrapped with the hybrid wrap, environment keys from the master key, canonical signed content, key IDs derived from the key, test vectors in `testdata/vectors`.
- **S2 core vault model (pkg/core):** genesis/vouch/removal/re-admission records, signed file formats (machines, wraps, secrets with key ID + AAD, per-env keyinfo and rotation-pending), the local trust store, verification rules, marker bump.
- **S3 CLI:** `init` signed by default + `--unsigned`, `join` vault-ID confirmation, every write path signing, `vault policy --signed` opt-in with show-and-ask on other machines, `vault verify` + `--fix`.
- **S4 apps' Go core (pkg/mobile):** signing keys at `Unlock`, signed Put/Delete/Grant/Revoke/Join, QR link carries the vault ID, trust store in the app data dir.
- **S5 Android + iOS UI:** vault-ID confirmation, "unverified" states, new error texts; device rounds.
