package otp

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// Test seeds only (RFC 6238 appendix B); never real ones.
var (
	seed1   = []byte("12345678901234567890")
	seed256 = []byte("12345678901234567890123456789012")
	seed512 = []byte("1234567890123456789012345678901234567890123456789012345678901234")
)

// RFC 6238 appendix B, 8 digits, period 30.
func TestRFC6238Vectors(t *testing.T) {
	vecs := []struct {
		t                int64
		sha1, s256, s512 string
	}{
		{59, "94287082", "46119246", "90693936"},
		{1111111109, "07081804", "68084774", "25091201"},
		{1111111111, "14050471", "67062674", "99943326"},
		{1234567890, "89005924", "91819424", "93441116"},
		{2000000000, "69279037", "90698825", "38618901"},
		{20000000000, "65353130", "77737706", "47863826"},
	}
	for _, v := range vecs {
		tm := time.Unix(v.t, 0)
		for _, c := range []struct {
			k    *Key
			want string
		}{
			{&Key{Secret: seed1, Algorithm: SHA1, Digits: 8, Period: 30}, v.sha1},
			{&Key{Secret: seed256, Algorithm: SHA256, Digits: 8, Period: 30}, v.s256},
			{&Key{Secret: seed512, Algorithm: SHA512, Digits: 8, Period: 30}, v.s512},
		} {
			if got := c.k.Code(tm); got != c.want {
				t.Errorf("%s t=%d: %s, want %s", c.k.Algorithm, v.t, got, c.want)
			}
		}
	}
	// 6 and 7 digits are the low digits of the same value.
	k := &Key{Secret: seed1, Algorithm: SHA1, Digits: 6, Period: 30}
	if got := k.Code(time.Unix(59, 0)); got != "287082" {
		t.Fatal(got)
	}
	k.Digits = 7
	if got := k.Code(time.Unix(59, 0)); got != "4287082" {
		t.Fatal(got)
	}
	// Period 60: counter 1 at t=60..119, the RFC's t=59 code with period 30 has counter 1 too.
	k = &Key{Secret: seed1, Algorithm: SHA1, Digits: 8, Period: 60}
	if got := k.Code(time.Unix(119, 0)); got != "94287082" {
		t.Fatal(got)
	}
	if r := k.Remaining(time.Unix(119, 0)); r != 1 {
		t.Fatal(r)
	}
}

