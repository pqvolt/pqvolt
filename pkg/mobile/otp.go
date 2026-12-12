package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/iluxav/nvolt/pkg/core/otp"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// OTP entries (rc2, ledger O1-O9, IC5): a secret "pqvolt:otp:<otpauth URI>".
// The screen gets the code, the seconds left and the parsed fields; the seed
// leaves the library only through RevealOTPSeed and RevealOTPURI (Reveal),
// OTPShareURI (Show as QR, without icon=/image=) and the migration export
// (ExportOTP),
// each an explicit user action behind the app's unlock.

// OTPEntry is one OTP entry as the screen shows it (never the seed).
type OTPEntry struct {
	Issuer  string
	Account string
	// Name is "Issuer (Account)", "Issuer" or "Account".
	Name string
	// Algorithm is SHA1, SHA256 or SHA512.
	Algorithm string
	Digits    int
	Period    int
	// Steam: a Steam Guard entry (5 characters).
	Steam bool
	// Icon is the icon= reference ("<pack uuid>/<filename>" or an issuer, "" = none).
	Icon string
	// HasImage: the entry has its own image (image=).
	HasImage bool
	// Code is the code at the time asked for; SecondsLeft how long it stays valid.
	Code        string
	SecondsLeft int
}

func entryOf(k *otp.Key, t time.Time) *OTPEntry {
	return &OTPEntry{
		Issuer: k.Issuer, Account: k.Account, Name: k.Name(), Algorithm: string(k.Algorithm),
		Digits: k.Digits, Period: k.Period, Steam: k.Steam, Icon: k.Icon, HasImage: len(k.Image) > 0,
		Code: k.Code(t), SecondsLeft: k.Remaining(t),
	}
}

// otpKey decrypts key and parses it as an OTP entry: a pqvolt:otp: value or,
// as the CLI's `otp KEY`, a plain otpauth:// value. Caller holds c.mu.
func (c *Client) otpKey(repoID, project, environment, key string) (*otp.Key, bool, error) {
	val, err := c.secretValue(repoID, project, environment, key)
	if err != nil {
		return nil, false, err
	}
	if info := pqvalue.Type(val); info.Typed && !info.Known {
		return nil, false, errTyped(key, "")
	}
	k, ok, err := otp.FromValue(val)
	if !ok {
		return nil, false, fmt.Errorf("%s is not an OTP entry", key)
	}
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", key, err)
	}
	return k, pqvalue.Is(val), nil
}

// OTPCode returns the entry's code at unixTime (seconds; 0 = now), the
// seconds it stays valid and the entry's fields, never the seed. The
// environment must be unlocked.
func (c *Client) OTPCode(repoID, project, environment, key string, unixTime int64) (*OTPEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, _, err := c.otpKey(repoID, project, environment, key)
	if err != nil {
		return nil, err
	}
	t := time.Now()
	if unixTime > 0 {
		t = time.Unix(unixTime, 0)
	}
	return entryOf(k, t), nil
}

// RevealOTPSeed returns the entry's seed in base32 (the app's Reveal: an
// explicit user action behind the unlock).
func (c *Client) RevealOTPSeed(repoID, project, environment, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, _, err := c.otpKey(repoID, project, environment, key)
	if err != nil {
		return "", err
	}
	return otp.EncodeSecret(k.Secret), nil
}

// RevealOTPURI returns the full stored otpauth URI of the entry, with icon=
// and image= (the app's Reveal, ledger "custom icons per OTP entry": Reveal
// shows the full URI; Show as QR and exports strip icon/image). It holds the
// seed: same rules as RevealOTPSeed (explicit user action behind the unlock,
// never in a list). For a pqvolt:otp: value this is the URI without the
// prefix; a plain otpauth:// value is returned as stored. The entry must
// parse as an OTP entry (otherwise refused, as RevealOTPSeed).
func (c *Client) RevealOTPURI(repoID, project, environment, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, _, err := c.otpKey(repoID, project, environment, key); err != nil {
		return "", err
	}
	val, err := c.secretValue(repoID, project, environment, key)
	if err != nil {
		return "", err
	}
	if !pqvalue.Is(val) {
		return val, nil
	}
	v, err := pqvalue.Unwrap(val)
	if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}
	return string(v.Data), nil
}

