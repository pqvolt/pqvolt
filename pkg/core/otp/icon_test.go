package otp

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"net/url"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// testPNG is a w x h PNG; noisy pixels make it large (incompressible).
func testPNG(t testing.TB, w, h int, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(1))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{200, 40, 40, 255}
			if noisy {
				c = color.NRGBA{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256))}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const iconBase = "otpauth://totp/GitHub:alice?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=GitHub"

func TestIconParamsKept(t *testing.T) {
	img := testPNG(t, 32, 32, false)
	data := ImageData(img)
	for name, uri := range map[string]string{
		"escaped": iconBase + "&icon=c1018b93-4e8c-490a-b575-30dde62a833e%2Ficons%2Fgithub.svg&image=" + url.QueryEscape(data),
		"raw":     iconBase + "&icon=c1018b93-4e8c-490a-b575-30dde62a833e/icons/github.svg&image=" + data, // raw '+', '/', '=' in base64
	} {
		k, err := Parse(uri)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if k.Icon != "c1018b93-4e8c-490a-b575-30dde62a833e/icons/github.svg" || !bytes.Equal(k.Image, img) {
			t.Fatalf("%s: icon %q image %d bytes", name, k.Icon, len(k.Image))
		}
		if u := UnknownParams(uri); len(u) != 0 {
			t.Fatalf("%s: unknown %v", name, u)
		}
		// URI keeps both and reads back the same; ShareURI leaves both out.
		full := k.URI()
		if !strings.Contains(full, "&icon=") || !strings.Contains(full, "&image=data") {
			t.Fatalf("%s: URI %s", name, full)
		}
		k2, err := Parse(full)
		if err != nil || k2.Icon != k.Icon || !bytes.Equal(k2.Image, img) || k2.URI() != full {
			t.Fatalf("%s: round trip: %v", name, err)
		}
		share := k.ShareURI()
		if strings.Contains(share, "icon=") || strings.Contains(share, "image=") || share != iconBase {
			t.Fatalf("%s: ShareURI %s", name, share)
		}
		if _, err := pqvalue.WrapOTP(full); err != nil {
			t.Fatal(err)
		}
	}
	// issuer form of icon=
	k, err := Parse(iconBase + "&icon=GitHub%20Enterprise")
	if err != nil || k.Icon != "GitHub Enterprise" || k.Image != nil {
		t.Fatal(k, err)
	}
	// Steam keeps them too
	k, err = Parse("otpauth://totp/Steam:g?secret=GEZDGNBVGY3TQOJQ&issuer=Steam&icon=steam")
	if err != nil || !k.Steam || k.Icon != "steam" || !strings.HasSuffix(k.URI(), "&icon=steam") {
		t.Fatal(k, err)
	}
}

func TestImageURLDropped(t *testing.T) {
	for _, v := range []string{"https%3A%2F%2Ftracker.example%2Fa.png", "http://x/a.png", "file:///etc/passwd", "a.png", ""} {
		uri := iconBase + "&image=" + v
		k, err := Parse(uri)
		if err != nil || k.Image != nil {
			t.Fatalf("%q: %v", v, err)
		}
		if strings.Contains(k.URI(), "image") {
			t.Fatalf("%q kept: %s", v, k.URI())
		}
		u := UnknownParams(uri)
		if len(u) != 1 || !strings.Contains(u[0], "never fetched") {
			t.Fatalf("%q: %v", v, u)
		}
	}
}

func TestImageAndIconRefused(t *testing.T) {
	img := testPNG(t, 32, 32, false)
	b64 := base64.StdEncoding.EncodeToString(img)
	big := testPNG(t, 128, 128, true) // > 16 KB
	if len(big) <= MaxImageBytes {
		t.Fatalf("test image only %d bytes", len(big))
	}
	wide := testPNG(t, 129, 10, false)
	for name, c := range map[string]string{
		"jpeg":         "&image=data:image/jpeg;base64," + b64,
		"svg":          "&image=data:image/svg+xml;base64," + b64,
		"no base64":    "&image=data:image/png," + b64,
		"upper DATA":   "&image=DATA:image/png;base64," + b64,
		"bad base64":   "&image=data:image/png;base64,!!!!",
		"not png":      "&image=" + url.QueryEscape(ImageData([]byte("GIF89a....."))),
		"truncated":    "&image=" + url.QueryEscape(ImageData(img[:40])),
		"too big":      "&image=" + url.QueryEscape(ImageData(big)),
		"too wide":     "&image=" + url.QueryEscape(ImageData(wide)),
		"two images":   "&image=" + url.QueryEscape(ImageData(img)) + "&image=" + url.QueryEscape(ImageData(img)),
		"two icons":    "&icon=a&icon=b",
		"empty icon":   "&icon=",
		"icon URL":     "&icon=https%3A%2F%2Fexample.com%2Fi.png",
		"icon control": "&icon=a%07b",
		"icon C1":      "&icon=a%C2%9Bb",
		"icon long":    "&icon=" + strings.Repeat("a", MaxIconBytes+1),
	} {
		if _, err := Parse(iconBase + c); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// header claims a huge image: refused before decoding
	hdr := append([]byte(nil), img...)
	copy(hdr[16:24], []byte{0, 0x0f, 0, 0, 0, 0x0f, 0, 0}) // IHDR width/height (CRC now wrong too)
	if CheckImage(hdr) == nil {
		t.Fatal("huge header accepted")
	}
	// Validate checks keys built in code
	k, _ := Parse(iconBase)
	k.Image = []byte("nope")
	if k.Validate() == nil {
		t.Fatal("Validate: bad image accepted")
	}
	k.Image, k.Icon = nil, "a\nb"
	if k.Validate() == nil {
		t.Fatal("Validate: bad icon accepted")
	}
}

// The largest own image still fits a stored value.
func TestLargestImageFits(t *testing.T) {
	var img []byte
	for side := 64; side > 0; side-- {
		if b := testPNG(t, side, side, true); len(b) <= MaxImageBytes {
			img = b
			break
		}
	}
	if len(img) < MaxImageBytes*3/4 {
		t.Fatalf("test image only %d bytes", len(img))
	}
	k, err := Parse(iconBase + "&icon=" + strings.Repeat("%25", MaxIconBytes) + "&image=" + url.QueryEscape(ImageData(img)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pqvalue.WrapOTP(k.URI()); err != nil {
		t.Fatalf("URI of %d bytes: %v", len(k.URI()), err)
	}
	if _, err := Parse(k.URI()); err != nil {
		t.Fatal(err)
	}
}

// The otpauth-migration export never carries icon= or image=.
func TestMigrationStripsIcons(t *testing.T) {
	img := testPNG(t, 32, 32, false)
	k, err := Parse(iconBase + "&icon=github&image=" + url.QueryEscape(ImageData(img)))
	if err != nil {
		t.Fatal(err)
	}
	uris, left, err := BuildMigration([]ExportItem{{Label: "K", Key: k}})
	if err != nil || len(left) != 0 || len(uris) != 1 {
		t.Fatal(err, left)
	}
	m, err := ParseMigrationURI(uris[0])
	if err != nil || len(m.Entries) != 1 {
		t.Fatal(err)
	}
	if e := m.Entries[0].Key; e.Icon != "" || e.Image != nil {
		t.Fatalf("%+v", e)
	}
	raw, _ := url.QueryUnescape(strings.TrimPrefix(uris[0], "otpauth-migration://offline?data="))
	payload, _ := base64.StdEncoding.DecodeString(raw)
	if bytes.Contains(payload, pngSignature) || bytes.Contains(payload, []byte("github")) {
		t.Fatal("icon data in the export payload")
	}
}
