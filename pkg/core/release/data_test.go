package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func testHostKeyLine(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
}

const testPackUUID = "c1018b93-4e8c-490a-b575-30dde62a833e"

func testData(t *testing.T, tag string) *ReleaseData {
	t.Helper()
	base := "1.0.25.3"
	b, err := ParseBuild(base, "812", "0123456789abcdef0123456789abcdef01234567")
	if err != nil {
		t.Fatal(err)
	}
	return &ReleaseData{
		Release: tag,
		Build:   b,
		SSHHostKeys: map[string][]string{
			"github.com":         {testHostKeyLine(t)},
			"ssh.github.com:443": {testHostKeyLine(t)},
		},
		IconPacks: []IconPackEntry{{UUID: testPackUUID, Name: "Aegis icons", Version: 20260701,
			Homepage: "https://github.com/aegis-icons/aegis-icons", Licence: "CC0-1.0",
			URL:    "https://github.com/aegis-icons/aegis-icons/releases/download/v20260701/aegis-icons.zip",
			SHA256: strings.Repeat("ab", 32), Size: 1000}},
	}
}

func TestDataRoundTrip(t *testing.T) {
	for _, tag := range []string{"v1.0.25.3-rc2", "v1.0.25.3", DevTag} {
		d := testData(t, tag)
		b := d.Marshal()
		got, err := ParseData(b)
		if err != nil {
			t.Fatalf("%s: %v\n%s", tag, err, b)
		}
		if !bytes.Equal(got.Marshal(), b) {
			t.Fatalf("%s: not stable", tag)
		}
		if got.Release != tag || got.Build.N != 812 || len(got.SSHHostKeys) != 2 || len(got.IconPacks) != 1 {
			t.Fatalf("%s: %+v", tag, got)
		}
		wantFam := FamilyRelease
		if tag == DevTag {
			wantFam = FamilyDev
		}
		if got.Family() != wantFam {
			t.Fatalf("%s: family %s", tag, got.Family())
		}
	}
	// Empty lists.
	d := &ReleaseData{SSHHostKeys: map[string][]string{}, IconPacks: nil}
	if _, err := ParseBaseData(d.Marshal()); err != nil {
		t.Fatalf("empty base: %v\n%s", err, d.Marshal())
	}
	if _, err := ParseData(d.Marshal()); err == nil {
		t.Fatal("ParseData took base data (no release/build)")
	}
	if _, err := ParseBaseData(testData(t, "dev").Marshal()); err == nil {
		t.Fatal("ParseBaseData took a release/build")
	}
	if HostKey("github.com", 22) != "github.com" || HostKey("ssh.github.com", 443) != "ssh.github.com:443" {
		t.Fatal("HostKey")
	}
}

