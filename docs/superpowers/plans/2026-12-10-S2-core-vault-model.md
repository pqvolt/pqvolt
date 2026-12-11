# S2: Signed vaults, core vault model — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** the signed vault format and its rules in the Go core, shared by the CLI and both apps: signed machine files, membership records (genesis, vouch, removal, re-admission), signed wraps / secrets / per-environment keyinfo and rotation-pending / policy, the second fail-closed marker, the local trust store, and one verification path (`vaultops.Signed`) that every reader and writer goes through. Unsigned vaults keep using the existing code unchanged.

**Architecture:** new packages `pkg/core/members` (record schemas, membership resolution) and `pkg/core/trust` (per-vault local memory, pure Go, the caller passes the file path); new files in `pkg/core/model` (schemas, marker) and `pkg/core/vaultops` (type `Signed` wrapping the existing `Vault`). Signed mode is a separate type, not a flag on `Vault`, so every unsigned code path stays byte-for-byte as today and is easy to review. Writers return `[]SignedWrite` that `vaultops.Apply` writes with the existing two-phase staging (`Changes.Writes`). Nothing in `internal/cli` or `pkg/mobile` calls this yet (S3, S4).

**Tech Stack:** Go; S1 packages `pkg/core/sign`, `pkg/core/canon`, `pkg/core/signedfile`, `hybrid.WrapSigningSeed`; existing `pkg/core/vaultops`, `pkg/core/model`, `pkg/types`, `pkg/core/atomicfile`.

**Spec:** `docs/superpowers/specs/2026-12-08-signed-vault-design.md` sections 1–6, 8 (marker), 9. Ledger: "Finding + design in progress: signed vault changes (2026-12-08)" (rulings: throwaway root key; "yea any member seems fine"; re-admission "B"; approach "A"; per-environment key "yes"; repair from history; keyinfo/rotation-pending split), "25.3 on the Mac" item c (sign paths relative to the content root).

Depends on: S1 (merged). This is plan S2 of S1–S5.

## Global Constraints

- **Content root** = `filepath.Dir(v.MachinesDir)`: the org repo root, or the project vault's `.nvolt/.nvolt/` (CLI layout) or `.nvolt/` (pre-25.3 app layout; `pkg/mobile.projectRoot`). **Logical path** = path relative to the content root, `/`-separated (`signedfile.CheckPath`). Org vault files under a project include `<project>/`.
- Signed vault layout (org vault shown; a project vault has the same names without `<project>/`):

  | Logical path | Content | Signatures |
  |---|---|---|
  | `machines/<id>.json` | machine file + `signing` block | `sig` by `<id>` itself (self-signature) |
  | `machines/!requires-nvolt-hybrid.json` | existing hybrid marker | none (fixed content) |
  | `machines/!requires-pqvolt-signed.json` | new signed marker | none (fixed content) |
  | `members/genesis.json` | genesis | `root_sig` |
  | `members/vouch-<id>-<h16>.json` | vouch | `sigs[]` by a member |
  | `members/removal-<id>-<h16>.json` | removal | `sigs[]` by a member |
  | `members/readmit-<id>-<h16>.json` | re-admission | `sigs[]` by a member |
  | `policy.json` | policy, `signed: true` | `sig` by a member |
  | `<project>/wrapped_keys/<env>/<id>.json` | wrap, `version` 3 | `sig` member + `env_sig` |
  | `<project>/secrets/<env>/<KEY>.enc.json` | secret, `version` 3 | `sig` member + `env_sig` |
  | `<project>/keyinfo/<env>.json` | env key record | `sig` member + `env_sig` (+ `prev_env_sig` after a rotation) |
  | `<project>/rotation-pending/<env>.json` | pending removals of one env | `sig` member + `env_sig` |

  `<h16>` = the first 16 hex digits after `sha256:` of `signedfile.Hash(file)`; a record whose name does not match its hash is refused. Signed vaults have no `keyinfo.json` / `.rotation-pending.json` (spec 3a split).
- Mac's call: membership records live in `members/` next to `machines/` (never read by `ListMachines`; upstream lists only machines/, secrets/, wrapped_keys/). In signed org vaults the project names `members` and `machines` are refused (`invalid project "members"`).
- Backward compatibility:
  - Unsigned vaults (no `members/genesis.json`, no signed marker): every existing function behaves exactly as today. `vaultops.IsSigned(v)` is the only new check on those paths.
  - Signed vaults stop older writers: (1) the signed marker makes pqvolt rc2–1.0.25.3 fail in `ListMachines` (`machine file !requires-pqvolt-signed.json: invalid machine name "../../../machines/!requires-pqvolt-signed": must not contain '/', '\' or '..'; fix or remove that file`) and pre-rc2 builds / upstream fail on its non-PEM `public_key`, like the hybrid marker; (2) wraps are `version` 3, so every older build fails to get a master key (`unsupported wrapped key version 3 (upgrade pqvolt)`), which blocks push/pull/grant/rotate even if someone deletes the markers; (3) secrets are `version` 3 (`unsupported secret version: 3`). Anything an older build still manages to write (an unsigned machine file, a deletion) is never used by 25.4 readers (section 6 of the spec: unsigned files fail verification).
  - `model.ParseWrapped` returns an error for `version` 3 (`wrapped key version 3 is a signed-vault wrap: open it through the signed vault`), so no unsigned code path ever uses a v3 wrap unverified.
- Error texts (exact; prefix `signed vault: ` so the apps classify them; sentinel errors in `vaultops`, all wrapping `ErrUnverified` except the two trust ones):
  - `signed vault: <path>: not signed`
  - `signed vault: <path>: signature does not verify (<ed25519|ml-dsa-65>)`
  - `signed vault: <path>: signer <id> is not a member`
  - `signed vault: <path>: signer <id> was removed (removal <h12>) and this file is not listed in that removal`
  - `signed vault: <path>: <id> may not sign this file`
  - `signed vault: <path>: environment signature missing or wrong for <label>`
  - `signed vault: <path>: record name does not match its content`
  - `signed vault: machine <id> is not a member: ask a member to grant it (the first grant vouches for it)`
  - `signed vault: machine <id> is pending: a member must vouch for its signing key first (pqvolt machine vouch <id>)`
  - `signed vault: machine <id> changed its key without a change signed by its previous key` (`ErrKeyChanged`)
  - `signed vault: machine <id> was removed (removal <h12>): re-admit it to grant it again`
  - `signed vault: environment <label> changed its key without a handover from the previous key` (`ErrEnvFork`)
  - `signed vault: environment <label> already exists on this machine with another key; refusing a re-created environment` (`ErrEnvFork`)
  - `signed vault: secret <KEY> in <label> is encrypted with an older key (<id8>, current <id8>): run 'pqvolt vault verify --fix' on a machine that held the old key` (`ErrStaleKey`)
  - `signed vault: vault ID mismatch: this machine trusts <short pinned>, the vault is <short found>` (`ErrVaultIDMismatch`, does not wrap `ErrUnverified`)
  - `signed vault: <location> was trusted as signed vault <short> but has no genesis or signed marker; refusing to treat it as unsigned` (`ErrDowngrade`)
  - `signed vault: not trusted yet: confirm vault ID <short>` (`ErrNotPinned`; S3/S4 turn it into the first-contact prompt)
  - `<label>` is `<project>/<env>`, or `<env>` in a project vault.
