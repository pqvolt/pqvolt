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

## 5. Org-vault live check (ran unattended 2026-12-05, all plan B steps green)

Full log: `docs/superpowers/notes/2026-12-B-live-check.md`. Nothing for you to
do unless you want to re-run it. Two setup facts you need for any temp-HOME
run against GitHub:

- `nvolt init --repo` / `nvolt join` accept only `org/repo` and clone over SSH
  (`git@github.com:`). A full `https://` URL is rejected. With a temp HOME, use
  HTTPS via gh credentials:
  `GIT_CONFIG_GLOBAL=~/.gitconfig GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=url.https://github.com/.insteadOf GIT_CONFIG_VALUE_0=git@github.com:`
- `~/.gitconfig` has no `user.name`/`user.email`, so nvolt's auto-commit fails
  with `Author identity unknown`. Set `GIT_AUTHOR_NAME/EMAIL` and
  `GIT_COMMITTER_NAME/EMAIL` for the run (or add an identity to ~/.gitconfig).

To confirm the run left nothing in the keychain:
`security dump-keychain ~/Library/Keychains/login.keychain-db | grep -c '"svce"<blob>="nvolt-pq"'` → `0`.
(Only true while the real `~/.nvolt` machine has no keychain sealer. Once you
run `nvolt machine upgrade` on your real identity with the keychain sealer,
expect exactly your own machine id.)

The test vault `vanlid/nvolt-test-vault` now holds test data: policy hybrid,
marker, 2 test machines, project `demo`. Reset it by removing everything
except README.md if you want a clean slate.

Pre-existing issues found (not plan B, not fixed): `nvolt machine rm`/`machine
add` in an org vault fail at `git add .nvolt`, and rm leaves project wraps in
place; `vault verify` does not understand org vaults; aborted confirmations
exit 0. Details are in F1-F6 of the live-check notes.
