# Plan B — user checklist

Items only the user can do (or confirm) on the Mac mini. Commands assume a
login shell (`zsh -lc` sets DEVELOPER_DIR, GOCACHE, ...).

## 1. Build and install the Secure Enclave helper

```sh
cd ~/dev/work/nvolt-b && make nvolt-se
cp bin/nvolt-se "$(dirname "$(command -v nvolt)")/"
```

Expected: `swiftc -swift-version 6 -O -o bin/nvolt-se tools/nvolt-se/main.swift`,
no warnings. `nvolt-se version` prints `{"version":"1"}`. nvolt looks for the
helper next to its own executable, then in PATH (`NVOLT_SE_HELPER` overrides).
Without it, `nvolt machine init --key-type p256 --secure-enclave` stops with
`Secure Enclave helper nvolt-se not found (...): build it with `make nvolt-se` ...`.

## 2. Integration tests (Secure Enclave + login keychain)

Ran green unattended on 2026-12-04 (Task 4). Re-run after changes:

```sh
zsh -lc 'cd ~/dev/work/nvolt-b && make nvolt-se && go test -tags integration -v -run "SecureEnclave|KeychainSealerRoundTrip|InitSecureEnclaveMachineLive" ./internal/keyprovider/'
```

Expected:

```
--- PASS: TestSecureEnclaveECDHMatchesSoftware
--- PASS: TestKeychainSealerRoundTrip
--- PASS: TestInitSecureEnclaveMachineLive
ok   github.com/iluxav/nvolt/internal/keyprovider
```

Keychain items use service `nvolt-pq-test` and are deleted by the tests.
Check nothing is left: `security dump-keychain ~/Library/Keychains/login.keychain-db | grep -c nvolt-pq-test` → `0`.

## 3. CLI smoke test with the real service name (not run unattended)

Writes one item `nvolt-pq` / `<test machine id>` to the login keychain; the
last command deletes it. Real `~/.nvolt` is not touched (temp HOME).

```sh
T=$(mktemp -d); mkdir -p "$T/bin" "$T/proj"
cd ~/dev/work/nvolt-b && go build -o "$T/bin/nvolt" ./cmd/nvolt && cp bin/nvolt-se "$T/bin/"
cd "$T/proj"
HOME="$T" NVOLT_CONFIG= "$T/bin/nvolt" machine init --key-type p256 --secure-enclave --name smoke
HOME="$T" NVOLT_CONFIG= "$T/bin/nvolt" init
HOME="$T" NVOLT_CONFIG= "$T/bin/nvolt" push -k A=1
HOME="$T" NVOLT_CONFIG= "$T/bin/nvolt" pull
ID=$(sed -n 's/.*"id": "\(.*\)".*/\1/p' "$T/.nvolt/machines/machine-info.json" | head -1)
security delete-generic-password -s nvolt-pq -a "$ID" ~/Library/Keychains/login.keychain-db >/dev/null && echo deleted
```

Expected: `Machine initialized (Secure Enclave, hybrid)` with `Key type p256
(Secure Enclave)`; `ls -l $T/.nvolt/se` shows one 284-byte `-rw-------` blob;
`.nvolt/machines/!requires-nvolt-hybrid.json` exists in `$T/proj`; `pull`
prints `A=1`; `.nvolt/wrapped_keys/default/<id>.json` has `"version": 2` and
`"alg": "p256-ecdh"`; last line `deleted`.

## 4. Locked keychain over ssh (optional confirmation)

From another machine: `ssh mac-mini` (keychain locked in that session), then
in a vault where this machine holds a v2 wrap:

```sh
nvolt pull
```

Expected, exit status 1:

```
Error: login keychain is locked (ssh session?) — run: security unlock-keychain ~/Library/Keychains/login.keychain-db
```

A pull of an environment where this machine only holds a v1 wrap must still
work (the keychain is only read for v2 wraps).
