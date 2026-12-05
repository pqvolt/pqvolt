# rc2 full test

(Skeleton: the main controller fills in the other sections.)

## Sealed seed in the vault (item 20G)

- PC, YubiKey (fido2 sealer): `pqvolt machine upgrade` on the existing machine; check machines/<id>.json has `pq.sealed_seed` with `"sealer": "fido2"` and the ~/.nvolt/pq/<id>.sealed blob starts with `NVPQ2`.
- PC, fresh home: `set NVOLT_CONFIG=%TEMP%\nvolt-fresh` (empty), the same YubiKey: `pqvolt join --pkcs11 --pkcs11-uri "pkcs11:token=<label>;id=%18;type=private" <org/repo>` (always the explicit URI of the TEST key in slot 95, so the real 9D key is never enrolled) → "This key is already registered in the vault as machine <id>", PIN + touch, "Recovered the pq seed from the vault (sealer fido2)"; then `pqvolt pull -e <v2 env>` works; no second machine appears in machines/.
- The fresh home on the SAME PC gets the same machine ID (hostname + key fingerprint); that case failed before 92525b7 ("this machine has no PQ key loaded") and must now recover the same way.
- Lost cache: delete ~/.nvolt/pq/<id>.sealed, `pqvolt pull` → works (vault copy, PIN + touch), the file is back.
- TPM machine (opt-in): `pqvolt machine upgrade --publish-sealed`; delete ~/.nvolt/pq, pull works on the same PC.
- Refusals: `--publish-sealed` on a Mac Secure Enclave/keychain machine is refused; a sealed_seed copied into another machine's file does not unseal.
