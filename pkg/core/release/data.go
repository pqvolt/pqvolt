package release

import (
	"bytes"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/iluxav/nvolt/pkg/core/sign"
)

// release-data.json (rc2 K2 + IC3; spec reports/release-data-spec.md in the
// notes repo): curated data the apps trust because OUR release key signed
// it, kept apart from release.json so that old clients, whose release.json
// parser is strict, never see a new field. It holds the SSH host keys of
// github.com and gitlab.com (and their port-443 front doors) and the icon
// packs the apps offer for download.
//
// release-data.json.sig is the release.json.sig format (SigFormat) with its
// own label, so a release.json signature never verifies as release-data and
// the reverse:
//
//	"pqvolt/release-data/v1" || 0x00 || release-data.json
//
// Signed by the release key for tags and by the dev key for the dev
// release; a client of family F accepts only F's keys (KeysFor).
const (
	DataName         = "release-data.json"
	DataSigName      = "release-data.json.sig"
	UnsignedDataName = "release-data-unsigned.json"
	ReleaseDataSig   = "pqvolt/release-data/v1" // the label
	DataSchema       = 1

	MaxDataSize        = 256 << 10
	MaxDataHosts       = 16
	MaxDataKeysPerHost = 8
	MaxDataPacks       = 50
	MaxDataPackSize    = 20 << 20 // the device icon pack import cap (pkg/core/iconpack.MaxImportZipBytes)
	maxDataURL         = 2048
	maxDataText        = 200
)

// ErrBadReleaseDataSig is wrapped by every release-data.json signature
// failure.
var ErrBadReleaseDataSig = errors.New("release-data.json signature does not verify")

// ReleaseData is a release's release-data.json (schema 1). Base data
// (release/release-data.base.json, built into the apps) has no Release and
// a zero Build.
type ReleaseData struct {
	Release     string // the tag (dev: "dev"); "" in base data
	Build       Build  // as release.json
	SSHHostKeys map[string][]string
	IconPacks   []IconPackEntry
}