// RFC 4648 section 10 base32 vectors (padding optional, case-insensitive).
func TestBase32RFC4648(t *testing.T) {
	for in, enc := range map[string]string{"": "", "f": "MY======", "fo": "MZXQ====", "foo": "MZXW6===", "foob": "MZXW6YQ=", "fooba": "MZXW6YTB", "foobar": "MZXW6YTBOI======"} {
		for _, s := range []string{enc, strings.TrimRight(enc, "="), strings.ToLower(enc)} {
			b, err := decodeBase32(s)
			if err != nil || string(b) != in {
				t.Errorf("%q: %q %v", s, b, err)
			}
		}
		if got := EncodeSecret([]byte(in)); got != strings.TrimRight(enc, "=") {
			t.Errorf("encode %q: %s", in, got)
		}
	}
	for _, bad := range []string{"MZXW1", "MZ XW", "MZXW6YTB0I"} {
		if _, err := decodeBase32(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := DecodeSecret(EncodeSecret(make([]byte, 9))); err == nil {
		t.Fatal("72-bit seed accepted")
	}
	if _, err := DecodeSecret(EncodeSecret(make([]byte, MaxSecretBytes+1))); err == nil {
		t.Fatal("huge seed accepted")
	}
}

// Steam Guard: the 31-bit value in Steam's alphabet (expected values made
// with an independent implementation of the same steps).
func TestSteam(t *testing.T) {
	k := &Key{Secret: seed1, Algorithm: SHA1, Digits: 5, Period: 30, Steam: true}
	if got := k.Code(time.Unix(59, 0)); got != "PV9M4" {
		t.Fatal(got)
	}
	if got := k.Code(time.Unix(1234567890, 0)); got != "VHHQY" {
		t.Fatal(got)
	}
	s := EncodeSecret(seed1)
	for _, uri := range []string{
		"otpauth://totp/Steam:alice?secret=" + s + "&issuer=Steam",
		"otpauth://totp/Steam:alice?secret=" + s,
		"otpauth://steam/Steam:alice?secret=" + s + "&issuer=Steam&digits=5",
		"otpauth://totp/alice?secret=" + s + "&issuer=steam",
	} {
		k, err := Parse(uri)
		if err != nil || !k.Steam || k.Digits != 5 {
			t.Fatalf("%s: %+v %v", uri, k, err)
		}
		if k.Code(time.Unix(59, 0)) != "PV9M4" {
			t.Fatal(uri)
		}
		back, err := Parse(k.URI())
		if err != nil || !back.Steam || back.Account != "alice" {
			t.Fatalf("round trip %s: %v", k.URI(), err)
		}
	}
	for _, uri := range []string{
		"otpauth://totp/Steam:alice?secret=" + s + "&digits=6",
		"otpauth://totp/Steam:alice?secret=" + s + "&period=60",
		"otpauth://totp/Steam:alice?secret=" + s + "&algorithm=SHA256",
		"otpauth://totp/alice?secret=" + s + "&digits=5",
	} {
		if _, err := Parse(uri); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", uri, err)
		}
	}
}

func TestParse(t *testing.T) {
	s := EncodeSecret(seed1)
	k, err := Parse("otpauth://totp/ACME%20Co:john.doe%40example.com?secret=" + strings.ToLower(s) + "&issuer=ACME%20Co&algorithm=sha256&digits=8&period=60&counter=5&image=https%3A%2F%2Fx&icon=github")
	if err != nil {
		t.Fatal(err)
	}
	if k.Issuer != "ACME Co" || k.Account != "john.doe@example.com" || !bytes.Equal(k.Secret, seed1) || k.Algorithm != SHA256 || k.Digits != 8 || k.Period != 60 || k.Steam || k.Icon != "github" || k.Image != nil {
		t.Fatalf("%+v", k)
	}
	// icon= is kept (icon.go); an image= that is no inline PNG is reported once
	if u := UnknownParams("otpauth://totp/x?secret=A&image=x&Icon=y&image=z&Foo=1"); strings.Join(u, ",") != "image (not an inline PNG: never fetched, not stored),Foo" {
		t.Fatal(u)
	}
	// round trip through the generator
	back, err := Parse(k.URI())
	if err != nil || back.Issuer != k.Issuer || back.Account != k.Account || !bytes.Equal(back.Secret, k.Secret) || back.Algorithm != k.Algorithm || back.Digits != 8 || back.Period != 60 {
		t.Fatalf("%s: %+v %v", k.URI(), back, err)
	}
	// defaults, %3A separator, issuer param wins over a different label prefix
	k, err = Parse("OTPAUTH://TOTP/Old%3Abob?secret=" + s + "&issuer=New")
	if err != nil || k.Issuer != "New" || k.Account != "bob" || k.Digits != 6 || k.Period != 30 || k.Algorithm != SHA1 {
		t.Fatalf("%+v %v", k, err)
	}
	if u := k.URI(); u != "otpauth://totp/New:bob?secret="+s+"&issuer=New" {
		t.Fatal(u)
	}
	// no issuer at all
	k, err = Parse("otpauth://totp/bob?secret=" + s)
	if err != nil || k.Issuer != "" || k.Account != "bob" || k.URI() != "otpauth://totp/bob?secret="+s {
		t.Fatalf("%+v %v", k, err)
	}
	// an issuer with & and = round-trips
	k = &Key{Issuer: "A&B=C+D", Account: "x y", Secret: seed1, Algorithm: SHA1, Digits: 6, Period: 30}
	back, err = Parse(k.URI())
	if err != nil || back.Issuer != k.Issuer || back.Account != "x y" {
		t.Fatalf("%s: %+v %v", k.URI(), back, err)
	}

	bad := map[string]error{
		"https://example.com":                                                             ErrInvalid,
		"otpauth://totp/x?issuer=a":                                                       ErrInvalid, // no secret
		"otpauth://totp/x?secret=" + s + "&secret=" + s:                                   ErrInvalid,
		"otpauth://totp/x?secret=" + s + "&digits=9":                                      ErrInvalid,
		"otpauth://totp/x?secret=" + s + "&digits=6&digits=6":                             ErrInvalid,
		"otpauth://totp/x?secret=" + s + "&period=0":                                      ErrInvalid,
		"otpauth://totp/x?secret=" + s + "&period=-30":                                    ErrInvalid,
		"otpauth://totp/x?secret=" + s + "&period=30s":                                    ErrInvalid,
		"otpauth://totp/x?secret=" + s + "&algorithm=MD5":                                 ErrInvalid,
		"otpauth://totp/a:b:c?secret=" + s:                                                ErrInvalid,
		"otpauth://totp/a%3Ab%3Ac?secret=" + s:                                            ErrInvalid,
		"otpauth://totp/x?secret=GEZDGNBV":                                                ErrInvalid, // 40-bit seed
		"otpauth://totp/x?secret=1234567890":                                              ErrInvalid,
		"otpauth://totp/x\n?secret=" + s:                                                  ErrInvalid,
		"otpauth://totp/x%01?secret=" + s:                                                 ErrInvalid,
		"otpauth://hotp/x?secret=" + s + "&counter=1":                                     ErrUnsupported,
		"otpauth://HOTP/x?secret=" + s + "&counter=1":                                     ErrUnsupported,
		"otpauth://motp/x?secret=" + s:                                                    ErrUnsupported,
		"motp://x?secret=abc":                                                             ErrUnsupported,
		"otpauth://yaotp/x?secret=" + s:                                                   ErrUnsupported,
		"otpauth://yandex/x?secret=" + s:                                                  ErrUnsupported,
		"otpauth://foo/x?secret=" + s:                                                     ErrUnsupported,
		"otpauth-migration://offline?data=CgA=":                                           ErrInvalid,
		"otpauth://totp/x?secret=" + s + "&x=" + strings.Repeat("a", pqvalue.MaxOTPBytes): ErrInvalid,
	}
	for uri, want := range bad {
		_, err := Parse(uri)
		if !errors.Is(err, want) {
			t.Errorf("%.60s: %v, want %v", uri, err, want)
		}
		if err != nil && strings.Contains(err.Error(), s) {
			t.Errorf("error contains the secret: %v", err)
		}
	}
	// clear refusal texts
	_, err = Parse("otpauth://hotp/x?secret=" + s + "&counter=1")
	if !strings.Contains(err.Error(), "HOTP") {
		t.Fatal(err)
	}
	_, err = Parse("otpauth://motp/x?secret=" + s)
	if !strings.Contains(err.Error(), "mOTP") {
		t.Fatal(err)
	}
	_, err = Parse("otpauth://yaotp/x?secret=" + s)
	if !strings.Contains(err.Error(), "Yandex") {
		t.Fatal(err)
	}
}

// Importing the package registers the pqvalue validator: WrapOTP refuses
// what Parse refuses; Unwrap still reads anything stored.
func TestValidatorAndFromValue(t *testing.T) {
	s := EncodeSecret(seed1)
	good := "otpauth://totp/GitHub:alice?secret=" + s + "&issuer=GitHub"
	w, err := pqvalue.WrapOTP(good)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pqvalue.WrapOTP("otpauth://hotp/x?secret=" + s + "&counter=1"); !errors.Is(err, pqvalue.ErrMalformed) {
		t.Fatal(err)
	}
	if _, err := pqvalue.WrapOTP("not a uri"); err == nil {
		t.Fatal("junk wrapped")
	}
	k, ok, err := FromValue(w)
	if !ok || err != nil || k.Issuer != "GitHub" {
		t.Fatal(ok, err)
	}
	k, ok, err = FromValue(good) // a plain otpauth value works too
	if !ok || err != nil || k.Account != "alice" {
		t.Fatal(ok, err)
	}
	if _, ok, _ := FromValue("hunter2"); ok {
		t.Fatal("plain value is OTP")
	}
	pack, _ := pqvalue.WrapIconPack([]byte("PK"))
	if _, ok, _ := FromValue(pack); ok {
		t.Fatal("pack is OTP")
	}
	if _, ok, err := FromValue("pqvolt:otp:otpauth://hotp/x?secret=" + s); !ok || err == nil {
		t.Fatal("stored hotp not refused", ok, err)
	}
}
