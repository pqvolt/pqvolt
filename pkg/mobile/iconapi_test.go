package mobile

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

const (
	testPackUUID  = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	otherPackUUID = "11111111-2222-3333-4444-555555555555"
)

// testPack is an Aegis icon pack ZIP with one SVG icon for issuer.
func testPack(t *testing.T, uuid string, version int, issuer string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	meta := map[string]any{"uuid": uuid, "name": "Test pack", "version": version,
		"icons": []map[string]any{{"filename": "icons/logo.svg", "issuer": []string{issuer}, "name": issuer}}}
	mj, _ := json.Marshal(meta)
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"pack.json", mj},
		{"icons/logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="#c00"/></svg>`)},
	} {
		// fixed time: the same pack gives the same bytes
		w, err := z.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(f.data)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func testPNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	img.Set(0, 0, color.NRGBA{1, 2, 3, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func otpIcon(t *testing.T, c *Client, id, key string) *OTPIcon {
	t.Helper()
	ic, err := c.OTPIconFor(id, "demo", "default", key, 32)
	if err != nil {
		t.Fatal(err)
	}
	return ic
}

func isPNG(b []byte, side int) bool {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	return err == nil && (side == 0 || cfg.Width == side && cfg.Height == side)
}

// IC5 order: own image > icon= > pack by issuer > letter.
func TestOTPIconResolution(t *testing.T) {
	e := setupOrg(t, true)
	c, id := e.phone, e.phID
	if _, err := c.AddOTP(id, "demo", "default", "GH", ghURI, false); err != nil {
		t.Fatal(err)
	}
	if ic := otpIcon(t, c, id, "GH"); ic.Source != "letter" || ic.Letter != "G" || ic.PNG != nil {
		t.Fatalf("no pack: %+v", ic)
	}
	if _, err := c.AddIconPack(id, "demo", "default", "ICONS", testPack(t, testPackUUID, 1, "github"), false); err != nil {
		t.Fatal(err)
	}
	if ic := otpIcon(t, c, id, "GH"); ic.Source != "issuer" || !isPNG(ic.PNG, 32) {
		t.Fatalf("issuer: %+v", ic.Source)
	}
	img := testPNG(t, 64)
	if err := c.SetOTPIcon(id, "demo", "default", "GH", "", img); err != nil {
		t.Fatal(err)
	}
	if ic := otpIcon(t, c, id, "GH"); ic.Source != "image" || !bytes.Equal(ic.PNG, img) {
		t.Fatalf("image: %+v", ic.Source)
	}
	// the share URI and the code are unchanged by the icon
	if u := mustStr(t)(c.OTPShareURI(id, "demo", "default", "GH")); strings.Contains(u, "image=") || strings.Contains(u, "icon=") {
		t.Fatalf("share URI %s", u)
	}
	if err := c.SetOTPIcon(id, "demo", "default", "GH", testPackUUID+"/icons/logo.svg", nil); err != nil {
		t.Fatal(err)
	}
	if ic := otpIcon(t, c, id, "GH"); ic.Source != "icon" || !isPNG(ic.PNG, 32) {
		t.Fatalf("icon=: %+v", ic.Source)
	}
	if en, err := c.OTPCode(id, "demo", "default", "GH", 59); err != nil || en.Icon != testPackUUID+"/icons/logo.svg" || en.HasImage {
		t.Fatalf("%+v %v", en, err)
	}
	if err := c.SetOTPIcon(id, "demo", "default", "GH", "", nil); err != nil { // reset
		t.Fatal(err)
	}
	if ic := otpIcon(t, c, id, "GH"); ic.Source != "issuer" {
		t.Fatalf("reset: %+v", ic.Source)
	}
	for name, f := range map[string]func() error{
		"both":      func() error { return c.SetOTPIcon(id, "demo", "default", "GH", "x", img) },
		"big image": func() error { return c.SetOTPIcon(id, "demo", "default", "GH", "", testPNG(t, 129)) },
		"not png":   func() error { return c.SetOTPIcon(id, "demo", "default", "GH", "", []byte("GIF89a")) },
		"url icon":  func() error { return c.SetOTPIcon(id, "demo", "default", "GH", "https://x.example/a.png", nil) },
		"not otp":   func() error { return c.SetOTPIcon(id, "demo", "default", "API_KEY", "x", nil) },
		"plain uri": func() error {
			c.Put(id, "demo", "default", "PLAIN", ghURI)
			return c.SetOTPIcon(id, "demo", "default", "PLAIN", "x", nil)
		},
		"bad size":   func() error { _, err := c.OTPIconFor(id, "demo", "default", "GH", 8); return err },
		"icon of pk": func() error { _, err := c.OTPIconFor(id, "demo", "default", "ICONS", 32); return err },
	} {
		if err := f(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

type packRow struct {
	Source, Key, UUID, Name, Error string
	Version                        int64
	Icons, Size                    int
}

func packRows(t *testing.T) func(string, error) []packRow {
	t.Helper()
	return func(s string, err error) []packRow {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var rows []packRow
		if err := json.Unmarshal([]byte(s), &rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
}

func TestIconPacksVaultAndDevice(t *testing.T) {
	e := setupOrg(t, true)
	c, id := e.phone, e.phID
	pk := testPack(t, testPackUUID, 2, "GitHub")
	if _, err := c.AddIconPack(id, "demo", "default", "ICONS", pk, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddIconPack(id, "demo", "default", "ICONS", pk, false); err == nil {
		t.Fatal("existing key replaced without replace")
	}
	if _, err := c.AddIconPack(id, "demo", "default", "BAD", []byte("PK not a zip"), false); err == nil {
		t.Fatal("bad zip stored")
	}
	// device packs: no unlock needed
	if _, err := c.ImportDeviceIconPack(testPack(t, otherPackUUID, 3, "GitLab")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ImportDeviceIconPack(testPack(t, otherPackUUID, 1, "GitLab")); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Fatalf("older device pack: %v", err)
	}
	if rows := packRows(t)(c.ListDeviceIconPacks()); len(rows) != 1 || rows[0].UUID != otherPackUUID || rows[0].Version != 3 || rows[0].Source != "device" {
		t.Fatalf("%+v", rows)
	}
	rows := packRows(t)(c.ListIconPacks(id, "demo", "default"))
	if len(rows) != 2 || rows[0].Source != "vault" || rows[0].Key != "ICONS" || rows[0].Icons != 1 || rows[0].Version != 2 ||
		rows[1].Source != "device" || rows[1].UUID != otherPackUUID {
		t.Fatalf("%+v", rows)
	}
	var icons []struct {
		Filename string
		Issuers  []string
	}
	decodeJSON(t, mustStr(t)(c.IconPackIcons(id, "demo", "default", strings.ToUpper(testPackUUID))), &icons)
	if len(icons) != 1 || icons[0].Filename != "icons/logo.svg" || icons[0].Issuers[0] != "GitHub" {
		t.Fatalf("%+v", icons)
	}
	if b, err := c.IconPNG(id, "demo", "default", testPackUUID+"/icons/logo.svg", 0); err != nil || !isPNG(b, 128) {
		t.Fatalf("IconPNG: %v", err)
	}
	if b, err := c.IconPNG(id, "demo", "default", "gitlab", 16); err != nil || !isPNG(b, 16) {
		t.Fatalf("device pack by issuer: %v", err)
	}
	// a device-pack issuer resolves for an entry too
	if _, err := c.AddOTP(id, "demo", "default", "GL", strings.ReplaceAll(ghURI, "GitHub", "GitLab"), false); err != nil {
		t.Fatal(err)
	}
	if ic := otpIcon(t, c, id, "GL"); ic.Source != "issuer" {
		t.Fatalf("%+v", ic.Source)
	}
	if err := c.RemoveIconPack(id, "demo", "default", "API_KEY"); err == nil {
		t.Fatal("plain value removed as a pack")
	}
	if err := c.RemoveIconPack(id, "demo", "default", "ICONS"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveDeviceIconPack(otherPackUUID); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveDeviceIconPack("../x"); err == nil {
		t.Fatal("bad id accepted")
	}
	if rows := packRows(t)(c.ListIconPacks(id, "demo", "default")); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
	if ic := otpIcon(t, c, id, "GL"); ic.Source != "letter" {
		t.Fatalf("%+v", ic.Source)
	}
	// the pack is a vault secret: pushed and seen by the laptop's clone
	if err := c.Push(id, "icons"); err != nil {
		t.Fatal(err)
	}
	if v, err := pqvalue.WrapIconPack(pk); err != nil || v == "" {
		t.Fatal(err)
	}
}
