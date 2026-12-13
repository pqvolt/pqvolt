// Package iconpack reads Aegis-format icon packs (rc2 issuer icons) and turns
// their icons into PNG images the apps can show with the platform decoder.
//
// A pack is a ZIP with pack.json at its root:
//
//	{"uuid": "...", "name": "...", "version": 3,
//	 "icons": [{"filename": "icons/github.svg", "issuer": ["GitHub"],
//	            "name": "GitHub", "category": null}]}
//
// Images are SVG, PNG or JPEG. An OTP entry's issuer matches an icon when it
// equals one of the icon's issuer strings, ignoring case (exact otherwise).
// A pack with the same uuid and a newer (or the same) version replaces the
// installed one (Library.Add).
//
// Every pack is untrusted input (a vault secret anyone with write access can
// set, a downloaded or imported file), so Parse enforces the limits before it
// reads anything: ZIP size, entry count, per-file and total unpacked size
// (checked against the declared sizes and again while reading, so a ZIP that
// lies about its sizes is refused), and ZIP paths (no "..", no absolute or
// drive paths, no backslashes, no links, no duplicates, no encryption). SVG
// rendering has its own work and time caps (render.go). A broken icon gives
// an error: the app shows the letter circle, the rest of the pack still works.
//
// Pure Go, standard library only (it is compiled into the mobile library).
// Importing the package registers the pqvolt:iconpack:v1 validator with
// pqvalue, so pqvalue.WrapIconPack refuses a ZIP that Parse refuses.
package iconpack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// Size limits (ledger, user 2026-12-11; Mac's calls where marked).
const (
	// MaxVaultZipBytes: a pack stored as a vault secret (pqvolt:iconpack:v1).
	MaxVaultZipBytes = pqvalue.MaxIconPackBytes // 10 MB
	// MaxImportZipBytes: a pack downloaded (pinned in release.json) or imported from a file.
	MaxImportZipBytes = 20 << 20
	// MaxUnpackedBytes: all files of a pack together, unpacked (zip bomb).
	MaxUnpackedBytes = 50 << 20
	// MaxFileBytes: one file in the pack, unpacked.
	MaxFileBytes = 1 << 20
	// MaxPackJSONBytes: pack.json itself (Mac's call: 10000 icons need ~2 MB of JSON).
	MaxPackJSONBytes = 4 << 20
	// MaxIcons: icons listed in pack.json.
	MaxIcons = 10000
	// MaxEntries: ZIP entries (icons plus directories, licence, readme; Mac's call).
	MaxEntries = MaxIcons + 1000
	// MaxTextBytes: pack name, icon name, category, one issuer string (Mac's call).
	MaxTextBytes = 256
	// MaxIssuers: issuer strings of one icon (Mac's call).
	MaxIssuers = 64
)

var (
	// ErrInvalid: the ZIP or pack.json is not a valid icon pack.
	ErrInvalid = errors.New("invalid icon pack")
	// ErrTooLarge: the pack is over one of the size limits.
	ErrTooLarge = errors.New("icon pack over a size limit")
	// ErrOlderVersion: Library.Add got an older version of an installed pack.
	ErrOlderVersion = errors.New("a newer version of this icon pack is already installed")
	// ErrNoIcon: no icon for this issuer or reference (show the letter circle).
	ErrNoIcon = errors.New("no icon")
)

func init() {
	pqvalue.RegisterValidator(pqvalue.TypeIconPack, func(payload []byte, _ string) error {
		_, err := Parse(payload, MaxVaultZipBytes)
		return err
	})
}

// Icon is one entry of pack.json.
type Icon struct {
	// Filename is the path of the image inside the ZIP.
	Filename string
	// Issuers are the issuer strings the icon is for.
	Issuers []string
	// Name and Category are optional ("" when missing).
	Name, Category string
}

// Pack is a parsed, checked icon pack. It keeps the ZIP bytes and reads an
// image only when it is rendered. Safe for concurrent use.
type Pack struct {
	// UUID is the pack's uuid in lower case.
	UUID string
	Name string
	// Version: a higher version of the same uuid replaces the pack.
	Version int64
	Icons   []Icon

	files    map[string]*zip.File
	byIssuer map[string]int // lower-case issuer -> first icon
	byFile   map[string]int

	mu         sync.Mutex
	cache      map[cacheKey]cached
	cacheBytes int
}