- Times in files (`created_at`, `rotated_at`, `removed_at`) are informative only; nothing orders by time (spec 4).
- Writers never write a file they could not verify afterwards: every writer runs the verification of Task 8 on its output in memory before returning it (tests assert this).

## Review Focus

1. Membership resolution (Task 4) is deterministic and identical on every client: record order, removal/re-admission matching, keep lists, two keys vouched for one ID, the mutual-removal case. Tests `TestResolve*`.
2. Key swap during grant/rewrap/rotate is refused: the target's machine file must be self-signed by its member key and its classical/pq fingerprints must match the member entry and the trust store (`TestGrantRefusesSwappedKey`, `TestRotateRefusesSwappedKey`).
3. Environment key continuity: re-creation and forks refused, older branch accepted (`TestEnvChain*`). A member without access to an environment cannot replace it (`TestMemberWithoutAccessCannotReplaceEnv`).
4. A removed key never comes back through a replayed vouch, an old branch or a deleted removal record (trust store memory) (`TestRemovedVouchReplayRefused`, `TestRemovalRememberedAfterFileDeleted`).
5. Secret AAD binds project, environment, key name and key ID: a ciphertext copied to another key/env/project fails even with a valid-looking signature (`TestSecretAADBinds`).
6. No downgrade: a pinned signed location without genesis is refused; deleting the signed marker alone does not turn a signed vault unsigned (`IsSigned` = genesis OR marker) (`TestDowngradeRefused`).
7. The throwaway root private key and seed never leave `InitSigned` / `OptIn` and are wiped (`TestInitWipesRoot`, code review).
8. Opt-in pending members (Task 13) cannot sign anything until vouched (see Open questions 1).

---

### Task 1: Machine signing block and self-signed machine files

**Files:**
- Modify: `pkg/types/types.go` (`MachineInfo` gains `Signing *SigningInfo `json:"signing,omitempty"``)
- Create: `pkg/types/signing.go`
- Create: `pkg/core/members/machine.go`
- Test: `pkg/core/members/machine_test.go`

**Interfaces:**
- Produces (`pkg/types`, no new imports):
  - `type SigningPublic struct { Ed25519 string `json:"ed25519"`; MLDSA65 string `json:"mldsa65"` }`
  - `type SealedCT struct { Alg string `json:"alg"`; PublicKeyFingerprint string `json:"public_key_fingerprint"`; CT string `json:"ct"` }`
  - `type WrappedSigningSeed struct { Scheme string `json:"scheme"`; Classical SealedCT `json:"classical"`; PQ SealedCT `json:"pq"`; Nonce string `json:"nonce"`; Wrapped string `json:"wrapped"` }` (scheme `hybrid-v1`)
  - `type SigningInfo struct { V int `json:"v"`; Public SigningPublic `json:"public"`; Fingerprint string `json:"fingerprint"`; WrappedSeed *WrappedSigningSeed `json:"wrapped_seed,omitempty"` }`
