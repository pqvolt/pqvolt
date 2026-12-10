# S1: Signed vaults, core primitives — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

> **Note for the user (2026-12-10):** you have not reviewed plan S0 yet
> (`docs/superpowers/plans/2026-12-08-S0-refuse-rewritten-history.md`; built on
> branch `feat/25.3-s0-rewrite`, see the ledger "25.3 on the Mac"). S1–S5 build on
> it: the signed-vault plans assume the apps' and the CLI's org clones already
> refuse rewritten history, and S4 extends the same sync code. A change to S0's
> design may change S3/S4.

**Goal:** pure-Go building blocks for signed vaults, with no vault behaviour change yet: hybrid signatures (Ed25519 + ML-DSA-65, both must verify), signing keys derived from a 32-byte seed, the machine's signing seed wrapped to itself with the existing hybrid wrap under its own label, the per-environment signing seed derived from the master key, the master-key ID, the vault ID, a canonical JSON encoding, the signed-file message, and cross-platform test vectors.

**Architecture:** three new packages under `pkg/core` (`sign`, `canon`, `signedfile`), two new functions in `pkg/core/hybrid`, a vector checker package `pkg/core/sigvectors` that the Go tests and (in S4) the phones run, and a generator `internal/tools/gensigvectors`. Nothing in `pkg/core/vaultops`, `internal/` or `pkg/mobile` calls them yet (S2 does). Every byte format below is frozen at the 25.4 release.

**Tech Stack:** Go 1.26 std (`crypto/ed25519`, `crypto/hkdf`, `crypto/hmac`, `crypto/sha256`, `crypto/mlkem`, `encoding/base32`); `github.com/cloudflare/circl v1.6.3` `sign/mldsa/mldsa65` (already in go.mod as `// indirect`; this plan makes it a direct dependency, no version change).

**Spec:** `docs/superpowers/specs/2026-12-08-signed-vault-design.md` sections 1, 2, 3, 3a, 9, "Left to the builder". Ledger: "Finding + design in progress: signed vault changes (2026-12-08)" (user rulings "yeah 2", "yes" to the per-environment key, vault ID = root fingerprint), version plan (signed vaults = release 1.0.25.4).

This is plan S1 of S1–S5 (index: `docs/superpowers/plans/2026-12-10-S-index.md`).

## Global Constraints

- Pure Go: no cgo, no `os/exec`, no I/O except the vector generator and the vector tests. Must build with gomobile (pkg/mobile imports it in S4).
- All binary values in JSON are standard base64 with padding (as `testdata/vectors`).
- Length prefixes are big-endian: `lp16(x)` = uint16 length then bytes; `lp32(x)` = uint32 length then bytes. A field longer than its prefix allows is an error, never truncated.
- HKDF is always `HKDF-SHA256(ikm, salt = nil, info = <label>, 32)` (`crypto/hkdf.Key(sha256.New, ikm, nil, label, 32)`).
- Labels (exact ASCII, frozen):
  - `pqvolt/sign/ed25519/v1`, `pqvolt/sign/ml-dsa-65/v1` (seed → per-algorithm seeds)
  - `pqvolt/env-signing-seed/v1` (master key → environment signing seed)
  - `pqvolt/master-key-id/v1` (HMAC message for the key ID)
  - `pqvolt/vault-id/v1` (vault ID hash prefix)
  - `pqvolt/sign-pub/v1` (signing public key fingerprint prefix)
  - `pqvolt/wrap/signing-seed/v1` (hybrid wrap info prefix of the self-wrapped signing seed; differs from `nvolt/wrap/v2` and `nvolt/wrap/classical-v1`)
  - `pqvolt/signed-file/v1` (signed message prefix)
  - ML-DSA-65 context string `pqvolt/v1` (FIPS 204 ctx)
