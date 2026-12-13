package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/release"
)

// A non-canonical (one-line) but valid release-data-unsigned.json for the
// dev release, as a generator might write it.
const rkUnsignedData = `{"schema": 1, "release": "dev", "build": {"base": "1.0.25.3", "n": 9, "commit": "0123456789abcdef0123456789abcdef01234567"},
 "ssh_host_keys": {"github.com": ["ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"]}, "icon_packs": []}
`

func TestReleaseKeySignVerifyData(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "dev.key")
	if err := releaseKeyGenerate(&bytes.Buffer{}, key); err != nil {
		t.Fatal(err)
	}
	unsigned := filepath.Join(dir, release.UnsignedDataName)
	if err := os.WriteFile(unsigned, []byte(rkUnsignedData), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, release.DataName)
	var buf bytes.Buffer
	if err := releaseKeySignData(&buf, key, unsigned, out, "dev"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(key)
	if strings.Contains(buf.String(), strings.Split(string(raw), "\n")[1]) {
		t.Fatal("sign-data printed the private key")
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	d, err := release.ParseData(b)
	if err != nil || !bytes.Equal(d.Marshal(), b) {
		t.Fatalf("OUT is not the canonical data: %v\n%s", err, b)
	}
	buf.Reset()
	if err := releaseKeyVerifyData(&buf, "", key, out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "OK:") {
		t.Fatal(buf.String())
	}
	// Signing in place (no --from) signs the exact bytes.
	if err := releaseKeySignData(&bytes.Buffer{}, key, "", out, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := releaseKeyVerifyData(&bytes.Buffer{}, "", key, out); err != nil {
		t.Fatal(err)
	}
	// Another key, the compiled-in families (this test key is in neither),
	// a tampered file: refused.
	other := filepath.Join(dir, "other.key")
	_ = releaseKeyGenerate(&bytes.Buffer{}, other)
	if err := releaseKeyVerifyData(&bytes.Buffer{}, "", other, out); err == nil {
		t.Fatal("verified with another key")
	}
	for _, fam := range []string{"release", "dev"} {
		if err := releaseKeyVerifyData(&bytes.Buffer{}, fam, "", out); err == nil {
			t.Fatalf("verified with the compiled-in %s keys", fam)
		}
	}
	if err := releaseKeyVerifyData(&bytes.Buffer{}, "", "", out); err == nil {
		t.Fatal("no --family/--key")
	}
	if err := releaseKeyVerifyData(&bytes.Buffer{}, "dev", key, out); err == nil {
		t.Fatal("--family and --key")
	}
	_ = os.WriteFile(out, bytes.Replace(b, []byte(`"n": 9`), []byte(`"n": 10`), 1), 0o644)
	if err := releaseKeyVerifyData(&bytes.Buffer{}, "", key, out); err == nil {
		t.Fatal("tampered data verified")
	}
	// A release.json signature is not a release-data signature.
	rj := filepath.Join(dir, "release.json")
	_ = os.WriteFile(rj, []byte(rkReleaseJSON), 0o644)
	if err := releaseKeySign(&bytes.Buffer{}, key, rj, "v1.0.25.3-rc1"); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(out, b, 0o644)
	sig, _ := os.ReadFile(rj + ".sig")
	_ = os.WriteFile(out+".sig", sig, 0o644)
	if err := releaseKeyVerifyData(&bytes.Buffer{}, "", key, out); err == nil {
		t.Fatal("release.json.sig verified as release-data")
	}
	// ...and the reverse.
	if err := releaseKeySignData(&bytes.Buffer{}, key, "", out, "dev"); err != nil {
		t.Fatal(err)
	}
	dsig, _ := os.ReadFile(out + ".sig")
	_ = os.WriteFile(rj+".sig", dsig, 0o644)
	if err := releaseKeyVerify(&bytes.Buffer{}, "", key, rj); err == nil {
		t.Fatal("release-data.json.sig verified as release.json")
	}
}

func TestReleaseKeySignDataRefuses(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "k.key")
	if err := releaseKeyGenerate(&bytes.Buffer{}, key); err != nil {
		t.Fatal(err)
	}
	from := filepath.Join(dir, "in.json")
	out := filepath.Join(dir, "out.json")
	bad := []string{"", "{}", rkReleaseJSON, strings.Replace(rkUnsignedData, `"icon_packs": []`, `"icon_packs": [], "x": 1`, 1),
		strings.Replace(rkUnsignedData, "ssh-ed25519", "ssh-dss", 1)}
	for _, body := range bad {
		_ = os.WriteFile(from, []byte(body), 0o644)
		if err := releaseKeySignData(&bytes.Buffer{}, key, from, out, "dev"); err == nil {
			t.Errorf("signed %.40q", body)
		}
		if _, err := os.Stat(out + ".sig"); err == nil {
			t.Fatal("wrote a signature")
		}
		if _, err := os.Stat(out); err == nil {
			t.Fatal("wrote OUT")
		}
	}
	_ = os.WriteFile(from, []byte(rkUnsignedData), 0o644)
	for _, tag := range []string{"", "v1.0.25.3", "v1.0.25.3-rc2", "DEV"} {
		if err := releaseKeySignData(&bytes.Buffer{}, key, from, out, tag); err == nil {
			t.Errorf("signed for --release %q", tag)
		}
	}
	if err := releaseKeySignData(&bytes.Buffer{}, "", from, out, "dev"); err == nil {
		t.Fatal("no --key")
	}
	if _, err := os.Stat(out + ".sig"); err == nil {
		t.Fatal("wrote a signature")
	}
	c, _, err := rootCmd.Find([]string{"release-key", "sign-data"})
	if err != nil || c.Name() != "sign-data" {
		t.Fatalf("sign-data not registered: %v", err)
	}
	if c, _, err := rootCmd.Find([]string{"release-key", "verify-data"}); err != nil || c.Name() != "verify-data" {
		t.Fatalf("verify-data not registered: %v", err)
	}
}
