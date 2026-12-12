package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

func TestResolveFileValues(t *testing.T) {
	dir := t.TempDir()
	pem := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	bin := []byte{0x30, 0x82, 0, 1, 0xff}
	big := bytes.Repeat([]byte("a"), pqvalue.InlineMaxBytes+1)
	w := func(n string, b []byte) string {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	kv := map[string]string{
		"PEM": "@" + w("c.pem", []byte(pem)), "BIN": "@" + w("c.p12", bin), "BIG": "@" + w("big.txt", big),
		"SELF": "@" + w("self.txt", []byte("pqvolt:otp:x")),
		"LIT":  "@@x", "PLAIN": "v", "OTP": "otpauth://totp/a?secret=AA",
	}
	if _, err := captureStdout(func() error { return resolveFileValues(kv) }); err != nil {
		t.Fatal(err)
	}
	if kv["PEM"] != pem || kv["LIT"] != "@x" || kv["PLAIN"] != "v" {
		t.Fatalf("%q", kv)
	}
	for k, want := range map[string][]byte{"BIN": bin, "BIG": big, "SELF": []byte("pqvolt:otp:x")} {
		v, err := pqvalue.Unwrap(kv[k])
		if err != nil || v.Type != pqvalue.TypeFile || !bytes.Equal(v.Data, want) {
			t.Fatalf("%s: %v %v", k, v.Type, err)
		}
	}
	if v, _ := pqvalue.Unwrap(kv["BIN"]); v.Name != "c.p12" {
		t.Fatal(v.Name)
	}
	// warning for a plain otpauth value
	out, _ := captureStdout(func() error { return resolveFileValues(map[string]string{"O": "otpauth://totp/a?secret=AA"}) })
	if !strings.Contains(out, "pqvolt otp add") {
		t.Fatalf("no OTP warning: %q", out)
	}
	// errors
	for _, bad := range []string{"@", "@" + filepath.Join(dir, "missing"), "@" + dir} {
		if err := resolveFileValues(map[string]string{"X": bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := resolveFileValues(map[string]string{"X": "@" + w("huge", make([]byte, pqvalue.MaxFileBytes+1))}); err == nil {
		t.Error("huge file accepted")
	}
}

func TestWriteSecretValue(t *testing.T) {
	dir := t.TempDir()
	file, _ := pqvalue.WrapFile("cert.p12", []byte{0, 1, 2})
	pack, _ := pqvalue.WrapIconPack([]byte("PK-zip"))
	otp, _ := pqvalue.WrapOTP("otpauth://totp/x?secret=GEZDGNBVGY3TQOJQ")
	for name, c := range map[string]struct{ val, want string }{
		"f": {file, "\x00\x01\x02"}, "p": {pack, "PK-zip"}, "o": {otp, "otpauth://totp/x?secret=GEZDGNBVGY3TQOJQ"}, "n": {"plain", "plain"},
	} {
		out := filepath.Join(dir, name)
		if _, err := writeSecretValue("K", c.val, out, false); err != nil {
			t.Fatal(name, err)
		}
		b, _ := os.ReadFile(out)
		if string(b) != c.want {
			t.Fatalf("%s: %q", name, b)
		}
		if runtime.GOOS != "windows" {
			if fi, _ := os.Stat(out); fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s: mode %v", name, fi.Mode().Perm())
			}
		}
		// no overwrite without force
		if _, err := writeSecretValue("K", "other", out, false); err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("%s: overwrote: %v", name, err)
		}
		if b, _ := os.ReadFile(out); string(b) != c.want {
			t.Fatalf("%s changed", name)
		}
	}
	// force replaces (and fixes the mode)
	out := filepath.Join(dir, "f")
	if _, err := writeSecretValue("K", "new", out, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "new" {
		t.Fatalf("%q", b)
	}
	// directory: stored name for file secrets, refused otherwise
	sub := t.TempDir()
	if p, err := writeSecretValue("K", file, sub, false); err != nil || filepath.Base(p) != "cert.p12" {
		t.Fatal(p, err)
	}
	if _, err := writeSecretValue("K", "plain", sub, false); err == nil {
		t.Fatal("directory accepted for a plain value")
	}
	// unknown type refused, nothing written
	un := filepath.Join(dir, "unknown")
	if _, err := writeSecretValue("K", "pqvolt:passkey:v1;zz", un, true); err == nil || !strings.Contains(err.Error(), "update pqvolt") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(un); err == nil {
		t.Fatal("unknown type wrote a file")
	}
	// symlink refused even with force
	if runtime.GOOS != "windows" {
		target := filepath.Join(dir, "target")
		_ = os.WriteFile(target, []byte("t"), 0o644)
		link := filepath.Join(dir, "link")
		if os.Symlink(target, link) == nil {
			if _, err := writeSecretValue("K", "x", link, true); err == nil {
				t.Fatal("wrote through a symlink")
			}
			if b, _ := os.ReadFile(target); string(b) != "t" {
				t.Fatal("target changed")
			}
		}
	}
}

func TestPullFlagsRegistered(t *testing.T) {
	for _, n := range []string{"key", "output", "force"} {
		if pullCmd.Flags().Lookup(n) == nil {
			t.Fatalf("pull --%s missing", n)
		}
	}
	if pullCmd.Flags().ShorthandLookup("k") == nil || pullCmd.Flags().ShorthandLookup("o") == nil {
		t.Fatal("-k/-o missing")
	}
}

// End to end on a signed vault: typed values are skipped by pull and run,
// and pull -k -o gives every type back in plain form.
func TestPullRunPrefixedValues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	f := newSignedFixture(t, false)
	file, _ := pqvalue.WrapFile("cert.p12", []byte{0, 1, 2, 0xff})
	pack, _ := pqvalue.WrapIconPack([]byte("PK-zip"))
	otp, _ := pqvalue.WrapOTP("otpauth://totp/x?secret=GEZDGNBVGY3TQOJQ")
	f.seedEnv("prod", map[string]string{
		"API": "s3cret", "PLAINOTP": "otpauth://totp/p?secret=BB", "CERT": file, "PACK": pack, "TOTP": otp, "FUTURE": "pqvolt:passkey:v1;zz",
	})
	out, err := f.pullOut("prod")
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "API=s3cret") || !strings.Contains(out, "PLAINOTP=") || strings.Contains(out, "pqvolt:") || strings.Contains(out, "CERT") {
		t.Fatalf("pull output:\n%s", out)
	}
	if !strings.Contains(out, "skipped 1 OTP entry (use pqvolt otp KEY), 1 icon pack, 1 file") || !strings.Contains(out, "1 value of an unknown pqvolt type") {
		t.Fatalf("no skip note:\n%s", out)
	}
	// run
	outFile := filepath.Join(t.TempDir(), "env")
	if _, err := captureStdout(func() error {
		return runWithSecrets("prod", nil, []string{"sh", "-c", `env | grep -E '^(API|CERT|PACK|TOTP|FUTURE|PLAINOTP)=' > "$0"`, outFile})
	}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(outFile)
	if !strings.Contains(string(b), "API=s3cret") || !strings.Contains(string(b), "PLAINOTP=") || strings.Contains(string(b), "CERT=") || strings.Contains(string(b), "PACK=") || strings.Contains(string(b), "TOTP=") || strings.Contains(string(b), "FUTURE=") {
		t.Fatalf("child env:\n%s", b)
	}
	// pull -k -o
	d := t.TempDir()
	for k, want := range map[string]string{"CERT": "\x00\x01\x02\xff", "PACK": "PK-zip", "TOTP": "otpauth://totp/x?secret=GEZDGNBVGY3TQOJQ", "API": "s3cret"} {
		p := filepath.Join(d, k)
		if _, err := captureStdout(func() error { return runPull("prod", nil, false, k, p, false) }); err != nil {
			t.Fatal(k, err)
		}
		if b, _ := os.ReadFile(p); string(b) != want {
			t.Fatalf("%s: %q", k, b)
		}
	}
	if _, err := captureStdout(func() error { return runPull("prod", nil, false, "FUTURE", filepath.Join(d, "F"), false) }); err == nil || !strings.Contains(err.Error(), "update pqvolt") {
		t.Fatalf("FUTURE: %v", err)
	}
	if _, err := captureStdout(func() error { return runPull("prod", nil, false, "NOPE", filepath.Join(d, "N"), false) }); err == nil {
		t.Fatal("missing key accepted")
	}
}