// OTPShareURI returns the otpauth://totp URI for Show as QR: the canonical
// form WITHOUT icon= and image= (Key.ShareURI). It holds the seed: draw it
// only on an explicit user action, with screenshot protection.
func (c *Client) OTPShareURI(repoID, project, environment, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, _, err := c.otpKey(repoID, project, environment, key)
	if err != nil {
		return "", err
	}
	return k.ShareURI(), nil
}

// otpPreviewJSON is what PreviewOTPURI and AddOTP report (no seed).
type otpPreviewJSON struct {
	Key       string   `json:"key,omitempty"`
	Name      string   `json:"name"`
	Issuer    string   `json:"issuer"`
	Account   string   `json:"account"`
	Algorithm string   `json:"algorithm"`
	Digits    int      `json:"digits"`
	Period    int      `json:"period"`
	Steam     bool     `json:"steam"`
	Icon      string   `json:"icon"`
	HasImage  bool     `json:"has_image"`
	Ignored   []string `json:"ignored"`
}

func previewOf(k *otp.Key, uri string) otpPreviewJSON {
	ign := otp.UnknownParams(uri)
	if ign == nil {
		ign = []string{}
	}
	return otpPreviewJSON{Name: k.Name(), Issuer: k.Issuer, Account: k.Account, Algorithm: string(k.Algorithm),
		Digits: k.Digits, Period: k.Period, Steam: k.Steam, Icon: k.Icon, HasImage: len(k.Image) > 0, Ignored: ign}
}

// parseOneOTP parses a scanned or pasted otpauth:// URI (one line).
func parseOneOTP(uri string) (*otp.Key, string, error) {
	uri = strings.TrimSpace(uri)
	if strings.ContainsAny(uri, "\r\n") {
		return nil, "", errors.New("one otpauth:// URI expected (several lines given): use the import for several accounts")
	}
	if otp.IsMigrationURI(uri) {
		return nil, "", errors.New("this is a Google Authenticator export (otpauth-migration://): use Import")
	}
	k, err := otp.Parse(uri)
	if err != nil {
		return nil, "", err
	}
	return k, uri, nil
}

// PreviewOTPURI parses a scanned or pasted otpauth:// URI and returns JSON
// {"name","issuer","account","algorithm","digits","period","steam","icon",
// "has_image","ignored":[...]} (never the seed). ignored lists URI
// parameters pqvolt drops (an image= that is not an inline PNG: never
// fetched, not stored). An otpauth-migration:// URI is refused (ImportOTP),
// as are HOTP, mOTP and Yandex.
func PreviewOTPURI(uri string) (string, error) {
	k, uri, err := parseOneOTP(uri)
	if err != nil {
		return "", err
	}
	return jsonString(previewOf(k, uri))
}

// AddOTP stores the otpauth:// URI as OTP entry key (canonical form, with
// icon= and an inline image= kept, other unknown parameters dropped) in the
// local clone; Push publishes it. An existing key is refused unless
// replace. Returns PreviewOTPURI's JSON plus "key". The environment must be
// unlocked.
func (c *Client) AddOTP(repoID, project, environment, key, uri string, replace bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, uri, err := parseOneOTP(uri)
	if err != nil {
		return "", err
	}
	w, err := pqvalue.WrapOTP(k.URI())
	if err != nil {
		return "", err
	}
	if err := c.putNew(repoID, project, environment, key, w, replace); err != nil {
		return "", err
	}
	p := previewOf(k, uri)
	p.Key = key
	return jsonString(p)
}