- Produces (`pkg/core/members`):
  - `func NewSigningInfo(m *types.MachineInfo, seed []byte) (*types.SigningInfo, error)`: needs `m.PQ`; derives the key (`sign.NewKeyFromSeed`), wraps the seed (`hybrid.WrapSigningSeed` to the machine's classical + pq public keys).
  - `func OpenSigningSeed(m *types.MachineInfo, ck hybrid.ClassicalKey, pq hybrid.PQKey) (*sign.PrivateKey, error)`: unwraps `m.Signing.WrappedSeed`, derives, checks the derived public key equals `m.Signing.Public` (`members: signing seed does not match the published signing key`).
  - `func SignMachineFile(data []byte, id string, k *sign.PrivateKey, vaultID string) ([]byte, error)` (role member, path `machines/<id>.json`, signer `<id>`).
  - `func VerifyMachineFile(data []byte, id, vaultID string) (*types.MachineInfo, sign.PublicKey, error)`: parses, requires `signing`, `signing.fingerprint == Public.Fingerprint()`, signer `== id == m.ID`, signature by `signing.public`; the wrapped seed's classical/pq fingerprints must equal the file's `fingerprint` / `pq.fingerprint` (else `members: machines/<id>.json: wrapped signing seed is for other keys`).
- Example `machines/mac-mini-AbC1234.json` (signed vault; base64 shortened):
```json
{
  "created_at": "2026-12-10T10:00:00Z",
  "description": "Machine: mac-mini",
  "fingerprint": "SHA256:AbC1234...",
  "hostname": "mac-mini",
  "id": "mac-mini-AbC1234",
  "key_type": "p256",
  "pq": {"alg": "ml-kem-768", "fingerprint": "SHA256:...", "public_key": "...", "sealer": "keychain"},
  "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----\n",
  "signing": {
    "fingerprint": "SHA256:...",
    "public": {"ed25519": "...", "mldsa65": "..."},
    "v": 1,
    "wrapped_seed": {"classical": {"alg": "p256-ecdh", "ct": "...", "public_key_fingerprint": "SHA256:AbC1234..."}, "nonce": "...", "pq": {"alg": "ml-kem-768", "ct": "...", "public_key_fingerprint": "SHA256:..."}, "scheme": "hybrid-v1", "wrapped": "..."}
  },
  "sig": {"ed25519": "...", "mldsa65": "...", "signer": "mac-mini-AbC1234"}
}
```
  Unknown fields (e.g. a future block, `key_source`) are covered by the signature (canonical content = everything but signature members); any writer that changes a machine file re-signs it (S3 `PublishMachinePQ`).

- [ ] **Step 1: Write the failing tests** in `machine_test.go`: `TestSigningInfoRoundTrip` (P-256 + ML-KEM software keys, `OpenSigningSeed` gives the same public key), `TestSigningInfoNeedsPQ`, `TestVerifyMachineFileSelfSigned`, `TestVerifyMachineFileRejectsOtherSigner` (signed by another machine's key), `TestVerifyMachineFileRejectsSwappedPublicKey` (change `public_key` after signing → signature fails), `TestVerifyMachineFileRejectsStaleSeedWrap`, `TestMachineInfoJSONUnchangedWithoutSigning` (a MachineInfo without `Signing` marshals byte-identically to today: upstream compatibility).
- [ ] **Step 2: Run** `go test ./pkg/core/members/ ./pkg/types/ -v` — expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/members/ ./pkg/types/ ./pkg/core/vaultops/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/types pkg/core/members
git commit -m "feat(core): machine signing block and self-signed machine files"
```

### Task 2: Signed marker, version-3 wrap guard, ListMachines

**Files:**
- Modify: `pkg/core/model/model.go` (add constants/functions below; `ParseWrapped` case 3)
- Modify: `pkg/core/vaultops/machines.go` (`ListMachines` and `AddMachine` skip/refuse the signed marker like the hybrid one; new `EnsureSignedMarker`)
- Test: `pkg/core/model/model_test.go`, `pkg/core/vaultops/signedmarker_test.go`

**Interfaces:**
- Produces:
  - `const SignedMarkerFileName = "!requires-pqvolt-signed.json"`
  - `const SignedMarkerMessage = "This vault uses signed changes. Upgrade to pqvolt 1.0.25.4 or later (github.com/pqvolt/pqvolt) to write to it."`
  - `func SignedMarkerContent(projectVault bool) []byte`: same construction as `MarkerContent` (machine-shaped JSON, `id` = `../../../machines/!requires-pqvolt-signed` (org) or `../../machines/!requires-pqvolt-signed` (project), `hostname` `UPGRADE-PQVOLT-signed-vault`, PEM type `PQVOLT SIGNED VAULT - UPGRADE PQVOLT`).
  - `func IsSignedMarker(filename string) bool`; `func IsAnyMarker(filename string) bool` (hybrid or signed).
  - `ParseWrapped`: `case 3:` returns `nil, nil, errors.New("wrapped key version 3 is a signed-vault wrap: open it through the signed vault")`.
  - `Policy` gains `Signed bool `json:"signed,omitempty"`` (unsigned policies marshal unchanged).
  - `func EnsureSignedMarker(machinesDir string) error` (vaultops; writes both markers, hybrid first).

- [ ] **Step 1: Write the failing tests**: `TestSignedMarkerFailsClosedForOldBuilds` (decode as `types.MachineInfo`: `machineid.Validate(m.ID)` errors, `pem.Decode` type is not `PUBLIC KEY`, file name sorts after `!requires-nvolt-hybrid.json` and before any machine ID), `TestSignedMarkerProjectAndOrgIDs`, `TestParseWrappedRefusesV3`, `TestListMachinesSkipsSignedMarker`, `TestAddMachineRefusesSignedMarkerName`, `TestPolicyWithoutSignedUnchanged`.
- [ ] **Step 2: Run** `go test ./pkg/core/model/ ./pkg/core/vaultops/ -run 'SignedMarker|V3|Policy' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/... -v` — expected: PASS (all existing vaultops tests unchanged).
- [ ] **Step 5: Commit**
```bash
git add pkg/core/model pkg/core/vaultops/machines.go pkg/core/vaultops/signedmarker_test.go
git commit -m "feat(core/model): signed-vault marker and version-3 wrap guard"
```

### Task 3: Membership record schemas

**Files:**
- Create: `pkg/core/members/records.go`
- Test: `pkg/core/members/records_test.go`

**Interfaces:**
- Produces:
  - `const Dir = "members"`, `const GenesisFile = "genesis.json"`, `const Format = "pqvolt-signed/1"`
  - `type Member struct { MachineID string `json:"machine_id"`; Signing *types.SigningPublic `json:"signing"`; PublicKeyFP string `json:"public_key_fp"`; PQFP string `json:"pq_fp"` }` (`Signing` null = pending member, Task 13)
  - `type Genesis struct { Type string `json:"type"` /* "genesis" */; V int `json:"v"`; Format string `json:"format"`; Layout string `json:"layout"` /* "org"|"project" */; Root types.SigningPublic `json:"root"`; Members []Member `json:"members"`; CreatedAt time.Time `json:"created_at"` }`
  - `type Vouch struct { Type "vouch"; V int; Member Member `json:"member"`; CreatedAt time.Time }`
  - `type Removal struct { Type "removal"; V int; Member Member `json:"member"`; Access []string `json:"access"` /* labels the machine had a wrap for */; Keep []Kept `json:"keep"`; CreatedAt time.Time }`, `type Kept struct { Path string `json:"path"`; Hash string `json:"hash"` /* signedfile.FileHash */ }`
  - `type Readmit struct { Type "readmit"; V int; Member Member `json:"member"`; Removal string `json:"removal"` /* signedfile.Hash of the removal record */; CreatedAt time.Time }`
  - `func BuildGenesis(g Genesis, root *sign.PrivateKey) (data []byte, vaultID string, err error)` (signs `root_sig` with path `members/genesis.json` and `vaultID = sign.VaultID(root.Public())`).
  - `func BuildRecord(rec any, vaultID string, by string, k *sign.PrivateKey) (name string, data []byte, err error)` → name `<type>-<machine_id>-<h16>.json`.
  - `func AddSignature(data []byte, name, vaultID, by string, k *sign.PrivateKey) ([]byte, error)` (second signature; format ready for a later two-signature rule, spec 4).
  - `func ParseRecord(name string, data []byte) (any, error)`: strict (`DisallowUnknownFields` on the record content, unknown `type` refused, name/hash match, `v == 1`).
- Example `members/removal-old-phone-Xy12abc-3f9a0c1d2b4e5f60.json`:
```json
{
  "access": ["app/prod", "app/staging"],
  "created_at": "2026-12-10T11:00:00Z",
  "keep": [{"hash": "sha256:9c1e...", "path": "app/secrets/prod/API_KEY.enc.json"}, {"hash": "sha256:41aa...", "path": "members/vouch-ci-Qw34rty-77aa01c2d3e4f5a6.json"}],
  "member": {"machine_id": "old-phone-Xy12abc", "pq_fp": "SHA256:...", "public_key_fp": "SHA256:Xy12abc...", "signing": {"ed25519": "...", "mldsa65": "..."}},
  "type": "removal",
  "v": 1,
  "sigs": [{"ed25519": "...", "mldsa65": "...", "signer": "mac-mini-AbC1234"}]
}
```
  Mac's call: records carry the full signing public keys (not only fingerprints), so membership never depends on machine files, which a removal deletes.

- [ ] **Step 1: Write the failing tests**: `TestGenesisVaultID` (vault ID from root keys; `root_sig` verifies with `signedfile.Verify(..., RoleRoot, id, "members/genesis.json", root)`), `TestRecordNameMatchesHash`, `TestParseRecordRejectsRenamed`, `TestParseRecordRejectsUnknownField`, `TestAddSecondSignatureKeepsHash`.
- [ ] **Step 2: Run** `go test ./pkg/core/members/ -run 'Genesis|Record|Second' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/members/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/members/records.go pkg/core/members/records_test.go
git commit -m "feat(core/members): genesis, vouch, removal and re-admission records"
```

### Task 4: Membership resolution

**Files:**
- Create: `pkg/core/members/resolve.go`
- Test: `pkg/core/members/resolve_test.go`

**Interfaces:**
- Produces:
  - `type Status string` = `member` | `pending` | `removed` | `unknown`
  - `type KeyEntry struct { Member Member; Via string /* "genesis" or record hash */; Removed []string /* removal hashes not yet re-admitted */ }`
  - `type State struct { VaultID string; Layout string; Machines map[string]*KeyEntry; Removals map[string]*Removal /* by hash */; Ignored []Problem }`
  - `type Problem struct { Path, Reason string }`
  - `type RememberedRemoval struct { MachineID, SigningFP string }`
  - `func Resolve(root string, pinned string, remembered map[string]RememberedRemoval) (*State, error)`: reads `<root>/members/`.
  - `func (s *State) StatusOf(id string) Status`, `func (s *State) KeyOf(id string) (sign.PublicKey, bool)` (current signing key of a member)
  - `func (s *State) SignerOK(id string, fileHash, path string) error`: may `id`'s key sign a file with this path/hash (member; or removed and `{path, hash}` is in that removal's `keep`).
- Rules (exact, in this order):
  1. Exactly one `members/genesis.json`; `root_sig` verifies under `sign.VaultID(root)`; that ID equals `pinned` (if `pinned != ""`, else `ErrNotPinned` is returned with the found ID by the caller in vaultops). Genesis members are key entries (`Via: "genesis"`).
  2. Records are parsed (Task 3); invalid ones go to `Ignored` with the reason, never fail the whole vault.
  3. Fixpoint, records sorted by record hash: repeat until nothing changes: a record not yet accepted is accepted if one of its `sigs` is by a machine whose current key entry passes `SignerOK` for that record and verifies. Effects: vouch → new key entry, unless the machine ID has an outstanding removal (then `Ignored`: `vouch for removed machine <id>: re-admission needed`); removal → marks the matching key entry (`machine_id` + signing key) removed; readmit → only if `removal` is the hash of an accepted removal of that machine ID: clears that removal and installs `member` as the key entry.
  4. After the fixpoint every accepted record's signer is re-checked against the final state; records that now fail are dropped and the fixpoint reruns (terminates: records only leave).
  5. `remembered` removals (trust store) count as accepted removals even if their file is gone (goal 3); only a readmit referencing that hash clears them.
  6. Two current keys for one machine ID (two vouches, different keys) → the ID is `unknown` and a `Problem` is recorded (fail closed).
  7. Mac's call (see Open questions 2): a removal signed by a machine that is itself removed counts only if the removing record is in that machine's removal `keep` list; two members removing each other on parallel branches are resolved by the fixpoint order (lower record hash first), so exactly one removal wins and the other is reported in `Ignored` as `removal by removed machine <id> ignored`.
     **Replaced after the 25.4 review (A1, A5):** removals are decided before vouches and readmits (`pkg/core/members/removals.go`). A removal Q *hits* a removal R when R's signer key is the key Q removes (R not in Q's keep list) or R's signer key is no longer reachable from genesis once the vouches/readmits signed by Q's key and not kept by Q are cut. Q defeats R when Q hits R and R does not hit Q; remembered removals defeat every removal they hit (except remembered ones). A removal counts unless defeated by a counting removal (grounded labelling, cycles count), and its signer must be able to sign it once all other counting removals apply except the ones it hits. Results: a removed key never creates valid membership again (its self-removal, keep list included, and its vouches are cut by its removal, whatever the record-hash order); two members removing each other both count (no record hash to grind); a machine that remembered one removal first keeps that remover.

- [ ] **Step 1: Write the failing tests** (helpers build a vault dir with software keys):
  - `TestResolveGenesisOnly`, `TestResolveVouchChain` (A genesis vouches B, B vouches C, files in reverse hash order → all members), `TestResolveVouchByNonMemberIgnored`,
  - `TestResolveRemoval`, `TestRemovedVouchReplayRefused` (old vouch for the removed key copied back under a new name → ignored; same name → still removed), `TestResolveReadmitNeedsRemovalHash` (readmit with a made-up hash ignored), `TestResolveReadmitNewKeys`,
  - `TestResolveKeepList` (file signed by a removed key valid only if listed; a later file by that key refused), `TestRemovalRememberedAfterFileDeleted`,
  - `TestResolveTwoKeysForOneID` (fail closed), `TestResolveMutualRemovalDeterministic` (same result for both directory orders; exactly one removed),
  - `TestResolveWrongVaultID` (pinned differs).
- [ ] **Step 2: Run** `go test ./pkg/core/members/ -run Resolve -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/members/ -v -count=3` — expected: PASS (count 3: no map-order flakiness).
- [ ] **Step 5: Commit**
```bash
git add pkg/core/members/resolve.go pkg/core/members/resolve_test.go
git commit -m "feat(core/members): deterministic membership resolution"
```

### Task 5: Trust store

**Files:**
- Create: `pkg/core/trust/trust.go`
- Test: `pkg/core/trust/trust_test.go`

**Interfaces:**
- Produces:
  - `type Store struct { V int `json:"v"`; Location string `json:"location"`; VaultID string `json:"vault_id"`; Machines map[string]Known `json:"machines"`; Removals map[string]members.RememberedRemoval `json:"removals"`; Envs map[string][]string `json:"envs"` }`; `type Known struct { SigningFP, PublicKeyFP, PQFP string }` (JSON `signing_fp`, `public_key_fp`, `pq_fp`)
  - `func LocationKey(remoteURL, sub, absPath string) string`: Mac's call (spec 5): `remote:<host>/<owner>/<repo>` from the remote URL (lowercase host, `.git` and trailing `/` stripped, `https://`, `ssh://git@` and `git@host:` forms equal), plus `#<sub>` for a project vault (`#.nvolt`); `path:<abs path>` when there is no remote.
  - `func FileName(location string) string` = first 32 hex of SHA-256(location) + `.json`
  - `func Load(path string) (*Store, error)` (absent file → empty store with `V: 1`), `func (s *Store) Save(path string) error` (`atomicfile.Write`, 0600 / dir 0700)
  - `func (s *Store) Pinned() string`, `func (s *Store) Pin(vaultID string) error` (refuses changing a set ID: `ErrVaultIDMismatch`)
  - `func (s *Store) CheckMachines(st *members.State, files map[string]*types.MachineInfo) (changed bool, err error)`: per member: unknown ID → learn; same signing fp → learn new classical/pq fps (the machine file is self-signed by that key, Task 1); different signing fp → allowed only when the state's entry came from a readmit (`Via` is a readmit hash), else `ErrKeyChanged`. Every accepted removal is remembered.
  - `func (s *Store) CheckEnv(label string, chain []string) (changed bool, err error)`: `chain` = env public key fingerprints oldest → current (Task 6). Stored empty → learn. Stored is a prefix of `chain` → learn (newer). `chain` is a prefix of stored → accept unchanged (older branch). Otherwise `ErrEnvFork`.
- Example `~/.nvolt/trust/3f9a…json`:
```json
{
  "envs": {"app/prod": ["SHA256:k1...", "SHA256:k2..."]},
  "location": "remote:github.com/acme/vault",
  "machines": {"mac-mini-AbC1234": {"pq_fp": "SHA256:...", "public_key_fp": "SHA256:AbC1234...", "signing_fp": "SHA256:..."}},
  "removals": {"sha256:3f9a0c1d...": {"MachineID": "old-phone-Xy12abc", "SigningFP": "SHA256:..."}},
  "v": 1,
  "vault_id": "pqv1-..."
}
```
- [ ] **Step 1: Write the failing tests**: `TestLocationKeyForms` (https, `.git`, trailing slash, `git@github.com:acme/vault.git`, `ssh://git@github.com/acme/vault` all equal; project `#.nvolt`; no remote → `path:`), `TestPinRefusesOtherID`, `TestCheckMachinesKeyChangeRefused`, `TestCheckMachinesReadmitAllowsNewKey`, `TestCheckMachinesLearnsUpgrade`, `TestEnvChainNewer`, `TestEnvChainOlderBranch`, `TestEnvChainFork`, `TestEnvChainRecreateRefused` (stored `[k1]`, file `[k9]`), `TestSaveLoadRoundTripPerms` (0600; skip perms on Windows).
- [ ] **Step 2: Run** `go test ./pkg/core/trust/ -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/trust/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/trust
git commit -m "feat(core/trust): per-vault trust store (vault ID, key continuity, removals, env chains)"
```

### Task 6: Per-environment keyinfo and rotation-pending

**Files:**
- Create: `pkg/core/model/signed.go` (schemas below)
- Create: `pkg/core/vaultops/signed_envfiles.go`
- Test: `pkg/core/vaultops/signed_envfiles_test.go`

**Interfaces:**
- Produces (`model`):
  - `type EnvKeyRef struct { KeyID string `json:"key_id"`; EnvPublic types.SigningPublic `json:"env_public"` }`
  - `type EnvKeyInfo struct { V int `json:"v"`; Project string `json:"project"`; Env string `json:"env"`; KeyID string `json:"key_id"`; EnvPublic types.SigningPublic `json:"env_public"`; Prev *EnvKeyRef `json:"prev,omitempty"`; History []EnvKeyRef `json:"history,omitempty"`; RotatedBy string `json:"rotated_by"`; RotatedAt time.Time `json:"rotated_at"` }`. `History` = every earlier key, oldest first; `Prev` = its last entry. Mac's call: keep the earlier env public keys in the current keyinfo so secrets and wraps signed under an older key (the merge case of spec 9) still verify and can be reported as stale instead of "forged".
  - `type EnvPending struct { V int `json:"v"`; Project string; Env string; Removed []PendingEntry `json:"removed"` }`, `type PendingEntry struct { MachineID string `json:"machine_id"`; RemovedAt time.Time `json:"removed_at"`; RemovedBy string `json:"removed_by"` }`
  - `const KeyInfoDir = "keyinfo"`, `const PendingDir = "rotation-pending"`
- Produces (`vaultops`):
  - `func (s *Signed) keyInfoPath(env string) string`, `pendingPath(env)`
  - `func BuildKeyInfo(project, env string, mk []byte, prev *model.EnvKeyInfo, prevMK []byte, by Signer, vaultID, path string) ([]byte, error)`: signs `sig` (member), `env_sig` (key from `mk`), and for a rotation `prev_env_sig` (key from `prevMK`); `History = prev.History + {prev.KeyID, prev.EnvPublic}`.
  - `func (s *Signed) EnvState(env string) (*EnvState, error)`: reads and verifies `keyinfo/<env>.json` (member sig by an allowed signer; `env_sig` by its own `env_public`; if `prev` set, `prev_env_sig` by `prev.env_public` and `prev == last(history)`; `project`/`env` fields equal the path's), then `Trust.CheckEnv(label, fps(history) + fp(current))`.
  - `type EnvState struct { Label, KeyID string; Public sign.PublicKey; Older map[string]sign.PublicKey /* key ID → env public */ }`
  - `func (s *Signed) RotationPending(env string) ([]model.PendingEntry, error)` (verified; absent = none)
- Example `app/keyinfo/prod.json` after one rotation:
```json
{
  "env": "prod",
  "env_public": {"ed25519": "...", "mldsa65": "..."},
  "history": [{"env_public": {"ed25519": "...", "mldsa65": "..."}, "key_id": "5d0c...e1"}],
  "key_id": "a41f...9b",
  "prev": {"env_public": {"ed25519": "...", "mldsa65": "..."}, "key_id": "5d0c...e1"},
  "project": "app",
  "rotated_at": "2026-12-10T12:00:00Z",
  "rotated_by": "mac-mini-AbC1234",
  "v": 1,
  "sig": {"ed25519": "...", "mldsa65": "...", "signer": "mac-mini-AbC1234"},
  "env_sig": {"ed25519": "...", "mldsa65": "..."},
  "prev_env_sig": {"ed25519": "...", "mldsa65": "..."}
}
```
- [ ] **Step 1: Write the failing tests**: `TestKeyInfoCreateVerifies`, `TestKeyInfoRotationNeedsPrevSig` (missing/forged `prev_env_sig` → `ErrUnverified`), `TestKeyInfoPathBinding` (file for `prod` copied to `staging` fails), `TestMemberWithoutAccessCannotReplaceEnv` (a member signs a new keyinfo with a fresh key and no `prev` → refused by a machine whose trust store knows the env: `ErrEnvFork`), `TestEnvChainOlderBranchAccepted`, `TestPendingVerifies`.
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run 'KeyInfo|EnvChain|Pending|MemberWithoutAccess' -v` — expected: FAIL.
- [ ] **Step 3: Implement** (uses `Signed` from Task 8; write Task 8's type skeleton first if needed, or order Task 8 before Task 6 when executing).
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/model/signed.go pkg/core/vaultops/signed_envfiles.go pkg/core/vaultops/signed_envfiles_test.go
git commit -m "feat(core): per-environment keyinfo with key handover, signed rotation-pending"
```

### Task 7: Signed secrets (key ID + AAD)

**Files:**
- Modify: `pkg/core/model/signed.go` (`SecretV3`)
- Create: `pkg/core/vaultops/signed_secret.go`
- Test: `pkg/core/vaultops/signed_secret_test.go`

**Interfaces:**
- Produces:
  - `type SecretV3 struct { Version int `json:"version"` /* 3 */; KeyID string `json:"key_id"`; Data string `json:"data"` /* b64 ct||tag */; Nonce string `json:"nonce"` }`
  - `func secretAAD(project, env, key, keyID string) []byte` = `"pqvolt/secret/v1" || lp16(project) || lp16(env) || lp16(key) || lp16(keyID)`
  - `func SealSecretV3(mk []byte, project, env, key, value string) ([]byte, error)` (AES-256-GCM, random 12-byte nonce, `key_id = sign.MasterKeyID(mk)`)
  - `func OpenSecretV3(data, mk []byte, project, env, key string) (string, error)`: refuses `key_id != MasterKeyID(mk)` with `ErrStaleKey` before decrypting.
  - `func (s *Signed) PutSecret(env, key, value string, mk []byte, by Signer) (SignedWrite, error)` (signs `sig` + `env_sig`, verifies own output)
  - `func (s *Signed) RevealSecret(env, key string, mk []byte) (string, error)` (verifies the file first: member sig + `env_sig` by the env key of the secret's `key_id` (current or `Older`); stale → `ErrStaleKey` text from Global Constraints)
- [ ] **Step 1: Write the failing tests**: `TestSecretV3RoundTrip`, `TestSecretAADBinds` (open with another project / env / key name → error; signature re-made by a member over the moved file still fails to decrypt), `TestSecretSwapBetweenKeysRefused` (copy `A.enc.json` to `B.enc.json` → path binding fails), `TestRevealStaleKey` (secret sealed + env-signed under K1 while keyinfo is K2 with K1 in history → `ErrStaleKey`, message names both IDs), `TestSecretNeedsEnvSig` (member-only signature → refused).
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run 'Secret|Reveal' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/model/signed.go pkg/core/vaultops/signed_secret.go pkg/core/vaultops/signed_secret_test.go
git commit -m "feat(core): signed secrets with master-key ID and AAD binding project, env and key"
```

### Task 8: `vaultops.Signed`: open and verify any file

**Files:**
- Create: `pkg/core/vaultops/signed.go`
- Test: `pkg/core/vaultops/signed_test.go` (fixture helper `newSignedFixture(t, layout)` in `signed_fixture_test.go`: two software machines A (P-256) and B (RSA), both with pq + signing, one env, one secret)

**Interfaces:**
- Produces:
  - `type Signer struct { MachineID string; Key *sign.PrivateKey }`
  - `type SignedWrite struct { Path string; Data []byte; Remove bool }` and `Changes.Writes []SignedWrite` (written in phase 2 after secrets and wraps, before deletions; restored on failure like every other file)
  - `func IsSigned(v Vault) bool` = genesis exists OR signed marker exists
  - `type Signed struct { Vault; Root, VaultID string; Trust *trust.Store; State *members.State }`
  - `func OpenSigned(v Vault, tr *trust.Store) (*Signed, error)`: `tr.Pinned() == ""` → `ErrNotPinned` carrying the found ID (`type NotPinnedError struct { VaultID string; Members []members.Member }`, `Is(ErrNotPinned)`); marker without genesis → `signed vault: members/genesis.json missing`; pinned but not signed → `ErrDowngrade` (checked by the callers that know the location: `CheckNotDowngraded(v Vault, tr *trust.Store) error`).
  - `func (s *Signed) LogicalPath(abs string) (string, error)`
  - `func (s *Signed) VerifyFile(abs string) error`: dispatch by logical path per the table in Global Constraints, using `State.SignerOK`, `EnvState`, and the machine file rules (Task 1). Markers: the exact `MarkerContent`/`SignedMarkerContent` bytes, else `signed vault: <path>: marker content changed`.
  - `type MachineStatus struct { Info *types.MachineInfo; Status members.Status; Problem string }`; `func (s *Signed) Machines() ([]MachineStatus, error)`: every machine file, verified or not, with its status (listing screens show "unverified" instead of failing, spec 6).
  - `func (s *Signed) Commit(trustPath string) error`: `Trust.CheckMachines` + remember removals, then `Save`. Called by S3/S4 after a successful read/write.
- [ ] **Step 1: Write the failing tests**: `TestOpenSignedNotPinned` (returns the vault ID and the member list), `TestOpenSignedWrongID`, `TestDowngradeRefused` (pinned store, genesis and marker deleted → `ErrDowngrade`), `TestVerifyFileTable` (one subtest per row of the layout table: valid file passes; wrong signer role fails with the exact text), `TestVerifyUnsignedFileRefused` (an upstream-format secret dropped into a signed vault → `signed vault: <path>: not signed`), `TestMachinesListsUnverified` (an unsigned `machines/evil.json` is listed with status `unknown` and a problem, not as a member), `TestPolicyNeedsMemberSig`.
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run 'Signed|VerifyFile|Downgrade|Machines' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/vaultops/signed.go pkg/core/vaultops/signed_test.go pkg/core/vaultops/signed_fixture_test.go pkg/core/vaultops/rotate.go
git commit -m "feat(core/vaultops): open and verify signed vaults"
```

### Task 9: Signed unwrap, grant (with vouch), rewrap, new environment

**Files:**
- Create: `pkg/core/vaultops/signed_wrap.go`
- Test: `pkg/core/vaultops/signed_wrap_test.go`

**Interfaces:**
- Consumes: `Vault.CheckWrappable`, `hybrid.Wrap`, `model.WrappedKeyV2` (marshalled with `Version: 3` and a new field `KeyID string `json:"key_id,omitempty"`` on `WrappedKeyV2`, empty for v2 files so they marshal unchanged).
- Produces:
  - `func (s *Signed) Unwrap(env, machineID string, ck hybrid.ClassicalKey, pq hybrid.PQKey) ([]byte, error)`: verifies the wrap file (member sig + `env_sig`), unwraps, then checks `MasterKeyID(mk) == wrap.key_id == EnvState.KeyID`; a wrap of an older key → `ErrStaleKey`-style `signed vault: <path>: wrap holds an older key`.
  - `func (s *Signed) CheckTarget(machineID string) (*types.MachineInfo, error)`: membership + continuity before wrapping (spec 6): status `member` (or `pending` with matching genesis fingerprints, Task 13), machine file verified and self-signed by the member key, classical/pq fingerprints equal the member entry and the trust store.
  - `func (s *Signed) Grant(env, machineID string, mk []byte, by Signer) (writes []SignedWrite, vouched bool, err error)`: if the target is `unknown` but its machine file is validly self-signed and it has no outstanding removal → writes a vouch first (spec 4, "the first grant writes the vouch"); outstanding removal → refused (`... was removed (removal <h12>): re-admit it ...`); then the v3 wrap signed by `by` + env key.
  - `func (s *Signed) RewrapExisting(env string, mk []byte, by Signer) ([]SignedWrite, error)`
  - `func (s *Signed) CreateEnv(env string, mk []byte, by Signer, machines []string) ([]SignedWrite, error)`: refuses an env that exists in the vault or in `Trust.Envs` (`ErrEnvFork` re-created text); writes `keyinfo/<env>.json` and wraps.
- [ ] **Step 1: Write the failing tests**: `TestSignedGrantWritesVouch` (B not yet vouched; A grants → vouch file + wrap; B now `member`), `TestGrantRefusesSwappedKey` (B's `public_key` replaced in its machine file → `CheckTarget` error; nothing written), `TestGrantRefusesUnsignedMachine`, `TestGrantRefusesRemovedMachine`, `TestSignedUnwrapChecksKeyID`, `TestCreateEnvTwiceRefused`, `TestWrapV3FailsInOldParser` (`model.ParseWrapped` on the output → v3 error).
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run 'SignedGrant|Swapped|SignedUnwrap|CreateEnv|WrapV3|RemovedMachine|UnsignedMachine' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/vaultops/signed_wrap.go pkg/core/vaultops/signed_wrap_test.go pkg/core/model/model.go
git commit -m "feat(core/vaultops): signed wraps, grant with membership check and first-grant vouch"
```

### Task 10: Signed rotation and revoke

**Files:**
- Modify: `pkg/core/vaultops/rotate.go` (`RotatePlan` gains `signed *signedPlan`; `Apply` writes a signed plan's keyinfo/pending writes instead of `nextKeyInfo` and the project pending file)
- Create: `pkg/core/vaultops/signed_rotate.go`
- Test: `pkg/core/vaultops/signed_rotate_test.go`

**Interfaces:**
- Produces:
  - `func (s *Signed) PrepareRotate(env string, oldKey, newKey []byte, by Signer) (*RotatePlan, error)`: re-encrypts every secret (`OpenSecretV3` with old, `SealSecretV3` with new, signed), wraps the new key for every holder after `CheckTarget` (key-swap protection during rotation, spec 6), new `keyinfo/<env>.json` with `prev_env_sig`, deletes `rotation-pending/<env>.json`.
  - `func (s *Signed) PrepareRevoke(env string, oldKey, newKey []byte, by Signer, revoke []string) (*RotatePlan, error)`
  - `func (s *Signed) PendingWrite(env string, mk []byte, by Signer, add []model.PendingEntry) (SignedWrite, error)` (revoke without rotation; needs the env's master key for `env_sig`)
  - Existing `RotatePlan` accessors (`Env`, `Secrets`, `Machines`, `Revoked`, `Stale`) work for signed plans; `ApplyRotations` unchanged for callers.
- [ ] **Step 1: Write the failing tests**: `TestSignedRotateHandover` (after Apply: keyinfo verifies, trust chain `[k1,k2]`, secrets verify and decrypt with k2, a k1 wrap file left by a stale machine is reported, not used), `TestRotateRefusesSwappedKey` (holder's machine file swapped → `PrepareRotate` fails, nothing written), `TestSignedRevokeDeletesWrapAndPending`, `TestSignedPendingWrite`, `TestUnsignedRotateUnchanged` (existing `rotate_test.go` passes untouched).
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run 'SignedRotate|SignedRevoke|SignedPending|Swapped' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ -v` — expected: PASS (all existing rotate/fixwave/staged tests unchanged).
- [ ] **Step 5: Commit**
```bash
git add pkg/core/vaultops/rotate.go pkg/core/vaultops/signed_rotate.go pkg/core/vaultops/signed_rotate_test.go
git commit -m "feat(core/vaultops): signed rotation with environment key handover"
```

### Task 11: Removal and re-admission

**Files:**
- Create: `pkg/core/vaultops/signed_members.go`
- Test: `pkg/core/vaultops/signed_members_test.go`

**Interfaces:**
- Produces:
  - `func (s *Signed) PrepareRemoval(machineID string, by Signer) (SignedWrite, error)`: the removal record with `access` (labels where the machine has a wrap) and `keep`: every file in the vault (all projects of an org vault) whose member signature, or record signature, is by that machine's key and currently valid, as `{path, FileHash}` (spec 4: "computed from its checkout, public keys only"). Any member may remove any member (ruling "yea any member seems fine"); removing oneself is allowed only if another member remains.
  - `func (s *Signed) PrepareReadmit(m *types.MachineInfo, by Signer) ([]SignedWrite, error)`: one readmit record per outstanding removal of `m.ID`, `member` = the machine's current self-signed keys; refuses if there is no outstanding removal (`machine <id> was not removed: grant it normally`).
  - `func (s *Signed) PrepareVouch(id string, by Signer) (SignedWrite, error)` (explicit vouch; used for pending members, Task 13)
- [ ] **Step 1: Write the failing tests**: `TestRemovalKeepListValidatesOldFiles` (B granted a wrap and wrote a secret; A removes B; the wrap and secret stay valid; a secret B writes afterwards is refused with the "not listed in that removal" text), `TestRemovalByAnyMember`, `TestReadmitAfterPQLoss` (same ID, new keys: grant refused until readmit; readmit references the removal hash; then grant works), `TestReadmitWithoutRemovalRefused`, `TestReplayedOldVouchAfterRemovalRefused`.
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run 'Removal|Readmit|Replayed' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ ./pkg/core/members/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/vaultops/signed_members.go pkg/core/vaultops/signed_members_test.go
git commit -m "feat(core/vaultops): removal records with keep lists, re-admission by reference"
```

### Task 12: New signed vault (genesis with a throwaway root)

**Files:**
- Create: `pkg/core/vaultops/signed_init.go`
- Test: `pkg/core/vaultops/signed_init_test.go`

**Interfaces:**
- Produces:
  - `func InitSigned(v Vault, layout string, first *types.MachineInfo, by Signer) (vaultID string, ch Changes, err error)`: `first.Signing` set (caller made it with `members.NewSigningInfo`); generates a root seed (`sign.GenerateSeed`), root key, `members.BuildGenesis` with `first` as the only member, then `rootKey.Wipe()` and `clear(seed)` before returning (spec 1: never stored); returns writes for both markers, `members/genesis.json`, the self-signed `machines/<id>.json`, and `policy.json` (`{"min_scheme":"hybrid","signed":true}` signed by `by`). Refuses a vault that already has machines or a genesis (`init: vault already has machines; use 'pqvolt vault policy --signed' to switch it`).
- [ ] **Step 1: Write the failing tests**: `TestInitSignedOrgAndProject` (after `Apply`: `OpenSigned` with a store pinned to the returned ID verifies every file; the first machine is a member), `TestInitWipesRoot` (a test hook `initRootHook func(*sign.PrivateKey)` captures the key; after return its `Sign` fails with `sign: key wiped`), `TestInitRefusesExistingVault`, `TestInitPolicyHybridSigned`.
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run InitSigned -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/vaultops/signed_init.go pkg/core/vaultops/signed_init_test.go
git commit -m "feat(core/vaultops): signed vault genesis with a throwaway root key"
```

### Task 13: Opt-in of an existing vault (one-way)

**Files:**
- Create: `pkg/core/vaultops/signed_optin.go`
- Test: `pkg/core/vaultops/signed_optin_test.go`

**Interfaces:**
- Produces:
  - `type OptInInput struct { Projects []Vault /* every project of an org vault, or the one project vault */; Layout string; MasterKeys map[string][]byte /* label → key */; By Signer; Self *types.MachineInfo /* with Signing */ }`
  - `func PlanOptIn(in OptInInput) (vaultID string, ch Changes, err error)`:
    - refuses unless every machine has a pq block (`signed vaults need a pq key on every machine: <ids> (run 'pqvolt machine upgrade' on them)`), every wrap is a hybrid v2 wrap (`rewrap first: <paths> (pqvolt rotate)`), and `MasterKeys` covers every environment of every project (`the opting-in machine has no access to: <labels>`; spec 8);
    - genesis members: every current machine. Only `Self` gets its signing key; every other machine is a **pending member** (`signing: null`) pinned by its classical and pq fingerprints, even if its machine file already carries a `signing` block (Mac's call, decided-safer 2026-12-10: a signing key from a machine file never enters genesis unproven; it becomes a member key only through a vouch after the machine's own first signed file; see Open questions 1);
    - converts: secrets v2 → v3 (re-encrypted with AAD and key ID, signed), wraps v2 → v3 (same crypto, `version` 3, `key_id`, signed), `keyinfo.json` → `keyinfo/<env>.json` per env, `.rotation-pending.json` → `rotation-pending/<env>.json`, old two files removed; `policy.json` signed with `min_scheme: hybrid`, `signed: true`; both markers; `Self` machine file self-signed. Everything in one `Changes` (atomic with the existing staging).
  - Pending members: valid wrap targets (enc fingerprints pinned by genesis) and can decrypt as today; a pending member's own signatures are refused until a member vouches its signing key (`PrepareVouch`, Task 11; the vouch must carry the same classical/pq fingerprints as its genesis entry).
- [ ] **Step 1: Write the failing tests**: `TestOptInConvertsEverything` (org vault, 2 projects × 2 envs: afterwards `VerifyAll` (Task 14) reports no problem; old files gone; secrets decrypt), `TestOptInRefusesMissingAccess` (names the label), `TestOptInRefusesNoPQ`, `TestOptInRefusesV1Wrap`, `TestOptInPendingMemberCannotSign` (pending machine signs a secret → refused with the pending text), `TestOptInPendingThenVouched` (after `PrepareVouch` it can sign), `TestOptInOneWay` (`PlanOptIn` on a signed vault → `vault is already signed`).
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run OptIn -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/vaultops/ -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/vaultops/signed_optin.go pkg/core/vaultops/signed_optin_test.go
git commit -m "feat(core/vaultops): one-way opt-in of an existing vault to signed changes"
```

### Task 14: Verify all, stale-key secrets, repair with an old key

**Files:**
- Create: `pkg/core/vaultops/signed_verify.go`
- Test: `pkg/core/vaultops/signed_verify_test.go`

**Interfaces:**
- Produces:
  - `type Problem struct { Path, Reason string; Kind ProblemKind }`, kinds `unverified`, `stale-key`, `pending-member`, `ignored-record`
  - `func (s *Signed) VerifyAll() ([]Problem, error)`: every file of every project, plus `State.Ignored` (spec 6: "`vault verify` checks every signature and reports all failures").
  - `type StaleSecret struct { Path, Env, Key, KeyID string; Holders []string /* machines that had a wrap of that key ID, from keep lists / current wraps */ }`; `func (s *Signed) StaleSecrets(env string) ([]StaleSecret, error)`
  - `func (s *Signed) CheckOldWrap(env, machineID string, data []byte) (keyID string, err error)`: verifies a wrap file content taken from history (member sig + `env_sig` against the env key of its `key_id` from `EnvState.Older`), so S3 can trust what it reads from git (spec 9).
  - `func (s *Signed) RepairSecret(env, key string, oldMK, curMK []byte, by Signer) (SignedWrite, error)`: requires `MasterKeyID(oldMK)` == the secret's key ID; decrypts, re-seals with the current key, signs. `func (s *Signed) RotatedAfterRemoval(env, keyID string) (bool, error)`: the handover away from `keyID` happened in a rotation that also cleared a pending removal or followed a removal record listing this env in `access` (S3 warns, spec 9).
- [ ] **Step 1: Write the failing tests**: `TestVerifyAllReportsEverything` (one bad signature, one unsigned file, one stale secret, one ignored record → four problems with the exact texts), `TestStaleSecretFromMergedBranch` (simulate: secret sealed under k1 after rotation to k2 → `StaleSecrets` lists it with holders), `TestRepairSecret`, `TestRepairRefusesWrongOldKey`, `TestCheckOldWrapRefusesForgedHistory`.
- [ ] **Step 2: Run** `go test ./pkg/core/vaultops/ -run 'VerifyAll|Stale|Repair|OldWrap' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/... -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/vaultops/signed_verify.go pkg/core/vaultops/signed_verify_test.go
git commit -m "feat(core/vaultops): verify all signatures, report and repair stale-key secrets"
```

### Task 15: Machine key change in a signed vault

**Files:**
- Modify: `pkg/core/members/machine.go`
- Test: `pkg/core/members/machine_test.go`

**Interfaces:**
- Produces:
  - `func RewrapSigningSeed(m *types.MachineInfo /* new keys */, k *sign.PrivateKey, seed []byte) (*types.SigningInfo, error)`: `machine upgrade` (keys still available, spec 4): same signing key, seed wrapped to the new classical/pq keys; the new machine file is self-signed by the unchanged signing key, which is "signed by the previous key". `pq.replaces` keeps working as today.
- [ ] **Step 1: Write the failing tests**: `TestUpgradeKeepsSigningKey` (new pq key; `VerifyMachineFile` ok; trust store learns the new pq fp via `CheckMachines`), `TestNewSigningKeySameIDRefused` (pq seed lost, new signing seed, same ID: `CheckMachines` → `ErrKeyChanged` until a readmit).
- [ ] **Step 2: Run** `go test ./pkg/core/members/ ./pkg/core/trust/ -run 'Upgrade|SameID' -v` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./pkg/core/... -v` — expected: PASS.
- [ ] **Step 5: Commit**
```bash
git add pkg/core/members pkg/core/trust
git commit -m "feat(core): machine upgrade keeps the signing key in signed vaults"
```

### Task 16: Signed-vault vector and docs

**Files:**
- Create: `testdata/vectors/signed/vault-small.json` (kind `signed-vault`: `files` = map logical path → file content for a project vault with machines A and B, one env, one secret; `pinned_vault_id`; TEST-ONLY keys of A; `expect {members: [...], secret: {env, key, value}}`; `negatives`: swap two secret files, drop `env_sig`, replace B's `public_key`, wrong pinned ID — each must fail)
- Modify: `pkg/core/sigvectors/sigvectors.go` (kind `signed-vault`: write files to a temp dir, `OpenSigned`, `VerifyAll` empty, unwrap with A's keys, `RevealSecret`), `internal/tools/gensigvectors/main.go`, `testdata/vectors/signed/README.md` (file format section: the layout table and examples of this plan)
- Modify: `docs/superpowers/notes/2026-12-rulings-and-ledger.md` (S2 done, hashes, Mac's calls)

- [ ] **Step 1:** Extend `TestCommittedSignedVectors` to expect 8 files; add `TestSignedVaultVectorNegatives`.
- [ ] **Step 2:** Run `go test ./pkg/core/sigvectors/ -v` — expected: FAIL (file missing).
- [ ] **Step 3:** Generate, document.
- [ ] **Step 4:** Run `go vet ./pkg/... && go test ./pkg/core/... ./pkg/types/... ./internal/tools/...` — expected: PASS. Also `go test ./internal/vault/... ./pkg/mobile/...` (callers of the touched `model`/`vaultops` APIs) — expected: PASS unchanged.
- [ ] **Step 5: Commit**
```bash
git add testdata/vectors/signed pkg/core/sigvectors internal/tools/gensigvectors docs/superpowers/notes/2026-12-rulings-and-ledger.md
git commit -m "test(vectors): small signed vault vector; docs: S2 format"
```

---

## Mac's calls in this plan (reversible until the 25.4 release)

- `members/` directory and record file names with a content-hash suffix; records carry full signing public keys.
- Separate `Signed` type instead of a flag on `Vault`.
- Wraps become `version` 3 (with `key_id`), secrets `version` 3: the second, strongest stop for older builds besides the signed marker.
- Keyinfo keeps the full env-key history (old env public keys) so stale secrets verify and are reported as stale.
- Two keys vouched for one machine ID: fail closed (ID unknown).
- Trust store location key normalisation (`remote:` / `#.nvolt` / `path:`).
- Pending members at opt-in (Task 13) and explicit vouch for them.
- Projects named `members` refused in signed org vaults.

## What S2 leaves for S3/S4

The CLI and apps still use the unsigned code everywhere. S3 wires `IsSigned`/`OpenSigned` into every CLI read and write, loads the machine's signer (one unseal), stores trust files under `~/.nvolt/trust/`, adds init/join/opt-in/verify/vouch UX and `--fix` (reads git history and calls `CheckOldWrap`/`RepairSecret`). S4 does the same in `pkg/mobile` with the app data directory, and runs the signed vectors on the phones.

## Open questions for the user

1. **Opt-in and machines without a signing key yet.** The design puts "every current machine" in genesis, but at the switch only the opting-in machine has a signing key (the others get one when they first run 25.4). Proposed (built in Task 13): they are *pending members* pinned by their encryption-key fingerprints: they keep receiving wraps and can read, but nothing they sign counts until a member vouches their signing key (`pqvolt machine vouch <id>`, prompted on sync; a "Vouch" action in the apps). Alternative: a self-claim record co-signed with the environment key of an environment the machine can open (no human step, but a new record type). Which one?
2. **Two members remove each other on parallel branches.** Proposed: deterministic, the removal with the lower record hash wins and the other is reported as ignored (Task 4 rule 7). Alternative: both removals count (safer for secrecy, but can leave a two-machine vault with no member). Which one? **25.4 review (A5), Mac's call: both removals count** (the lower hash could be ground by the remover); a machine that saw one removal first (trust store) keeps that remover.
4. **Signing blocks already in machine files at opt-in.** Decided (Mac's call, safer option, 2026-12-10): they are ignored; every machine except the opting-in one is pending until vouched (`TestOptInPlantedSigningBlockStaysPending`).
3. **Deleted removal record on a fresh clone.** Machines that saw a removal remember it (trust store), but a machine that first clones after someone deleted the removal record file cannot know it (first-contact limit, like environment re-creation in spec 3a). Accept as a known limit? (No fix proposed: it would need git history, which project vaults cannot rely on.)
