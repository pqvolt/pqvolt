package otp

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Google Authenticator's export: otpauth-migration://offline?data=<base64 of
// a protobuf MigrationPayload>. The protobuf is read and written by hand
// (a few fields, no dependency):
//
//	MigrationPayload { repeated OtpParameters otp_parameters = 1; int32 version = 2;
//	                   int32 batch_size = 3; int32 batch_index = 4; int32 batch_id = 5; }
//	OtpParameters    { bytes secret = 1; string name = 2; string issuer = 3;
//	                   Algorithm algorithm = 4; DigitCount digits = 5; OtpType type = 6;
//	                   int64 counter = 7; }
//	Algorithm  0 unspecified (SHA1), 1 SHA1, 2 SHA256, 3 SHA512, 4 MD5
//	DigitCount 0 unspecified (6), 1 six, 2 eight
//	OtpType    0 unspecified, 1 HOTP, 2 TOTP
//
// The format has no period (always 30 s), only 6 or 8 digits, and no Steam.

// Migration limits.
const (
	// MaxMigrationURIBytes: one pasted export URI (a QR code holds < 3 KB).
	MaxMigrationURIBytes = 8 << 10
	// MaxMigrationEntries: accounts in one payload.
	MaxMigrationEntries = 100
	// ExportBatchSize: accounts per exported QR code.
	ExportBatchSize = 10
	// MaxExportURIBytes: an exported URI stays below this so its QR code
	// (level M, version 40 holds 2331 bytes) scans on a phone.
	MaxExportURIBytes = 1800
)

// ErrMigration: a malformed otpauth-migration payload.
var ErrMigration = errors.New("invalid otpauth-migration export")

func migErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrMigration, fmt.Sprintf(format, a...))
}

// MigrationEntry is one account of an export: a usable key, or the reason it
// was refused (HOTP, MD5, ...). Name is shown in either case.
type MigrationEntry struct {
	Name string
	Key  *Key
	Err  error
}

// Migration is one decoded export QR code.
type Migration struct {
	Entries []MigrationEntry
	// Batch info: QR BatchIndex+1 of BatchSize; BatchID ties the QR codes of
	// one export together. BatchSize is 0 or 1 for a single QR code.
	BatchSize, BatchIndex, BatchID int
	Version                        int
}

// ParseMigrationURI decodes one otpauth-migration://offline?data=... URI.
func ParseMigrationURI(uri string) (*Migration, error) {
	if len(uri) > MaxMigrationURIBytes {
		return nil, migErr("longer than %d bytes", MaxMigrationURIBytes)
	}
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok || !strings.EqualFold(scheme, "otpauth-migration") {
		return nil, migErr("not an otpauth-migration:// URI")
	}
	host, q, _ := strings.Cut(rest, "?")
	if !strings.EqualFold(strings.TrimSuffix(host, "/"), "offline") {
		return nil, migErr("unknown form (expected otpauth-migration://offline?data=...)")
	}
	var data string
	found := false
	for _, kv := range strings.Split(q, "&") {
		k, v, _ := strings.Cut(kv, "=")
		if k != "data" {
			continue
		}
		if found {
			return nil, migErr("data appears more than once")
		}
		found = true
		// PathUnescape: a raw '+' stays '+' (it is base64, not a space).
		d, err := url.PathUnescape(v)
		if err != nil {
			return nil, migErr("bad percent-encoding")
		}
		data = d
	}
	if !found || data == "" {
		return nil, migErr("no data")
	}
	raw, err := decodeB64(data)
	if err != nil {
		return nil, migErr("data is not base64")
	}
	return DecodeMigrationPayload(raw)
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}

// pbReader reads protobuf wire format from a byte slice.
type pbReader struct {
	b []byte
}

func (r *pbReader) varint() (uint64, error) {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		return 0, migErr("bad varint")
	}
	r.b = r.b[n:]
	return v, nil
}

// field reads one field: number, wire type, and the varint value or the
// length-delimited bytes. Fixed32/64 fields are skipped (value 0, nil).
func (r *pbReader) field() (num int, wt int, v uint64, b []byte, err error) {
	tag, err := r.varint()
	if err != nil {
		return 0, 0, 0, nil, err
	}
	num, wt = int(tag>>3), int(tag&7)
	if num <= 0 || tag>>3 > 1<<29 {
		return 0, 0, 0, nil, migErr("bad field number")
	}
	switch wt {
	case 0:
		v, err = r.varint()
	case 1:
		if len(r.b) < 8 {
			return 0, 0, 0, nil, migErr("truncated")
		}
		r.b = r.b[8:]
	case 2:
		var l uint64
		if l, err = r.varint(); err != nil {
			return
		}
		if l > uint64(len(r.b)) {
			return 0, 0, 0, nil, migErr("truncated")
		}
		b, r.b = r.b[:l], r.b[l:]
	case 5:
		if len(r.b) < 4 {
			return 0, 0, 0, nil, migErr("truncated")
		}
		r.b = r.b[4:]
	default:
		return 0, 0, 0, nil, migErr("unsupported wire type %d", wt)
	}
	return
}

