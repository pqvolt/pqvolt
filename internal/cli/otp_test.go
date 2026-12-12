package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iluxav/nvolt/pkg/core/otp"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// Test seeds only (RFC 6238); never real ones.
var (
	tSeed1   = []byte("12345678901234567890")
	tSeed1B  = otp.EncodeSecret(tSeed1)
	tSeed256 = otp.EncodeSecret([]byte("12345678901234567890123456789012"))
)

// otpPipe makes stdin a pipe holding in (not a terminal).
func otpPipe(t *testing.T, in string) {
	t.Helper()
	stdinIsTerminalForTest(t, false)
	old := otpStdin
	otpStdin = strings.NewReader(in)
	t.Cleanup(func() { otpStdin = old })
}

func otpCode(t *testing.T, env, key string, at int64) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	_, err := captureStdout(func() error { return runOTPCode(&buf, env, nil, key, false, time.Unix(at, 0)) })
	return strings.TrimSpace(buf.String()), err
}

func TestOTPAddAndCode(t *testing.T) {
	f := newLocalUpgradeFixture(t)
	uri := "otpauth://totp/GitHub:alice?secret=" + tSeed1B + "&issuer=GitHub&image=https%3A%2F%2Ftracker.example%2Fa.png"
	otpPipe(t, uri+"\n")
	out, err := captureStdout(func() error { return runOTPAdd("prod", "", "GH_OTP", false, iconChoice{}) })
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "Ignored URI parameters: image") || strings.Contains(out, tSeed1B) {
		t.Fatalf("add output:\n%s", out)
	}
	if code, err := otpCode(t, "prod", "GH_OTP", 59); err != nil || code != "287082" {
		t.Fatalf("code %q %v", code, err)
	}
	// stored as pqvolt:otp:<canonical URI>, image= dropped
	enc, err := os.ReadFile(f.paths.GetSecretFilePath("prod", "GH_OTP"))
	if err != nil || bytes.Contains(enc, []byte("otpauth")) {
		t.Fatalf("not encrypted at rest: %v", err)
	}
	p := filepath.Join(t.TempDir(), "uri")
	if _, err := captureStdout(func() error { return runPull("prod", nil, false, "GH_OTP", p, false) }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "otpauth://totp/GitHub:alice?secret="+tSeed1B+"&issuer=GitHub" {
		t.Fatalf("stored %q", b)
	}
	// pull leaves it out, with the note
	if out, err := captureStdout(func() error { return runPull("prod", nil, false, "", "", false) }); err != nil || strings.Contains(out, "GH_OTP") || !strings.Contains(out, "skipped 1 OTP entry") {
		t.Fatalf("pull: %v\n%s", err, out)
	}

	// an existing key is only replaced with --force
	otpPipe(t, "otpauth://totp/x?secret="+tSeed256+"&algorithm=SHA256&digits=8\n")
	if _, err := captureStdout(func() error { return runOTPAdd("prod", "", "GH_OTP", false, iconChoice{}) }); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	otpPipe(t, "otpauth://totp/x?secret="+tSeed256+"&algorithm=SHA256&digits=8\n")
	if _, err := captureStdout(func() error { return runOTPAdd("prod", "", "GH_OTP", true, iconChoice{}) }); err != nil {
		t.Fatal(err)
	}
	if code, err := otpCode(t, "prod", "GH_OTP", 59); err != nil || code != "46119246" {
		t.Fatalf("code %q %v", code, err)
	}

	// refusals
	for _, c := range []struct{ key, in, want string }{
		{"K=otpauth://totp/x", uri, "never given on the command line"},
		{"bad key", uri, "not a valid key name"},
		{"K", "otpauth://hotp/x?secret=" + tSeed1B + "&counter=0", "HOTP"},
		{"K", "otpauth://motp/x?secret=" + tSeed1B, "mOTP"},
		{"K", "otpauth://yaotp/x?secret=" + tSeed1B, "Yandex"},
		{"K", "otpauth-migration://offline?data=AA", "pqvolt otp import"},
		{"K", uri + "\n" + uri, "several lines"},
		{"K", "hunter2", "not an otpauth"},
		{"K", "", "invalid OTP URI"},
	} {
		otpPipe(t, c.in)
		_, err := captureStdout(func() error { return runOTPAdd("prod", "", c.key, false, iconChoice{}) })
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %.30q: %v", c.key, c.in, err)
		}
		if err != nil && strings.Contains(err.Error(), tSeed1B) {
			t.Errorf("secret in error: %v", err)
		}
	}
	if _, err := os.Stat(f.paths.GetSecretFilePath("prod", "K")); err == nil {
		t.Fatal("refused add wrote K")
	}

	// otp on a value that is no OTP entry, or missing
	if _, err := otpCode(t, "prod", "FOO", 59); err == nil || !strings.Contains(err.Error(), "not an OTP entry") {
		t.Fatal(err)
	}
	if _, err := otpCode(t, "prod", "NOPE", 59); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal(err)
	}
	// a plain otpauth:// value (push -k, with its warning) still gives a code
	if out, err := captureStdout(func() error {
		return runPush("", "prod", "", []string{"PLAIN=otpauth://totp/p?secret=" + tSeed1B}, false)
	}); err != nil || !strings.Contains(out, "PLAIN looks like an OTP URI: use pqvolt otp add") {
		t.Fatalf("%v\n%s", err, out)
	}
	if code, err := otpCode(t, "prod", "PLAIN", 59); err != nil || code != "287082" {
		t.Fatal(code, err)
	}
}

