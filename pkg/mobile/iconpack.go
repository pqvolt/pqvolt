package mobile

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/iluxav/nvolt/pkg/core/iconpack"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// Icon packs (rc2, ledger IC1-IC5): Aegis-format ZIPs. A pack is either a
// vault secret "pqvolt:iconpack:v1;base64,..." of an environment (AddIconPack,
// at most 10 MB) or imported on this device only (ImportDeviceIconPack, at
// most 20 MB, kept under the app's data directory). An OTP entry's icon is
// resolved in the ledger's order: its own image (image=) > its icon=
// reference > the first pack matching its issuer (the environment's vault
// packs by key name, then the device's packs by name) > a letter.
// Nothing is ever fetched from the network here; an image= URL was never
// stored (pkg/core/otp).

const deviceIconDir = "iconpacks"

// OTPIcon is the icon to draw for an OTP entry (OTPIconFor).
type OTPIcon struct {
	// Source is "image" (the entry's own PNG), "icon" (its icon= reference),
	// "issuer" (an installed pack's icon for its issuer) or "letter".
	Source string
	// PNG is the image (nil for "letter"): size x size for pack icons, the
	// stored image (at most 128 x 128) for "image".
	PNG []byte
	// Letter is set for every source (fallback when PNG cannot be decoded).
	Letter string
}

// --- caches -----------------------------------------------------------------

// packCache holds parsed packs by the SHA-256 of their ZIP (a parse checks
// every entry; rendering is cached inside each Pack). Bounded; cleared by
// Lock (vault packs come from decrypted secrets).
var packCache = struct {
	sync.Mutex
	m map[[32]byte]*iconpack.Pack
}{m: map[[32]byte]*iconpack.Pack{}}

const maxCachedPacks = 16

func parsePackCached(zip []byte) (*iconpack.Pack, error) {
	return parsePackLimit(zip, iconpack.MaxVaultZipBytes)
}

func parsePackLimit(zip []byte, max int) (*iconpack.Pack, error) {
	if len(zip) > max {
		return nil, fmt.Errorf("%w: the ZIP is %d bytes, the limit is %d", iconpack.ErrTooLarge, len(zip), max)
	}
	h := sha256.Sum256(zip)
	packCache.Lock()
	p := packCache.m[h]
	packCache.Unlock()
	if p != nil {
		return p, nil
	}
	p, err := iconpack.Parse(zip, max)
	if err != nil {
		return nil, err
	}
	packCache.Lock()
	if len(packCache.m) >= maxCachedPacks {
		packCache.m = map[[32]byte]*iconpack.Pack{}
	}
	packCache.m[h] = p
	packCache.Unlock()
	return p, nil
}

// envLib is the icon library of one environment, rebuilt when the
// environment's secret files or the device packs change (sig).
type envLib struct {
	sig   string
	lib   *iconpack.Library
	packs []packJSON
}

type libCache struct {
	mu   sync.Mutex
	libs map[string]*envLib
}

var iconLibs = libCache{libs: map[string]*envLib{}}

// clearIconCaches drops every parsed pack and library (Lock).
func clearIconCaches() {
	packCache.Lock()
	packCache.m = map[[32]byte]*iconpack.Pack{}
	packCache.Unlock()
	iconLibs.mu.Lock()
	iconLibs.libs = map[string]*envLib{}
	iconLibs.mu.Unlock()
}

// dirSig describes the regular files of dir (name, size, mtime).
func dirSig(dir string) string {
	es, err := os.ReadDir(dir)
	if err != nil {
		return "-"
	}
	var b strings.Builder
	for _, e := range es {
		fi, err := e.Info()
		if err != nil {
			continue
		}
		b.WriteString(e.Name() + "\x00" + strconv.FormatInt(fi.Size(), 10) + "\x00" + strconv.FormatInt(fi.ModTime().UnixNano(), 10) + "\n")
	}
	return b.String()
}

type packJSON struct {
	// Source: "vault" (a secret of the environment) or "device".
	Source  string `json:"source"`
	Key     string `json:"key,omitempty"`
	UUID    string `json:"uuid,omitempty"`
	Name    string `json:"name,omitempty"`
	Version int64  `json:"version"`
	Icons   int    `json:"icons"`
	Size    int    `json:"size"`
	Error   string `json:"error,omitempty"`
}

func packInfo(p *iconpack.Pack, size int) packJSON {
	return packJSON{UUID: p.UUID, Name: p.Name, Version: p.Version, Icons: len(p.Icons), Size: size}
}