// IconPackEntry is one curated icon pack (Aegis format ZIP).
type IconPackEntry struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Homepage string `json:"homepage"`
	Licence  string `json:"licence"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

// Family is the family whose key must sign d: dev for the dev release,
// release for every tag.
func (d *ReleaseData) Family() Family {
	if d.Release == DevTag {
		return FamilyDev
	}
	return FamilyRelease
}

// HostKey is the list key of an SSH server: host for port 22, else
// host:port.
func HostKey(host string, port int) string {
	if port == 22 || port == 0 {
		return host
	}
	return host + ":" + strconv.Itoa(port)
}

// Pack returns the listed pack with uuid.
func (d *ReleaseData) Pack(uuid string) (IconPackEntry, bool) {
	for _, p := range d.IconPacks {
		if p.UUID == uuid {
			return p, true
		}
	}
	return IconPackEntry{}, false
}

type dataBuildJSON struct {
	Base   string `json:"base"`
	N      int    `json:"n"`
	Commit string `json:"commit"`
}

type dataJSON struct {
	Schema      int                 `json:"schema"`
	Release     *string             `json:"release"`
	Build       *dataBuildJSON      `json:"build"`
	SSHHostKeys map[string][]string `json:"ssh_host_keys"`
	IconPacks   []IconPackEntry     `json:"icon_packs"`
}

// shape is what the strict key walk allows at a place in the document.
type shape struct {
	keys   map[string]*shape // object with exactly these (optional) keys
	anyKey *shape            // object with any keys (a map)
	elem   *shape            // array of
	scalar bool
}

var (
	scalarShape  = &shape{scalar: true}
	packShape    = &shape{keys: map[string]*shape{"uuid": scalarShape, "name": scalarShape, "version": scalarShape, "homepage": scalarShape, "licence": scalarShape, "url": scalarShape, "sha256": scalarShape, "size": scalarShape}}
	dataTopShape = &shape{keys: map[string]*shape{
		"schema":        scalarShape,
		"release":       scalarShape,
		"build":         {keys: map[string]*shape{"base": scalarShape, "n": scalarShape, "commit": scalarShape}},
		"ssh_host_keys": {anyKey: &shape{elem: scalarShape}},
		"icon_packs":    {elem: packShape},
	}}
)

// walkStrict checks one value against sh: only the allowed keys, spelled
// exactly, none twice in one object, the right nesting.
func walkStrict(dec *json.Decoder, sh *shape) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	switch t {
	case json.Delim('{'):
		if sh.keys == nil && sh.anyKey == nil {
			return errors.New("unexpected object")
		}
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return err
			}
			k, _ := kt.(string)
			child := sh.anyKey
			if sh.keys != nil {
				child = sh.keys[k]
			}
			if child == nil {
				return fmt.Errorf("unknown key %q", k)
			}
			if seen[k] {
				return fmt.Errorf("key %q twice", k)
			}
			seen[k] = true
			if err := walkStrict(dec, child); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
		_, err = dec.Token()
		return err
	case json.Delim('['):
		if sh.elem == nil {
			return errors.New("unexpected array")
		}
		for dec.More() {
			if err := walkStrict(dec, sh.elem); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	}
	if !sh.scalar {
		return fmt.Errorf("expected an object or array, found %v", t)
	}
	if t == nil {
		return errors.New("null is not allowed")
	}
	return nil
}

var (
	dataHostRE    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	packUUIDRE    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	licenceRE     = regexp.MustCompile(`^[A-Za-z0-9.+-]{1,64}$`)
	dataKeyTypes  = map[string]bool{ssh.KeyAlgoED25519: true, ssh.KeyAlgoECDSA256: true, ssh.KeyAlgoECDSA384: true, ssh.KeyAlgoECDSA521: true, ssh.KeyAlgoRSA: true}
	errDataPrefix = "release-data.json: "
)

// ParseData parses and checks a release-data.json (schema 1): strict JSON
// (only the known keys, spelled exactly, none twice, nothing after the
// object), a release tag and its build (as release.json: a full commit, the
// tag's base), and the data rules below. It does NOT check the signature:
// callers that act on the data use VerifyData.
func ParseData(b []byte) (*ReleaseData, error) { return parseData(b, false) }

// ParseBaseData parses the reviewed baseline release/release-data.base.json:
// the same rules, without "release" and "build" (refused when present).
func ParseBaseData(b []byte) (*ReleaseData, error) { return parseData(b, true) }

func parseData(b []byte, base bool) (*ReleaseData, error) {
	fail := func(format string, a ...any) (*ReleaseData, error) {
		return nil, errors.New(errDataPrefix + fmt.Sprintf(format, a...))
	}
	if len(b) > MaxDataSize {
		return fail("larger than %d bytes", MaxDataSize)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := walkStrict(dec, dataTopShape); err != nil {
		return fail("%v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fail("data after the JSON object")
	}
	var j dataJSON
	dec = json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&j); err != nil {
		return fail("%v", err)
	}
	if j.Schema != DataSchema {
		return fail("schema %d is not supported (this pqvolt reads schema %d)", j.Schema, DataSchema)
	}
	d := &ReleaseData{}
	if base {
		if j.Release != nil || j.Build != nil {
			return fail("the baseline has no \"release\" or \"build\"")
		}
	} else {
		if j.Release == nil || j.Build == nil {
			return fail("\"release\" and \"build\" are required")
		}
		ch, tagBase, ok := ParseTag(*j.Release)
		if !ok {
			return fail("release %q is not a pqvolt release tag", *j.Release)
		}
		if !fullSHARE.MatchString(j.Build.Commit) {
			return fail("commit %q is not a full hex commit", j.Build.Commit)
		}
		bld, err := ParseBuild(j.Build.Base, strconv.Itoa(j.Build.N), j.Build.Commit)
		if err != nil || strings.HasPrefix(j.Build.Base, "v") {
			return fail("build: bad base or n")
		}
		if ch != Dev && tagBase != bld.Base {
			return fail("release %s is not of base %s", *j.Release, bld.Base)
		}
		d.Release, d.Build = *j.Release, bld
	}
	if j.SSHHostKeys == nil || j.IconPacks == nil {
		return fail("\"ssh_host_keys\" and \"icon_packs\" are required (may be empty)")
	}
	if len(j.SSHHostKeys) > MaxDataHosts {
		return fail("more than %d hosts", MaxDataHosts)
	}
	for h, keys := range j.SSHHostKeys {
		if err := checkDataHost(h); err != nil {
			return fail("ssh_host_keys: %v", err)
		}
		if len(keys) == 0 || len(keys) > MaxDataKeysPerHost {
			return fail("ssh_host_keys %s: 1 to %d keys", h, MaxDataKeysPerHost)
		}
		for i, k := range keys {
			if err := CheckHostKeyLine(k); err != nil {
				return fail("ssh_host_keys %s: key %d: %v", h, i+1, err)
			}
			if i > 0 && keys[i-1] >= k {
				return fail("ssh_host_keys %s: keys twice or not in C order", h)
			}
		}
	}
	d.SSHHostKeys = j.SSHHostKeys
	if len(j.IconPacks) > MaxDataPacks {
		return fail("more than %d icon packs", MaxDataPacks)
	}
	for i, p := range j.IconPacks {
		if err := checkPackEntry(p); err != nil {
			return fail("icon_packs %d: %v", i+1, err)
		}
		if i > 0 && j.IconPacks[i-1].UUID >= p.UUID {
			return fail("icon_packs: uuid %s twice or not in C order", p.UUID)
		}
	}
	d.IconPacks = j.IconPacks
	return d, nil
}

// checkDataHost: a lower-case DNS name with at least one dot, optional
// ":port" (1-65535, decimal, never ":22": that is the bare host).
func checkDataHost(h string) error {
	name, port := h, ""
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		name, port = h[:i], h[i+1:]
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port || n == 22 {
			return fmt.Errorf("host %q: bad port", h)
		}
	}
	if len(name) > 253 || !dataHostRE.MatchString(name) {
		return fmt.Errorf("host %q is not a lower-case DNS name", h)
	}
	return nil
}

// CheckHostKeyLine checks one "<type> <base64>" SSH public key (no comment,
// no options, canonical base64, the stated type is the key's type; RSA at
// least 2048 bits).
func CheckHostKeyLine(line string) error {
	typ, b64, ok := strings.Cut(line, " ")
	if !ok || !dataKeyTypes[typ] || strings.ContainsAny(b64, " \t\r\n") {
		return errors.New("not \"<type> <base64>\" with type ssh-ed25519, ecdsa-sha2-nistp256/384/521 or ssh-rsa")
	}
	k, _, opts, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(opts) > 0 || len(rest) > 0 || k.Type() != typ {
		return errors.New("not a valid SSH public key")
	}
	if strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) != line {
		return errors.New("not in canonical form")
	}
	if typ == ssh.KeyAlgoRSA {
		var rk *rsa.PublicKey
		if ck, ok := k.(ssh.CryptoPublicKey); ok {
			rk, _ = ck.CryptoPublicKey().(*rsa.PublicKey)
		}
		if rk == nil || rk.Size()*8 < 2048 {
			return errors.New("RSA key shorter than 2048 bits")
		}
	}
	return nil
}

func plainText(s string) bool {
	if s == "" || len(s) > maxDataText || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if r < ' ' || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == ' ' || r == ' ' {
			return false
		}
	}
	return true
}

// CheckHTTPSURL accepts only an absolute https URL with a host: no user
// info, no fragment, no query, no spaces or control characters.
func CheckHTTPSURL(raw string) error {
	if raw == "" || len(raw) > maxDataURL {
		return errors.New("URL empty or too long")
	}
	for _, r := range raw {
		if r <= ' ' || r >= 0x7f {
			return errors.New("URL has spaces, control or non-ASCII characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "#") || strings.Contains(raw, "?") {
		return fmt.Errorf("%q is not a plain https URL", raw)
	}
	return nil
}

func checkPackEntry(p IconPackEntry) error {
	switch {
	case !packUUIDRE.MatchString(p.UUID):
		return fmt.Errorf("uuid %q is not a lower-case UUID", p.UUID)
	case !plainText(p.Name):
		return fmt.Errorf("pack %s: bad name", p.UUID)
	case p.Version < 1:
		return fmt.Errorf("pack %s: version must be positive", p.UUID)
	case !licenceRE.MatchString(p.Licence):
		return fmt.Errorf("pack %s: bad licence", p.UUID)
	case !sha256RE.MatchString(p.SHA256):
		return fmt.Errorf("pack %s: sha256 is not 64 lowercase hex digits", p.UUID)
	case p.Size <= 0 || p.Size > MaxDataPackSize:
		return fmt.Errorf("pack %s: size must be 1 to %d bytes", p.UUID, MaxDataPackSize)
	}
	if err := CheckHTTPSURL(p.Homepage); err != nil {
		return fmt.Errorf("pack %s: homepage: %w", p.UUID, err)
	}
	if err := CheckHTTPSURL(p.URL); err != nil {
		return fmt.Errorf("pack %s: url: %w", p.UUID, err)
	}
	return nil
}

// Marshal writes d in the canonical layout (2-space indent, keys in the
// spec's order, hosts and lists in C order, a trailing newline). Base data
// (Release "") is written without "release" and "build".
func (d *ReleaseData) Marshal() []byte {
	var b bytes.Buffer
	q := func(s string) string {
		var x bytes.Buffer
		enc := json.NewEncoder(&x)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(s)
		return strings.TrimSuffix(x.String(), "\n")
	}
	fmt.Fprintf(&b, "{\n  \"schema\": %d,\n", DataSchema)
	if d.Release != "" {
		fmt.Fprintf(&b, "  \"release\": %s,\n  \"build\": {\"base\": %s, \"n\": %d, \"commit\": %s},\n",
			q(d.Release), q(d.Build.Base), d.Build.N, q(d.Build.Commit))
	}
	hosts := make([]string, 0, len(d.SSHHostKeys))
	for h := range d.SSHHostKeys {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	if len(hosts) == 0 {
		b.WriteString("  \"ssh_host_keys\": {},\n")
	} else {
		b.WriteString("  \"ssh_host_keys\": {\n")
		for i, h := range hosts {
			keys := append([]string(nil), d.SSHHostKeys[h]...)
			sort.Strings(keys)
			fmt.Fprintf(&b, "    %s: [\n", q(h))
			for k, key := range keys {
				fmt.Fprintf(&b, "      %s", q(key))
				if k < len(keys)-1 {
					b.WriteString(",")
				}
				b.WriteString("\n")
			}
			b.WriteString("    ]")
			if i < len(hosts)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString("  },\n")
	}
	packs := append([]IconPackEntry(nil), d.IconPacks...)
	sort.SliceStable(packs, func(i, j int) bool { return packs[i].UUID < packs[j].UUID })
	if len(packs) == 0 {
		b.WriteString("  \"icon_packs\": []\n}\n")
		return b.Bytes()
	}
	b.WriteString("  \"icon_packs\": [\n")
	for i, p := range packs {
		fmt.Fprintf(&b, "    {\"uuid\": %s, \"name\": %s, \"version\": %d, \"homepage\": %s, \"licence\": %s, \"url\": %s, \"sha256\": %s, \"size\": %d}",
			q(p.UUID), q(p.Name), p.Version, q(p.Homepage), q(p.Licence), q(p.URL), q(p.SHA256), p.Size)
		if i < len(packs)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("  ]\n}\n")
	return b.Bytes()
}

// SignReleaseData signs data (the exact release-data.json bytes) and returns
// the release-data.json.sig file.
func SignReleaseData(k *sign.PrivateKey, data []byte) ([]byte, error) {
	return signLabeled(k, ReleaseDataSig, data)
}

// VerifyReleaseDataSig checks sigFile (release-data.json.sig) over data
// against trusted and returns the signing key's fingerprint. Every failure
// wraps ErrBadReleaseDataSig. A release.json.sig never verifies here (other
// label), and a release-data.json.sig never verifies as release.json.
func VerifyReleaseDataSig(trusted []sign.PublicKey, data, sigFile []byte) (string, error) {
	return verifyLabeled(trusted, ReleaseDataSig, DataSigName, ErrBadReleaseDataSig, data, sigFile)
}

// VerifyData is the one check a client runs on a downloaded
// release-data.json + .sig of release tag: size, then the signature with
// family fam's compiled-in keys BEFORE any field is read, then the strict
// parse, then that the data is for that very release (tag) and of family
// fam (dev data for the dev family only, tag data for the release family
// only).
func VerifyData(data, sig []byte, fam Family, tag string) (*ReleaseData, error) {
	keys, err := KeysFor(fam)
	if err != nil {
		return nil, err
	}
	return VerifyDataWithKeys(keys, data, sig, fam, tag)
}

// VerifyDataWithKeys is VerifyData with an explicit trust list; tag ""
// skips the tag check (a stored copy re-checked; its family still is).
func VerifyDataWithKeys(keys []sign.PublicKey, data, sig []byte, fam Family, tag string) (*ReleaseData, error) {
	if fam != FamilyRelease && fam != FamilyDev {
		return nil, fmt.Errorf("unknown family %q", fam)
	}
	if len(data) > MaxDataSize {
		return nil, fmt.Errorf("%s is larger than %d bytes", DataName, MaxDataSize)
	}
	if _, err := VerifyReleaseDataSig(keys, data, sig); err != nil {
		return nil, err
	}
	d, err := ParseData(data)
	if err != nil {
		return nil, err
	}
	if tag != "" && d.Release != tag {
		return nil, fmt.Errorf("its signed %s is for %s, not %s", DataName, d.Release, tag)
	}
	if d.Family() != fam {
		return nil, fmt.Errorf("its signed %s is for release %s (family %s), not of the %s family", DataName, d.Release, d.Family(), fam)
	}
	return d, nil
}
