package mobile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iluxav/nvolt/internal/vault"
	"github.com/iluxav/nvolt/pkg/core/atomicfile"
	"github.com/iluxav/nvolt/pkg/core/dotenv"
	"github.com/iluxav/nvolt/pkg/core/otp"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// Typed values (rc2): a secret whose value starts with "pqvolt:" is an OTP
// entry, an icon pack or a file (pkg/core/pqvalue). The apps never get one
// as text: Reveal refuses them, ListSecretTypes says what each key is, and
// the typed calls (otp.go, iconpack.go, the file calls below) hand out only
// what the screen needs. A file's or a pack's bytes leave the library only
// through SecretBytes or SaveSecretFile; an OTP seed only through
// RevealOTPSeed, RevealOTPURI or OTPShareURI. A value of an unknown pqvolt type is never
// handed out ("update pqvolt"). Copy as .env skips every typed value.

// Secret types reported by ListSecretTypes.
const (
	typePlain   = "plain"
	typeUnknown = "unknown" // a pqvolt: type this build does not know
)

// errTyped is Reveal's refusal of a typed value.
func errTyped(key, typ string) error {
	switch typ {
	case pqvalue.TypeOTP:
		return fmt.Errorf("%s is an OTP entry: it is shown as a code (RevealOTPSeed shows the seed)", key)
	case pqvalue.TypeIconPack:
		return fmt.Errorf("%s is an icon pack: it is not shown as text", key)
	case pqvalue.TypeFile:
		return fmt.Errorf("%s is a file: save or share it, it is not shown as text", key)
	}
	return fmt.Errorf("%s: unsupported pqvolt value: %w", key, pqvalue.ErrUnknownType)
}

// secretValue decrypts one stored value (the prefix kept). Caller holds c.mu.
// In a signed vault the file is verified first (Signed.RevealSecret).
func (c *Client) secretValue(repoID, project, environment, key string) (string, error) {
	if !keyName.MatchString(key) {
		return "", fmt.Errorf("invalid key name %q", key)
	}
	v, _, err := c.envVault(repoID, project, environment)
	if err != nil {
		return "", err
	}
	sr, err := c.signedFor(repoID, project)
	if err != nil {
		return "", err
	}
	mk, _, err := c.masterKey(repoID, project, environment)
	if err != nil {
		return "", err
	}
	defer clear(mk)
	if sr != nil {
		val, err := sr.sv.RevealSecret(environment, key, mk)
		if err != nil {
			return "", err
		}
		return val, sr.commit()
	}
	es, err := vault.LoadEncryptedSecret(paths(v), environment, key)
	if err != nil {
		return "", err
	}
	return vault.DecryptSecret(mk, es)
}

// envValues decrypts every secret of environment (stored values, prefix
// kept). strict: the first secret that does not decrypt or verify fails the
// call (naming the key); otherwise such keys are returned in failed (key ->
// error) and the rest still decrypt. Caller holds c.mu.
func (c *Client) envValues(repoID, project, environment string, strict bool) (vals map[string]string, failed map[string]error, err error) {
	v, _, err := c.envVault(repoID, project, environment)
	if err != nil {
		return nil, nil, err
	}
	sr, err := c.signedFor(repoID, project)
	if err != nil {
		return nil, nil, err
	}
	mk, _, err := c.masterKey(repoID, project, environment)
	if err != nil {
		return nil, nil, err
	}
	defer clear(mk)
	dir := paths(v).GetSecretsPath(environment)
	if sr != nil {
		dir = filepath.Join(sr.sv.SecretsDir, environment)
	}
	es, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	vals, failed = map[string]string{}, map[string]error{}
	for _, e := range es {
		key, ok := strings.CutSuffix(e.Name(), secretSuffix)
		if e.IsDir() || !ok || !keyName.MatchString(key) {
			continue // a file name that is no key name cannot inject a line (review 25.4 C-N3)
		}
		var val string
		var derr error
		if sr != nil {
			val, derr = sr.sv.RevealSecret(environment, key, mk)
		} else {
			enc, lerr := vault.LoadEncryptedSecret(paths(v), environment, key)
			if derr = lerr; lerr == nil {
				val, derr = vault.DecryptSecret(mk, enc)
			}
		}
		if derr != nil {
			if strict {
				return nil, nil, fmt.Errorf("%s: %w", key, derr)
			}
			failed[key] = derr
			continue
		}
		vals[key] = val
	}
	if sr != nil {
		if err := sr.commit(); err != nil {
			return nil, nil, err
		}
	}
	return vals, failed, nil
}