// envLibrary returns the icon library of environment (caller holds c.mu;
// the environment must be unlocked).
func (c *Client) envLibrary(repoID, project, environment string) (*envLib, error) {
	v, _, err := c.envVault(repoID, project, environment)
	if err != nil {
		return nil, err
	}
	if _, _, err := c.masterKey(repoID, project, environment); err != nil {
		return nil, err
	}
	sig := dirSig(paths(v).GetSecretsPath(environment)) + "|" + dirSig(c.deviceIconDir())
	k := c.dataDir + "\x00" + unlockKey(repoID, project, environment)
	iconLibs.mu.Lock()
	el := iconLibs.libs[k]
	iconLibs.mu.Unlock()
	if el != nil && el.sig == sig {
		return el, nil
	}
	vals, _, err := c.envValues(repoID, project, environment, false)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(vals))
	for key, val := range vals {
		if pqvalue.Type(val).Type == pqvalue.TypeIconPack {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	el = &envLib{sig: sig, packs: []packJSON{}}
	var vaultPacks []*iconpack.Pack
	for _, key := range keys {
		pj := packJSON{Source: "vault", Key: key}
		pv, err := pqvalue.Unwrap(vals[key])
		if err == nil {
			var p *iconpack.Pack
			if p, err = parsePackCached(pv.Data); err == nil {
				vaultPacks = append(vaultPacks, p)
				pj = packInfo(p, len(pv.Data))
				pj.Source, pj.Key = "vault", key
			}
		}
		if err != nil {
			pj.Error = err.Error()
		}
		el.packs = append(el.packs, pj)
	}
	clear(vals)
	devPacks, devInfo := c.devicePacks()
	el.packs = append(el.packs, devInfo...)
	el.lib = iconpack.NewLibrary(vaultPacks, devPacks)
	iconLibs.mu.Lock()
	iconLibs.libs[k] = el
	iconLibs.mu.Unlock()
	return el, nil
}

func iconSize(size int) int {
	if size == 0 {
		return iconpack.DefaultSize
	}
	return size
}

// OTPIconFor resolves the icon of OTP entry key at size x size px (16..512;
// 0 = 128): own image > icon= > first installed pack matching the issuer
// (this environment's vault packs, then the device's) > letter. The
// environment must be unlocked.
func (c *Client) OTPIconFor(repoID, project, environment, key string, size int) (*OTPIcon, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	size = iconSize(size)
	if size < iconpack.MinSize || size > iconpack.MaxSize {
		return nil, fmt.Errorf("icon size %d is outside %d..%d", size, iconpack.MinSize, iconpack.MaxSize)
	}
	k, _, err := c.otpKey(repoID, project, environment, key)
	if err != nil {
		return nil, err
	}
	el, err := c.envLibrary(repoID, project, environment)
	if err != nil {
		return nil, err
	}
	r := iconpack.Resolve(el.lib, k, size)
	return &OTPIcon{Source: string(r.Source), PNG: r.PNG, Letter: r.Letter}, nil
}

// ListIconPacks returns JSON [{"source","key","uuid","name","version","icons",
// "size","error"}] of the packs an OTP entry of environment can use, in the
// order icons are looked up: the environment's vault packs (source "vault",
// key = the secret, by key name; a broken one has "error" and is not used),
// then this device's packs (source "device"). The environment must be
// unlocked.
func (c *Client) ListIconPacks(repoID, project, environment string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, err := c.envLibrary(repoID, project, environment)
	if err != nil {
		return "", err
	}
	return jsonString(el.packs)
}

type iconJSON struct {
	Filename string   `json:"filename"`
	Name     string   `json:"name,omitempty"`
	Issuers  []string `json:"issuers"`
}

// IconPackIcons returns JSON [{"filename","name","issuers"}] of the pack with
// uuid in environment's library (the Change icon sheet's "pick from pack";
// the icon= reference of a pick is "<uuid>/<filename>").
func (c *Client) IconPackIcons(repoID, project, environment, uuid string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, err := c.envLibrary(repoID, project, environment)
	if err != nil {
		return "", err
	}
	u := strings.ToLower(strings.TrimSpace(uuid))
	for _, p := range el.lib.Packs() {
		if p.UUID != u {
			continue
		}
		out := make([]iconJSON, 0, len(p.Icons))
		for _, ic := range p.Icons {
			is := ic.Issuers
			if is == nil {
				is = []string{}
			}
			out = append(out, iconJSON{Filename: ic.Filename, Name: ic.Name, Issuers: is})
		}
		return jsonString(out)
	}
	return "", fmt.Errorf("no icon pack %q", uuid)
}

// IconPNG renders the icon ref ("<pack uuid>/<filename>", or an issuer) of
// environment's library as a size x size PNG (0 = 128). An icon that cannot
// be rendered is an error: draw the letter.
func (c *Client) IconPNG(repoID, project, environment, ref string, size int) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, err := c.envLibrary(repoID, project, environment)
	if err != nil {
		return nil, err
	}
	return el.lib.PNG(ref, iconSize(size))
}

