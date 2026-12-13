package pqvalue

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	o, err := WrapOTP("otpauth://totp/a:b?secret=JBSWY3DPEHPK3PXP")
	if err != nil || o != "pqvolt:otp:otpauth://totp/a:b?secret=JBSWY3DPEHPK3PXP" {
		t.Fatal(o, err)
	}
	v, err := Unwrap(o)
	if err != nil || v.Type != TypeOTP || string(v.Data) != "otpauth://totp/a:b?secret=JBSWY3DPEHPK3PXP" {
		t.Fatal(v, err)
	}
	zip := []byte("PK\x03\x04binary\x00")
	p, err := WrapIconPack(zip)
	if err != nil || !strings.HasPrefix(p, "pqvolt:iconpack:v1;base64,") {
		t.Fatal(p, err)
	}
	if v, err := Unwrap(p); err != nil || v.Type != TypeIconPack || !bytes.Equal(v.Data, zip) {
		t.Fatal(v, err)
	}
	f, err := WrapFile("my cert;1,.p12", []byte{0, 1, 2, 255})
	if err != nil || !strings.HasPrefix(f, "pqvolt:file:v1;name=my%20cert;1,.p12;base64,") && !strings.HasPrefix(f, "pqvolt:file:v1;name=") {
		t.Fatal(f, err)
	}
	if strings.Count(strings.SplitN(f, ";base64,", 2)[0], ";") != 1 {
		t.Fatalf("name not escaped: %s", f)
	}
	v, err = Unwrap(f)
	if err != nil || v.Type != TypeFile || v.Name != "my cert;1,.p12" || !bytes.Equal(v.Data, []byte{0, 1, 2, 255}) {
		t.Fatal(v, err)
	}
	empty, err := WrapFile("e", nil)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := Unwrap(empty); err != nil || len(v.Data) != 0 {
		t.Fatal(v, err)
	}
}

func TestTypeAndUnknown(t *testing.T) {
	cases := []struct {
		in    string
		typed bool
		typ   string
		known bool
	}{
		{"plain", false, "", false},
		{"otpauth://totp/x", false, "", false},
		{"pqvolt:otp:otpauth://x", true, "otp", true},
		{"pqvolt:iconpack:v1;base64,AA==", true, "iconpack", true},
		{"pqvolt:iconpack:v2;base64,AA==", true, "iconpack", false},
		{"pqvolt:file:v1;name=a;base64,", true, "file", true},
		{"pqvolt:file:v9;x", true, "file", false},
		{"pqvolt:passkey:v1;zz", true, "passkey", false},
		{"pqvolt:", true, "", false},
		{"pqvolt:otp", true, "", false},
		{"pqvolt:OTP:x", true, "", false},
		{"PQVOLT:otp:x", false, "", false},
	}
	for _, c := range cases {
		i := Type(c.in)
		if i.Typed != c.typed || i.Type != c.typ || i.Known != c.known {
			t.Errorf("%q: %+v", c.in, i)
		}
		if c.typed && !c.known {
			if _, err := Unwrap(c.in); !errors.Is(err, ErrUnknownType) {
				t.Errorf("%q: %v", c.in, err)
			}
			if _, _, err := Plain(c.in); err == nil {
				t.Errorf("Plain %q handed out", c.in)
			}
		}
	}
}

func TestMalformed(t *testing.T) {
	for _, in := range []string{
		"pqvolt:otp:",
		"pqvolt:iconpack:v1;base64,!!!",
		"pqvolt:iconpack:v1;b64,AA==",
		"pqvolt:file:v1;base64,AA==",
		"pqvolt:file:v1;name=;base64,AA==",
		"pqvolt:file:v1;name=a%2Fb;base64,AA==",
		"pqvolt:file:v1;name=..;base64,AA==",
		"pqvolt:file:v1;name=a%00b;base64,AA==",
		"pqvolt:file:v1;name=%zz;base64,AA==",
		"pqvolt:file:v1;name=a",
	} {
		if v, err := Unwrap(in); !errors.Is(err, ErrMalformed) || v.Data != nil {
			t.Errorf("%q: %v %v", in, v, err)
		}
	}
	if _, err := Unwrap("plain"); err == nil {
		t.Error("plain unwrapped")
	}
}

