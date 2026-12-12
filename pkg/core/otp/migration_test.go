package otp

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Hand-built protobuf, independent of the encoder in migration.go.
func pbVarint(v uint64) []byte {
	var b []byte
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}
func pbTag(num, wt int) []byte { return pbVarint(uint64(num<<3 | wt)) }
func pbBytes(num int, v []byte) []byte {
	return append(append(pbTag(num, 2), pbVarint(uint64(len(v)))...), v...)
}
func pbInt(num int, v uint64) []byte { return append(pbTag(num, 0), pbVarint(v)...) }
func cat(bs ...[]byte) []byte        { return bytes.Join(bs, nil) }

func otpParams(secret []byte, name, issuer string, alg, digits, typ uint64) []byte {
	b := cat(pbBytes(1, secret), pbBytes(2, []byte(name)))
	if issuer != "" {
		b = cat(b, pbBytes(3, []byte(issuer)))
	}
	return cat(b, pbInt(4, alg), pbInt(5, digits), pbInt(6, typ))
}

func migURI(payload []byte) string {
	return "otpauth-migration://offline?data=" + url.QueryEscape(base64.StdEncoding.EncodeToString(payload))
}

func TestParseMigration(t *testing.T) {
	payload := cat(
		pbBytes(1, otpParams(seed1, "GitHub:alice", "GitHub", 1, 1, 2)),
		pbBytes(1, otpParams(seed256, "bob@example.com", "", 2, 2, 2)),
		pbBytes(1, cat(otpParams(seed1, "Old:counter", "", 1, 1, 1), pbInt(7, 5))), // HOTP
		pbBytes(1, otpParams(seed1, "md5", "X", 4, 1, 2)),
		pbBytes(1, otpParams(seed1, "short", "Y", 1, 1, 2)[0:0]), // empty message: unknown type
		pbBytes(1, otpParams(seed1, "Steam:gamer", "Steam", 1, 1, 2)),
		pbBytes(1, otpParams(seed1[:8], "tiny", "Z", 1, 1, 2)),
		pbInt(2, 1), pbInt(3, 3), pbInt(4, 1), pbInt(5, 12345),
		pbBytes(99, []byte("future field")), // unknown fields are skipped
		append(pbTag(98, 5), 1, 2, 3, 4),
		append(pbTag(97, 1), 1, 2, 3, 4, 5, 6, 7, 8),
	)
	m, err := ParseMigrationURI(migURI(payload))
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != 1 || m.BatchSize != 3 || m.BatchIndex != 1 || m.BatchID != 12345 || len(m.Entries) != 7 {
		t.Fatalf("%+v", m)
	}
	e := m.Entries
	if e[0].Err != nil || e[0].Key.Issuer != "GitHub" || e[0].Key.Account != "alice" || !bytes.Equal(e[0].Key.Secret, seed1) || e[0].Key.Digits != 6 {
		t.Fatalf("0: %+v", e[0])
	}
	if e[1].Err != nil || e[1].Key.Issuer != "" || e[1].Key.Account != "bob@example.com" || e[1].Key.Algorithm != SHA256 || e[1].Key.Digits != 8 || e[1].Key.Period != 30 {
		t.Fatalf("1: %+v", e[1])
	}
	if !errors.Is(e[2].Err, ErrUnsupported) || !strings.Contains(e[2].Err.Error(), "HOTP") || e[2].Name != "Old (counter)" {
		t.Fatalf("2: %+v", e[2])
	}
	for i := 3; i < 7; i++ {
		if e[i].Err == nil || e[i].Key != nil {
			t.Fatalf("%d accepted: %+v", i, e[i])
		}
	}
	if e[1].Key.Code(time.Unix(59, 0)) != "46119246" {
		t.Fatal("code")
	}

	// a raw '+' in data is base64, not a space; unpadded data works too
	p := cat(pbBytes(1, otpParams(append([]byte{0xfb, 0xff}, seed1...), "a", "b", 1, 1, 2)))
	raw := base64.StdEncoding.EncodeToString(p)
	if !strings.ContainsAny(raw, "+/") {
		t.Fatal("test payload has no + or /")
	}
	for _, u := range []string{"otpauth-migration://offline?data=" + raw, "otpauth-migration://offline?data=" + strings.TrimRight(raw, "=")} {
		m, err := ParseMigrationURI(u)
		if err != nil || len(m.Entries) != 1 || m.Entries[0].Err != nil || m.Entries[0].Key.Secret[0] != 0xfb {
			t.Fatalf("%s: %v", u, err)
		}
	}
}