// typedValue decrypts key and decodes it as a typed value of type want.
// Caller holds c.mu.
func (c *Client) typedValue(repoID, project, environment, key, want string) (pqvalue.Value, error) {
	val, err := c.secretValue(repoID, project, environment, key)
	if err != nil {
		return pqvalue.Value{}, err
	}
	info := pqvalue.Type(val)
	if !info.Typed {
		return pqvalue.Value{}, fmt.Errorf("%s is not %s", key, typeArticle(want))
	}
	if !info.Known {
		return pqvalue.Value{}, errTyped(key, "")
	}
	if info.Type != want {
		return pqvalue.Value{}, fmt.Errorf("%s is not %s", key, typeArticle(want))
	}
	return pqvalue.Unwrap(val)
}

func typeArticle(t string) string {
	switch t {
	case pqvalue.TypeOTP:
		return "an OTP entry"
	case pqvalue.TypeIconPack:
		return "an icon pack"
	case pqvalue.TypeFile:
		return "a file"
	}
	return t
}

// secretTypeJSON is one ListSecretTypes entry.
type secretTypeJSON struct {
	Key string `json:"key"`
	// Type: plain, otp, iconpack, file, unknown; "" with Error set.
	Type string `json:"type"`
	// Label: an OTP entry's "Issuer (Account)"; an icon pack's name.
	Label string `json:"label,omitempty"`
	// Name and Size: a file's stored name and its size in bytes (also the
	// ZIP size of an icon pack).
	Name  string `json:"name,omitempty"`
	Size  int    `json:"size,omitempty"`
	Error string `json:"error,omitempty"`
}

