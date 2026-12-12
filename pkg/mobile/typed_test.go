package mobile

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// rfcSeed is the RFC 6238 SHA1 test seed "12345678901234567890" in base32.
const rfcSeed = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

const ghURI = "otpauth://totp/GitHub:alice?secret=" + rfcSeed + "&issuer=GitHub&digits=8"

type typeRow struct {
	Key, Type, Label, Name, Error string
	Size                          int
}

func secretTypes(t *testing.T, c *Client, id, project, env string) map[string]typeRow {
	t.Helper()
	s := mustStr(t)(c.ListSecretTypes(id, project, env))
	var rows []typeRow
	if err := json.Unmarshal([]byte(s), &rows); err != nil {
		t.Fatal(err)
	}
	out := map[string]typeRow{}
	for _, r := range rows {
		out[r.Key] = r
	}
	return out
}

// typedEnv: the phone (unlocked on demo/default) with one value of each type.
func typedEnv(t *testing.T) (*orgEnv, []byte) {
	t.Helper()
	e := setupOrg(t, true)
	if _, err := e.phone.AddOTP(e.phID, "demo", "default", "GH_OTP", ghURI, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.phone.AddIconPack(e.phID, "demo", "default", "ICONS", testPack(t, testPackUUID, 1, "GitHub"), false); err != nil {
		t.Fatal(err)
	}
	file := []byte{0, 1, 2, 0xff, 'x'}
	fv, err := pqvalue.WrapFile("id.bin", file)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"CERT": fv, "FUTURE": "pqvolt:future:v9;abc"} {
		if err := e.phone.Put(e.phID, "demo", "default", k, v); err != nil {
			t.Fatal(err)
		}
	}
	return e, file
}

func TestListSecretTypesAndRevealRefusesTyped(t *testing.T) {
	e, file := typedEnv(t)
	rows := secretTypes(t, e.phone, e.phID, "demo", "default")
	want := map[string]typeRow{
		"API_KEY": {Key: "API_KEY", Type: "plain"},
		"GH_OTP":  {Key: "GH_OTP", Type: "otp", Label: "GitHub (alice)"},
		"ICONS":   {Key: "ICONS", Type: "iconpack", Label: "Test pack", Size: len(testPack(t, testPackUUID, 1, "GitHub"))},
		"CERT":    {Key: "CERT", Type: "file", Name: "id.bin", Size: len(file)},
		"FUTURE":  {Key: "FUTURE", Type: "unknown"},
	}
	for k, w := range want {
		if rows[k] != w {
			t.Errorf("%s: %+v, want %+v", k, rows[k], w)
		}
	}
	raw := mustStr(t)(e.phone.ListSecretTypes(e.phID, "demo", "default"))
	if strings.Contains(raw, rfcSeed) || strings.Contains(raw, "base64") {
		t.Fatalf("ListSecretTypes leaks a value: %s", raw)
	}
	if v := mustStr(t)(e.phone.Reveal(e.phID, "demo", "default", "API_KEY")); v != "v1" {
		t.Fatalf("plain %q", v)
	}
	for _, k := range []string{"GH_OTP", "ICONS", "CERT", "FUTURE"} {
		v, err := e.phone.Reveal(e.phID, "demo", "default", k)
		if err == nil || v != "" || strings.Contains(err.Error(), rfcSeed) {
			t.Errorf("Reveal %s: %q %v", k, v, err)
		}
	}
	if _, err := e.phone.Reveal(e.phID, "demo", "default", "FUTURE"); !errors.Is(err, pqvalue.ErrUnknownType) {
		t.Fatalf("unknown type: %v", err)
	}
	e.phone.Lock()
	if _, err := e.phone.ListSecretTypes(e.phID, "demo", "default"); !errors.Is(err, errLocked) {
		t.Fatalf("locked: %v", err)
	}
}

