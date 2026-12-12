package cli

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// rawIconPackValue builds a stored pqvolt:iconpack:v1 value without the pack
// validator (Unwrap never validates: a stored value can always be read back).
func rawIconPackValue(zipBytes string) string {
	return pqvalue.Prefix + pqvalue.TypeIconPack + ":" + pqvalue.VersionIconPack + ";base64," + base64.StdEncoding.EncodeToString([]byte(zipBytes))
}

func testIconPackZip(t *testing.T, extra ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"pack.json": `{"uuid":"c1018b93-4e8c-490a-b575-30dde62a833e","name":"Our icons","version":2,
			"icons":[{"filename":"icons/a.svg","issuer":["Acme"],"category":null}]}`,
		"icons/a.svg": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="12" fill="#B02CCE"/></svg>`,
	}
	for i := 0; i+1 < len(extra); i += 2 {
		files[extra[i]] = extra[i+1]
	}
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(data))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIconPackAddRefusals(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good.zip", testIconPackZip(t))
	for name, c := range map[string]struct{ key, path, want string }{
		"bad key":    {"A=B", good, "not a valid key name"},
		"empty key":  {"", good, "not a valid key name"},
		"no file":    {"ICONS", filepath.Join(dir, "missing.zip"), "no such file"},
		"directory":  {"ICONS", dir, "not a regular file"},
		"not a zip":  {"ICONS", write("junk.zip", []byte("hello")), "invalid icon pack"},
		"zip slip":   {"ICONS", write("slip.zip", testIconPackZip(t, "../evil.svg", "x")), "invalid icon pack"},
		"over 10 MB": {"ICONS", write("big.zip", make([]byte, pqvalue.MaxIconPackBytes+1)), "limit"},
		"no pack.json": {"ICONS", write("nopack.zip", func() []byte {
			var b bytes.Buffer
			zw := zip.NewWriter(&b)
			w, _ := zw.Create("a.svg")
			_, _ = w.Write([]byte("<svg/>"))
			_ = zw.Close()
			return b.Bytes()
		}()), "no pack.json"},
	} {
		_, err := captureStdout(func() error { return runIconPackAdd(c.key, c.path, "prod", "", false) })
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

func TestIconPackAddSigned(t *testing.T) {
	f := newSignedFixture(t, false)
	f.seedEnv("prod", map[string]string{"API": "s3cret"})
	zipBytes := testIconPackZip(t)
	zp := filepath.Join(t.TempDir(), "our-icons.zip")
	if err := os.WriteFile(zp, zipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// --dry-run: checked, nothing stored.
	out, err := captureStdout(func() error { return runIconPackAdd("ICONS", zp, "prod", "", true) })
	if err != nil || !strings.Contains(out, "Icon pack: Our icons, version 2, 1 icons") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if _, err := os.Stat(f.abs(f.plp("secrets/prod/ICONS.enc.json"))); !os.IsNotExist(err) {
		t.Fatalf("dry run stored the secret: %v", err)
	}
	if out, err := captureStdout(func() error { return runIconPackAdd("ICONS", zp, "prod", "", false) }); err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	f.assertClean()
	// pull and run skip it with a note; pull -k -o gives the same ZIP back.
	out, err = f.pullOut("prod")
	if err != nil || !strings.Contains(out, "API=s3cret") || strings.Contains(out, "ICONS") || !strings.Contains(out, "skipped 1 icon pack") {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	dst := filepath.Join(t.TempDir(), "back.zip")
	if _, err := captureStdout(func() error { return runPull("prod", nil, false, "ICONS", dst, false) }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); !bytes.Equal(b, zipBytes) {
		t.Fatal("pull -k -o did not give the original ZIP back")
	}
}

func TestIconPackCommandRegistered(t *testing.T) {
	c, _, err := rootCmd.Find([]string{"otp", "icon-pack", "add"})
	if err != nil || c != iconPackAddCmd {
		t.Fatalf("otp icon-pack add not registered: %v", err)
	}
	// not at the top level (ledger: pqvolt otp icon-pack add)
	for _, sub := range rootCmd.Commands() {
		if sub.Name() == "icon-pack" {
			t.Fatal("icon-pack registered at the top level")
		}
	}
	for _, fl := range []string{"env", "project", "dry-run"} {
		if c.Flags().Lookup(fl) == nil {
			t.Errorf("flag --%s missing", fl)
		}
	}
}