// ListSecretTypes returns JSON [{"key","type","label","name","size","error"}]
// for every secret of environment, sorted by key: type is "plain", "otp",
// "iconpack", "file" or "unknown" (a pqvolt type this build does not know:
// show "unsupported pqvolt value", never the value). label is an OTP
// entry's "Issuer (Account)" or an icon pack's name; name and size describe
// a file (size also for an icon pack). A secret that does not decrypt or
// verify has type "" and error set (the others are still listed). No value,
// seed or file content is returned. The environment must be unlocked.
func (c *Client) ListSecretTypes(repoID, project, environment string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	vals, failed, err := c.envValues(repoID, project, environment, false)
	if err != nil {
		return "", err
	}
	out := []secretTypeJSON{}
	for k, v := range vals {
		out = append(out, describeValue(k, v))
	}
	for k, e := range failed {
		out = append(out, secretTypeJSON{Key: k, Error: e.Error()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return jsonString(out)
}

func describeValue(key, val string) secretTypeJSON {
	info := pqvalue.Type(val)
	switch {
	case !info.Typed:
		return secretTypeJSON{Key: key, Type: typePlain}
	case !info.Known:
		return secretTypeJSON{Key: key, Type: typeUnknown}
	}
	d := secretTypeJSON{Key: key, Type: info.Type}
	pv, err := pqvalue.Unwrap(val)
	if err != nil {
		d.Error = err.Error()
		return d
	}
	switch info.Type {
	case pqvalue.TypeOTP:
		if k, err := otp.Parse(string(pv.Data)); err == nil {
			d.Label = k.Name()
		} else {
			d.Error = err.Error()
		}
	case pqvalue.TypeIconPack:
		d.Size = len(pv.Data)
		if p, err := parsePackCached(pv.Data); err == nil {
			d.Label = p.Name
		} else {
			d.Error = err.Error()
		}
	case pqvalue.TypeFile:
		d.Name, d.Size = pv.Name, len(pv.Data)
	}
	return d
}

type fileInfoJSON struct {
	Name string `json:"name"`
	Size int    `json:"size"`
}

// FileSecretInfo returns JSON {"name","size"} of a file secret (its stored
// file name and size in bytes), never its content. The environment must
// be unlocked.
func (c *Client) FileSecretInfo(repoID, project, environment, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, err := c.typedValue(repoID, project, environment, key, pqvalue.TypeFile)
	if err != nil {
		return "", err
	}
	return jsonString(fileInfoJSON{Name: v.Name, Size: len(v.Data)})
}

// SecretBytes returns the content of a file secret (the original bytes) or
// of an icon pack (the plain ZIP), for the app's Share sheet. Only on an
// explicit user action (behind the Reveal unlock). Any other value is
// refused: OTP entries have their own calls, plain values are text (Reveal).
func (c *Client) SecretBytes(repoID, project, environment, key string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.secretBytes(repoID, project, environment, key)
}

func (c *Client) secretBytes(repoID, project, environment, key string) ([]byte, error) {
	val, err := c.secretValue(repoID, project, environment, key)
	if err != nil {
		return nil, err
	}
	info := pqvalue.Type(val)
	switch {
	case !info.Typed:
		return nil, fmt.Errorf("%s is not a file or an icon pack", key)
	case !info.Known:
		return nil, errTyped(key, "")
	case info.Type != pqvalue.TypeFile && info.Type != pqvalue.TypeIconPack:
		return nil, fmt.Errorf("%s is not a file or an icon pack", key)
	}
	pv, err := pqvalue.Unwrap(val)
	if err != nil {
		return nil, err
	}
	return pv.Data, nil
}

// SaveSecretFile writes the content of a file secret (original bytes) or an
// icon pack (plain ZIP) to path, a location the app chose (Save to Files,
// Export pack). When path is an existing directory, a file secret is saved
// under its stored name in it (an icon pack needs a file name). The file is
// created 0600; an existing file is replaced only with overwrite, and a
// symbolic link or anything but a regular file is never written through.
// Returns the path written. Other value types are refused (as SecretBytes).
func (c *Client) SaveSecretFile(repoID, project, environment, key, path string, overwrite bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.TrimSpace(path) == "" {
		return "", errors.New("no output path")
	}
	val, err := c.secretValue(repoID, project, environment, key)
	if err != nil {
		return "", err
	}
	info := pqvalue.Type(val)
	if !info.Known || (info.Type != pqvalue.TypeFile && info.Type != pqvalue.TypeIconPack) {
		if info.Typed && !info.Known {
			return "", errTyped(key, "")
		}
		return "", fmt.Errorf("%s is not a file or an icon pack", key)
	}
	pv, err := pqvalue.Unwrap(val)
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		if pv.Name == "" {
			return "", fmt.Errorf("%s is a directory: name the output file", path)
		}
		path = filepath.Join(path, pv.Name) // a stored name has no '/' or '\\' and is not "." or ".." (pqvalue)
	}
	return path, writeNewFile(path, pv.Data, overwrite)
}

// writeNewFile writes data to path with mode 0600: never through a link or
// into a non-regular file; an existing file only with overwrite; a new file
// is created exclusively (a file created meanwhile is not replaced).
func writeNewFile(path string, data []byte, overwrite bool) error {
	fi, err := os.Lstat(path)
	switch {
	case err == nil:
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link: not writing through it", path)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		if !overwrite {
			return fmt.Errorf("%s already exists", path)
		}
		return atomicfile.Write(path, data, 0o600, 0o700)
	case errors.Is(err, os.ErrNotExist):
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = os.Remove(path)
		}
		return werr
	default:
		return err
	}
}

// DotEnvExport is ExportDotEnvWithNote's result.
type DotEnvExport struct {
	// Text is the .env text (every plain value: clipboard only, never on
	// screen or in logs).
	Text string
	// Note is what was left out, e.g. "skipped 2 OTP entries (...) and 1
	// file (...)" ("" when nothing was).
	Note string
	// Skipped counts the typed values left out.
	Skipped int
}

// ExportDotEnvWithNote is ExportDotEnv plus the skip note: OTP entries, icon
// packs, files and unknown pqvolt values are never part of the text (the
// skip rule of `pqvolt run` and `pull --write`, pqvalue.Filter); Note says
// how many were left out. An environment whose every value is typed is an
// error naming what was skipped.
func (c *Client) ExportDotEnvWithNote(repoID, project, environment string) (*DotEnvExport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	vals, _, err := c.envValues(repoID, project, environment, true)
	if err != nil {
		return nil, err
	}
	if len(vals) == 0 {
		return nil, fmt.Errorf("no secrets in %s", environment)
	}
	kept, sk := pqvalue.Filter(vals)
	clear(vals)
	if len(kept) == 0 {
		return nil, fmt.Errorf("nothing to copy in %s: %s", environment, sk.Note())
	}
	text, err := dotenv.Format(kept)
	if err != nil {
		return nil, err
	}
	return &DotEnvExport{Text: text, Note: sk.Note(), Skipped: sk.Total()}, nil
}