func TestOTPQRNeedsTerminal(t *testing.T) {
	newLocalUpgradeFixture(t)
	otpPipe(t, "otpauth://totp/GitHub:alice?secret="+tSeed1B+"&issuer=GitHub&icon=github")
	if _, err := captureStdout(func() error { return runOTPAdd("prod", "", "GH_OTP", false, iconChoice{}) }); err != nil {
		t.Fatal(err)
	}
	// no terminal: refused before anything is read
	stdinIsTerminalForTest(t, false)
	_ = otpCmd.Flags().Set("qr", "true")
	_ = otpCmd.Flags().Set("env", "prod")
	t.Cleanup(func() { _ = otpCmd.Flags().Set("qr", "false"); _ = otpCmd.Flags().Set("env", "default") })
	err := otpCmd.RunE(otpCmd, []string{"GH_OTP"})
	if err != errNeedTerminal {
		t.Fatalf("got %v", err)
	}
	if err := otpExportCmd.RunE(otpExportCmd, nil); err != errNeedTerminal {
		t.Fatalf("export: %v", err)
	}

	// a terminal: alternate screen, wait for Enter, leave again
	stdinIsTerminalForTest(t, true)
	oldOut, oldIn := stdoutIsTerminal, altScreenInput
	stdoutIsTerminal = func() bool { return true }
	altScreenInput = strings.NewReader("\n")
	t.Cleanup(func() { stdoutIsTerminal, altScreenInput = oldOut, oldIn })
	var buf bytes.Buffer
	if _, err := captureStdout(func() error { return runOTPCode(&buf, "prod", nil, "GH_OTP", true, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	if !strings.HasPrefix(s, altScreenEnter) || !strings.HasSuffix(s, altScreenLeave) || !strings.Contains(s, "GH_OTP: GitHub (alice)") || strings.Contains(s, tSeed1B) {
		t.Fatalf("qr output:\n%q", s)
	}
}

// hand-built migration payload (protobuf), independent of the encoder
func tPB(num int, wt int, v []byte) []byte {
	b := binary.AppendUvarint(nil, uint64(num<<3|wt))
	if wt == 2 {
		b = binary.AppendUvarint(b, uint64(len(v)))
		return append(b, v...)
	}
	return append(b, v...)
}

func tVar(num int, v uint64) []byte { return tPB(num, 0, binary.AppendUvarint(nil, v)) }

func tAccount(secret []byte, name, issuer string, typ uint64) []byte {
	return bytes.Join([][]byte{tPB(1, 2, secret), tPB(2, 2, []byte(name)), tPB(3, 2, []byte(issuer)), tVar(4, 1), tVar(5, 1), tVar(6, typ)}, nil)
}

func tMigURI(parts ...[]byte) string {
	return "otpauth-migration://offline?data=" + url.QueryEscape(base64.StdEncoding.EncodeToString(bytes.Join(parts, nil)))
}

func TestOTPImport(t *testing.T) {
	f := newSignedFixture(t, false)
	f.seedEnv("prod", map[string]string{"OTP_GITHUB_ALICE": "keep me"})

	in := strings.Join([]string{
		tMigURI(
			tPB(1, 2, tAccount(tSeed1, "GitHub:alice", "GitHub", 2)), // exists: skipped
			tPB(1, 2, tAccount(tSeed1, "bob@example.com", "Example Co", 2)),
			tPB(1, 2, tAccount(tSeed1, "bob@example.com", "Example Co", 2)), // same name: _2
			tPB(1, 2, tAccount(tSeed1, "counter", "Old", 1)),                // HOTP
			tVar(3, 2), tVar(4, 0), tVar(5, 77),
		),
		"otpauth://totp/Steam:gamer?secret=" + tSeed1B + "&issuer=Steam",
		"",
	}, "\n")
	otpPipe(t, in)
	out, err := captureStdout(func() error { return runOTPImport("prod", "", "", "OTP_", false) })
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"QR code 2 of 2 not given", "Old (counter)", "HOTP", "already in environment 'prod', not replaced: OTP_GITHUB_ALICE", "OTP_EXAMPLE_CO_BOB_EXAMPLE_COM_2", "OTP_STEAM_GAMER"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, tSeed1B) {
		t.Fatal("seed printed")
	}
	for key, code := range map[string]string{"OTP_EXAMPLE_CO_BOB_EXAMPLE_COM": "287082", "OTP_EXAMPLE_CO_BOB_EXAMPLE_COM_2": "287082", "OTP_STEAM_GAMER": "PV9M4"} {
		if got, err := otpCode(t, "prod", key, 59); err != nil || got != code {
			t.Errorf("%s: %q %v", key, got, err)
		}
	}
	if _, err := otpCode(t, "prod", "OTP_GITHUB_ALICE", 59); err == nil || !strings.Contains(err.Error(), "not an OTP entry") {
		t.Fatalf("existing key replaced: %v", err)
	}

	// Aegis file, with a prefix; a junk line fails the whole input
	aegis := `{"version":1,"header":{"slots":null,"params":null},"db":{"version":2,"entries":[` +
		`{"type":"totp","name":"carol","issuer":"GitLab","info":{"secret":"` + tSeed256 + `","algo":"SHA256","digits":8,"period":30}},` +
		`{"type":"yandex","name":"y","issuer":"Yandex","info":{"secret":"` + tSeed1B + `"}}]}}`
	af := filepath.Join(t.TempDir(), "aegis.json")
	if err := os.WriteFile(af, []byte(aegis), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = captureStdout(func() error { return runOTPImport("prod", "", af, "TOTP_", false) })
	if err != nil || !strings.Contains(out, "Yandex") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, err := otpCode(t, "prod", "TOTP_GITLAB_CAROL", 59); err != nil || got != "46119246" {
		t.Fatal(got, err)
	}
	otpPipe(t, "otpauth://totp/a?secret="+tSeed1B+"\nmy password\n")
	if _, err := captureStdout(func() error { return runOTPImport("prod", "", "", "OTP_", false) }); err == nil || !strings.Contains(err.Error(), "line 2 is not") || strings.Contains(err.Error(), "password") {
		t.Fatal(err)
	}
	otpPipe(t, `{"version":1,"header":{"slots":[{}],"params":{}},"db":"Zm9v"}`)
	if _, err := captureStdout(func() error { return runOTPImport("prod", "", "", "OTP_", false) }); err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Fatal(err)
	}
	// everything already there
	if _, err := captureStdout(func() error { return runOTPImport("prod", "", af, "TOTP_", false) }); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	if _, err := captureStdout(func() error { return runOTPImport("prod", "", af, "1x", false) }); err == nil {
		t.Fatal("bad prefix accepted")
	}
}

func TestImportKeyName(t *testing.T) {
	for _, c := range []struct{ iss, acc, want string }{
		{"GitHub", "alice@example.com", "OTP_GITHUB_ALICE_EXAMPLE_COM"},
		{"", "bob", "OTP_BOB"},
		{"Ünïcødé", "", "OTP_N_C_D"},
		{"", "", "OTP_ENTRY"},
		{"--", "__", "OTP_ENTRY"},
	} {
		if got := importKeyName("OTP_", &otp.Key{Issuer: c.iss, Account: c.acc}); got != c.want {
			t.Errorf("%q %q: %s", c.iss, c.acc, got)
		}
	}
	if got := importKeyName("OTP_", &otp.Key{Issuer: strings.Repeat("a", 300)}); len(got) > 100 {
		t.Fatal(len(got))
	}
}

func TestOTPExport(t *testing.T) {
	f := newLocalUpgradeFixture(t)
	var kv []string
	for i := 0; i < 12; i++ {
		w, _ := pqvalue.WrapOTP(fmt.Sprintf("otpauth://totp/Iss:u%d?secret=%s&issuer=Iss", i, tSeed1B))
		kv = append(kv, fmt.Sprintf("T%02d=%s", i, w))
	}
	steam, _ := pqvalue.WrapOTP("otpauth://totp/Steam:g?secret=" + tSeed1B + "&issuer=Steam")
	p60, _ := pqvalue.WrapOTP("otpauth://totp/x?secret=" + tSeed1B + "&period=60")
	kv = append(kv, "STEAM="+steam, "P60="+p60, "PLAIN=otpauth://totp/p?secret="+tSeed1B, "N=normal")
	if _, err := captureStdout(func() error { return runPush("", "prod", "", kv, false) }); err != nil {
		t.Fatal(err)
	}
	// "default" exists but this machine cannot open it
	if err := os.Remove(f.paths.GetWrappedKeyPath("default", f.self.ID)); err != nil {
		t.Fatal(err)
	}

	stdinIsTerminalForTest(t, true)
	oldOut, oldIn, oldConfirm := stdoutIsTerminal, altScreenInput, otpConfirm
	stdoutIsTerminal = func() bool { return true }
	t.Cleanup(func() { stdoutIsTerminal, altScreenInput, otpConfirm = oldOut, oldIn, oldConfirm })
	var question string
	otpConfirm = func(_ io.Writer, q string) bool { question = q; return false }

	var buf bytes.Buffer
	out, err := captureStdout(func() error { return runOTPExport(&buf, "", nil, true) })
	if err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(question, "Export 12 OTP seed(s) from 1 environment(s) as 2 QR code(s)?") {
		t.Fatalf("question %q", question)
	}
	for _, want := range []string{"skipped (this machine cannot open them): default", "local/prod/STEAM: Steam Guard entry", "local/prod/P60: period 60 s", "local/prod/PLAIN"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(buf.String(), "otpauth-migration") || strings.Contains(out, "otpauth-migration") || strings.Contains(out, tSeed1B) {
		t.Fatal("something shown before confirming")
	}

	// confirmed: two QR codes on the alternate screen
	otpConfirm = func(io.Writer, string) bool { return true }
	altScreenInput = strings.NewReader("\n\n")
	buf.Reset()
	if out, err := captureStdout(func() error { return runOTPExport(&buf, "", []string{"prod"}, false) }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s := buf.String()
	if strings.Count(s, altScreenEnter) != 2 || strings.Count(s, altScreenLeave) != 2 || !strings.Contains(s, "QR code 1 of 2") || !strings.Contains(s, "QR code 2 of 2") || strings.Contains(s, tSeed1B) {
		t.Fatalf("export screens:\n%q", s)
	}
}

// The export's QR payloads carry project/env in the account names, and
// read back with the importer.
func TestExportNamesRoundTrip(t *testing.T) {
	k, err := otp.Parse("otpauth://totp/Iss:u?secret=" + tSeed1B + "&issuer=Iss")
	if err != nil {
		t.Fatal(err)
	}
	uris, _, err := otp.BuildMigration([]otp.ExportItem{{Label: "app/prod/K", Key: k, Account: "u (app/prod)"}})
	if err != nil || len(uris) != 1 {
		t.Fatal(err)
	}
	es, warns, err := parseImport(uris[0])
	if err != nil || len(warns) != 0 || len(es) != 1 || es[0].key.Account != "u (app/prod)" || es[0].key.Issuer != "Iss" {
		t.Fatalf("%v %v %+v", err, warns, es)
	}
}

func TestOTPCheckNames(t *testing.T) {
	for _, bad := range []string{"..", ".x", "a/b", `a\b`, "a:b", "a\x01"} {
		if otpCheckNames(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := otpCheckNames("prod", "", "my-app"); err != nil {
		t.Fatal(err)
	}
}

func TestOTPAddArgsRefuseURI(t *testing.T) {
	if err := otpAddCmd.Args(otpAddCmd, []string{"K", "otpauth://totp/x?secret=" + tSeed1B}); err != errURIOnArgv {
		t.Fatal(err)
	}
	if err := otpAddCmd.Args(otpAddCmd, []string{"K"}); err != nil {
		t.Fatal(err)
	}
	if err := otpAddCmd.Args(otpAddCmd, []string{"K", "L"}); err == nil {
		t.Fatal("two keys accepted")
	}
}
