package cli

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iluxav/nvolt/pkg/core/otp"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
	"github.com/spf13/cobra"
)

func tIconPNG(t *testing.T, w, h int, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(2))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{20, 90, 200, 255}
			if noisy {
				c = color.NRGBA{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), 255}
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

// pullURI is the plain URI of key as pull -k KEY -o FILE writes it.
func pullURI(t *testing.T, env, key string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "uri")
	if out, err := captureStdout(func() error { return runPull(env, nil, false, key, p, false) }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// captureQR replaces the QR drawing and collects the encoded texts.
func captureQR(t *testing.T) *[]string {
	t.Helper()
	var got []string
	old := otpShowQR
	otpShowQR = func(_ io.Writer, text string, _ bool, _ []string, _ string) error {
		got = append(got, text)
		return nil
	}
	t.Cleanup(func() { otpShowQR = old })
	return &got
}

// otp add keeps icon= and image=; pull shows the full URI; --qr and export strip both.
func TestOTPAddKeepsIcons(t *testing.T) {
	newLocalUpgradeFixture(t)
	img := tIconPNG(t, 48, 48, false)
	base := "otpauth://totp/GitHub:alice?secret=" + tSeed1B + "&issuer=GitHub"
	// raw base64 in the pasted URI ('+', '/', '=' unescaped) and an unknown parameter
	otpPipe(t, base+"&icon=github&foo=bar&image="+otp.ImageData(img)+"\n")
	out, err := captureStdout(func() error { return runOTPAdd("prod", "", "GH_OTP", false, iconChoice{}) })
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "Ignored URI parameters: foo") || strings.Contains(out, "image") {
		t.Fatalf("add output:\n%s", out)
	}
	full := pullURI(t, "prod", "GH_OTP")
	if !strings.HasPrefix(full, base+"&icon=github&image=data") {
		t.Fatalf("stored %.200s", full)
	}
	k, err := otp.Parse(full)
	if err != nil || k.Icon != "github" || !bytes.Equal(k.Image, img) {
		t.Fatalf("round trip: %v", err)
	}
	// the code still works
	if code, err := otpCode(t, "prod", "GH_OTP", 59); err != nil || code != "287082" {
		t.Fatalf("code %q %v", code, err)
	}

	// --qr: the QR code carries the URI without icon= and image=
	qr := captureQR(t)
	if _, err := captureStdout(func() error { return runOTPCode(io.Discard, "prod", nil, "GH_OTP", true, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	if len(*qr) != 1 || (*qr)[0] != base {
		t.Fatalf("QR text %.200q", *qr)
	}

	// export: no icon or image in the migration payload
	oldConfirm := otpConfirm
	otpConfirm = func(io.Writer, string) bool { return true }
	t.Cleanup(func() { otpConfirm = oldConfirm })
	*qr = nil
	if out, err := captureStdout(func() error { return runOTPExport(io.Discard, "", []string{"prod"}, false) }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(*qr) != 1 {
		t.Fatalf("%d QR codes", len(*qr))
	}
	m, err := otp.ParseMigrationURI((*qr)[0])
	if err != nil || len(m.Entries) != 1 || m.Entries[0].Key.Icon != "" || m.Entries[0].Key.Image != nil {
		t.Fatalf("export: %v %+v", err, m)
	}
	if len((*qr)[0]) > 400 {
		t.Fatalf("export URI carries more than the account: %d bytes", len((*qr)[0]))
	}

	// a FreeOTP image URL is dropped with a message, never stored
	otpPipe(t, base+"&image="+url.QueryEscape("https://tracker.example/a.png")+"\n")
	out, err = captureStdout(func() error { return runOTPAdd("prod", "", "GH2", false, iconChoice{}) })
	if err != nil || !strings.Contains(out, "image (not an inline PNG: never fetched, not stored)") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := pullURI(t, "prod", "GH2"); got != base {
		t.Fatalf("stored %q", got)
	}
	// an image= data: URI that is not a small PNG is refused at save
	for name, v := range map[string]string{
		"jpeg":    "data:image/jpeg;base64,AAAA",
		"too big": otp.ImageData(tIconPNG(t, 128, 128, true)),
		"129 px":  otp.ImageData(tIconPNG(t, 129, 4, false)),
	} {
		otpPipe(t, base+"&image="+url.QueryEscape(v)+"\n")
		if _, err := captureStdout(func() error { return runOTPAdd("prod", "", "BAD", false, iconChoice{}) }); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// --image on add replaces the URI's icon=
	otpPipe(t, base+"&icon=github\n")
	if _, err := captureStdout(func() error {
		return runOTPAdd("prod", "", "GH3", false, iconChoice{image: img})
	}); err != nil {
		t.Fatal(err)
	}
	if k, err := otp.Parse(pullURI(t, "prod", "GH3")); err != nil || k.Icon != "" || !bytes.Equal(k.Image, img) {
		t.Fatalf("add --image: %v %+v", err, k)
	}
}

// otp import of otpauth:// lines keeps icon=/image= and names a dropped image URL.
func TestOTPImportIcons(t *testing.T) {
	img := tIconPNG(t, 16, 16, false)
	in := "otpauth://totp/A:a?secret=" + tSeed1B + "&issuer=A&icon=a&image=" + url.QueryEscape(otp.ImageData(img)) + "\n" +
		"otpauth://totp/B:b?secret=" + tSeed1B + "&issuer=B&image=https%3A%2F%2Ft.example%2Fb.png\n"
	es, warns, err := parseImport(in)
	if err != nil || len(es) != 2 || es[0].err != nil || es[1].err != nil {
		t.Fatal(err, es)
	}
	if es[0].key.Icon != "a" || !bytes.Equal(es[0].key.Image, img) || es[1].key.Image != nil {
		t.Fatalf("%+v %+v", es[0].key, es[1].key)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "line 2: ignored URI parameters: image (not an inline PNG") {
		t.Fatalf("%q", warns)
	}
}

// otp KEY --icon / --image / --reset-icon on a signed vault.
func TestOTPSetIcon(t *testing.T) {
	f := newSignedFixture(t, false)
	base := "otpauth://totp/GitHub:alice?secret=" + tSeed1B + "&issuer=GitHub"
	entry, _ := pqvalue.WrapOTP(base)
	f.seedEnv("prod", map[string]string{"GH": entry, "PLAIN": base, "N": "normal"})

	img := tIconPNG(t, 64, 64, false)
	steps := []struct {
		ic         iconChoice
		icon       string
		image      []byte
		wantOutput string
	}{
		{iconChoice{icon: "c1018b93-4e8c-490a-b575-30dde62a833e/icons/github.svg"}, "c1018b93-4e8c-490a-b575-30dde62a833e/icons/github.svg", nil, "OTP entry GH (GitHub (alice)): icon c1018b93"},
		{iconChoice{image: img}, "", img, "own image"},
		{iconChoice{icon: "GitHub"}, "GitHub", nil, "icon GitHub"},
		{iconChoice{reset: true}, "", nil, "custom icon removed"},
	}
	for i, s := range steps {
		out, err := captureStdout(func() error { return runOTPSetIcon("prod", "", "GH", s.ic) })
		if err != nil || !strings.Contains(out, s.wantOutput) {
			t.Fatalf("step %d: %v\n%s", i, err, out)
		}
		k, err := otp.Parse(pullURI(t, "prod", "GH"))
		if err != nil || k.Icon != s.icon || !bytes.Equal(k.Image, s.image) || k.ShareURI() != base {
			t.Fatalf("step %d: %v %+v", i, err, k)
		}
	}
	if got := pullURI(t, "prod", "GH"); got != base {
		t.Fatalf("after reset: %q", got)
	}
	for key, want := range map[string]string{"PLAIN": "plain otpauth:// value", "N": "not an OTP entry", "NOPE": "not found"} {
		if _, err := captureStdout(func() error { return runOTPSetIcon("prod", "", key, iconChoice{icon: "x"}) }); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", key, err)
		}
	}
	if pullURI(t, "prod", "PLAIN") != base {
		t.Fatal("plain value changed")
	}
}

func TestOTPIconFlags(t *testing.T) {
	newCmd := func(args ...string) *cobra.Command {
		c := &cobra.Command{Use: "x"}
		addIconFlags(c)
		c.Flags().Bool("reset-icon", false, "")
		if err := c.ParseFlags(args); err != nil {
			t.Fatal(err)
		}
		return c
	}
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("logo.png", tIconPNG(t, 128, 128, false))
	ic, err := iconFlags(newCmd("--image", good))
	if err != nil || ic.image == nil || !ic.set() {
		t.Fatal(err)
	}
	if ic, err := iconFlags(newCmd()); err != nil || ic.set() {
		t.Fatal(err, ic)
	}
	if ic, err := iconFlags(newCmd("--icon", "GitHub")); err != nil || ic.icon != "GitHub" {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"two choices":  {"--icon", "a", "--image", good},
		"reset + icon": {"--icon", "a", "--reset-icon"},
		"empty icon":   {"--icon", ""},
		"icon URL":     {"--icon", "https://example.com/x.png"},
		"image URL":    {"--image", "https://example.com/x.png"},
		"empty image":  {"--image", ""},
		"missing":      {"--image", filepath.Join(dir, "nope.png")},
		"directory":    {"--image", dir},
		"too big":      {"--image", write("big.png", tIconPNG(t, 128, 128, true))},
		"too wide":     {"--image", write("wide.png", tIconPNG(t, 200, 10, false))},
		"not png":      {"--image", write("x.jpg", []byte("\xff\xd8\xff\xe0 not a png"))},
	} {
		if _, err := iconFlags(newCmd(args...)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// otp KEY refuses --qr with an icon flag, and more than one -p
	if err := otpCmd.Flags().Set("icon", "x"); err != nil {
		t.Fatal(err)
	}
	_ = otpCmd.Flags().Set("qr", "true")
	t.Cleanup(func() {
		_ = otpCmd.Flags().Set("qr", "false")
		_ = otpCmd.Flags().Set("icon", "")
		otpCmd.Flags().Lookup("icon").Changed = false
	})
	if err := otpCmd.RunE(otpCmd, []string{"K"}); err == nil || !strings.Contains(err.Error(), "--qr cannot be combined") {
		t.Fatal(err)
	}
}
