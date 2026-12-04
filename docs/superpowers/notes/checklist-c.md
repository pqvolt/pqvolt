# Plan C — Windows sealers: steps only the user can do

PC is Windows 11; binary from the PR's release artifact; YubiKey PIV slot 9D is never touched.

1. **TPM sealer: AES / AES-GCM support on the wolfPKCS11 TPM token.**
   Needs Task 3's `machine upgrade --sealer tpm` wiring; use the release build
   (`-tags "pkcs11 tpm_embed"`) on a machine already enrolled with the built-in TPM module.
   If `nvolt` is not on PATH, run the commands from the folder holding the unzipped artifact
   and use `.\nvolt.exe` in place of `nvolt`.

   ```powershell
   nvolt machine upgrade --sealer tpm
   nvolt pull            # any vault/project: unseals the seed
   ```

   Expected, one of:
   - **AES-256 (best):** upgrade succeeds with no warning; `pull` works and asks for the
     PIN at most once (no second prompt for the sealer).
   - **AES-128 fallback:** upgrade succeeds and prints exactly
     `TPM supports only AES-128 for sealing (≈64-bit post-quantum margin)`; `pull` as above.
   - **Unsupported:** upgrade fails with an error ending in
     ``use `nvolt machine upgrade --sealer software` instead``. Run
     `nvolt machine upgrade --sealer software` instead.

   Report which of the three you got.

   Note on the unsupported case: if the token could create the AES key but then refused
   CKM_AES_GCM, an unused key object labelled `nvolt-pq-seal-<machineID>` stays on the TPM
   token. It is harmless: it is non-extractable, nothing else uses that label, and a
   later `--sealer tpm` attempt reuses it instead of creating another. nvolt has no command
   to delete it; leave it in place (it is removed if the TPM token is ever re-initialised).

2. **FIDO2 sealer: YubiKey hmac-secret through webauthn.dll.**
   This needs Task 3's `machine upgrade --sealer fido2` wiring, which **does not exist yet**.
   Run the step once a PR that contains it has a Windows release artifact. Use a normal
   (non-admin) PowerShell window with the YubiKey plugged in. If `nvolt` is not on PATH, run
   the commands from the folder holding the unzipped artifact and use `.\nvolt.exe` in place
   of `nvolt`. Background: `docs/superpowers/notes/2026-12-C-webauthn-notes.md`.

   Before (record the output):

   ```powershell
   ykman piv info                 # note the slot 9D certificate (subject, fingerprint)
   ykman fido credentials list    # asks for the FIDO2 PIN; note the list
   ```

   Then:

   ```powershell
   nvolt machine upgrade --sealer fido2
   nvolt pull            # any vault/project: unseals the seed in a new process
   nvolt pull            # again: same result, so the derived key is stable
   ```

   Expected:
   - `upgrade`: **two** Windows Security prompts, each asking for touch + the FIDO2 PIN
     (first creates the credential, second derives the key). It must not offer Windows
     Hello/face/fingerprint as the choice; if it does, report it. It succeeds with no gate error.
     A gate error would read "needs Windows WebAuthn API version 4 or later … this Windows
     reports version N"; report N if you see it.
   - each `pull`: **one** prompt (touch + PIN) and decryption works.
   - Exactly one credential, RP ID `nvolt.local`, user = this machine's ID. It is a
     *non-discoverable* credential, so it is stored only as the credential ID inside
     `~\.nvolt\pq\<machineID>.sealed` and takes no slot on the key. **`ykman fido credentials
     list` shows only discoverable credentials, so its list must be the same as before**
     (no `nvolt.local` entry). If an `nvolt.local` entry does appear, report it: that would
     mean Windows made it resident.
   - `ykman piv info` after: the slot 9D certificate is the same as before (PIV is never touched).

   Optional negative check (only if you have a **second** YubiKey; never reset the FIDO
   application of your main key): plug in only the other key and run `nvolt pull`. Expected:
   an error saying the FIDO2 credential is no longer on this security key and the sealed seed
   is unrecoverable, with "re-run `nvolt machine upgrade --force` after another machine
   re-grants access". The error may instead be "cancelled or timed out … if Windows said this
   security key is not recognised …" after you close the "not recognised" dialog. Report
   which one, and the HRESULT shown. Plug the main key back in afterwards; `pull` works again.
   (Recovery after a real reset, `nvolt machine upgrade --force`, never reuses the old
   credential ID: it creates a fresh non-discoverable credential, so expect the two prompts
   of a first upgrade again.)

   Report: the two prompt counts, whether pull worked twice, the before/after ykman outputs,
   and the negative-check message if you ran it.