type packJSON struct {
	UUID    string     `json:"uuid"`
	Name    string     `json:"name"`
	Version *int64     `json:"version"`
	Icons   []iconJSON `json:"icons"`
}

type iconJSON struct {
	Filename string   `json:"filename"`
	Issuer   []string `json:"issuer"`
	Name     *string  `json:"name"`
	Category *string  `json:"category"`
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

func tooLarge(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrTooLarge, fmt.Sprintf(format, a...))
}

// Parse checks an Aegis-format pack ZIP and returns it. maxZip is the size
// limit of the ZIP itself: MaxVaultZipBytes for a vault secret,
// MaxImportZipBytes for a download or import (a value outside 1..
// MaxImportZipBytes means MaxImportZipBytes). Every file is unpacked once to
// check its real size and CRC; the images are not decoded here.
func Parse(data []byte, maxZip int) (*Pack, error) {
	if maxZip <= 0 || maxZip > MaxImportZipBytes {
		maxZip = MaxImportZipBytes
	}
	if len(data) > maxZip {
		return nil, tooLarge("the ZIP is %d bytes, the limit is %d MB", len(data), maxZip>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, invalid("not a readable ZIP (%v)", err)
	}
	if len(zr.File) > MaxEntries {
		return nil, tooLarge("%d ZIP entries, the limit is %d", len(zr.File), MaxEntries)
	}
	files := make(map[string]*zip.File, len(zr.File))
	var declared uint64
	for _, f := range zr.File {
		if err := checkEntry(f); err != nil {
			return nil, err
		}
		if strings.HasSuffix(f.Name, "/") {
			continue // directory
		}
		if _, dup := files[f.Name]; dup {
			return nil, invalid("ZIP entry %q appears twice", f.Name)
		}
		if f.UncompressedSize64 > uint64(fileLimit(f.Name)) {
			return nil, tooLarge("%q is %d bytes unpacked, the limit is %d", f.Name, f.UncompressedSize64, fileLimit(f.Name))
		}
		declared += f.UncompressedSize64
		if declared > MaxUnpackedBytes {
			return nil, tooLarge("the pack is over %d MB unpacked", MaxUnpackedBytes>>20)
		}
		files[f.Name] = f
	}
	// The declared sizes can lie: unpack everything once through the same
	// limits (archive/zip also checks the CRC and the declared size at EOF).
	var unpacked int64
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		n, err := readEntry(f, io.Discard)
		if err != nil {
			return nil, err
		}
		unpacked += n
		if unpacked > MaxUnpackedBytes {
			return nil, tooLarge("the pack is over %d MB unpacked", MaxUnpackedBytes>>20)
		}
	}

	pj, ok := files["pack.json"]
	if !ok {
		return nil, invalid("no pack.json at the root of the ZIP")
	}
	var buf bytes.Buffer
	if _, err := readEntry(pj, &buf); err != nil {
		return nil, err
	}
	var meta packJSON
	if err := json.Unmarshal(buf.Bytes(), &meta); err != nil {
		return nil, invalid("pack.json: %v", err)
	}
	return newPack(meta, files)
}