- A hybrid signature is valid only if BOTH algorithms verify. Verification never short-circuits into "one is enough".
- Secrets (seeds, private keys, master keys) are cleared best effort (`clear`) after use; `(*sign.PrivateKey).Wipe` exists.
- Test vectors are TEST ONLY and live in `testdata/vectors/signed/` (a subdirectory: the existing 13-file pins in `internal/tools/genvectors` `TestCommittedVectorsMatchGeneratorFormat`, `pkg/core/vectors_test.go` and the apps' `VectorsTests` glob only `testdata/vectors/*.json` and stay green). Mac's call: subdirectory instead of new top-level files, so no existing pin changes in S1.
- Error texts start with the package name (`sign: `, `canon: `, `signedfile: `, `hybrid: `) like the existing `hybrid: ` errors.

## Review Focus

1. Both-must-verify: `sign.Verify` must fail when either half is wrong, missing, truncated, or swapped between messages. Tests `TestVerifyNeedsBoth*`.
2. Domain separation: a signing-seed wrap never opens as a master-key wrap and vice versa (`TestSigningSeedWrapIsNotMasterWrap`); a signature for one role/path/vault ID never verifies for another (`TestMessageBindsEverything`); env seed, key ID and machine keys use distinct labels.
3. Canonical JSON is byte-exact and rejects everything ambiguous (duplicate keys, floats, exponents, numbers beyond 2^53, invalid UTF-8, non-ASCII object keys, trailing data). A verifier and a signer that canonicalize differently would split the vault; vectors pin it.
4. Deterministic ML-DSA signing (Mac's call: FIPS 204 deterministic variant, `randomized = false`, so vectors pin exact bytes; the format does not depend on it and hedged signing can be switched on later without any format change). Reviewer: is deterministic acceptable on phones (fault attacks)?
5. `MasterKeyID` must not leak the key (HMAC, truncated to 128 bits) and must be stable across platforms (vector).
6. No new dependency beyond circl; `go mod tidy` must only move circl from indirect to direct.

---

### Task 1: Hybrid signature keys (`pkg/core/sign`)

**Files:**
- Create: `pkg/core/sign/sign.go`
- Test: `pkg/core/sign/sign_test.go`
- Modify: `go.mod`, `go.sum` (`go mod tidy`: circl becomes direct)

**Interfaces:**
- Produces:
  - `const SeedSize = 32`
  - `const MLDSAContext = "pqvolt/v1"`
  - `type PublicKey struct { Ed25519 []byte; MLDSA65 []byte }` with JSON `{"ed25519": "<b64, 32 bytes>", "mldsa65": "<b64, 1952 bytes>"}` (custom `MarshalJSON`/`UnmarshalJSON`; unmarshal checks both lengths: `sign: ed25519 public key must be 32 bytes`, `sign: ml-dsa-65 public key must be 1952 bytes`)
  - `type Signature struct { Ed25519 []byte; MLDSA65 []byte }` (64 and 3309 bytes)
  - `type PrivateKey struct { /* unexported: ed ed25519.PrivateKey; ml *mldsa65.PrivateKey; pub PublicKey */ }`
  - `func GenerateSeed() ([]byte, error)` (32 random bytes)
  - `func NewKeyFromSeed(seed []byte) (*PrivateKey, error)`: refuses `len(seed) != 32` (`sign: seed must be 32 bytes`); `edSeed = HKDF(seed, "pqvolt/sign/ed25519/v1")` → `ed25519.NewKeyFromSeed`; `mlSeed = HKDF(seed, "pqvolt/sign/ml-dsa-65/v1")` → `mldsa65.NewKeyFromSeed((*[32]byte)(mlSeed))`; both derived seeds cleared.
  - `func (k *PrivateKey) Public() PublicKey`
  - `func (k *PrivateKey) Sign(msg []byte) (Signature, error)`: `ed25519.Sign(k.ed, msg)` and `mldsa65.SignTo(k.ml, msg, []byte(MLDSAContext), false, sig)`.
  - `func (k *PrivateKey) Wipe()` (clears the Ed25519 key bytes; drops the ML-DSA key; later `Sign` returns `sign: key wiped`)
  - `func Verify(pub PublicKey, msg []byte, sig Signature) error`: checks lengths, then BOTH `ed25519.Verify` and `mldsa65.Verify(pk, msg, ctx, sig)`; errors (exact): `sign: ed25519 signature does not verify`, `sign: ml-dsa-65 signature does not verify`, `sign: malformed signature` (wrong lengths). Sentinel `var ErrBadSignature = errors.New("sign: signature does not verify")`; all three wrap it (`errors.Is`).
  - `func (p PublicKey) Fingerprint() string` = `"SHA256:" + base64(SHA-256("pqvolt/sign-pub/v1" || lp16(ed25519) || lp16(mldsa65)))`
  - `func (p PublicKey) Equal(q PublicKey) bool`

- [ ] **Step 1: Write the failing tests** in `pkg/core/sign/sign_test.go`:
  - `TestNewKeyFromSeedDeterministic`: same seed → equal `Public()`; different seed → different.
  - `TestNewKeyFromSeedRejectsLength`: 31 and 33 bytes → error `sign: seed must be 32 bytes`.
  - `TestSignVerifyRoundTrip`: sign `"hello"`, `Verify` ok.
  - `TestVerifyNeedsBothEd25519`: flip one bit of `sig.Ed25519` → `errors.Is(err, ErrBadSignature)` and text `sign: ed25519 signature does not verify`.
  - `TestVerifyNeedsBothMLDSA`: flip one bit of `sig.MLDSA65` → `sign: ml-dsa-65 signature does not verify`.
  - `TestVerifyNeedsBothMissingHalf`: `sig.MLDSA65 = nil` → `sign: malformed signature`.
  - `TestVerifyMixedKeys`: Ed25519 half from key A, ML-DSA half from key B, both over the same msg, verify with A's public key → error.
  - `TestSignDeterministic`: two `Sign` calls on the same msg give identical bytes (deterministic ML-DSA, Ed25519).
  - `TestMLDSAContextBound`: an ML-DSA signature made with ctx `""` over msg does not verify through `Verify`.
  - `TestPublicKeyJSONRoundTrip` and `TestPublicKeyJSONRejectsLengths`.
  - `TestFingerprintStable`: fingerprint of the key from seed `00..1f` equals a constant pasted from the first run (also pinned by Task 6 vectors).
  - `TestWipe`: after `Wipe`, `Sign` returns `sign: key wiped`.

- [ ] **Step 2: Run them to verify they fail**
  Run: `go test ./pkg/core/sign/ -v`
  Expected: FAIL to compile (`package sign` has no non-test files / undefined `NewKeyFromSeed`).

- [ ] **Step 3: Implement `sign.go`** as in Interfaces; run `go mod tidy` (expect only the circl line to move from the indirect block to the direct block).

- [ ] **Step 4: Run tests**
  Run: `go test ./pkg/core/sign/ -v && go vet ./pkg/core/sign/`
  Expected: PASS. Then `git diff go.mod` shows only circl moved.

- [ ] **Step 5: Commit**
```bash
git add pkg/core/sign go.mod go.sum
git commit -m "feat(core/sign): hybrid Ed25519 + ML-DSA-65 signatures from a 32-byte seed"
```

### Task 2: Derived keys and identifiers (`pkg/core/sign`)

**Files:**
- Create: `pkg/core/sign/derive.go`
- Test: `pkg/core/sign/derive_test.go`

**Interfaces:**
- Produces:
  - `func EnvSeedFromMaster(masterKey []byte) ([]byte, error)`: refuses `len != 32` (`sign: master key must be 32 bytes`); returns `HKDF(masterKey, "pqvolt/env-signing-seed/v1")`. Mac's call: the label does NOT bind project or environment name (the master key is random per environment; binding names would turn a project rename into a key change without handover, spec 3a "renaming ... re-signs").
  - `func EnvKeyFromMaster(masterKey []byte) (*PrivateKey, error)` = `NewKeyFromSeed(EnvSeedFromMaster(mk))`, intermediate seed cleared.
  - `func MasterKeyID(masterKey []byte) (string, error)`: `hex(HMAC-SHA256(key = masterKey, msg = "pqvolt/master-key-id/v1"))[:32]` (lowercase, 128 bits). Spec section 9: "a keyed hash with a fixed label".
  - `const VaultIDPrefix = "pqv1-"`
  - `func VaultID(root PublicKey) string` = `"pqv1-" + lowercase(base32.StdEncoding.WithPadding(NoPadding)(SHA-256("pqvolt/vault-id/v1" || lp16(ed25519) || lp16(mldsa65))))` → `pqv1-` + 52 chars `[a-z2-7]`.
  - `func CheckVaultID(id string) error`: regex `^pqv1-[a-z2-7]{52}$`, error `sign: invalid vault ID`.
  - `func ShortVaultID(id string) string`: first 20 characters after the prefix, uppercase, groups of 4 joined by `-` (e.g. `RVYK-WSBT-DU02-5QDS-AB3K`; 100 bits). Mac's call: the short form is what screens and prompts show and what a person compares by eye; code always compares the full ID; `vault show` prints both. Same style as the 25.3 machine-QR short code (ledger "machine QR for approving").

- [ ] **Step 1: Write the failing tests** in `derive_test.go`:
  - `TestEnvSeedDiffersFromMasterAndMachineSeed`: `EnvSeedFromMaster(mk) != mk`, and `EnvKeyFromMaster(mk).Public() != NewKeyFromSeed(mk).Public()` (label separation).
  - `TestEnvKeyDeterministic`: same mk → same public key.
  - `TestMasterKeyIDStable`: mk = 32 × `0x01` → constant pinned from the first run; length 32; `[0-9a-f]` only.
  - `TestMasterKeyIDDiffers`: two keys → different IDs.
  - `TestMasterKeyIDRejectsLength`.
  - `TestVaultIDFormat`: matches `^pqv1-[a-z2-7]{52}$`; `CheckVaultID` accepts it; rejects uppercase, wrong prefix, 51/53 chars.
  - `TestShortVaultID`: `ShortVaultID("pqv1-abcdefghijklmnopqrstuvwxyz234567abcdefghijklmnop")` == `ABCD-EFGH-IJKL-MNOP-QRST`.

- [ ] **Step 2: Run to verify they fail**
  Run: `go test ./pkg/core/sign/ -run 'Env|MasterKeyID|VaultID' -v`
  Expected: FAIL (undefined).

- [ ] **Step 3: Implement `derive.go`.**

- [ ] **Step 4: Run tests**
  Run: `go test ./pkg/core/sign/ -v`
  Expected: PASS.

- [ ] **Step 5: Commit**
```bash
git add pkg/core/sign/derive.go pkg/core/sign/derive_test.go
git commit -m "feat(core/sign): environment signing key, master-key ID and vault ID"
```

### Task 3: Self-wrapped signing seed (`pkg/core/hybrid`)

**Files:**
- Modify: `pkg/core/hybrid/hybrid.go` (`buildInfo` gains the prefix as a parameter; `Wrap`/`Unwrap` keep their signatures and pass `infoPrefix`)
- Create: `pkg/core/hybrid/signingseed.go`
- Test: `pkg/core/hybrid/signingseed_test.go`

**Interfaces:**
- Consumes: `Wrap(r Recipient, ctx Context, masterKey []byte) (*Sealed, error)`, `Unwrap(s *Sealed, ctx Context, ck ClassicalKey, pq PQKey) ([]byte, error)`, `encapClassical`, `recoverClassical`, `newGCM` (hybrid.go, unchanged behaviour).
- Produces:
  - `const signingSeedInfoPrefix = "pqvolt/wrap/signing-seed/v1"`
  - internal `func wrapWith(prefix string, r Recipient, ctx Context, secret []byte) (*Sealed, error)` and `func unwrapWith(prefix string, s *Sealed, ctx Context, ck ClassicalKey, pq PQKey) ([]byte, error)`; `Wrap`/`Unwrap` become one-line calls with `infoPrefix` (byte-identical output: the existing `testdata/vectors` must still open).
  - `func WrapSigningSeed(r Recipient, machineID string, seed []byte) (*Sealed, error)`: `ctx = Context{MachineID: machineID}` (project and environment empty), `len(seed) == 32`, `r.PQPub` non-empty, else `hybrid: a signing seed needs an ML-KEM key` (classical-only machines cannot be members of a signed vault, spec section 2).
  - `func UnwrapSigningSeed(s *Sealed, machineID string, ck ClassicalKey, pq PQKey) ([]byte, error)`: same checks as `Unwrap`; refuses a wrap without a pq part.
- Info / AAD: `"pqvolt/wrap/signing-seed/v1" || lp16(machineID) || lp16("") || lp16("") || lp16(classical_ct) || lp16(pq_ct)`, KEK = HKDF-SHA256(c || ss, info), AES-256-GCM(aad = info): the hybrid-v1 combiner with only the prefix changed.

- [ ] **Step 1: Write the failing tests** in `signingseed_test.go` (software keys as in `hybrid_test.go`: P-256 + ML-KEM, and RSA + ML-KEM):
  - `TestSigningSeedRoundTrip` (p256, rsa).
  - `TestSigningSeedWrapIsNotMasterWrap`: `Unwrap(WrapSigningSeed(...), Context{MachineID: id}, ck, pq)` fails with `hybrid: authentication failed`; `UnwrapSigningSeed(Wrap(r, Context{MachineID: id}, mk), id, ...)` fails too.
  - `TestSigningSeedBindsMachineID`: unwrap with another machine ID fails.
  - `TestSigningSeedNeedsPQ`: `Recipient` without `PQPub` → `hybrid: a signing seed needs an ML-KEM key`.
  - `TestWrapUnchangedByRefactor`: the existing vectors still open (run `go test ./pkg/core/ -run Vector`).

- [ ] **Step 2: Run to verify they fail**
  Run: `go test ./pkg/core/hybrid/ -run SigningSeed -v`
  Expected: FAIL (undefined `WrapSigningSeed`).

- [ ] **Step 3: Implement** the refactor and `signingseed.go`.

- [ ] **Step 4: Run tests**
  Run: `go test ./pkg/core/hybrid/... ./pkg/core/ -v`
  Expected: PASS, including `pkg/core` vector tests (13 vectors).

- [ ] **Step 5: Commit**
```bash
git add pkg/core/hybrid
git commit -m "feat(core/hybrid): wrap a machine's signing seed to itself under its own label"
```

### Task 4: Canonical JSON (`pkg/core/canon`)

**Files:**
- Create: `pkg/core/canon/canon.go`
- Test: `pkg/core/canon/canon_test.go`

**Interfaces:**
- Produces:
  - `func Canonical(data []byte) ([]byte, error)`: RFC 8785 (JCS) restricted to what vault files use (Mac's call; spec "Left to the builder: canonical encoding"):
    - objects: members sorted by key bytes; keys must be ASCII (`canon: non-ASCII object key`), no duplicates (`canon: duplicate key "<k>"`);
    - numbers: integers only, `-(2^53-1)..2^53-1`, no fraction, no exponent, no leading zeros, no `-0` (`canon: unsupported number "<n>"`);
    - strings: valid UTF-8 (`canon: invalid UTF-8`); escaped exactly as JCS: `\"`, `\\`, `\b`, `\f`, `\n`, `\r`, `\t`, other code points below 0x20 as `\u00xx` (lowercase hex), everything else literal (no `\u` for non-ASCII, `/` not escaped, no HTML escaping);
    - `true`, `false`, `null` literal; no whitespace; exactly one top-level value (`canon: trailing data`).
    - Implemented with `json.Decoder` + `UseNumber()` + `Token()` (detects duplicate keys, which `Unmarshal` would silently merge).
  - `func Without(data []byte, members ...string) ([]byte, error)`: the canonical form of the top-level object with the named members removed (`canon: not a JSON object` otherwise). Used by signedfile.
  - `func Indent(data []byte, last ...string) ([]byte, error)`: writer helper: canonical member order, 2-space indent, trailing newline, members named in `last` moved to the end in the given order (so `sig` blocks sit at the bottom of a file). Only for writing: verification never depends on whitespace or order.

- [ ] **Step 1: Write the failing tests** (table-driven) in `canon_test.go`:
  - `TestCanonicalSortsAndCompacts`: `{"b":1, "a":{"d":[1,"x"],"c":null}}` → `{"a":{"c":null,"d":[1,"x"]},"b":1}`.
  - `TestCanonicalEscapes`: `"\u0007é/<>"` input → output `"\u0007é/<>"` with literal `é`, `/`, `<`, `>`.
  - `TestCanonicalRejects`: duplicate key, `1.5`, `1e3`, `-0`, `9007199254740993`, invalid UTF-8 bytes, `{"é":1}`, `{} {}`, `01`.
  - `TestCanonicalIdempotent`: `Canonical(Canonical(x)) == Canonical(x)` for every accepted table entry.
  - `TestWithoutRemovesMembers`: `Without({"a":1,"sig":{...},"env_sig":{...}}, "sig","env_sig")` == `{"a":1}`; absent members are fine.
  - `TestIndentPutsLastAtEnd` and `TestIndentRoundTrip`: `Canonical(Indent(x)) == Canonical(x)`.

- [ ] **Step 2: Run to verify they fail**
  Run: `go test ./pkg/core/canon/ -v`
  Expected: FAIL (undefined).

- [ ] **Step 3: Implement `canon.go`.**

- [ ] **Step 4: Run tests**
  Run: `go test ./pkg/core/canon/ -v`
  Expected: PASS.

- [ ] **Step 5: Commit**
```bash
git add pkg/core/canon
git commit -m "feat(core/canon): strict canonical JSON (JCS subset) for signed vault files"
```

### Task 5: Signed-file message and embedded signatures (`pkg/core/signedfile`)

**Files:**
- Create: `pkg/core/signedfile/signedfile.go`
- Test: `pkg/core/signedfile/signedfile_test.go`

**Interfaces:**
- Consumes: `sign.PrivateKey.Sign`, `sign.Verify`, `canon.Without`, `canon.Indent`, `canon.Canonical`.
- Produces:
  - Roles (each has its own JSON member, so one file can carry several signatures):

    | Role const | value | JSON member | signer field |
    |---|---|---|---|
    | `RoleMember` | `member` | `sig` | machine ID |
    | `RoleEnv` | `env` | `env_sig` | (empty) |
    | `RolePrevEnv` | `prev-env` | `prev_env_sig` | (empty) |
    | `RoleRoot` | `root` | `root_sig` | (empty) |
    | `RoleRecord` | `record` | `sigs` (array) | machine ID per entry |

  - `var SigMembers = []string{"sig", "env_sig", "prev_env_sig", "root_sig", "sigs"}`: always excluded from the signed content.
  - `type Sig struct { Signer string `json:"signer,omitempty"`; Ed25519 string `json:"ed25519"`; MLDSA65 string `json:"mldsa65"` }` (base64)
  - `func CheckPath(p string) error`: logical path rules: non-empty, `/`-separated, no leading `/`, no `\`, no empty, `.` or `..` segment, no control characters, at most 1024 bytes; error `signedfile: invalid logical path "<p>"`.
  - `func Message(role, vaultID, path string, content []byte) ([]byte, error)` = `"pqvolt/signed-file/v1" || 0x00 || role || 0x00 || lp16(vaultID) || lp16(path) || lp32(content)`. For the genesis record (which defines the vault ID), `vaultID` is the ID computed from its own `root` keys.
  - `func Content(file []byte) ([]byte, error)` = `canon.Without(file, SigMembers...)`
  - `func Sign(file []byte, role, vaultID, path, signer string, k *sign.PrivateKey) ([]byte, error)`: computes `Content`, signs `Message`, sets the role's member (for `RoleRecord`: appends to `sigs`, refusing a second entry by the same signer), returns `canon.Indent(out, "sigs", "sig", "env_sig", "prev_env_sig", "root_sig")`.
  - `func Verify(file []byte, role, vaultID, path string, pub sign.PublicKey) (signer string, err error)`: single-signature roles.
  - `func RecordSigs(file []byte) ([]Sig, error)` and `func VerifyRecordSig(file []byte, s Sig, vaultID, path string, pub sign.PublicKey) error`: for `sigs` arrays (S2 resolves each signer's key).
  - `func Hash(file []byte) (string, error)` = `"sha256:" + hex(SHA-256(Content(file)))`: the record hash (excludes signatures, so adding a second signature to a removal record later does not change the hash a re-admission references).
  - `func FileHash(file []byte) (string, error)` = `"sha256:" + hex(SHA-256(canon.Canonical(file)))`: the whole file including signatures (used by removal "keep" lists, S2).
  - Errors (exact): `signedfile: not signed (<member> missing)`, `signedfile: malformed <member>`, plus `sign.ErrBadSignature` wrapped as `signedfile: <member>: <sign error>`.

- [ ] **Step 1: Write the failing tests** in `signedfile_test.go`:
  - `TestSignVerifyMember`: sign `{"a":1}` as member `m1` at `secrets/prod/K.enc.json` → `Verify` returns `m1`.
  - `TestMessageBindsEverything`: verify fails after changing each of: vault ID, path, role (`env` instead of `member`), content (`"a":2`), and after moving the `sig` block to another file with identical content but another path.
  - `TestFormattingDoesNotMatter`: re-indent / reorder members of a signed file → still verifies.
  - `TestTwoRolesIndependent`: a file with `sig` and `env_sig`; removing `env_sig` leaves `sig` valid; content excludes both.
  - `TestRecordSigsAppend`: two signers on one record, both verify; same signer twice → error `signedfile: <signer> already signed this record`.
  - `TestHashExcludesSigs`: `Hash` equal before and after adding a second record signature; `FileHash` differs.
  - `TestCheckPath`: accepts `machines/m-1.json`, `app/secrets/prod/K.enc.json`; rejects `""`, `/x`, `a//b`, `a/../b`, `a\b`, `./a`.
  - `TestNotSigned`: verify on a file without `sig` → `signedfile: not signed (sig missing)`.

- [ ] **Step 2: Run to verify they fail**
  Run: `go test ./pkg/core/signedfile/ -v`
  Expected: FAIL (undefined).

- [ ] **Step 3: Implement `signedfile.go`.**

- [ ] **Step 4: Run tests**
  Run: `go test ./pkg/core/signedfile/ ./pkg/core/canon/ ./pkg/core/sign/ -v`
  Expected: PASS.

- [ ] **Step 5: Commit**
```bash
git add pkg/core/signedfile
git commit -m "feat(core/signedfile): embedded hybrid signatures over vault ID, path and canonical content"
```

### Task 6: Test vectors (`testdata/vectors/signed`, checker, generator)

**Files:**
- Create: `pkg/core/sigvectors/sigvectors.go` (checker; non-test code so pkg/mobile can call it in S4)
- Create: `pkg/core/sigvectors/sigvectors_test.go` (runs the committed files)
- Create: `internal/tools/gensigvectors/main.go`, `internal/tools/gensigvectors/main_test.go`
- Create: `testdata/vectors/signed/README.md` and the vector files below
- Modify: `testdata/vectors/README.md` (one paragraph pointing at `signed/`)

**Interfaces:**
- Schema `pqvolt-signed-vector/1`; every file has `schema`, `test_only: true`, `name`, `kind`, `description` starting with `TEST ONLY — private keys are public.`
- Files and `kind`s:

  | File | kind | content |
  |---|---|---|
  | `sign-derive.json` | `sign` | `seed_b64`; expected `ed25519_public_b64`, `mldsa65_public_b64`, `fingerprint`; `message_b64`; expected `signature {ed25519, mldsa65}` (deterministic) |
  | `env-key.json` | `env-key` | `master_key_b64`; expected `env_seed_b64`, `public {ed25519, mldsa65}`, `master_key_id` |
  | `vault-id.json` | `vault-id` | `root {ed25519, mldsa65}`; expected `vault_id`, `short` |
  | `canon.json` | `canon` | `accept: [{in, out}]`, `reject: [in, ...]` (strings) |
  | `signed-file.json` | `signed-file` | `vault_id`, `path`, `role`, `public {..}`, `file` (object) → must verify to `signer`; `negatives: [{why, vault_id?, path?, role?, file?}]` must each fail |
  | `signing-seed-wrap-p256.json`, `signing-seed-wrap-rsa.json` | `signing-seed-wrap` | `classical` (same fields as `nvolt-vector/1`), `pq {seed_b64, encapsulation_key_b64}`, `machine_id`, `wrapped {scheme, classical{alg, public_key_fingerprint, ct}, pq{...}, nonce, wrapped_seed}`, `expected_seed_b64`, `expected_public {..}`; negatives: another machine ID fails; opening as a master-key wrap fails |

  Keys reuse the published TEST-ONLY keys of `testdata/vectors/p256-default.json` and `rsa-default.json` (no new private keys to publish).
- `func Check(raw []byte) error` (dispatch on `kind`; unknown schema or kind → `sigvectors: <name>: unsupported`), `func CheckDir(dir string) (int, error)` (all `*.json` except README, sorted; returns the count).
- Generator: `go run ./internal/tools/gensigvectors` writes missing files only, `-force` overwrites (same rule as `internal/tools/genvectors`). Deterministic except the ML-KEM encapsulation in the wrap vectors (decrypt-only direction, as the existing wrap vectors).

- [ ] **Step 1: Write the failing tests**
  - `pkg/core/sigvectors/sigvectors_test.go`: `TestCommittedSignedVectors`: `CheckDir("../../../testdata/vectors/signed")` returns `7, nil`.
  - `TestCheckRejectsTampered`: for each committed file, flip one byte of an expected value → `Check` returns an error.
  - `internal/tools/gensigvectors/main_test.go`: `TestGeneratorMatchesCommitted`: regenerating the deterministic kinds (`sign`, `env-key`, `vault-id`, `canon`, `signed-file`) in a temp dir gives byte-identical files; `TestGenMarksTestOnly`.

- [ ] **Step 2: Run to verify they fail**
  Run: `go test ./pkg/core/sigvectors/ ./internal/tools/gensigvectors/ -v`
  Expected: FAIL (no checker, no files).

- [ ] **Step 3: Implement** checker and generator; run `go run ./internal/tools/gensigvectors`; write `testdata/vectors/signed/README.md` (field table as in `testdata/vectors/README.md`, the exact derivations of Tasks 1–5, "How to verify" steps).

- [ ] **Step 4: Run tests**
  Run: `go test ./pkg/core/... ./internal/tools/... -v`
  Expected: PASS; `pkg/core` existing vector tests and `TestCommittedVectorsMatchGeneratorFormat` still count 13 top-level files.

- [ ] **Step 5: Commit**
```bash
git add pkg/core/sigvectors internal/tools/gensigvectors testdata/vectors
git commit -m "test(vectors): signed-vault vectors (signatures, env key, vault ID, canon, seed wrap)"
```

### Task 7: Package docs and ledger

**Files:**
- Modify: `docs/superpowers/notes/2026-12-rulings-and-ledger.md` (S1 done, commit hashes, Mac's calls of this plan)

- [ ] **Step 1:** Doc comments on every exported identifier (package comment states: pure Go, TEST-ONLY vectors in `testdata/vectors/signed`, formats frozen at 25.4).
- [ ] **Step 2:** Run `go vet ./pkg/core/... && go test ./pkg/core/... ./internal/tools/...` — expected: PASS. (Not the full `go test ./...`: S1 touches no CLI or app code.)
- [ ] **Step 3: Commit**
```bash
git add docs/superpowers/notes/2026-12-rulings-and-ledger.md pkg/core
git commit -m "docs: S1 signed-vault primitives done; ledger"
```

---

## Mac's calls in this plan (reversible until the 25.4 release)

- Canonical JSON = strict JCS subset (Task 4); written files are indented with signatures last.
- Signatures in named members per role (`sig`, `env_sig`, `prev_env_sig`, `root_sig`, `sigs[]`), not sidecar files (spec already chose embedded).
- Environment seed not bound to project/environment names (Task 2).
- Vault ID `pqv1-` + 52 base32 chars; short display form 20 chars in groups of 4 (Task 2).
- Deterministic ML-DSA signing (Review Focus 4).
- Vectors in `testdata/vectors/signed/` (Global Constraints).

## What S1 leaves for S2

Nothing reads or writes vault files with these primitives yet. S2 defines the file schemas (machine `signing` block, membership records, signed wraps/secrets/keyinfo/rotation-pending, signed policy, the second marker), membership and verification rules, the trust store, and the secret AAD; S4 makes `RunSignedVectors` run `testdata/vectors/signed` on the phones.

## Open questions for the user

1. Formats freeze at the 25.4 release: the labels above, the vault-ID format (`pqv1-…`, 52 chars) and its 20-character short form. Approve, or ask for a different shape (e.g. a shorter full ID), before S2 writes files with them.