// DecodeMigrationPayload decodes the protobuf MigrationPayload. Structural
// errors fail the whole payload; an account pqvolt cannot use (HOTP, MD5,
// a short seed) is kept with its Err set.
func DecodeMigrationPayload(b []byte) (*Migration, error) {
	if len(b) > MaxMigrationURIBytes {
		return nil, migErr("payload too large")
	}
	m := &Migration{}
	r := &pbReader{b: b}
	for len(r.b) > 0 {
		num, wt, v, sub, err := r.field()
		if err != nil {
			return nil, err
		}
		switch {
		case num == 1 && wt == 2:
			if len(m.Entries) >= MaxMigrationEntries {
				return nil, migErr("more than %d accounts", MaxMigrationEntries)
			}
			e, err := decodeOtpParameters(sub)
			if err != nil {
				return nil, err
			}
			m.Entries = append(m.Entries, e)
		case num >= 2 && num <= 5 && wt == 0:
			n := int(int32(v))
			switch num {
			case 2:
				m.Version = n
			case 3:
				m.BatchSize = n
			case 4:
				m.BatchIndex = n
			case 5:
				m.BatchID = n
			}
		case num <= 5:
			return nil, migErr("field %d has the wrong type", num)
		}
		// unknown fields are skipped
	}
	if m.BatchSize < 0 || m.BatchIndex < 0 || (m.BatchSize > 0 && m.BatchIndex >= m.BatchSize) {
		return nil, migErr("bad batch numbers")
	}
	return m, nil
}

func decodeOtpParameters(b []byte) (MigrationEntry, error) {
	var (
		secret, name, issuer []byte
		alg, digits, typ     uint64
		seen                 = map[int]bool{}
	)
	r := &pbReader{b: b}
	for len(r.b) > 0 {
		num, wt, v, sub, err := r.field()
		if err != nil {
			return MigrationEntry{}, err
		}
		if num >= 1 && num <= 7 {
			if seen[num] {
				return MigrationEntry{}, migErr("account field %d appears more than once", num)
			}
			seen[num] = true
		}
		want := 0
		if num <= 3 {
			want = 2
		}
		if num >= 1 && num <= 7 && wt != want {
			return MigrationEntry{}, migErr("account field %d has the wrong type", num)
		}
		switch num {
		case 1:
			secret = sub
		case 2:
			name = sub
		case 3:
			issuer = sub
		case 4:
			alg = v
		case 5:
			digits = v
		case 6:
			typ = v
		}
	}
	e := MigrationEntry{}
	iss, acc, err := splitName(string(name), string(issuer))
	if err != nil {
		e.Name = "(unreadable name)"
		e.Err = err
		return e, nil
	}
	k := &Key{Issuer: iss, Account: acc, Secret: append([]byte(nil), secret...), Period: DefaultPeriod}
	e.Name = k.Name()
	if e.Name == "" {
		e.Name = "(no name)"
	}
	switch typ {
	case 2:
	case 1:
		e.Err = refusedType("hotp")
		return e, nil
	default:
		e.Err = fmt.Errorf("%w: unknown OTP type %d", ErrUnsupported, typ)
		return e, nil
	}
	switch alg {
	case 0, 1:
		k.Algorithm = SHA1
	case 2:
		k.Algorithm = SHA256
	case 3:
		k.Algorithm = SHA512
	default:
		e.Err = invalid("algorithm not supported (MD5 or unknown)")
		return e, nil
	}
	switch digits {
	case 0, 1:
		k.Digits = 6
	case 2:
		k.Digits = 8
	default:
		e.Err = invalid("unknown digit count")
		return e, nil
	}
	if strings.EqualFold(k.Issuer, "steam") {
		// the format cannot hold Steam codes; refuse rather than guess
		e.Err = invalid("a Steam entry in a Google Authenticator export cannot be read correctly: add it as an otpauth:// URI")
		return e, nil
	}
	if err := k.Validate(); err != nil {
		e.Err = err
		return e, nil
	}
	e.Key = k
	return e, nil
}

// splitName splits a migration name ("Issuer:account" or "account") and
// prefers the separate issuer field.
func splitName(name, issuer string) (string, string, error) {
	acc := name
	iss := ""
	if i, a, ok := strings.Cut(name, ":"); ok {
		iss, acc = i, strings.TrimLeft(a, " ")
	}
	if issuer != "" {
		iss = issuer
	}
	if strings.Contains(acc, ":") || strings.Contains(iss, ":") {
		return "", "", invalid("the name has more than one colon")
	}
	if err := checkText("issuer", iss); err != nil {
		return "", "", err
	}
	if err := checkText("account", acc); err != nil {
		return "", "", err
	}
	return iss, acc, nil
}