// putNew stores value under key unless key exists and !replace. Caller holds c.mu.
func (c *Client) putNew(repoID, project, environment, key, value string, replace bool) error {
	if !keyName.MatchString(key) {
		return fmt.Errorf("invalid key name %q", key)
	}
	exists, err := c.keyExists(repoID, project, environment, key)
	if err != nil {
		return err
	}
	if exists && !replace {
		return fmt.Errorf("%s already exists in %s", key, environment)
	}
	return c.put(repoID, project, environment, key, value)
}

func (c *Client) keyExists(repoID, project, environment, key string) (bool, error) {
	v, _, err := c.envVault(repoID, project, environment)
	if err != nil {
		return false, err
	}
	return fileExists(paths(v).GetSecretFilePath(environment, key)), nil
}

// SetOTPIcon changes an OTP entry's custom icon (the apps' Change icon
// sheet): icon is an icon= reference ("<pack uuid>/<filename>" or an
// issuer), png the entry's own image (a PNG of at most 16 KB and 128 x 128
// px: the app scales it first). One of the two, or neither to reset to the
// automatic icon; each choice replaces the other. A plain otpauth:// value
// (not stored by pqvolt) is refused: add it again with AddOTP. The change is
// in the local clone; Push publishes it.
func (c *Client) SetOTPIcon(repoID, project, environment, key, icon string, png []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if icon != "" && len(png) > 0 {
		return errors.New("choose an icon or an image, not both")
	}
	if icon != "" {
		if err := otp.CheckIcon(icon); err != nil {
			return err
		}
	}
	if len(png) > 0 {
		if err := otp.CheckImage(png); err != nil {
			return err
		}
	}
	k, typed, err := c.otpKey(repoID, project, environment, key)
	if err != nil {
		return err
	}
	if !typed {
		return fmt.Errorf("%s is a plain otpauth:// value, not an OTP entry stored by pqvolt: add it again as an OTP entry first", key)
	}
	k.Icon, k.Image = icon, nil
	if len(png) > 0 {
		k.Image = append([]byte(nil), png...)
	}
	w, err := pqvalue.WrapOTP(k.URI())
	if err != nil {
		return err
	}
	return c.put(repoID, project, environment, key, w)
}

// --- import -----------------------------------------------------------------

type importPreviewEntry struct {
	Key   string `json:"key,omitempty"`
	Name  string `json:"name"`
	Error string `json:"error,omitempty"`
}

type importPreviewJSON struct {
	Entries  []importPreviewEntry `json:"entries"`
	Warnings []string             `json:"warnings"`
}

// planImport parses import text and names the usable accounts.
func planImport(text, prefix string) ([]importPreviewEntry, []*otp.Key, []string, error) {
	if prefix != "" && !keyName.MatchString(prefix+"X") {
		return nil, nil, nil, fmt.Errorf("prefix %q does not make valid key names", prefix)
	}
	es, warns, err := otp.ParseImport(text)
	if err != nil {
		return nil, nil, nil, err
	}
	if warns == nil {
		warns = []string{}
	}
	out := []importPreviewEntry{}
	keys := []*otp.Key{}
	used := map[string]bool{}
	for _, e := range es {
		if e.Err != nil {
			out = append(out, importPreviewEntry{Name: e.Name, Error: e.Err.Error()})
			keys = append(keys, nil)
			continue
		}
		base := otp.ImportKeyName(prefix, e.Key)
		key := base
		for i := 2; used[key]; i++ {
			key = fmt.Sprintf("%s_%d", base, i)
		}
		used[key] = true
		out = append(out, importPreviewEntry{Key: key, Name: e.Name})
		keys = append(keys, e.Key)
	}
	return out, keys, warns, nil
}

// PreviewOTPImport reads import text (scanned otpauth-migration:// QR codes
// and otpauth:// URIs, one per line, or an unencrypted Aegis JSON export)
// and returns JSON {"entries":[{"key","name","error"}],"warnings":[...]}:
// each account with the key name it gets (<prefix><ISSUER>_<ACCOUNT>, "OTP_"
// when prefix is ""), or the reason it cannot be imported (HOTP, ...);
// warnings name missing QR codes of a multi-QR export. Never a seed.
func PreviewOTPImport(text, prefix string) (string, error) {
	if prefix == "" {
		prefix = "OTP_"
	}
	es, _, warns, err := planImport(text, prefix)
	if err != nil {
		return "", err
	}
	return jsonString(importPreviewJSON{Entries: es, Warnings: warns})
}

