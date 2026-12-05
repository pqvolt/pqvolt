# pqvolt rc2 release notes (draft)

Draft; other items add their own sections. Not released.

## wolfPKCS11 2.2 token format

The built-in TPM module (Windows and Linux `pqvolt` builds with the TPM module, and the
`tpm-static` Linux build) moves from wolfPKCS11 2.1.0 to 2.2.0 (with wolfTPM 4.2.0 and wolfSSL
5.9.4). wolfPKCS11 2.2 rewrites the TPM token store in a format 2.1 cannot read (the sealing key
`nvolt-pq-seal-<machine id>` included), so after the first rc2 command on a TPM machine, rc1 and
older binaries can no longer use that token.

Before the first rc2 command that opens the built-in TPM module on a token store written by an
older build, pqvolt copies the store folder (`<config>/pkcs11`, i.e. `%USERPROFILE%\.nvolt\pkcs11`
on Windows and `~/.nvolt/pkcs11` on Linux, or under `NVOLT_CONFIG`/`PQVOLT_CONFIG` when set) to
`<config>/pkcs11.backup-wolfpkcs11-2.1-<YYYYMMDD>` (a numeric suffix is added if that folder
exists; an existing folder is never overwritten) and prints exactly one line:

    Backed up your TPM token store to <path>. wolfPKCS11 2.2 rewrites it, so pqvolt/nvolt rc1 and older cannot use the token afterwards (to go back, restore that folder).

This happens once (`<config>/pkcs11.backup-done` records it). If the copy fails, pqvolt does not
open the TPM token and says why; nothing is converted. To go back to an older binary, restore the
backup folder as `<config>/pkcs11`. Fresh token stores (first use with rc2) need no backup.
YubiKey and other external PKCS#11 modules (OpenSC) are not affected.

wolfPKCS11 2.2 also limits the token store path: pqvolt refuses to open the built-in TPM module
when the store path is longer than 64 characters, because 2.2 would silently fail to save key
changes there. Keep `NVOLT_CONFIG` (or `WOLFPKCS11_TOKEN_PATH`) short.
