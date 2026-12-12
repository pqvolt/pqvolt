package mobile

import (
	"net/url"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/pkg/core/otp"
)

func TestOTPCodeSeedAndShareURI(t *testing.T) {
	e := setupOrg(t, true)
	c, id := e.phone, e.phID
	img := testPNG(t, 16)
	uri := ghURI + "&icon=github&image=" + url.QueryEscape(otp.ImageData(img)) + "&foo=bar"
	var p struct {
		Key, Name, Issuer, Account, Algorithm, Icon string
		Digits, Period                              int
		HasImage                                    bool `json:"has_image"`
		Ignored                                     []string
	}
	raw := mustStr(t)(PreviewOTPURI(uri))
	decodeJSON(t, raw, &p)
	if p.Name != "GitHub (alice)" || p.Digits != 8 || p.Period != 30 || p.Algorithm != "SHA1" || p.Icon != "github" || !p.HasImage ||
		len(p.Ignored) != 1 || p.Ignored[0] != "foo" || strings.Contains(raw, rfcSeed) {
		t.Fatalf("%s", raw)
	}
	raw = mustStr(t)(c.AddOTP(id, "demo", "default", "GH", uri, false))
	decodeJSON(t, raw, &p)
	if p.Key != "GH" || strings.Contains(raw, rfcSeed) {
		t.Fatalf("%s", raw)
	}
	en, err := c.OTPCode(id, "demo", "default", "GH", 59)
	if err != nil {
		t.Fatal(err)
	}
	if en.Code != "94287082" || en.SecondsLeft != 1 || en.Issuer != "GitHub" || en.Account != "alice" || en.Icon != "github" || !en.HasImage {
		t.Fatalf("%+v", en)
	}
	if en, err := c.OTPCode(id, "demo", "default", "GH", 0); err != nil || len(en.Code) != 8 || en.SecondsLeft < 1 || en.SecondsLeft > 30 {
		t.Fatalf("now: %+v %v", en, err)
	}
	if s := mustStr(t)(c.RevealOTPSeed(id, "demo", "default", "GH")); s != rfcSeed {
		t.Fatalf("seed %q", s)
	}
	// Reveal: the full stored URI, icon= and image= kept (canonical form)
	full := mustStr(t)(c.RevealOTPURI(id, "demo", "default", "GH"))
	if !strings.HasPrefix(full, "otpauth://totp/") || strings.HasPrefix(full, "pqvolt:") || !strings.Contains(full, "secret="+rfcSeed) ||
		!strings.Contains(full, "&icon=github") || !strings.Contains(full, "&image=") || strings.Contains(full, "foo") {
		t.Fatalf("reveal uri %s", full)
	}
	if k, err := otp.Parse(full); err != nil || k.Icon != "github" || len(k.Image) == 0 {
		t.Fatalf("reveal uri parse: %+v %v", k, err)
	}
	share := mustStr(t)(c.OTPShareURI(id, "demo", "default", "GH"))
	if strings.Contains(share, "icon=") || strings.Contains(share, "image=") || strings.Contains(share, "foo") || !strings.Contains(share, "secret="+rfcSeed) {
		t.Fatalf("share %s", share)
	}
	if _, err := c.AddOTP(id, "demo", "default", "GH", ghURI, false); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing: %v", err)
	}
	if _, err := c.AddOTP(id, "demo", "default", "GH", ghURI, true); err != nil {
		t.Fatal(err)
	}
	// a FreeOTP image URL is dropped, never fetched or stored
	raw = mustStr(t)(c.AddOTP(id, "demo", "default", "FREE", ghURI+"&image=https%3A%2F%2Fx.example%2Fa.png", false))
	if !strings.Contains(raw, "never fetched") {
		t.Fatalf("%s", raw)
	}
	if en, _ := c.OTPCode(id, "demo", "default", "FREE", 59); en == nil || en.HasImage {
		t.Fatalf("%+v", en)
	}
	for name, u := range map[string]string{
		"hotp":      "otpauth://hotp/A:a?secret=" + rfcSeed + "&counter=1",
		"migration": "otpauth-migration://offline?data=AA",
		"two lines": ghURI + "\n" + ghURI,
		"junk":      "hello",
		"md5":       ghURI + "&algorithm=MD5",
	} {
		if _, err := c.AddOTP(id, "demo", "default", "X", u, false); err == nil {
			t.Errorf("%s accepted", name)
		}
		if _, err := PreviewOTPURI(u); err == nil {
			t.Errorf("preview %s accepted", name)
		}
	}
	for _, k := range []string{"API_KEY", "NOPE"} {
		if _, err := c.OTPCode(id, "demo", "default", k, 0); err == nil {
			t.Errorf("OTPCode %s accepted", k)
		}
		if _, err := c.RevealOTPSeed(id, "demo", "default", k); err == nil {
			t.Errorf("RevealOTPSeed %s accepted", k)
		}
		if _, err := c.RevealOTPURI(id, "demo", "default", k); err == nil {
			t.Errorf("RevealOTPURI %s accepted", k)
		}
	}
	// plain otpauth:// value: a code (as the CLI), but no icon change
	if err := c.Put(id, "demo", "default", "PLAIN", ghURI); err != nil {
		t.Fatal(err)
	}
	if en, err := c.OTPCode(id, "demo", "default", "PLAIN", 59); err != nil || en.Code != "94287082" {
		t.Fatalf("%+v %v", en, err)
	}
	if s, err := c.RevealOTPURI(id, "demo", "default", "PLAIN"); err != nil || s != ghURI {
		t.Fatalf("plain reveal uri %q %v", s, err)
	}
	c.Lock()
	if _, err := c.OTPCode(id, "demo", "default", "GH", 0); err == nil {
		t.Fatal("locked")
	}
	if _, err := c.RevealOTPURI(id, "demo", "default", "GH"); err == nil {
		t.Fatal("RevealOTPURI while locked")
	}
}