func TestLimits(t *testing.T) {
	if _, err := WrapIconPack(make([]byte, MaxIconPackBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Error(err)
	}
	if _, err := WrapIconPack(make([]byte, MaxIconPackBytes)); err != nil {
		t.Error(err)
	}
	if _, err := WrapFile("a", make([]byte, MaxFileBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Error(err)
	}
	big := "pqvolt:file:v1;name=a;base64," + strings.Repeat("AAAA", MaxFileBytes/3+10)
	if _, err := Unwrap(big); !errors.Is(err, ErrTooLarge) {
		t.Error(err)
	}
	if _, err := WrapOTP(strings.Repeat("a", MaxOTPBytes+1)); err == nil {
		t.Error("long otp")
	}
	for _, bad := range []string{"", "a\nb", "a\x00"} {
		if _, err := WrapOTP(bad); err == nil {
			t.Errorf("otp %q", bad)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", `a\b`, "a\nb", strings.Repeat("x", 256), "\xff"} {
		if _, err := WrapFile(n, []byte("x")); err == nil {
			t.Errorf("name %q", n)
		}
	}
}

func TestValidatorHook(t *testing.T) {
	RegisterValidator(TypeOTP, func(p []byte, _ string) error {
		if !strings.HasPrefix(string(p), "otpauth://") {
			return errors.New("not an otpauth URI")
		}
		return nil
	})
	defer RegisterValidator(TypeOTP, nil)
	if _, err := WrapOTP("nope"); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
	if _, err := WrapOTP("otpauth://totp/x"); err != nil {
		t.Error(err)
	}
	// Unwrap never runs validators: a stored value stays readable.
	if _, err := Unwrap("pqvolt:otp:nope"); err != nil {
		t.Error(err)
	}
}

func TestNeedsFileForm(t *testing.T) {
	pem := []byte("-----BEGIN CERTIFICATE-----\nMIIB\r\n\tx\n-----END CERTIFICATE-----\n")
	for in, want := range map[string]bool{
		string(pem):                    false,
		"":                             false,
		"héllo":                        false,
		"a\x00b":                       true,
		"\x1b[0m":                      true,
		"\xff\xfe":                     true,
		strings.Repeat("a", 128<<10):   false,
		strings.Repeat("a", 128<<10+1): true,
	} {
		if got := NeedsFileForm([]byte(in)); got != want {
			t.Errorf("%.20q: %v", in, got)
		}
	}
}

func TestFilter(t *testing.T) {
	in := map[string]string{
		"A": "plain", "B": "otpauth://totp/x", "C": "",
		"O1": "pqvolt:otp:otpauth://x", "O2": "pqvolt:otp:otpauth://y",
		"P": "pqvolt:iconpack:v1;base64,AA==", "F": "pqvolt:file:v1;name=a;base64,",
		"U": "pqvolt:passkey:v1;x", "V": "pqvolt:iconpack:v7;x",
	}
	kept, sk := Filter(in)
	if len(kept) != 3 || kept["A"] != "plain" || kept["B"] != "otpauth://totp/x" || len(in) != 9 {
		t.Fatal(kept)
	}
	if sk.OTP != 2 || sk.IconPack != 1 || sk.File != 1 || sk.Unknown != 2 || sk.Total() != 6 || len(sk.Keys) != 6 {
		t.Fatalf("%+v", sk)
	}
	want := "skipped 2 OTP entries (use pqvolt otp KEY), 1 icon pack, 1 file (use pqvolt pull -k KEY -o FILE) and 2 values of an unknown pqvolt type (update pqvolt)"
	if sk.Note() != want {
		t.Fatal(sk.Note())
	}
	_, one := Filter(map[string]string{"X": "pqvolt:iconpack:v1;base64,AA=="})
	if one.Note() != "skipped 1 icon pack" {
		t.Fatal(one.Note())
	}
	_, none := Filter(map[string]string{"X": "y"})
	if none.Note() != "" || none.Total() != 0 {
		t.Fatal(none)
	}
}

func TestPlain(t *testing.T) {
	d, n, err := Plain("hello")
	if err != nil || string(d) != "hello" || n != "" {
		t.Fatal(d, n, err)
	}
	f, _ := WrapFile("x.bin", []byte{1, 2})
	d, n, err = Plain(f)
	if err != nil || n != "x.bin" || !bytes.Equal(d, []byte{1, 2}) {
		t.Fatal(d, n, err)
	}
}