func newPack(meta packJSON, files map[string]*zip.File) (*Pack, error) {
	uuid, ok := normUUID(meta.UUID)
	if !ok {
		return nil, invalid("pack.json: uuid %q is not a UUID", clip(meta.UUID))
	}
	if meta.Name == "" || !text(meta.Name) {
		return nil, invalid("pack.json: missing or bad name")
	}
	if meta.Version == nil || *meta.Version < 0 {
		return nil, invalid("pack.json: missing or negative version")
	}
	if len(meta.Icons) == 0 {
		return nil, invalid("pack.json: no icons")
	}
	if len(meta.Icons) > MaxIcons {
		return nil, tooLarge("%d icons, the limit is %d", len(meta.Icons), MaxIcons)
	}
	p := &Pack{
		UUID:     uuid,
		Name:     meta.Name,
		Version:  *meta.Version,
		Icons:    make([]Icon, 0, len(meta.Icons)),
		files:    files,
		byIssuer: make(map[string]int),
		byFile:   make(map[string]int, len(meta.Icons)),
	}
	for i, ic := range meta.Icons {
		if _, ok := files[ic.Filename]; !ok || ic.Filename == "pack.json" {
			return nil, invalid("pack.json: icon %d: file %q is not in the ZIP", i+1, clip(ic.Filename))
		}
		if imageKind(ic.Filename) == "" {
			return nil, invalid("pack.json: icon %d: %q is not .svg, .png, .jpg or .jpeg", i+1, clip(ic.Filename))
		}
		if len(ic.Issuer) > MaxIssuers {
			return nil, invalid("pack.json: icon %d: more than %d issuers", i+1, MaxIssuers)
		}
		icon := Icon{Filename: ic.Filename, Issuers: make([]string, 0, len(ic.Issuer))}
		for _, is := range ic.Issuer {
			if !text(is) {
				return nil, invalid("pack.json: icon %d: bad issuer", i+1)
			}
			icon.Issuers = append(icon.Issuers, is)
		}
		if ic.Name != nil {
			if !text(*ic.Name) {
				return nil, invalid("pack.json: icon %d: bad name", i+1)
			}
			icon.Name = *ic.Name
		}
		if ic.Category != nil {
			if !text(*ic.Category) {
				return nil, invalid("pack.json: icon %d: bad category", i+1)
			}
			icon.Category = *ic.Category
		}
		idx := len(p.Icons)
		p.Icons = append(p.Icons, icon)
		if _, seen := p.byFile[icon.Filename]; !seen {
			p.byFile[icon.Filename] = idx
		}
		for _, is := range icon.Issuers {
			if is == "" {
				continue
			}
			k := strings.ToLower(is)
			if _, seen := p.byIssuer[k]; !seen {
				p.byIssuer[k] = idx
			}
		}
	}
	return p, nil
}

func fileLimit(name string) int {
	if name == "pack.json" {
		return MaxPackJSONBytes
	}
	return MaxFileBytes
}

// checkEntry refuses path tricks and anything but plain files and directories.
func checkEntry(f *zip.File) error {
	name := f.Name
	if f.Flags&0x1 != 0 {
		return invalid("ZIP entry %q is encrypted", clip(name))
	}
	if f.Method != zip.Store && f.Method != zip.Deflate {
		return invalid("ZIP entry %q uses compression method %d", clip(name), f.Method)
	}
	mode := f.Mode()
	isDir := strings.HasSuffix(name, "/")
	switch {
	case mode&fs.ModeSymlink != 0:
		return invalid("ZIP entry %q is a link", clip(name))
	case isDir != mode.IsDir():
		return invalid("ZIP entry %q: name and type do not agree", clip(name))
	case !isDir && !mode.IsRegular():
		return invalid("ZIP entry %q is not a regular file", clip(name))
	case isDir && f.UncompressedSize64 != 0:
		return invalid("ZIP directory %q has content", clip(name))
	}
	clean := strings.TrimSuffix(name, "/")
	if clean == "" || len(name) > 1024 || !utf8.ValidString(name) {
		return invalid("bad ZIP entry name %q", clip(name))
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return invalid("bad ZIP entry name %q (control character or backslash)", clip(name))
		}
	}
	if strings.HasPrefix(clean, "/") || len(clean) >= 2 && clean[1] == ':' {
		return invalid("ZIP entry %q is an absolute path", clip(name))
	}
	for _, el := range strings.Split(clean, "/") {
		if el == "" || el == "." || el == ".." {
			return invalid("ZIP entry %q has an empty, . or .. path element", clip(name))
		}
	}
	if path.Clean(clean) != clean {
		return invalid("ZIP entry %q is not a clean path", clip(name))
	}
	return nil
}

// readEntry unpacks f into w through its size limit and returns the size.
func readEntry(f *zip.File, w io.Writer) (int64, error) {
	limit := int64(fileLimit(f.Name))
	rc, err := f.Open()
	if err != nil {
		return 0, invalid("ZIP entry %q: %v", clip(f.Name), err)
	}
	defer func() { _ = rc.Close() }()
	n, err := io.Copy(w, io.LimitReader(rc, limit+1))
	if err != nil {
		return n, invalid("ZIP entry %q: %v", clip(f.Name), err)
	}
	if n > limit {
		return n, tooLarge("%q is over %d bytes unpacked", clip(f.Name), limit)
	}
	return n, nil
}