type importResultJSON struct {
	Added    []importPreviewEntry `json:"added"`
	Existing []string             `json:"existing"`
	Refused  []importPreviewEntry `json:"refused"`
	Warnings []string             `json:"warnings"`
}

// ImportOTP stores every usable account of the import text (PreviewOTPImport)
// as an OTP entry in environment of the local clone; Push publishes them. A
// key that already exists is never replaced (listed in "existing"). Returns
// JSON {"added":[{"key","name"}],"existing":[keys],"refused":[{"name","error"}],
// "warnings":[...]}; nothing stored is an error. The environment must be
// unlocked.
func (c *Client) ImportOTP(repoID, project, environment, text, prefix string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if prefix == "" {
		prefix = "OTP_"
	}
	es, keys, warns, err := planImport(text, prefix)
	if err != nil {
		return "", err
	}
	if _, _, err := c.masterKey(repoID, project, environment); err != nil {
		return "", err
	}
	res := importResultJSON{Added: []importPreviewEntry{}, Existing: []string{}, Refused: []importPreviewEntry{}, Warnings: warns}
	type item struct{ key, value string }
	var todo []item
	for i, e := range es {
		if keys[i] == nil {
			res.Refused = append(res.Refused, e)
			continue
		}
		there, err := c.keyExists(repoID, project, environment, e.Key)
		if err != nil {
			return "", err
		}
		if there {
			res.Existing = append(res.Existing, e.Key)
			continue
		}
		w, err := pqvalue.WrapOTP(keys[i].URI())
		if err != nil {
			return "", fmt.Errorf("%s: %w", e.Name, err)
		}
		todo = append(todo, item{e.Key, w})
		res.Added = append(res.Added, importPreviewEntry{Key: e.Key, Name: e.Name})
	}
	if len(todo) == 0 {
		return "", errors.New("nothing to import: no usable account, or every account's key already exists")
	}
	for i, it := range todo {
		if err := c.put(repoID, project, environment, it.key, it.value); err != nil {
			return "", fmt.Errorf("save %s: %w (%d of %d entries written)", it.key, err, i, len(todo))
		}
	}
	return jsonString(res)
}

// --- export -----------------------------------------------------------------

type leftOutJSON struct {
	Label  string `json:"label"`
	Reason string `json:"reason"`
}

type otpExportJSON struct {
	// Count is the number of accounts in the QR codes.
	Count int `json:"count"`
	// Environments are the environments those accounts come from.
	Environments []string `json:"environments"`
	// QRCodes is the number of QR codes ("1 of N").
	QRCodes int `json:"qr_codes"`
	// LeftOut: entries the format cannot carry (Steam, period != 30, 7
	// digits, too large), never converted: show them one by one.
	LeftOut []leftOutJSON `json:"left_out"`
	// SkippedEnvironments are not unlocked (or do not decrypt) on this device.
	SkippedEnvironments []string `json:"skipped_environments"`
	// NotOTP are plain otpauth:// values (not OTP entries, not exported).
	NotOTP []string `json:"not_otp"`
	// URIs are the otpauth-migration URIs, one per QR code (ExportOTP only).
	URIs []string `json:"uris,omitempty"`
}

// projectLabel names the project in exported account names: the org
// vault's project, or the repo's name for a project vault.
func (c *Client) projectLabel(repoID, project string) (string, error) {
	if project != "" {
		return project, nil
	}
	r, err := c.findRepo(repoID)
	if err != nil {
		return "", err
	}
	p := r.URL
	if u, err := url.Parse(r.URL); err == nil && u.Path != "" {
		p = u.Path
	}
	name := strings.TrimSuffix(path.Base(strings.TrimRight(p, "/")), ".git")
	if name == "" || name == "." || name == "/" {
		name = "local"
	}
	return name, nil
}

