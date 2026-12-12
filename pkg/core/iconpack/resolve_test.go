package iconpack

import (
	"bytes"
	"image"
	imgcolor "image/color"
	"image/png"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/otp"
)

const otherUUID = "6a371ea0-1178-4677-ae93-cda7a7a5b378"

const squareSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" fill="#00FF00"/></svg>`

// otherPack has its own uuid and also matches GitHub, with a different icon.
func otherPack(t testing.TB, uuid string, version int64) []byte {
	return makeZip(t,
		entry{name: "pack.json", data: packJSONBytes(t, uuid, version,
			iconJSON{Filename: "gh.svg", Issuer: []string{"GitHub"}},
			iconJSON{Filename: "only.svg", Issuer: []string{"OnlyHere"}},
		)},
		entry{name: "gh.svg", data: []byte(squareSVG)},
		entry{name: "only.svg", data: []byte(squareSVG)},
	)
}

func mustParse(t *testing.T, zip []byte) *Pack {
	t.Helper()
	p, err := Parse(zip, MaxImportZipBytes)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ownPNG(t *testing.T) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	img.SetNRGBA(1, 1, imgcolor.NRGBA{1, 2, 3, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestResolveOrder(t *testing.T) {
	vaultPack := mustParse(t, goodPack(t, 7))
	downloaded := mustParse(t, otherPack(t, otherUUID, 1))
	lib := NewLibrary([]*Pack{vaultPack}, []*Pack{downloaded})
	render := func(p *Pack, file string) []byte {
		b, err := p.PNG(file, 64)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	zyte := render(vaultPack, "icons/zyte.svg")
	ghVault := render(vaultPack, "icons/sub dir/GitHub.svg")
	ghDownloaded := render(downloaded, "gh.svg")
	if bytes.Equal(ghVault, ghDownloaded) {
		t.Fatal("test packs draw the same icon")
	}
	own := ownPNG(t)

	for name, c := range map[string]struct {
		k      otp.Key
		src    Source
		png    []byte
		letter string
	}{
		"own image wins":             {otp.Key{Issuer: "GitHub", Icon: "zyte", Image: own}, SourceImage, own, "G"},
		"icon uuid/file":             {otp.Key{Issuer: "GitHub", Icon: testUUID + "/icons/zyte.svg"}, SourceIcon, zyte, "G"},
		"icon issuer name":           {otp.Key{Issuer: "GitHub", Icon: "ZYTE.com"}, SourceIcon, zyte, "G"},
		"icon names downloaded":      {otp.Key{Issuer: "GitHub", Icon: otherUUID + "/gh.svg"}, SourceIcon, ghDownloaded, "G"},
		"vault pack before download": {otp.Key{Issuer: "github"}, SourceIssuer, ghVault, "G"},
		"only in downloaded":         {otp.Key{Issuer: "OnlyHere"}, SourceIssuer, render(downloaded, "only.svg"), "O"},
		"icon missing -> issuer":     {otp.Key{Issuer: "GitHub", Icon: testUUID + "/nope.svg"}, SourceIssuer, ghVault, "G"},
		"no pack -> issuer":          {otp.Key{Issuer: "GitHub", Icon: "00000000-0000-0000-0000-000000000000/x.svg"}, SourceIssuer, ghVault, "G"},
		"nothing -> letter":          {otp.Key{Issuer: " acme", Icon: "unknown"}, SourceLetter, nil, "A"},
		"account letter":             {otp.Key{Account: "9lives@example.com"}, SourceLetter, nil, "9"},
		"no letter":                  {otp.Key{Account: "@@"}, SourceLetter, nil, "?"},
		"bad own image -> icon":      {otp.Key{Issuer: "GitHub", Icon: "zyte", Image: []byte("not a png")}, SourceIcon, zyte, "G"},
	} {
		k := c.k
		r := Resolve(lib, &k, 64)
		if r.Source != c.src || !bytes.Equal(r.PNG, c.png) || r.Letter != c.letter {
			t.Errorf("%s: got %s %q (%d bytes)", name, r.Source, r.Letter, len(r.PNG))
		}
	}
	// no packs at all
	if r := Resolve(nil, &otp.Key{Issuer: "GitHub", Icon: "zyte"}, 64); r.Source != SourceLetter || r.Letter != "G" {
		t.Fatalf("%+v", r)
	}
	if r := Resolve(nil, nil, 64); r.Source != SourceLetter || r.Letter != "?" {
		t.Fatalf("%+v", r)
	}
}

func TestNewLibraryDuplicates(t *testing.T) {
	// the same pack (uuid) as a vault secret and downloaded: the newer one
	// is kept, at the vault pack's place
	v2 := mustParse(t, otherPack(t, testUUID, 2))
	v1 := mustParse(t, goodPack(t, 1))
	extra := mustParse(t, otherPack(t, otherUUID, 1))
	lib := NewLibrary([]*Pack{v2}, []*Pack{extra, v1, nil})
	ps := lib.Packs()
	if len(ps) != 2 || ps[0] != v2 || ps[1] != extra {
		t.Fatalf("%d packs", len(ps))
	}
	v3 := mustParse(t, goodPack(t, 3))
	lib = NewLibrary([]*Pack{v1, extra}, []*Pack{v3})
	if ps := lib.Packs(); len(ps) != 2 || ps[0] != v3 || ps[1] != extra {
		t.Fatalf("newer downloaded copy not kept first")
	}
}
