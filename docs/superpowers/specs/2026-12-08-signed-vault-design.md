# Signed vault changes — design

Date: 2026-12-08. Status: approved by the user 2026-12-08. Rulings quoted from the
ledger (`docs/superpowers/notes/2026-12-rulings-and-ledger.md`, sections "Finding +
design in progress: signed vault changes").

## Why

Today anyone with git write access to a vault (for example a leaked GitHub token)
can forge it without any machine key:

- **Forge an environment:** make a new master key, wrap it to every machine's public
  key (the public keys are in `machines/`), encrypt chosen values, push. Machines
  then use attacker-chosen values, and any secret added afterwards is encrypted
  with a key the attacker knows. Wraps need only public keys; `granted_by` is
  unsigned.
- **Swap a machine's public key:** edit `machines/<id>.json`. The victim machine
  just stops working, and the next grant, rewrap or **rotation** by an honest
  machine wraps the real master key to the attacker. Nothing checks the key against
  the ID or fingerprint.
- **Other edits:** add machine files, lower `policy.json`, swap `*.enc.json` files
  between keys of one environment (secret values use AES-GCM with no AAD).

Face ID on delete in the apps is app policy only. The CLI and both apps share the
Go core (`pkg/core`, `pkg/mobile` via gomobile), so one implementation serves all.

## Goals

1. In a signed vault, a machine accepts a machine entry, key wrap, secret value or
   vault-state file only if it is signed by a machine that is allowed to write it.
2. A machine's public key cannot be replaced except by a change signed by that
   machine's previous key.
3. A removed machine key never comes back through an old branch, an old commit or a
   replayed record; it comes back only through an explicit re-admission.
4. Works the same for org vaults (shared repo, pqvolt runs git) and project vaults
   (`.nvolt/` inside the project repo, the user's own git and branches).
5. New vaults are signed by default.

## Non-goals

- Detecting a file deleted without permission (user: "lossing data can happen with
  any file in git if people have write access"). Deletion is visible and recoverable
  from git history.
- Stopping an older, validly signed version of a file from coming back (switching to
  an older branch does this legitimately). Exception: removed machines (goal 3).
- Signing unsigned / upstream-compatible vaults. They stay exactly as today.
- Protecting against a compromised member machine. A member can vouch, grant and
  remove; that is what membership means. (It cannot forge other members' signatures.)

## Anti-goals (a failure even if it works)

- Merge conflicts when two branches each add a secret: today that merges cleanly
  and must keep doing so.
- Extra Face ID / PIN / touch prompts beyond the unlock the user already does for the
  same action.
- Relying on GitHub branch protection or on git history (project vaults can't).

## Approaches considered

- **A. A signature inside each file — chosen.** Each signed file carries its own
  signature over its path and content; membership events are separate small files.
  Branches merge as today. Unsigned deletion is not detected (accepted).
- **B. A + signed tombstones + local memory of seen files.** Catches silent deletes
  but warns on every switch to an older branch. Rejected: false alarms.
- **C. A signed list (manifest) per environment.** Catches deletions, but two
  branches adding secrets both edit the list: a merge conflict every time.
  Rejected (user: feature branches add secrets that get merged).

User ruling: "yeah A seems enough".

## Decided design

### 1. Trust root: a throwaway root key

User: "the key/machine that inits the repo is sort of the CA ... each cli/app needs
to save the "CA" machine key for each repo and that can never be changed", then
"would it not be like a real CA key, its used to sign the first machine and then
that root key is deleted?"

- `init` (and the opt-in switch for existing vaults, section 8) generates a random
  root key pair (same hybrid scheme as section 2, not derived from any machine),
  signs a **genesis record** and wipes the private key without storing it.
- Genesis content: format version, the root public keys, the vault layout
  (org/project), and the first member(s): machine ID + its signing public keys +
  classical/pq key fingerprints. For an opted-in existing vault, every current
  machine is listed.
- **Vault ID = fingerprint of the root public keys.** Every client pins it per
  vault (section 5). It can never change; a vault with a different genesis is a
  different vault.

### 2. Machine signing keys

User question: "isnt pq meant to be use two algos, so should signatures only use the
ML-KEM seed"; user ruling "yeah 2" (a self-wrapped signing seed).

- Each machine generates a random **signing seed** and **wraps it to itself with the
  existing hybrid wrap** (classical key + ML-KEM seed, the same scheme as an
  environment's master-key wrap, with its own context label so it can never be
  confused with a master-key wrap). Opening it needs the machine's classical key
  (often hardware: SE, TPM, YubiKey, StrongBox) **and** its ML-KEM seed: two
  independent secrets, as for the wraps.
- Two signing keys are derived from the signing seed with HKDF and distinct,
  versioned labels: **Ed25519** and **ML-DSA-65** (cloudflare/circl `sign/mldsa`;
  Go's std has no public ML-DSA yet). A signature is valid only if **both** verify.
  Forging needs breaking the hybrid wrap (both classical and ML-KEM) or both signature
  algorithms.
- Why not signing with the machine key directly: most machine keys can't sign (SE /
  StrongBox key agreement only, TPM/PKCS#11 EC `CKA_SIGN=0`, PIV key-management,
  X25519). Rejected alternative: a second hardware signing key per backend (SE signing
  key, StrongBox SIGN, TPM `CKA_SIGN`, PIV slot 9c): strongest, but a new key type in
  every backend, YubiKey slot setup and possibly extra prompts.
- The wrapped signing seed is kept locally and also published in the machine file
  (like `pq.sealed_seed`), so the machine can recover it; only that machine can open
  it. Opening it happens in the same unlock the user already does.
- Consequence: only machines with a pq block can be members of a signed vault (same
  requirement as `policy.min_scheme = hybrid`).
- The machine file gets a block with both signing public keys. The machine file is
  **self-signed** by those keys (proof of possession).

### 3. Signed files

Every file below carries an embedded `sig` member (my call: no sidecar files):
`{signer: <machine ID>, ed25519: <b64>, mldsa65: <b64>}`. The signed message is a
domain label, the vault ID, the file's **logical path relative to the vault root**
(the same for org and project layouts), and the file's content without the `sig`
member. Binding the path stops swaps between keys/environments/projects.

| File | Who may sign it |
|---|---|
| `machines/<id>.json` | the machine itself (self-signature); a key change: also the previous key (`pq.replaces` succession) |
| membership records (section 4) | any member (re-admission: see 4) |
| `wrapped_keys/<env>/<id>.json` | a member **and** the environment key (section 3a) |
| `secrets/<env>/<KEY>.enc.json` | a member **and** the environment key |
| `keyinfo/<env>.json` | a member **and** the environment key; on rotation also the previous environment key |
| `rotation-pending/<env>.json` | a member **and** the environment key |
| `policy.json` | any member |

### 3a. Environment signing keys (access is a real boundary)

User question: "if CI only has prod access, how would it get the staging master key
to rewrap it?"; user ruling "yes" to the per-environment key. Without it, a member
without access to an environment could replace that environment's key (make a new
one, wrap it to every machine, plant values, sign as a member).

- Each environment's signing key pair (Ed25519 + ML-DSA-65, both must verify) is
  derived from its master key with HKDF and its own label. Only a machine that holds
  the master key can sign with it; verifying needs only the public key, published
  in `keyinfo/<env>.json`.
- Files that need access to the environment (wraps, secrets, keyinfo,
  rotation-pending) carry **two** signatures: the writing member's (who) and the
  environment key's (has access).
- **Rotation:** the new `keyinfo/<env>.json` is signed by the new environment key and
  by the **previous** one (a handover). Each machine's trust store remembers every
  environment's current public key and accepts a new one only through such a
  handover. Switching to an older branch that shows an earlier key in that chain is
  accepted (older signed content is a non-goal); a different successor of a key
  already succeeded is refused (fork).
- **Creating an environment:** the first `keyinfo/<env>.json` is signed by a member
  and the new environment key. A machine that already knows that environment name
  refuses a re-creation (continuity); a fresh clone can't tell (first-contact limit).
- Known limits: a machine revoked without rotation still knows the key and can sign
  as the environment until the rotation (same as today: it can also read values); a
  race right after a revoke, where the revoked machine pushes a competing rotation
  first, is refused by machines that already saw the honest rotation but may be
  accepted by machines that had not synced yet.
- Phones derive the environment key at `Unlock` (they have the master key then) and
  wipe it with the master key.

Signed vaults split today's per-project `keyinfo.json` and `.rotation-pending.json`
into one file per environment (my call): a member with access to one environment can
then sign its own changes, and parallel branches merge.

For an org vault the logical path is relative to the repo root and so includes
`<project>/`; for a project vault it is relative to `.nvolt/`. One genesis per org
repo (the shared `machines/`). Renaming an org project means a member with access
re-signs its files; moving a project vault into an org vault is not supported
without re-signing (my calls).

In signed vaults the secret file's AES-GCM AAD also binds project, environment and
key name (today it is nil), so a ciphertext can't be copied to another key by a
member who never had the master key (my call; signed vaults are a new format
anyway).

Size: one hybrid signature is about 3.4 KB (Ed25519 64 B + ML-DSA-65 3309 B) before
base64.

### 4. Membership records

Each event is **its own small file** (merges cleanly), signed, and never deleted:

- **Genesis** (section 1).
- **Vouch:** a member vouches for a new machine: its machine ID, signing public keys
  and key fingerprints. A machine becomes a member once vouched. **The first grant to
  a machine writes the vouch** if there is none yet, so today's flow (phone joins,
  laptop grants) stays one step. My call.
- **Removal:** any member may remove any member (user: "yea any member seems fine").
  The record lists the machine ID and its key fingerprints. The format allows more
  than one signature so a two-signature rule can be added later without a format
  change.
- **Re-admission:** user ruling "if we are fixing stuff I think B is the better fix":
  a removed key comes back only through a new signed record that **contains the hash
  of the removal record**. Nothing signed before the removal can contain that hash,
  so old vouches can't be replayed. Ordering is by reference, not by time (signatures
  carry no trustworthy time).
- **What a removal does to the removed machine's earlier signatures** (my call,
  same "by reference" idea): the removal record lists the path and content hash of
  every file in the vault that the removed machine signed and that stays valid
  (secrets, wraps it granted, vouches it made, policy). The remover computes the
  list from its checkout (checking signatures needs public keys only, no
  environment access). A file signed by a removed key is valid only if listed in a
  removal record; anything it signs later can't be listed, so it is refused. No
  re-signing of the vault is needed on removal.
- **A machine that lost its keys** (reinstalled phone, reset keychain, lost
  YubiKey). User question: "why does it matter if a machine keeps or get a new id,
  when it lost its key?" It doesn't: a machine ID is `<name>-<7 chars of the
  classical key fingerprint>`, and the machine must be granted again either way.
  So no special key-change path, only the existing rules:
  - keys still available (normal `machine upgrade`): the change is signed by the
    previous key (continuity); the signing seed is re-wrapped to the new keys and
    the signing keys stay the same;
  - classical key lost: the new key gives a new ID; remove the old machine, the new
    one joins and is vouched like any new machine;
  - only the pq seed lost (same classical key, same ID, e.g. `machine upgrade
    --force`): remove, then re-admit with the new keys through a record that
    references the removal (as above).
- `machine add` (registering someone else's public key) writes a vouch without a
  self-signature from the added machine; the added machine's self-signature arrives
  with its first own write. Builder: decide whether such a machine may be granted
  before it has self-signed (see "Left to the builder").

### 5. What each machine remembers (local trust store)

Per vault, in `~/.nvolt` (CLI) and the app's data directory (apps), never in the repo:

- the pinned **vault ID** (root fingerprint), looked up by the vault's location:
  org vaults by remote URL, project vaults by the project's git remote URL plus
  `.nvolt/`, falling back to the absolute path (my call). A location pinned as
  signed that later shows no genesis or no signed marker is refused (no silent
  downgrade to unsigned);
- **key continuity:** the signing and encryption public keys accepted for every
  machine ID; a different key for a known ID is refused unless the change is signed
  by the previous key;
- **revocation memory:** every removal record seen (by hash). A removed key is
  refused even if a branch or old commit lists it, until a re-admission that
  references that removal is seen.

**First contact** is when a machine pins the vault ID: on join, on first clone, or
on the first sync after an existing vault opts in. My calls:

- the QR link (`pqvolt mobile link`) carries the vault ID; the app pins it from the
  QR, never from the repo;
- CLI `join` shows the vault ID and asks for confirmation, or takes it as a flag for
  scripts;
- after an opt-in, other machines show the new vault ID **and the member list** on
  their next sync and ask once (user: "I feel like asking is enought?"). Known limit:
  someone with git write access could do the opt-in first with their own key in the
  member list; the prompt's member list is what lets the user spot that.

### 6. Verification rules

- A file is used only if its signature verifies, the signer is a member (chain back
  to genesis, not removed or listed in a removal record, key matches the trust store),
  the file is allowed for that signer (table in section 3) and, where required, the
  environment signature verifies against the environment key in the trust store
  (section 3a).
- A file that fails is **never used**. The operation that needs it fails with a
  message naming the file and the reason. Listing screens may show it as "unverified"
  instead of failing the whole list. Builder: exact UX per command and screen.
- Before wrapping a master key for a machine (grant, rewrap, rotate), the writer
  checks that machine's membership and key continuity. This closes the key-swap
  attack, including during rotation.
- `vault verify` checks every signature in the vault and reports all failures.

### 7. Phones: no extra prompts

`Unlock` today unseals the seed, unwraps the master key and wipes the seed
(`pkg/mobile/repo.go:640-645`). In a signed vault it also unwraps the signing seed
(same classical key and ML-KEM key, same Face ID), derives the two signing keys and
keeps them **next to the master key**, wiped together on lock (background,
inactive, 30 s timers, as today). Put / Delete / Grant / Revoke sign with them. Join
signs with the fresh seed it just created. My call.

CLI commands that today write without unsealing (for example `machine rm
--no-rotate`, `vault policy`) now need one unseal to sign: one prompt where the
sealer needs one.

### 8. Default, opt-out, opt-in, compatibility

User: "if pqvolt is used I think it should be default at init, and an opt out if you
really want, since v1 has the forgery risk".

- `init` creates signed vaults by default; an opt-out flag (for example
  `init --unsigned`) keeps today's unsigned format. Upstream-compatible vaults
  (RSA-only, no marker) are never changed by this feature.
- Existing vaults opt in with a **one-way** policy switch (for example
  `vault policy --signed`). It requires a pq block on every machine (like
  `min_scheme = hybrid`), creates the root, signs genesis with every current machine
  as a member, and re-signs every existing file with the opting-in machine's key.
  The opting-in machine must therefore have access to every environment, or the
  switch is refused and names the environments.
- Signed vaults must stop **upstream nvolt and older pqvolt builds** from writing
  (they would write unsigned files): bump the fail-closed marker or add a second one,
  following the existing marker pattern (`model.MarkerContent`, `EnsureMarker`).

### 9. Secrets encrypted with an older key (repair)

A secret added on one branch while another branch rotates the environment ends up,
after both merge, encrypted with the old key, which no machine holds any more
(exists today too; git merges it cleanly). User: "I dont think adding key and rotate
in another would happen often, and K1 would still exist in the git history, so could
vault verify fix this case?"

- In signed vaults every secret records the **ID of the master key** it was
  encrypted with (inside the signed content and the GCM AAD). The key ID is derived
  from the key itself (a keyed hash with a fixed label), not random as today's
  `keyinfo` key_id, so a key found in history can be checked against it.
  `keyinfo/<env>.json` holds the current key ID.
- `pqvolt vault verify` reports secrets whose key ID is not current, with a clear
  message instead of a bare decryption error.
- `pqvolt vault verify --fix` reads the git history of the machine's own wrap file
  for that environment, opens old versions with its own keys until the recovered key
  matches the secret's key ID (the old wrap's signature is checked too), decrypts the
  secret, re-encrypts it with the current key and signs it. Push as usual. Reading
  git history is allowed here because everything read is verified.
- Only a machine that held the old key can repair; otherwise verify says which
  machines could.
- If that rotation followed a revocation, the repair warns that the removed machine
  could read this value and suggests changing it.
- Old keys are not kept under new ones (that would hand every later-granted machine
  all old values in history).

## Related change, done FIRST (user: "3 sure")

**Refuse rewritten history** in the shared vault repo (CLI global mode and the apps).
Both clients accept a force-pushed remote silently today: mobile `syncPull` merges
from the merge base (`pkg/mobile/git.go:309-323`), the CLI runs `git pull --rebase`
(`internal/git/git.go:35`). Proposed: accept the remote only if it descends from the
local head; otherwise stop with a clear error, plus an explicit way to accept a
deliberate rewrite. Does not apply to project vaults (pqvolt runs no git there).
Its own small change, planned and shipped before the signing work.

## Left to the builder

- Canonical encoding of the signed content (one Go implementation serves CLI and
  apps, but it must be byte-exact and stable; unknown JSON fields that
  `PublishMachinePQ` keeps must be covered or rejected), HKDF labels, record schema,
  file names for genesis and membership records (must not be read as machines by
  `ListMachines`, cf. `model.IsMarker`), the marker change.
- Cross-platform test vectors in `testdata/vectors` (run by `Client.RunVectors` on the
  phones) for derivation, signing and verification.
- Exact refusal texts and UX per command/screen within section 6.
- Whether `machine add` machines can be granted before they self-sign.
- Plan order (core, CLI, Android, iOS, migration), following the existing A-E plan
  split in `docs/superpowers/plans/`.