func (c *Client) otpExport(repoID, project, environmentsJSON string, withURIs bool) (string, error) {
	var envs []string
	if err := json.Unmarshal([]byte(environmentsJSON), &envs); err != nil {
		return "", fmt.Errorf("environments: want a JSON array of names: %w", err)
	}
	if len(envs) == 0 {
		return "", errors.New("no environments given")
	}
	label, err := c.projectLabel(repoID, project)
	if err != nil {
		return "", err
	}
	res := otpExportJSON{Environments: []string{}, LeftOut: []leftOutJSON{}, SkippedEnvironments: []string{}, NotOTP: []string{}}
	var items []otp.ExportItem
	var unusable []otp.ExportLeftOut
	seen := map[string]bool{}
	for _, env := range envs {
		if seen[env] {
			continue
		}
		seen[env] = true
		if err := checkName("environment", env); err != nil {
			return "", err
		}
		vals, _, err := c.envValues(repoID, project, env, true)
		if err != nil {
			if errors.Is(err, errLocked) {
				res.SkippedEnvironments = append(res.SkippedEnvironments, env)
				continue
			}
			return "", err
		}
		keys := make([]string, 0, len(vals))
		for k := range vals {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		used := false
		where := label + "/" + env
		for _, key := range keys {
			v := vals[key]
			if !pqvalue.Is(v) {
				if otp.IsURI(v) {
					res.NotOTP = append(res.NotOTP, where+"/"+key)
				}
				continue
			}
			if pqvalue.Type(v).Type != pqvalue.TypeOTP {
				continue
			}
			k, _, err := otp.FromValue(v)
			if err != nil {
				unusable = append(unusable, otp.ExportLeftOut{Label: where + "/" + key, Reason: "unreadable OTP entry"})
				continue
			}
			acct := k.Account
			if acct == "" {
				acct = key
			}
			items = append(items, otp.ExportItem{Label: where + "/" + key, Key: k, Account: acct + " (" + where + ")"})
			used = true
		}
		clear(vals)
		if used {
			res.Environments = append(res.Environments, env)
		}
	}
	uris, left, err := otp.BuildMigration(items)
	if err != nil {
		return "", err
	}
	for _, l := range append(unusable, left...) {
		res.LeftOut = append(res.LeftOut, leftOutJSON{l.Label, l.Reason})
	}
	res.Count = len(items) - len(left)
	res.QRCodes = len(uris)
	if withURIs {
		if len(uris) == 0 {
			return "", errors.New("no OTP entries to export")
		}
		res.URIs = uris
	}
	return jsonString(res)
}

// PreviewOTPExport describes the otpauth-migration export of the OTP entries
// of environments (a JSON array of names; a project vault's project is "")
// for the confirmation ("Export N OTP seeds from M environments as K QR
// codes? Copies in other apps cannot be revoked"), as JSON {"count",
// "environments","qr_codes","left_out":[{"label","reason"}],
// "skipped_environments","not_otp"}. No seed. Environments that are not
// unlocked (or do not decrypt) are listed as skipped; entries the format
// cannot carry (Steam, period != 30, 7 digits) are left out by name, never
// converted. Account names carry "(<project>/<env>)".
func (c *Client) PreviewOTPExport(repoID, project, environmentsJSON string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.otpExport(repoID, project, environmentsJSON, false)
}

// ExportOTP is PreviewOTPExport plus "uris": the otpauth-migration:// URIs,
// one per QR code, in order ("1 of N"). They hold the seeds: call it only
// after the user confirmed the preview, and show the codes with screenshot
// protection. Built from the entries' fields: icon= and image= never go
// into an export. No OTP entry to export is an error.
func (c *Client) ExportOTP(repoID, project, environmentsJSON string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.otpExport(repoID, project, environmentsJSON, true)
}
