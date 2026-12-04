# User checklist (items only the user can do)

Collected during the unattended run. See plan index for the end-to-end sequence.

1. **Windows TPM sealer (plan C Task 1) — verify on the PC.** The `tpm` sealer
   (PKCS#11 AES-GCM key `nvolt-pq-seal-<machineID>` on the wolfPKCS11 TPM token)
   is only tested against SoftHSM2 and cross-compiled. On the Windows PC with the
   release build (`-tags "pkcs11 tpm_embed"`), once Task 3 wires `machine upgrade
   --sealer tpm`: run it, confirm whether it printed
   `TPM supports only AES-128 for sealing (≈64-bit post-quantum margin)` (i.e. the
   TPM backend rejected AES-256) or an error suggesting `--sealer software`
   (no AES/GCM at all), then run a pull to confirm the seed unseals without a
   second PIN prompt. Report the outcome (AES-256 / AES-128 / unsupported).