// AddIconPack stores an icon pack ZIP (Aegis format, at most 10 MB, checked)
// as secret key of environment in the local clone; Push publishes it. An
// existing key is refused unless replace. Returns JSON {"source","key",
// "uuid","name","version","icons","size"}. The environment must be unlocked.
func (c *Client) AddIconPack(repoID, project, environment, key string, zip []byte, replace bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := parsePackCached(zip)
	if err != nil {
		return "", err
	}
	w, err := pqvalue.WrapIconPack(zip)
	if err != nil {
		return "", err
	}
	if err := c.putNew(repoID, project, environment, key, w, replace); err != nil {
		return "", err
	}
	pj := packInfo(p, len(zip))
	pj.Source, pj.Key = "vault", key
	return jsonString(pj)
}

// RemoveIconPack deletes the icon pack secret key from environment in the
// local clone (Push publishes it); a key that is not an icon pack is
// refused. The environment must be unlocked.
func (c *Client) RemoveIconPack(repoID, project, environment, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.typedValue(repoID, project, environment, key, pqvalue.TypeIconPack); err != nil {
		return err
	}
	return c.deleteKey(repoID, project, environment, key)
}

// --- device packs -----------------------------------------------------------

func (c *Client) deviceIconDir() string { return filepath.Join(c.dataDir, deviceIconDir) }

// devicePacks reads this device's packs, sorted by name (then uuid). A file
// that is no longer a valid pack is listed with its error and not used.
func (c *Client) devicePacks() ([]*iconpack.Pack, []packJSON) {
	dir := c.deviceIconDir()
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	type dp struct {
		p  *iconpack.Pack
		pj packJSON
	}
	var all []dp
	for _, e := range es {
		name, ok := strings.CutSuffix(e.Name(), ".zip")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		pj := packJSON{Source: "device", UUID: name}
		data, err := readRegular(filepath.Join(dir, e.Name()), iconpack.MaxImportZipBytes)
		var p *iconpack.Pack
		if err == nil {
			if p, err = parsePackLimit(data, iconpack.MaxImportZipBytes); err == nil {
				pj = packInfo(p, len(data))
				pj.Source = "device"
			}
		}
		if err != nil {
			pj.Error = err.Error()
		}
		all = append(all, dp{p, pj})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].pj.Name != all[j].pj.Name {
			return all[i].pj.Name < all[j].pj.Name
		}
		return all[i].pj.UUID < all[j].pj.UUID
	})
	var packs []*iconpack.Pack
	infos := []packJSON{}
	for _, d := range all {
		if d.p != nil {
			packs = append(packs, d.p)
		}
		infos = append(infos, d.pj)
	}
	return packs, infos
}

// readRegular reads a regular file (never through a link) of at most max bytes.
func readRegular(p string, max int) ([]byte, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(p))
	}
	if fi.Size() > int64(max) {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", iconpack.ErrTooLarge, filepath.Base(p), max)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > max {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", iconpack.ErrTooLarge, filepath.Base(p), max)
	}
	return data, nil
}

// ImportDeviceIconPack checks an icon pack ZIP (Aegis format, at most 20 MB)
// and keeps it on this device only (every repo's OTP entries can use it,
// after the vault packs). The same pack (uuid) is replaced by the same or a
// newer version; an older version is refused. Returns JSON {"source",
// "uuid","name","version","icons","size"}.
func (c *Client) ImportDeviceIconPack(zip []byte) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := parsePackLimit(zip, iconpack.MaxImportZipBytes)
	if err != nil {
		return "", err
	}
	dir := c.deviceIconDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, p.UUID+".zip") // UUID: 36 checked hex/'-' characters
	if old, err := readRegular(dst, iconpack.MaxImportZipBytes); err == nil {
		if op, err := iconpack.Parse(old, iconpack.MaxImportZipBytes); err == nil && op.Version > p.Version {
			return "", fmt.Errorf("%w (%s: installed %d, new %d)", iconpack.ErrOlderVersion, p.Name, op.Version, p.Version)
		}
	}
	if err := writeFileAtomic(dst, zip, 0o600); err != nil {
		return "", err
	}
	pj := packInfo(p, len(zip))
	pj.Source = "device"
	return jsonString(pj)
}

// ListDeviceIconPacks returns JSON [{"source","uuid","name","version","icons",
// "size","error"}] of this device's packs (no unlock needed).
func (c *Client) ListDeviceIconPacks() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, infos := c.devicePacks()
	if infos == nil {
		infos = []packJSON{}
	}
	return jsonString(infos)
}

// RemoveDeviceIconPack deletes this device's pack with uuid.
func (c *Client) RemoveDeviceIconPack(uuid string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	u := strings.ToLower(strings.TrimSpace(uuid))
	if len(u) != 36 || strings.Trim(u, "0123456789abcdef-") != "" {
		return fmt.Errorf("invalid icon pack id %q", uuid)
	}
	err := os.Remove(filepath.Join(c.deviceIconDir(), u+".zip"))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no icon pack %q on this device", uuid)
	}
	return err
}