func TestParseDataRefusals(t *testing.T) {
	good := string(testData(t, "v1.0.25.3-rc2").Marshal())
	key := testHostKeyLine(t)
	rk, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	rsp, _ := ssh.NewPublicKey(&rk.PublicKey)
	shortRSA := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(rsp)))
	hosts := func(body string) string {
		return `{"schema": 1, "release": "dev", "build": {"base": "1.0.25.3", "n": 5, "commit": "0123456789abcdef0123456789abcdef01234567"}, "ssh_host_keys": {` + body + `}, "icon_packs": []}`
	}
	pack := func(edit func(*IconPackEntry)) string {
		d := testData(t, "dev")
		edit(&d.IconPacks[0])
		return string(d.Marshal())
	}
	var many strings.Builder
	for i := 0; i <= MaxDataHosts; i++ {
		if i > 0 {
			many.WriteString(",")
		}
		fmt.Fprintf(&many, `"h%02d.example.com": [%q]`, i, key)
	}
	cases := map[string]string{
		"unknown key":        strings.Replace(good, `"schema": 1,`, `"schema": 1, "extra": 1,`, 1),
		"key twice":          strings.Replace(good, `"schema": 1,`, `"schema": 1, "schema": 1,`, 1),
		"key case":           strings.Replace(good, `"release":`, `"RELEASE":`, 1),
		"pack key case":      strings.Replace(good, `"uuid":`, `"UUID":`, 1),
		"pack key twice":     strings.Replace(good, `"size": 1000`, `"size": 1000, "size": 1`, 1),
		"trailing data":      good + "{}",
		"null":               strings.Replace(good, `"release": "v1.0.25.3-rc2"`, `"release": null`, 1),
		"schema 2":           strings.Replace(good, `"schema": 1`, `"schema": 2`, 1),
		"no release":         strings.Replace(good, `"release": "v1.0.25.3-rc2",`, ``, 1),
		"bad tag":            strings.Replace(good, `v1.0.25.3-rc2`, `v1.0.25.3-beta`, 1),
		"tag base":           strings.Replace(good, `v1.0.25.3-rc2`, `v1.0.25.4-rc2`, 1),
		"short commit":       strings.Replace(good, `0123456789abcdef0123456789abcdef01234567`, `0123456`, 1),
		"n zero":             strings.Replace(good, `"n": 812`, `"n": 0`, 1),
		"n string":           strings.Replace(good, `"n": 812`, `"n": "812"`, 1),
		"no icon_packs":      hosts(``)[:len(hosts(``))-len(`, "icon_packs": []}`)] + "}",
		"host upper":         hosts(`"GitHub.com": [` + fmt.Sprintf("%q", key) + `]`),
		"host port 22":       hosts(`"github.com:22": [` + fmt.Sprintf("%q", key) + `]`),
		"host ip":            hosts(`"127.0.0.1": [` + fmt.Sprintf("%q", key) + `]`),
		"host single label":  hosts(`"localhost": [` + fmt.Sprintf("%q", key) + `]`),
		"host port 0":        hosts(`"github.com:0": [` + fmt.Sprintf("%q", key) + `]`),
		"no keys":            hosts(`"github.com": []`),
		"key comment":        hosts(`"github.com": [` + fmt.Sprintf("%q", key+" me@host") + `]`),
		"key options":        hosts(`"github.com": [` + fmt.Sprintf("%q", "no-pty "+key) + `]`),
		"key type lie":       hosts(`"github.com": [` + fmt.Sprintf("%q", "ssh-rsa "+strings.Fields(key)[1]) + `]`),
		"key dsa":            hosts(`"github.com": ["ssh-dss AAAAB3NzaC1kc3M="]`),
		"key garbage":        hosts(`"github.com": ["ssh-ed25519 AAAA"]`),
		"key short rsa":      hosts(`"github.com": [` + fmt.Sprintf("%q", shortRSA) + `]`),
		"host key twice":     hosts(`"github.com": [` + fmt.Sprintf("%q, %q", key, key) + `]`),
		"too many hosts":     hosts(many.String()),
		"pack http":          pack(func(p *IconPackEntry) { p.URL = "http://github.com/x.zip" }),
		"pack homepage http": pack(func(p *IconPackEntry) { p.Homepage = "http://github.com/x" }),
		"pack url user":      pack(func(p *IconPackEntry) { p.URL = "https://u:p@github.com/x.zip" }),
		"pack url query":     pack(func(p *IconPackEntry) { p.URL = "https://github.com/x.zip?a=1" }),
		"pack url fragment":  pack(func(p *IconPackEntry) { p.URL = "https://github.com/x.zip#a" }),
		"pack url space":     pack(func(p *IconPackEntry) { p.URL = "https://github.com/x y.zip" }),
		"pack sha upper":     pack(func(p *IconPackEntry) { p.SHA256 = strings.Repeat("AB", 32) }),
		"pack sha short":     pack(func(p *IconPackEntry) { p.SHA256 = "abcd" }),
		"pack oversize":      pack(func(p *IconPackEntry) { p.Size = MaxDataPackSize + 1 }),
		"pack size 0":        pack(func(p *IconPackEntry) { p.Size = 0 }),
		"pack uuid upper":    pack(func(p *IconPackEntry) { p.UUID = strings.ToUpper(testPackUUID) }),
		"pack version 0":     pack(func(p *IconPackEntry) { p.Version = 0 }),
		"pack name ctrl":     pack(func(p *IconPackEntry) { p.Name = "a\nb" }),
		"pack licence":       pack(func(p *IconPackEntry) { p.Licence = "CC0 1.0" }),
		"oversize file":      strings.Replace(good, `"schema": 1,`, `"schema": 1,`+strings.Repeat(" ", MaxDataSize), 1),
	}
	for name, in := range cases {
		_, err := ParseData([]byte(in))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		t.Logf("%s: %.150v", name, err)
	}
	// Packs out of order / twice.
	d := testData(t, "dev")
	p2 := d.IconPacks[0]
	p2.UUID = "00000000-0000-4000-8000-000000000000"
	line1 := packLine(d.IconPacks[0])
	b := strings.Replace(string(d.Marshal()), line1, line1+",\n"+packLine(p2), 1)
	if _, err := ParseData([]byte(b)); err == nil {
		t.Errorf("packs out of order accepted:\n%s", b)
	}
	// Keys out of order.
	k1, k2 := testHostKeyLine(t), testHostKeyLine(t)
	if k1 < k2 {
		k1, k2 = k2, k1
	}
	if _, err := ParseData([]byte(hosts(`"github.com": [` + fmt.Sprintf("%q, %q", k1, k2) + `]`))); err == nil {
		t.Error("keys out of order accepted")
	}
	if _, err := ParseData([]byte(hosts(`"github.com": [` + fmt.Sprintf("%q, %q", k2, k1) + `]`))); err != nil {
		t.Errorf("keys in order refused: %v", err)
	}
}

func packLine(p IconPackEntry) string {
	d := &ReleaseData{SSHHostKeys: map[string][]string{}, IconPacks: []IconPackEntry{p}}
	s := string(d.Marshal())
	i := strings.Index(s, "    {")
	j := strings.Index(s[i:], "\n")
	return s[i : i+j]
}

