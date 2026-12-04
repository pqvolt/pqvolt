# Plan C — Windows sealers: steps only the user can do

PC is Windows 11; binary from the PR's release artifact; YubiKey PIV slot 9D is never touched.

1. **TPM sealer: AES / AES-GCM support on the wolfPKCS11 TPM token.**
   Needs Task 3's `machine upgrade --sealer tpm` wiring; use the release build
   (`-tags "pkcs11 tpm_embed"`) on a machine already enrolled with the built-in TPM module.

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

2. *(reserved: FIDO2 / YubiKey hmac-secret check, added by Task 2)*