// data returns the unpacked bytes of one image of the pack.
func (p *Pack) data(filename string) ([]byte, error) {
	f, ok := p.files[filename]
	if !ok {
		return nil, ErrNoIcon
	}
	var buf bytes.Buffer
	if _, err := readEntry(f, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Match returns the first icon (in pack.json order) with an issuer equal to
// issuer, ignoring case.
func (p *Pack) Match(issuer string) (Icon, bool) {
	if issuer == "" {
		return Icon{}, false
	}
	i, ok := p.byIssuer[strings.ToLower(issuer)]
	if !ok {
		return Icon{}, false
	}
	return p.Icons[i], true
}

// Icon returns the icon with this file name.
func (p *Pack) Icon(filename string) (Icon, bool) {
	i, ok := p.byFile[filename]
	if !ok {
		return Icon{}, false
	}
	return p.Icons[i], true
}

// Library is the ordered list of installed packs (vault packs first, then
// downloaded ones, in the user's order). Safe for concurrent use.
type Library struct {
	mu    sync.RWMutex
	packs []*Pack
}

// Add installs p at the end of the list. A pack with the same uuid is
// replaced in place when p's version is the same or higher; an older p is
// refused with ErrOlderVersion.
func (l *Library) Add(p *Pack) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, q := range l.packs {
		if q.UUID == p.UUID {
			if p.Version < q.Version {
				return fmt.Errorf("%w (%s: installed %d, new %d)", ErrOlderVersion, p.Name, q.Version, p.Version)
			}
			l.packs[i] = p
			return nil
		}
	}
	l.packs = append(l.packs, p)
	return nil
}

// Remove drops the pack with this uuid; it reports whether one was installed.
func (l *Library) Remove(uuid string) bool {
	u, _ := normUUID(uuid)
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, q := range l.packs {
		if q.UUID == u {
			l.packs = append(l.packs[:i], l.packs[i+1:]...)
			return true
		}
	}
	return false
}

// Packs returns the installed packs in order.
func (l *Library) Packs() []*Pack {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]*Pack(nil), l.packs...)
}

// Lookup finds the icon for ref: "<pack uuid>/<filename>" names one icon of
// one pack; anything else is an issuer, matched in every pack in order.
func (l *Library) Lookup(ref string) (*Pack, Icon, bool) {
	if u, file, ok := strings.Cut(ref, "/"); ok {
		if uuid, isUUID := normUUID(u); isUUID {
			for _, p := range l.Packs() {
				if p.UUID == uuid {
					ic, ok := p.Icon(file)
					return p, ic, ok
				}
			}
			return nil, Icon{}, false
		}
	}
	for _, p := range l.Packs() {
		if ic, ok := p.Match(ref); ok {
			return p, ic, true
		}
	}
	return nil, Icon{}, false
}

// PNG renders the icon for ref (see Lookup) as a size x size PNG. ErrNoIcon
// or any other error: show the letter circle. Only the first match is used:
// a broken icon is not replaced by a later pack's icon.
func (l *Library) PNG(ref string, size int) ([]byte, error) {
	p, ic, ok := l.Lookup(ref)
	if !ok {
		return nil, ErrNoIcon
	}
	return p.PNG(ic.Filename, size)
}

func normUUID(s string) (string, bool) {
	if len(s) != 36 {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return "", false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return "", false
			}
		}
	}
	return strings.ToLower(s), true
}

// text: valid UTF-8, at most MaxTextBytes, no control characters (C0, DEL,
// C1: the name is printed in terminals).
func text(s string) bool {
	if len(s) > MaxTextBytes || !utf8.ValidString(s) {
		return false
	}
	for _, c := range s {
		if c < 0x20 || c >= 0x7f && c <= 0x9f {
			return false
		}
	}
	return true
}

// clip shortens untrusted text for an error message.
func clip(s string) string {
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return strings.ToValidUTF8(s, "?")
}

func imageKind(filename string) string {
	ext := strings.ToLower(path.Ext(filename))
	switch ext {
	case ".svg":
		return "svg"
	case ".png":
		return "png"
	case ".jpg", ".jpeg":
		return "jpeg"
	}
	return ""
}