func TestReleaseDataSignature(t *testing.T) {
	rel := testData(t, "v1.0.25.3-rc2").Marshal()
	dev := testData(t, DevTag).Marshal()
	relSig, err := SignReleaseData(testReleaseKey, rel)
	if err != nil {
		t.Fatal(err)
	}
	devSig, err := SignReleaseData(testDevKey, dev)
	if err != nil {
		t.Fatal(err)
	}
	relKeys, devKeys := trust(testReleaseKey), trust(testDevKey)
	if _, err := VerifyDataWithKeys(relKeys, rel, relSig, FamilyRelease, "v1.0.25.3-rc2"); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyDataWithKeys(devKeys, dev, devSig, FamilyDev, DevTag); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyDataWithKeys(relKeys, rel, relSig, FamilyRelease, ""); err != nil {
		t.Fatal(err)
	}
	mustFail := func(name string, err error, want error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if want != nil && !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	// Families never cross.
	_, err = VerifyDataWithKeys(devKeys, rel, relSig, FamilyDev, "v1.0.25.3-rc2")
	mustFail("release-signed data, dev family", err, ErrBadReleaseDataSig)
	_, err = VerifyDataWithKeys(relKeys, dev, devSig, FamilyRelease, DevTag)
	mustFail("dev-signed data, release family", err, ErrBadReleaseDataSig)
	// Dev data signed by the release key is still not release-family data.
	devByRel, _ := SignReleaseData(testReleaseKey, dev)
	_, err = VerifyDataWithKeys(relKeys, dev, devByRel, FamilyRelease, DevTag)
	mustFail("dev data under the release family", err, nil)
	relByDev, _ := SignReleaseData(testDevKey, rel)
	_, err = VerifyDataWithKeys(devKeys, rel, relByDev, FamilyDev, "v1.0.25.3-rc2")
	mustFail("tag data under the dev family", err, nil)
	// Another tag.
	_, err = VerifyDataWithKeys(relKeys, rel, relSig, FamilyRelease, "v1.0.25.3-rc3")
	mustFail("other tag", err, nil)
	// Tampered byte.
	bad := bytes.Replace(rel, []byte(`"n": 812`), []byte(`"n": 813`), 1)
	_, err = VerifyDataWithKeys(relKeys, bad, relSig, FamilyRelease, "v1.0.25.3-rc2")
	mustFail("tampered", err, ErrBadReleaseDataSig)
	// Unknown key.
	_, err = VerifyDataWithKeys(trust(testOtherKey), rel, relSig, FamilyRelease, "v1.0.25.3-rc2")
	mustFail("untrusted key", err, ErrBadReleaseDataSig)
	_, err = VerifyDataWithKeys(nil, rel, relSig, FamilyRelease, "v1.0.25.3-rc2")
	mustFail("no keys", err, ErrBadReleaseDataSig)
	// Labels never cross: a release.json signature over the same bytes is
	// not a release-data signature, and the reverse.
	asJSON, _ := SignReleaseJSON(testReleaseKey, rel)
	_, err = VerifyReleaseDataSig(relKeys, rel, asJSON)
	mustFail("release.json sig as release-data", err, ErrBadReleaseDataSig)
	_, err = VerifyReleaseJSON(relKeys, rel, relSig)
	mustFail("release-data sig as release.json", err, ErrBadReleaseSig)
	// Relabelled files: the signed message carries the label too.
	relabel := editSig(t, asJSON, func(m map[string]string) { m["label"] = ReleaseDataSig })
	_, err = VerifyReleaseDataSig(relKeys, rel, relabel)
	mustFail("release.json sig relabelled", err, ErrBadReleaseDataSig)
	relabel = editSig(t, relSig, func(m map[string]string) { m["label"] = ReleaseJSONSig })
	_, err = VerifyReleaseJSON(relKeys, rel, relabel)
	mustFail("release-data sig relabelled", err, ErrBadReleaseSig)
	// One half missing.
	half := editSig(t, relSig, func(m map[string]string) { m["mldsa65"] = "" })
	_, err = VerifyReleaseDataSig(relKeys, rel, half)
	mustFail("ML-DSA half missing", err, ErrBadReleaseDataSig)
	// Signature checked before parsing: a garbage body with a bad signature
	// reports the signature.
	_, err = VerifyDataWithKeys(relKeys, []byte("{"), relSig, FamilyRelease, "")
	mustFail("garbage", err, ErrBadReleaseDataSig)
	// A valid signature over invalid data is still refused by the parser.
	junk := []byte(`{"schema": 9}`)
	junkSig, _ := SignReleaseData(testReleaseKey, junk)
	_, err = VerifyDataWithKeys(relKeys, junk, junkSig, FamilyRelease, "")
	mustFail("signed junk", err, nil)
}