// ExportItem is one account to export: the key, and the name to show in
// the other app (e.g. "alice@example.com (myapp/prod)").
type ExportItem struct {
	// Label identifies the entry in messages (e.g. "myapp/prod/GITHUB_OTP").
	Label string
	Key   *Key
	// Account replaces Key.Account in the export when not empty.
	Account string
}

// ExportLeftOut is an entry that the migration format cannot carry.
type ExportLeftOut struct {
	Label  string
	Reason string
}

// MigrationFits reports why k cannot go into an otpauth-migration export
// ("" when it fits): the format has no period field (30 s only), only 6 or
// 8 digits, and no Steam. Such entries are never converted.
func MigrationFits(k *Key) string {
	switch {
	case k.Steam:
		return "Steam Guard entry"
	case k.Period != DefaultPeriod:
		return fmt.Sprintf("period %d s (the format has 30 s only)", k.Period)
	case k.Digits != 6 && k.Digits != 8:
		return fmt.Sprintf("%d digits (the format has 6 or 8 only)", k.Digits)
	}
	return ""
}

// BuildMigration packs items into otpauth-migration URIs: at most
// ExportBatchSize accounts and MaxExportURIBytes per URI, all with one random
// batch id and "i of N" numbers. Entries that do not fit the format (or do
// not fit a QR code alone) are left out and returned, never converted.
func BuildMigration(items []ExportItem) (uris []string, left []ExportLeftOut, err error) {
	var encoded [][]byte
	for _, it := range items {
		if r := MigrationFits(it.Key); r != "" {
			left = append(left, ExportLeftOut{it.Label, r})
			continue
		}
		if it.Account != "" && (checkText("account", it.Account) != nil || strings.Contains(it.Account, ":")) {
			left = append(left, ExportLeftOut{it.Label, "name not usable in the export"})
			continue
		}
		e := encodeOtpParameters(it.Key, it.Account)
		// a lone entry must fit a URI by itself
		if migrationURILen([][]byte{e}) > MaxExportURIBytes {
			left = append(left, ExportLeftOut{it.Label, "too large for one QR code"})
			continue
		}
		encoded = append(encoded, e)
	}
	var batches [][][]byte
	var cur [][]byte
	for _, e := range encoded {
		if len(cur) > 0 && (len(cur) >= ExportBatchSize || migrationURILen(append(cur[:len(cur):len(cur)], e)) > MaxExportURIBytes) {
			batches = append(batches, cur)
			cur = nil
		}
		cur = append(cur, e)
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	if len(batches) == 0 {
		return nil, left, nil
	}
	var idb [4]byte
	if _, err := rand.Read(idb[:]); err != nil {
		return nil, nil, err
	}
	id := int32(binary.BigEndian.Uint32(idb[:]) & 0x7fffffff)
	for i, b := range batches {
		uris = append(uris, migrationURI(b, len(batches), i, id))
	}
	return uris, left, nil
}

func migrationURILen(entries [][]byte) int {
	return len(migrationURI(entries, 99, 98, 0x7fffffff))
}

func migrationURI(entries [][]byte, size, index int, id int32) string {
	var p []byte
	for _, e := range entries {
		p = appendBytesField(p, 1, e)
	}
	p = appendVarintField(p, 2, 1)
	p = appendVarintField(p, 3, uint64(size))
	p = appendVarintField(p, 4, uint64(index))
	p = appendVarintField(p, 5, uint64(id))
	return "otpauth-migration://offline?data=" + url.QueryEscape(base64.StdEncoding.EncodeToString(p))
}

func encodeOtpParameters(k *Key, account string) []byte {
	if account == "" {
		account = k.Account
	}
	name := account
	if k.Issuer != "" {
		name = k.Issuer + ":" + account
	}
	var b []byte
	b = appendBytesField(b, 1, k.Secret)
	b = appendBytesField(b, 2, []byte(name))
	if k.Issuer != "" {
		b = appendBytesField(b, 3, []byte(k.Issuer))
	}
	alg := uint64(1)
	switch k.Algorithm {
	case SHA256:
		alg = 2
	case SHA512:
		alg = 3
	}
	b = appendVarintField(b, 4, alg)
	d := uint64(1)
	if k.Digits == 8 {
		d = 2
	}
	b = appendVarintField(b, 5, d)
	b = appendVarintField(b, 6, 2) // TOTP
	return b
}

func appendVarintField(b []byte, num int, v uint64) []byte {
	b = binary.AppendUvarint(b, uint64(num)<<3)
	return binary.AppendUvarint(b, v)
}

func appendBytesField(b []byte, num int, v []byte) []byte {
	b = binary.AppendUvarint(b, uint64(num)<<3|2)
	b = binary.AppendUvarint(b, uint64(len(v)))
	return append(b, v...)
}
