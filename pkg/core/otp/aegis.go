package otp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Aegis export (github.com/beemdevelopment/Aegis, docs/vault.md), plain
// (unencrypted) form only:
//
//	{"version": 1, "header": {"slots": null, "params": null},
//	 "db": {"version": 2, "entries": [{"type": "totp", "name": "...", "issuer": "...",
//	        "info": {"secret": "BASE32", "algo": "SHA1", "digits": 6, "period": 30}}]}}
//
// An encrypted export has header slots and a base64 string as db: refused.

// MaxAegisBytes: an Aegis export with inline icons can be large; 10 MB is
// far above any real one.
const MaxAegisBytes = 10 << 20

// ErrAegis: not a usable Aegis export.
var ErrAegis = errors.New("invalid Aegis export")

type aegisFile struct {
	Version int             `json:"version"`
	Header  json.RawMessage `json:"header"`
	DB      json.RawMessage `json:"db"`
}

type aegisHeader struct {
	Slots  json.RawMessage `json:"slots"`
	Params json.RawMessage `json:"params"`
}

type aegisDB struct {
	Version int          `json:"version"`
	Entries []aegisEntry `json:"entries"`
}

type aegisEntry struct {
	Type   string    `json:"type"`
	Name   string    `json:"name"`
	Issuer string    `json:"issuer"`
	Info   aegisInfo `json:"info"`
}

type aegisInfo struct {
	Secret string `json:"secret"`
	Algo   string `json:"algo"`
	Digits int    `json:"digits"`
	Period int    `json:"period"`
}

func isNull(m json.RawMessage) bool {
	t := bytes.TrimSpace(m)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

// ParseAegis reads an unencrypted Aegis JSON export. Entries pqvolt cannot
// use (HOTP, mOTP, Yandex, bad values) come back with Err set.
func ParseAegis(data []byte) ([]MigrationEntry, error) {
	if len(data) > MaxAegisBytes {
		return nil, fmt.Errorf("%w: larger than %d MB", ErrAegis, MaxAegisBytes>>20)
	}
	var f aegisFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%w: not JSON", ErrAegis)
	}
	if f.Version != 1 {
		return nil, fmt.Errorf("%w: unsupported file version %d", ErrAegis, f.Version)
	}
	var h aegisHeader
	if !isNull(f.Header) {
		if err := json.Unmarshal(f.Header, &h); err != nil {
			return nil, fmt.Errorf("%w: bad header", ErrAegis)
		}
	}
	db := bytes.TrimSpace(f.DB)
	if !isNull(h.Slots) || !isNull(h.Params) || (len(db) > 0 && db[0] == '"') {
		return nil, fmt.Errorf("%w: the export is encrypted: export it from Aegis without encryption (and delete that file afterwards)", ErrAegis)
	}
	var d aegisDB
	if err := json.Unmarshal(db, &d); err != nil {
		return nil, fmt.Errorf("%w: bad db", ErrAegis)
	}
	if d.Version < 1 || d.Version > 3 {
		return nil, fmt.Errorf("%w: unsupported database version %d", ErrAegis, d.Version)
	}
	if len(d.Entries) > 10000 {
		return nil, fmt.Errorf("%w: too many entries", ErrAegis)
	}
	out := make([]MigrationEntry, 0, len(d.Entries))
	for _, e := range d.Entries {
		out = append(out, aegisEntryKey(e))
	}
	return out, nil
}

func aegisEntryKey(e aegisEntry) MigrationEntry {
	me := MigrationEntry{Name: (&Key{Issuer: e.Issuer, Account: e.Name}).Name()}
	if me.Name == "" {
		me.Name = "(no name)"
	}
	if len(me.Name) > 2*MaxLabelBytes+3 {
		me.Name = me.Name[:64] + "..."
	}
	k := &Key{Issuer: e.Issuer, Account: e.Name, Period: e.Info.Period, Digits: e.Info.Digits}
	switch strings.ToLower(e.Type) {
	case "totp":
	case "steam":
		k.Steam = true
	default:
		me.Err = refusedType(e.Type)
		return me
	}
	if strings.EqualFold(k.Issuer, "steam") {
		k.Steam = true
	}
	switch strings.ToUpper(e.Info.Algo) {
	case "SHA1", "":
		k.Algorithm = SHA1
	case "SHA256":
		k.Algorithm = SHA256
	case "SHA512":
		k.Algorithm = SHA512
	default:
		me.Err = invalid("algorithm %q is not supported", short(e.Info.Algo))
		return me
	}
	if k.Period == 0 {
		k.Period = DefaultPeriod
	}
	if k.Digits == 0 {
		k.Digits = DefaultDigits
		if k.Steam {
			k.Digits = SteamDigits
		}
	}
	sec, err := DecodeSecret(e.Info.Secret)
	if err != nil {
		me.Err = err
		return me
	}
	k.Secret = sec
	if err := k.Validate(); err != nil {
		me.Err = err
		return me
	}
	me.Key = k
	return me
}