func TestExportDotEnvSkipsTypedValues(t *testing.T) {
	e, _ := typedEnv(t)
	r, err := e.phone.ExportDotEnvWithNote(e.phID, "demo", "default")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(r.Text) != "API_KEY=v1" {
		t.Fatalf("text %q", r.Text)
	}
	if r.Skipped != 4 || !strings.Contains(r.Note, "skipped 1 OTP entry") || !strings.Contains(r.Note, "1 icon pack") ||
		!strings.Contains(r.Note, "1 file") || !strings.Contains(r.Note, "unknown pqvolt type") {
		t.Fatalf("note %q skipped %d", r.Note, r.Skipped)
	}
	if s := mustStr(t)(e.phone.ExportDotEnv(e.phID, "demo", "default")); s != r.Text {
		t.Fatalf("ExportDotEnv %q", s)
	}
	if err := e.phone.Delete(e.phID, "demo", "default", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.phone.ExportDotEnvWithNote(e.phID, "demo", "default"); err == nil || !strings.Contains(err.Error(), "nothing to copy") {
		t.Fatalf("only typed values: %v", err)
	}
}

func TestFileSecretCalls(t *testing.T) {
	e, file := typedEnv(t)
	c, id := e.phone, e.phID
	var info struct {
		Name string
		Size int
	}
	decodeJSON(t, mustStr(t)(c.FileSecretInfo(id, "demo", "default", "CERT")), &info)
	if info.Name != "id.bin" || info.Size != len(file) {
		t.Fatalf("%+v", info)
	}
	if b, err := c.SecretBytes(id, "demo", "default", "CERT"); err != nil || !bytes.Equal(b, file) {
		t.Fatalf("%v %v", b, err)
	}
	if b, err := c.SecretBytes(id, "demo", "default", "ICONS"); err != nil || !bytes.Equal(b, testPack(t, testPackUUID, 1, "GitHub")) {
		t.Fatalf("pack bytes: %v", err)
	}
	for _, k := range []string{"API_KEY", "GH_OTP", "FUTURE"} {
		if _, err := c.SecretBytes(id, "demo", "default", k); err == nil {
			t.Errorf("SecretBytes %s accepted", k)
		}
		if _, err := c.FileSecretInfo(id, "demo", "default", k); err == nil {
			t.Errorf("FileSecretInfo %s accepted", k)
		}
	}
	dir := t.TempDir()
	p := mustStr(t)(c.SaveSecretFile(id, "demo", "default", "CERT", dir, false))
	if p != filepath.Join(dir, "id.bin") {
		t.Fatalf("path %s", p)
	}
	got, _ := os.ReadFile(p)
	fi, _ := os.Stat(p)
	if !bytes.Equal(got, file) || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", got, fi.Mode())
	}
	if _, err := c.SaveSecretFile(id, "demo", "default", "CERT", p, false); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("overwrite without flag: %v", err)
	}
	os.WriteFile(p, []byte("old"), 0o600)
	if _, err := c.SaveSecretFile(id, "demo", "default", "CERT", p, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, file) {
		t.Fatal("not replaced")
	}
	if _, err := c.SaveSecretFile(id, "demo", "default", "ICONS", dir, false); err == nil {
		t.Fatal("icon pack into a directory without a name accepted")
	}
	zp := filepath.Join(dir, "pack.zip")
	if _, err := c.SaveSecretFile(id, "demo", "default", "ICONS", zp, false); err != nil {
		t.Fatal(err)
	}
	skipNoSymlinks(t)
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("keep"), 0o600)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveSecretFile(id, "demo", "default", "CERT", link, true); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("through a link: %v", err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Fatal("written through the link")
	}
	if _, err := c.SaveSecretFile(id, "demo", "default", "API_KEY", filepath.Join(dir, "plain"), false); err == nil {
		t.Fatal("plain value saved")
	}
}

// The typed calls go through the signed vault's verified reads and signed
// writes (project vault, CLI layout).
func TestTypedCallsSignedVault(t *testing.T) {
	e, _ := signedPhone(t, layoutNested)
	c, id, p := e.phone, e.phID, e.project
	if _, err := c.AddOTP(id, p, "default", "GH", ghURI, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddIconPack(id, p, "default", "ICONS", testPack(t, testPackUUID, 1, "GitHub"), false); err != nil {
		t.Fatal(err)
	}
	if en, err := c.OTPCode(id, p, "default", "GH", 59); err != nil || en.Code != "94287082" {
		t.Fatalf("%+v %v", en, err)
	}
	if ic, err := c.OTPIconFor(id, p, "default", "GH", 32); err != nil || ic.Source != "issuer" {
		t.Fatalf("%+v %v", ic, err)
	}
	rows := secretTypes(t, c, id, p, "default")
	if rows["GH"].Type != "otp" || rows["ICONS"].Type != "iconpack" || rows["API_KEY"].Type != "plain" {
		t.Fatalf("%+v", rows)
	}
	r, err := c.ExportDotEnvWithNote(id, p, "default")
	if err != nil || r.Skipped != 2 || strings.Contains(r.Text, "GH=") {
		t.Fatalf("%+v %v", r, err)
	}
	if err := c.Push(id, "otp"); err != nil {
		t.Fatal(err)
	}
	verifyClean(t, e)
	// a forged secret file is reported per key, the rest still listed
	forgeSecret(t, e, "API_KEY")
	if err := c.Sync(id); err != nil {
		t.Fatal(err)
	}
	rows = secretTypes(t, c, id, p, "default")
	if rows["API_KEY"].Error == "" || rows["GH"].Type != "otp" {
		t.Fatalf("%+v", rows)
	}
	if _, err := c.ExportDotEnvWithNote(id, p, "default"); err == nil || !strings.Contains(err.Error(), "API_KEY") {
		t.Fatalf("strict export: %v", err)
	}
}
