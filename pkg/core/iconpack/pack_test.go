package iconpack

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

const testUUID = "C1018B93-4E8C-490A-B575-30DDE62A833E"

const circleSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="12" fill="#B02CCE"/></svg>`

type entry struct {
	name   string
	data   []byte
	mode   fs.FileMode // 0 = regular 0644
	method uint16
	flags  uint16
}

func makeZip(t testing.TB, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		fh := &zip.FileHeader{Name: e.name, Method: e.method, Flags: e.flags}
		if e.method == 0 && !strings.HasSuffix(e.name, "/") {
			fh.Method = zip.Deflate
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		fh.SetMode(mode)
		if strings.HasSuffix(e.name, "/") && len(e.data) > 0 { // a directory with content
			fh.CRC32, fh.CompressedSize64, fh.UncompressedSize64 = crc32.ChecksumIEEE(e.data), uint64(len(e.data)), uint64(len(e.data))
			w, err := zw.CreateRaw(fh)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(e.data)
			continue
		}
		w, err := zw.CreateHeader(fh)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func packJSONBytes(t testing.TB, uuid string, version int64, icons ...iconJSON) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"uuid": uuid, "name": "Test pack", "version": version, "icons": icons})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func goodPack(t testing.TB, version int64) []byte {
	return makeZip(t,
		entry{name: "pack.json", data: packJSONBytes(t, testUUID, version,
			iconJSON{Filename: "icons/zyte.svg", Issuer: []string{"Zyte", "zyte.com"}},
			iconJSON{Filename: "icons/sub dir/GitHub.svg", Issuer: []string{"GitHub"}},
			iconJSON{Filename: "icons/dup.svg", Issuer: []string{"github"}},
		)},
		entry{name: "icons/"},
		entry{name: "icons/zyte.svg", data: []byte(circleSVG)},
		entry{name: "icons/sub dir/GitHub.svg", data: []byte(circleSVG)},
		entry{name: "icons/dup.svg", data: []byte(circleSVG)},
		entry{name: "LICENSE", data: []byte("CC0")},
	)
}

func TestParseGood(t *testing.T) {
	p, err := Parse(goodPack(t, 7), MaxVaultZipBytes)
	if err != nil {
		t.Fatal(err)
	}
	if p.UUID != strings.ToLower(testUUID) || p.Name != "Test pack" || p.Version != 7 || len(p.Icons) != 3 {
		t.Fatalf("%+v", p)
	}
	for _, is := range []string{"zyte", "ZYTE", "Zyte.COM"} {
		if ic, ok := p.Match(is); !ok || ic.Filename != "icons/zyte.svg" {
			t.Errorf("Match(%q) = %v %v", is, ic, ok)
		}
	}
	// First icon in pack.json order wins.
	if ic, ok := p.Match("GITHUB"); !ok || ic.Filename != "icons/sub dir/GitHub.svg" {
		t.Errorf("Match(GITHUB) = %v", ic)
	}
	// Exact apart from case: no trimming, no substring, no empty match.
	for _, is := range []string{" zyte", "zyt", "zyte.co", ""} {
		if _, ok := p.Match(is); ok {
			t.Errorf("Match(%q) matched", is)
		}
	}
	if _, ok := p.Icon("icons/dup.svg"); !ok {
		t.Error("Icon by file name")
	}
	png, err := p.PNG("icons/zyte.svg", DefaultSize)
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatal(err)
	}
	again, _ := p.PNG("icons/zyte.svg", DefaultSize)
	if &again[0] != &png[0] {
		t.Error("second render was not served from the cache")
	}
	if _, err := p.PNG("icons/missing.svg", DefaultSize); !errors.Is(err, ErrNoIcon) {
		t.Errorf("missing icon: %v", err)
	}
	if _, err := p.PNG("icons/zyte.svg", MaxSize+1); !errors.Is(err, ErrRender) {
		t.Errorf("size over the limit: %v", err)
	}
}

func TestParseRefusesPathTricks(t *testing.T) {
	pj := entry{name: "pack.json", data: packJSONBytes(t, testUUID, 1, iconJSON{Filename: "a.svg", Issuer: []string{"A"}})}
	svg := entry{name: "a.svg", data: []byte(circleSVG)}
	bad := []entry{
		{name: "../evil.svg", data: []byte("x")},
		{name: "a/../../evil.svg", data: []byte("x")},
		{name: "a/../b.svg", data: []byte("x")},
		{name: "./b.svg", data: []byte("x")},
		{name: "a//b.svg", data: []byte("x")},
		{name: "/etc/passwd", data: []byte("x")},
		{name: "C:/evil.svg", data: []byte("x")},
		{name: `a\..\evil.svg`, data: []byte("x")},
		{name: "a\x00b.svg", data: []byte("x")},
		{name: "a\nb.svg", data: []byte("x")},
		{name: "link.svg", data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777},
		{name: "fifo", mode: fs.ModeNamedPipe | 0o644},
		{name: "dir/", data: []byte("content in a directory")},
		{name: "enc.svg", data: []byte("x"), flags: 0x1},
		{name: "a.svg", data: []byte("duplicate")},
		{name: "\xff\xfe.svg", data: []byte("x")},
	}
	for _, b := range bad {
		z := makeZip(t, pj, svg, b)
		if _, err := Parse(z, MaxVaultZipBytes); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: got %v, want ErrInvalid", b.name, err)
		}
	}
}

func TestParseRefusesBadPackJSON(t *testing.T) {
	svg := entry{name: "a.svg", data: []byte(circleSVG)}
	ic := iconJSON{Filename: "a.svg", Issuer: []string{"A"}}
	long := strings.Repeat("x", MaxTextBytes+1)
	many := make([]string, MaxIssuers+1)
	for i := range many {
		many[i] = fmt.Sprint(i)
	}
	cases := map[string][]byte{
		"not json":       []byte("{"),
		"trailing data":  append(packJSONBytes(t, testUUID, 1, ic), []byte(" {}")...),
		"bad uuid":       packJSONBytes(t, "not-a-uuid", 1, ic),
		"uuid no dashes": packJSONBytes(t, "c1018b934e8c490ab57530dde62a833e0000", 1, ic),
		"no version":     []byte(`{"uuid":"` + testUUID + `","name":"n","icons":[{"filename":"a.svg","issuer":["A"]}]}`),
		"float version":  []byte(`{"uuid":"` + testUUID + `","name":"n","version":1.5,"icons":[{"filename":"a.svg","issuer":["A"]}]}`),
		"neg version":    packJSONBytes(t, testUUID, -1, ic),
		"no name":        []byte(`{"uuid":"` + testUUID + `","version":1,"icons":[{"filename":"a.svg","issuer":["A"]}]}`),
		"no icons":       packJSONBytes(t, testUUID, 1),
		"missing file":   packJSONBytes(t, testUUID, 1, iconJSON{Filename: "b.svg"}),
		"pack.json icon": packJSONBytes(t, testUUID, 1, iconJSON{Filename: "pack.json"}),
		"traversal icon": packJSONBytes(t, testUUID, 1, iconJSON{Filename: "../a.svg"}),
		"bad extension":  packJSONBytes(t, testUUID, 1, iconJSON{Filename: "LICENSE"}),
		"control issuer": packJSONBytes(t, testUUID, 1, iconJSON{Filename: "a.svg", Issuer: []string{"a\x07"}}),
		"long issuer":    packJSONBytes(t, testUUID, 1, iconJSON{Filename: "a.svg", Issuer: []string{long}}),
		"many issuers":   packJSONBytes(t, testUUID, 1, iconJSON{Filename: "a.svg", Issuer: many}),
	}
	for name, pj := range cases {
		z := makeZip(t, entry{name: "pack.json", data: pj}, svg, entry{name: "LICENSE", data: []byte("x")})
		if _, err := Parse(z, MaxVaultZipBytes); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", name, err)
		}
	}
	if _, err := Parse(makeZip(t, svg), MaxVaultZipBytes); !errors.Is(err, ErrInvalid) {
		t.Errorf("no pack.json: %v", err)
	}
	if _, err := Parse(makeZip(t, entry{name: "sub/pack.json", data: packJSONBytes(t, testUUID, 1, ic)}, svg), MaxVaultZipBytes); !errors.Is(err, ErrInvalid) {
		t.Errorf("pack.json not at the root: %v", err)
	}
	for _, junk := range [][]byte{nil, []byte("PK\x03\x04"), []byte("not a zip at all"), bytes.Repeat([]byte{0}, 4096)} {
		if _, err := Parse(junk, MaxVaultZipBytes); !errors.Is(err, ErrInvalid) {
			t.Errorf("junk %q: %v", junk[:min(len(junk), 8)], err)
		}
	}
}

func TestParseSizeLimits(t *testing.T) {
	ic := iconJSON{Filename: "a.svg", Issuer: []string{"A"}}
	pj := entry{name: "pack.json", data: packJSONBytes(t, testUUID, 1, ic)}
	svg := entry{name: "a.svg", data: []byte(circleSVG)}

	// ZIP over the caller's limit (vault 10 MB, import 20 MB).
	big := makeZip(t, pj, svg, entry{name: "pad.bin", data: randomBytes(1 << 20), method: zip.Store})
	if _, err := Parse(big, len(big)-1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zip over the limit: %v", err)
	}
	if _, err := Parse(make([]byte, MaxImportZipBytes+1), 0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zip over the import limit: %v", err)
	}

	// One file over 1 MB unpacked (a few KB packed).
	z := makeZip(t, pj, svg, entry{name: "big.svg", data: make([]byte, MaxFileBytes+1)})
	if _, err := Parse(z, MaxVaultZipBytes); !errors.Is(err, ErrTooLarge) {
		t.Errorf("file over 1 MB: %v", err)
	}

	// Zip bomb: 51 files of 1 MB zeros = over 50 MB unpacked, ~50 KB packed.
	es := []entry{pj, svg}
	for i := 0; i < 51; i++ {
		es = append(es, entry{name: fmt.Sprintf("z%02d.png", i), data: make([]byte, MaxFileBytes)})
	}
	z = makeZip(t, es...)
	if len(z) > 1<<20 {
		t.Fatalf("bomb fixture is %d bytes", len(z))
	}
	if _, err := Parse(z, MaxVaultZipBytes); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zip bomb: %v", err)
	}

	// Too many entries.
	es = []entry{pj, svg}
	for i := 0; i < MaxEntries; i++ {
		es = append(es, entry{name: fmt.Sprintf("e%05d", i), method: zip.Store})
	}
	if _, err := Parse(makeZip(t, es...), MaxImportZipBytes); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many entries: %v", err)
	}

	// Too many icons in pack.json.
	icons := make([]iconJSON, MaxIcons+1)
	for i := range icons {
		icons[i] = ic
	}
	z = makeZip(t, entry{name: "pack.json", data: packJSONBytes(t, testUUID, 1, icons...)}, svg)
	if _, err := Parse(z, MaxImportZipBytes); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many icons: %v", err)
	}
	// Exactly MaxIcons is fine.
	z = makeZip(t, entry{name: "pack.json", data: packJSONBytes(t, testUUID, 1, icons[:MaxIcons]...)}, svg)
	if _, err := Parse(z, MaxImportZipBytes); err != nil {
		t.Errorf("MaxIcons icons: %v", err)
	}
}

// TestParseLyingSizes: a ZIP whose headers claim a small size but whose data
// inflates to much more is refused while reading (zip bomb with false headers).
func TestParseLyingSizes(t *testing.T) {
	payload := make([]byte, 3*MaxFileBytes)
	var comp bytes.Buffer
	fw, _ := flate.NewWriter(&comp, flate.BestCompression)
	_, _ = fw.Write(payload)
	_ = fw.Close()
	for _, claim := range []uint64{100, MaxFileBytes} {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("pack.json")
		_, _ = w.Write(packJSONBytes(t, testUUID, 1, iconJSON{Filename: "a.svg"}))
		w, _ = zw.Create("a.svg")
		_, _ = w.Write([]byte(circleSVG))
		fh := &zip.FileHeader{Name: "liar.png", Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(payload),
			CompressedSize64: uint64(comp.Len()), UncompressedSize64: claim}
		rw, err := zw.CreateRaw(fh)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = rw.Write(comp.Bytes())
		_ = zw.Close()
		_, err = Parse(buf.Bytes(), MaxVaultZipBytes)
		if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrTooLarge) {
			t.Errorf("claim %d: got %v", claim, err)
		}
	}
}

func TestValidatorRegistered(t *testing.T) {
	good := goodPack(t, 1)
	w, err := pqvalue.WrapIconPack(good)
	if err != nil || !strings.HasPrefix(w, "pqvolt:iconpack:v1;base64,") {
		t.Fatalf("good pack: %v", err)
	}
	if _, err := pqvalue.WrapIconPack([]byte("PK\x03\x04 not really")); !errors.Is(err, pqvalue.ErrMalformed) {
		t.Fatalf("bad pack: %v", err)
	}
	// Unwrap does not validate: a stored value can always be read back.
	v, err := pqvalue.Unwrap(w)
	if err != nil || !bytes.Equal(v.Data, good) {
		t.Fatal(err)
	}
}

func TestLibrary(t *testing.T) {
	v1, _ := Parse(goodPack(t, 1), 0)
	v2, _ := Parse(goodPack(t, 2), 0)
	otherZip := makeZip(t,
		entry{name: "pack.json", data: packJSONBytes(t, "6a371ea0-1178-4677-ae93-cda7a7a5b378", 274,
			iconJSON{Filename: "z.svg", Issuer: []string{"Zyte"}},
			iconJSON{Filename: "o.svg", Issuer: []string{"Only here"}})},
		entry{name: "z.svg", data: []byte(circleSVG)},
		entry{name: "o.svg", data: []byte(`<svg viewBox="0 0 1 1"/>`)},
	)
	other, err := Parse(otherZip, 0)
	if err != nil {
		t.Fatal(err)
	}
	var l Library
	if err := l.Add(v2); err != nil {
		t.Fatal(err)
	}
	if err := l.Add(other); err != nil {
		t.Fatal(err)
	}
	if err := l.Add(v1); !errors.Is(err, ErrOlderVersion) {
		t.Fatalf("older version: %v", err)
	}
	if err := l.Add(v2); err != nil { // same version: replaces in place
		t.Fatal(err)
	}
	if ps := l.Packs(); len(ps) != 2 || ps[0] != v2 || ps[1] != other {
		t.Fatalf("order: %v", ps)
	}
	// Issuer: first pack in order wins.
	if p, ic, ok := l.Lookup("zyte"); !ok || p != v2 || ic.Filename != "icons/zyte.svg" {
		t.Errorf("Lookup(zyte) = %v %v", p, ic)
	}
	if p, _, ok := l.Lookup("only HERE"); !ok || p != other {
		t.Error("Lookup in the second pack")
	}
	// uuid/filename picks one pack.
	if p, ic, ok := l.Lookup("6A371EA0-1178-4677-AE93-CDA7A7A5B378/z.svg"); !ok || p != other || ic.Filename != "z.svg" {
		t.Errorf("Lookup by ref: %v %v %v", p, ic, ok)
	}
	if _, _, ok := l.Lookup("6a371ea0-1178-4677-ae93-cda7a7a5b378/missing.svg"); ok {
		t.Error("missing file in ref")
	}
	if _, err := l.PNG("nobody", DefaultSize); !errors.Is(err, ErrNoIcon) {
		t.Errorf("no icon: %v", err)
	}
	if png, err := l.PNG("Zyte", DefaultSize); err != nil || len(png) == 0 {
		t.Errorf("PNG: %v", err)
	}
	// A broken (empty) icon is an error: the app shows the letter circle.
	if _, err := l.PNG("Only here", DefaultSize); !errors.Is(err, ErrRender) {
		t.Errorf("broken icon: %v", err)
	}
	newer, _ := Parse(goodPack(t, 3), 0)
	if err := l.Add(newer); err != nil || l.Packs()[0] != newer {
		t.Fatal("newer version must replace in place")
	}
	if !l.Remove(testUUID) || l.Remove(testUUID) || len(l.Packs()) != 1 {
		t.Fatal("Remove")
	}
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	x := uint32(2463534242)
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x)
	}
	return b
}

func FuzzParse(f *testing.F) {
	f.Add(goodPack(f, 1))
	f.Add(makeZip(f, entry{name: "../x", data: []byte("x")}))
	f.Add(makeZip(f, entry{name: "pack.json", data: []byte(`{"uuid":"` + testUUID + `","name":"n","version":1,"icons":[{"filename":"a.svg","issuer":["A"]}]}`)},
		entry{name: "a.svg", data: []byte(circleSVG)}))
	f.Add([]byte("PK\x05\x06" + strings.Repeat("\x00", 18)))
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(data, MaxVaultZipBytes)
		if err != nil {
			if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error kind: %v", err)
			}
			return
		}
		for _, ic := range p.Icons {
			_, _ = p.PNG(ic.Filename, MinSize)
		}
	})
}
