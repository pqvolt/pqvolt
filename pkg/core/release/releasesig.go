package release

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/iluxav/nvolt/pkg/core/sign"
)

// Release signatures (user ruling 3, 2026-12-11: "use our own hybrid
// signature"). Every release's release.json is signed with pqvolt's own
// hybrid key (pkg/core/sign: Ed25519 + ML-DSA-65, BOTH must verify) and the
// signature is published next to it as release.json.sig. self-update verifies
// it with the keys compiled into the binary (keys.go) before it reads any
// field of release.json.
//
// The signed message is the domain-separation label, one NUL byte and the
// EXACT bytes of release.json:
//
//	"pqvolt/release-json/v1" || 0x00 || release.json
//
// release.json.sig is one line of JSON (SigFormat), small and canonical (the
// field order below, no spaces, a trailing newline):
//
//	{"format":"pqvolt-release-sig/v1","label":"pqvolt/release-json/v1",
//	 "key":"SHA256:<fingerprint of the signing key>",
//	 "ed25519":"<base64>","mldsa65":"<base64>"}
//
// Anything else is refused: another format or label, unknown fields, a key
// the family does not trust, either half failing.
const (
	SigFormat      = "pqvolt-release-sig/v1"
	ReleaseJSONSig = "pqvolt/release-json/v1" // the label
	MaxSigSize     = 16 << 10
)

// ErrBadReleaseSig is wrapped by every release.json signature failure.
var ErrBadReleaseSig = errors.New("release.json signature does not verify")

// UntrustedKeyError is wrapped (next to ErrBadReleaseSig) when a well-formed
// signature file names a key this build does not trust, before any
// signature bytes are checked. self-update uses it, and only it, to step
// through an older release after a key rotation: the signature is not
// verified, so it says nothing about who signed; a bad signature of a
// trusted key is never this error.
type UntrustedKeyError struct{ Key string }

func (e *UntrustedKeyError) Error() string {
	return fmt.Sprintf("signed by key %q, which this pqvolt does not trust", e.Key)
}

type sigJSON struct {
	Format  string `json:"format"`
	Label   string `json:"label"`
	Key     string `json:"key"`
	Ed25519 string `json:"ed25519"`
	MLDSA65 string `json:"mldsa65"`
}

func sigMessage(label string, data []byte) []byte {
	m := make([]byte, 0, len(label)+1+len(data))
	m = append(m, label...)
	m = append(m, 0)
	return append(m, data...)
}

// SignReleaseJSON signs data (the exact release.json bytes) and returns the
// release.json.sig file.
func SignReleaseJSON(k *sign.PrivateKey, data []byte) ([]byte, error) {
	return signLabeled(k, ReleaseJSONSig, data)
}

// signLabeled signs label || 0x00 || data and returns the .sig file.
func signLabeled(k *sign.PrivateKey, label string, data []byte) ([]byte, error) {
	s, err := k.Sign(sigMessage(label, data))
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(sigJSON{
		Format:  SigFormat,
		Label:   label,
		Key:     k.Public().Fingerprint(),
		Ed25519: base64.StdEncoding.EncodeToString(s.Ed25519),
		MLDSA65: base64.StdEncoding.EncodeToString(s.MLDSA65),
	})
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// VerifyReleaseJSON checks sigFile (release.json.sig) over data (the exact
// release.json bytes) against trusted. It returns the fingerprint of the key
// that signed. Fail closed: no trusted key, a malformed or unknown-format
// file, another label, a key not in trusted, or either half failing is an
// error wrapping ErrBadReleaseSig.
func VerifyReleaseJSON(trusted []sign.PublicKey, data, sigFile []byte) (string, error) {
	return verifyLabeled(trusted, ReleaseJSONSig, SigName, ErrBadReleaseSig, data, sigFile)
}

// verifyLabeled checks sigFile (named sigName in errors) over label ||
// 0x00 || data; every failure wraps errBad. The label must be exactly label
// both in the file and in the signed message, so a signature made for one
// label never verifies for another.
func verifyLabeled(trusted []sign.PublicKey, label, sigName string, errBad error, data, sigFile []byte) (string, error) {
	fail := func(format string, a ...any) (string, error) {
		return "", fmt.Errorf("%w: %s", errBad, fmt.Sprintf(format, a...))
	}
	if len(trusted) == 0 {
		return fail("this pqvolt trusts no signing key for its family")
	}
	if len(sigFile) == 0 || len(sigFile) > MaxSigSize {
		return fail("%s is empty or larger than %d bytes", sigName, MaxSigSize)
	}
	dec := json.NewDecoder(bytes.NewReader(sigFile))
	dec.DisallowUnknownFields()
	var j sigJSON
	if err := dec.Decode(&j); err != nil {
		return fail("%s: %v", sigName, err)
	}
	if dec.More() {
		return fail("%s: trailing data", sigName)
	}
	if j.Format != SigFormat {
		return fail("%s: format %q is not %s", sigName, j.Format, SigFormat)
	}
	if j.Label != label {
		return fail("%s: label %q is not %s", sigName, j.Label, label)
	}
	var pub *sign.PublicKey
	for i := range trusted {
		if fp := trusted[i].Fingerprint(); fp != "" && fp == j.Key {
			pub = &trusted[i]
			break
		}
	}
	if pub == nil {
		return "", fmt.Errorf("%w: %w", errBad, &UntrustedKeyError{Key: j.Key})
	}
	ed, err1 := base64.StdEncoding.Strict().DecodeString(j.Ed25519)
	ml, err2 := base64.StdEncoding.Strict().DecodeString(j.MLDSA65)
	if err1 != nil || err2 != nil {
		return fail("%s: signature is not base64", sigName)
	}
	if err := sign.Verify(*pub, sigMessage(label, data), sign.Signature{Ed25519: ed, MLDSA65: ml}); err != nil {
		return fail("%v", err)
	}
	return j.Key, nil
}

// Signing key files (`pqvolt release-key generate`): two lines, the format
// and the base64 32-byte seed of a pkg/core/sign key. Mode 0600.
const keyFileHeader = "pqvolt-release-signing-key/v1"

// EncodeSigningKey is the key file content for seed.
func EncodeSigningKey(seed []byte) []byte {
	return []byte(keyFileHeader + "\n" + base64.StdEncoding.EncodeToString(seed) + "\n")
}

// ParseSigningKey reads a key file's content.
func ParseSigningKey(b []byte) (*sign.PrivateKey, error) {
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) != 2 || lines[0] != keyFileHeader {
		return nil, fmt.Errorf("not a %s file", keyFileHeader)
	}
	seed, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(seed) != sign.SeedSize {
		return nil, fmt.Errorf("not a %s file (bad seed)", keyFileHeader)
	}
	defer clear(seed)
	return sign.NewKeyFromSeed(seed)
}

// LoadSigningKey reads a key file; on Unix it must not be readable by group
// or others.
func LoadSigningKey(path string) (*sign.PrivateKey, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by group or others (mode %v); chmod 600 it", path, fi.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer clear(b)
	k, err := ParseSigningKey(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return k, nil
}