func TestParseMigrationMalformed(t *testing.T) {
	good := pbBytes(1, otpParams(seed1, "a", "b", 1, 1, 2))
	many := []byte{}
	for i := 0; i <= MaxMigrationEntries; i++ {
		many = append(many, pbBytes(1, otpParams(seed1[:10], "", "", 1, 1, 2))...)
	}
	cases := map[string]string{
		"not migration":   "otpauth://totp/x?secret=AAAA",
		"other host":      "otpauth-migration://online?data=" + url.QueryEscape(base64.StdEncoding.EncodeToString(good)),
		"no data":         "otpauth-migration://offline?foo=1",
		"empty data":      "otpauth-migration://offline?data=",
		"two data":        migURI(good) + "&data=x",
		"bad base64":      "otpauth-migration://offline?data=!!!!",
		"bad escape":      "otpauth-migration://offline?data=%zz",
		"truncated len":   migURI(good[:len(good)-3]),
		"truncated tag":   migURI([]byte{0x80}),
		"group wire type": migURI(append(pbTag(1, 3), 0)),
		"field 1 varint":  migURI(pbInt(1, 5)),
		"version bytes":   migURI(pbBytes(2, []byte("x"))),
		"dup secret":      migURI(pbBytes(1, cat(otpParams(seed1, "a", "b", 1, 1, 2), pbBytes(1, seed1)))),
		"secret varint":   migURI(pbBytes(1, pbInt(1, 1))),
		"type bytes":      migURI(pbBytes(1, pbBytes(6, []byte{2}))),
		"inner truncated": migURI(pbBytes(1, []byte{0x0a, 0x30, 1})),
		"field zero":      migURI([]byte{0x00, 0x01}),
		"batch index":     migURI(cat(good, pbInt(3, 2), pbInt(4, 2))),
		"too many":        migURI(many),
		"oversized":       "otpauth-migration://offline?data=" + strings.Repeat("A", MaxMigrationURIBytes),
	}
	for name, u := range cases {
		if _, err := ParseMigrationURI(u); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := DecodeMigrationPayload(make([]byte, MaxMigrationURIBytes+1)); err == nil {
		t.Fatal("oversized payload accepted")
	}
}

func TestBuildMigration(t *testing.T) {
	var items []ExportItem
	for i := 0; i < 23; i++ {
		items = append(items, ExportItem{Label: fmt.Sprintf("app/prod/K%d", i), Key: &Key{Issuer: "Iss", Account: fmt.Sprintf("u%d", i), Secret: seed1, Algorithm: SHA1, Digits: 6, Period: 30}, Account: fmt.Sprintf("u%d (app/prod)", i)})
	}
	items = append(items,
		ExportItem{Label: "STEAM", Key: &Key{Issuer: "Steam", Account: "g", Secret: seed1, Algorithm: SHA1, Digits: 5, Period: 30, Steam: true}},
		ExportItem{Label: "P60", Key: &Key{Account: "p", Secret: seed1, Algorithm: SHA1, Digits: 6, Period: 60}},
		ExportItem{Label: "D7", Key: &Key{Account: "d", Secret: seed1, Algorithm: SHA1, Digits: 7, Period: 30}},
		ExportItem{Label: "D8", Key: &Key{Account: "e", Secret: seed512, Algorithm: SHA512, Digits: 8, Period: 30}},
		ExportItem{Label: "HUGE", Key: &Key{Account: strings.Repeat("h", 255), Issuer: strings.Repeat("i", 255), Secret: make([]byte, 256), Algorithm: SHA1, Digits: 6, Period: 30}, Account: strings.Repeat("h", 1500)},
	)
	uris, left, err := BuildMigration(items)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 4 || left[0].Label != "STEAM" || left[1].Label != "P60" || left[2].Label != "D7" || left[3].Label != "HUGE" {
		t.Fatalf("left out: %+v", left)
	}
	if len(uris) != 3 {
		t.Fatalf("%d uris", len(uris))
	}
	var got []*Key
	id := -1
	for i, u := range uris {
		if len(u) > MaxExportURIBytes {
			t.Fatalf("uri %d is %d bytes", i, len(u))
		}
		m, err := ParseMigrationURI(u)
		if err != nil {
			t.Fatal(err)
		}
		if m.BatchSize != 3 || m.BatchIndex != i || (id >= 0 && m.BatchID != id) || len(m.Entries) > ExportBatchSize {
			t.Fatalf("batch %d: %+v", i, m)
		}
		id = m.BatchID
		for _, e := range m.Entries {
			if e.Err != nil {
				t.Fatal(e.Err)
			}
			got = append(got, e.Key)
		}
	}
	if len(got) != 24 || got[0].Account != "u0 (app/prod)" || got[0].Issuer != "Iss" || got[23].Algorithm != SHA512 || got[23].Digits != 8 || !bytes.Equal(got[23].Secret, seed512) {
		t.Fatalf("%d keys, %+v", len(got), got[0])
	}
	if uris, left, err := BuildMigration(nil); err != nil || uris != nil || left != nil {
		t.Fatal("empty export")
	}
}