func migrationOf(t *testing.T, keys ...*otp.Key) string {
	t.Helper()
	var items []otp.ExportItem
	for _, k := range keys {
		items = append(items, otp.ExportItem{Label: k.Name(), Key: k})
	}
	uris, _, err := otp.BuildMigration(items)
	if err != nil || len(uris) != 1 {
		t.Fatal(err)
	}
	return uris[0]
}

func TestOTPImport(t *testing.T) {
	e := setupOrg(t, true)
	c, id := e.phone, e.phID
	k1, _ := otp.Parse("otpauth://totp/Acme:bob?secret=" + rfcSeed + "&issuer=Acme")
	k2, _ := otp.Parse("otpauth://totp/Acme:bob?secret=" + rfcSeed + "&issuer=Acme&algorithm=SHA256")
	text := migrationOf(t, k1, k2) + "\n" + ghURI + "&foo=1\n" + "otpauth://hotp/H:h?secret=" + rfcSeed + "&counter=1\n"
	var pv struct {
		Entries []struct {
			Key, Name, Error string
		}
		Warnings []string
	}
	raw := mustStr(t)(PreviewOTPImport(text, ""))
	decodeJSON(t, raw, &pv)
	if len(pv.Entries) != 4 || pv.Entries[0].Key != "OTP_ACME_BOB" || pv.Entries[1].Key != "OTP_ACME_BOB_2" ||
		pv.Entries[2].Key != "OTP_GITHUB_ALICE" || pv.Entries[3].Error == "" || pv.Entries[3].Key != "" ||
		len(pv.Warnings) != 1 || strings.Contains(raw, rfcSeed) {
		t.Fatalf("%s", raw)
	}
	var res struct {
		Added    []struct{ Key, Name string }
		Existing []string
		Refused  []struct{ Name, Error string }
		Warnings []string
	}
	raw = mustStr(t)(c.ImportOTP(id, "demo", "default", text, ""))
	decodeJSON(t, raw, &res)
	if len(res.Added) != 3 || len(res.Existing) != 0 || len(res.Refused) != 1 || strings.Contains(raw, rfcSeed) {
		t.Fatalf("%s", raw)
	}
	if en, err := c.OTPCode(id, "demo", "default", "OTP_ACME_BOB_2", 59); err != nil || en.Algorithm != "SHA256" {
		t.Fatalf("%+v %v", en, err)
	}
	rows := secretTypes(t, c, id, "demo", "default")
	if rows["OTP_GITHUB_ALICE"].Type != "otp" {
		t.Fatalf("%+v", rows)
	}
	// again: nothing new
	if _, err := c.ImportOTP(id, "demo", "default", text, ""); err == nil || !strings.Contains(err.Error(), "nothing to import") {
		t.Fatalf("%v", err)
	}
	raw = mustStr(t)(c.ImportOTP(id, "demo", "default", ghURI, "MY_"))
	decodeJSON(t, raw, &res)
	if len(res.Added) != 1 || res.Added[0].Key != "MY_GITHUB_ALICE" {
		t.Fatalf("%s", raw)
	}
	aegis := `{"version":1,"header":{"slots":null,"params":null},"db":{"version":2,"entries":[{"type":"totp","name":"carol","issuer":"Aeg","info":{"secret":"` + rfcSeed + `","algo":"SHA1","digits":6,"period":30}}]}}`
	raw = mustStr(t)(c.ImportOTP(id, "demo", "default", aegis, ""))
	decodeJSON(t, raw, &res)
	if len(res.Added) != 1 || res.Added[0].Key != "OTP_AEG_CAROL" {
		t.Fatalf("%s", raw)
	}
	for name, txt := range map[string]string{"junk line": ghURI + "\nnot a uri", "empty": " ", "bad prefix": ghURI} {
		prefix := ""
		if name == "bad prefix" {
			prefix = "1"
		}
		if _, err := c.ImportOTP(id, "demo", "default", txt, prefix); err == nil || strings.Contains(err.Error(), rfcSeed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

type exportJSON struct {
	Count               int
	Environments        []string
	QRCodes             int                              `json:"qr_codes"`
	LeftOut             []struct{ Label, Reason string } `json:"left_out"`
	SkippedEnvironments []string                         `json:"skipped_environments"`
	NotOTP              []string                         `json:"not_otp"`
	URIs                []string
}

func TestOTPExport(t *testing.T) {
	e := setupOrg(t, true)
	c, id, pi := e.phone, e.phID, e.phoneI
	if err := c.CreateEnvironment(id, "demo", "other", pi.id, pi.ck, pi.s, pi.blob); err != nil {
		t.Fatal(err)
	}
	for k, u := range map[string]string{
		"A":     "otpauth://totp/Acme:bob?secret=" + rfcSeed + "&issuer=Acme&icon=acme&image=" + url.QueryEscape(otp.ImageData(testPNG(t, 8))),
		"STEAM": "otpauth://totp/Steam:gamer?secret=" + rfcSeed + "&issuer=Steam",
		"P60":   "otpauth://totp/Slow:s?secret=" + rfcSeed + "&issuer=Slow&period=60",
	} {
		if _, err := c.AddOTP(id, "demo", "default", k, u, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Put(id, "demo", "default", "PLAIN", ghURI); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddOTP(id, "demo", "other", "B", ghURI, false); err != nil {
		t.Fatal(err)
	}
	c.dropKey(id, "demo", "other") // not unlocked on this device
	var pv exportJSON
	raw := mustStr(t)(c.PreviewOTPExport(id, "demo", `["default","other"]`))
	decodeJSON(t, raw, &pv)
	if pv.Count != 1 || pv.QRCodes != 1 || len(pv.LeftOut) != 2 || len(pv.SkippedEnvironments) != 1 || pv.SkippedEnvironments[0] != "other" ||
		len(pv.NotOTP) != 1 || pv.NotOTP[0] != "demo/default/PLAIN" || len(pv.URIs) != 0 || strings.Contains(raw, rfcSeed) ||
		len(pv.Environments) != 1 {
		t.Fatalf("%s", raw)
	}
	var ex exportJSON
	decodeJSON(t, mustStr(t)(c.ExportOTP(id, "demo", `["default","other"]`)), &ex)
	if len(ex.URIs) != 1 || ex.Count != 1 {
		t.Fatalf("%+v", ex)
	}
	m, err := otp.ParseMigrationURI(ex.URIs[0])
	if err != nil || len(m.Entries) != 1 {
		t.Fatal(err)
	}
	k := m.Entries[0].Key
	if k.Account != "bob (demo/default)" || k.Issuer != "Acme" || k.Icon != "" || k.Image != nil || otp.EncodeSecret(k.Secret) != rfcSeed {
		t.Fatalf("%+v", k)
	}
	if _, err := c.ExportOTP(id, "demo", `["other"]`); err == nil {
		t.Fatal("nothing to export accepted")
	}
	for _, bad := range []string{`[]`, `x`, `["../x"]`} {
		if _, err := c.PreviewOTPExport(id, "demo", bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
