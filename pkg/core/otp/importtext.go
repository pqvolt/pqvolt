package otp

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ImportEntry is one account found in import input: a usable key, or the
// reason it was refused (HOTP, MD5, ...). Name is shown in either case.
type ImportEntry struct {
	Name string
	Key  *Key
	Err  error
}

// ParseImport reads import input (`pqvolt otp import`, the apps' import): an
// Aegis JSON export (text starting with '{'), or lines of otpauth-migration://
// and otpauth:// URIs. It returns the accounts and warnings (missing QR codes
// of a batch, ignored URI parameters). A line that is no OTP URI fails the
// whole input; its text is never part of an error.
func ParseImport(text string) ([]ImportEntry, []string, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil, nil, errors.New("no input")
	}
	if len(t) > MaxAegisBytes {
		return nil, nil, fmt.Errorf("input larger than %d bytes", MaxAegisBytes)
	}
	var out []ImportEntry
	if strings.HasPrefix(t, "{") {
		es, err := ParseAegis([]byte(t))
		if err != nil {
			return nil, nil, err
		}
		for _, e := range es {
			out = append(out, ImportEntry(e))
		}
		return out, nil, nil
	}
	type batch struct {
		size int
		seen map[int]bool
	}
	batches := map[int]*batch{}
	var uriWarn []string
	for i, line := range strings.Split(t, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch {
		case IsMigrationURI(line):
			m, err := ParseMigrationURI(line)
			if err != nil {
				return nil, nil, fmt.Errorf("line %d: %w", i+1, err)
			}
			if m.BatchSize > 1 {
				b := batches[m.BatchID]
				if b == nil {
					b = &batch{size: m.BatchSize, seen: map[int]bool{}}
					batches[m.BatchID] = b
				}
				if b.seen[m.BatchIndex] {
					return nil, nil, fmt.Errorf("line %d: QR code %d of %d given twice", i+1, m.BatchIndex+1, m.BatchSize)
				}
				b.seen[m.BatchIndex] = true
			}
			for _, e := range m.Entries {
				out = append(out, ImportEntry(e))
			}
		case IsURI(line):
			k, err := Parse(line)
			name := fmt.Sprintf("line %d", i+1)
			if k != nil {
				name = k.Name()
				if extra := UnknownParams(line); len(extra) > 0 {
					uriWarn = append(uriWarn, fmt.Sprintf("line %d: ignored URI parameters: %s", i+1, strings.Join(extra, ", ")))
				}
			}
			out = append(out, ImportEntry{name, k, err})
		default:
			return nil, nil, fmt.Errorf("line %d is not an otpauth:// or otpauth-migration:// URI", i+1)
		}
	}
	var warn []string
	for _, b := range batches {
		if len(b.seen) < b.size {
			var missing []string
			for j := 0; j < b.size; j++ {
				if !b.seen[j] {
					missing = append(missing, fmt.Sprint(j+1))
				}
			}
			warn = append(warn, fmt.Sprintf("the export has %d QR codes; QR code %s of %d not given: import it too", b.size, strings.Join(missing, ", "), b.size))
		}
	}
	sort.Strings(warn)
	return out, append(warn, uriWarn...), nil
}

// keyPart is s in upper case with everything but letters and digits
// turned into single '_'.
func keyPart(s string) string {
	var b strings.Builder
	us := false
	for _, r := range strings.ToUpper(s) {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			us = false
		} else if !us && b.Len() > 0 {
			b.WriteByte('_')
			us = true
		}
	}
	return strings.TrimRight(b.String(), "_")
}

// ImportKeyName is the secret name an imported account gets:
// <prefix><ISSUER>_<ACCOUNT> (A-Z, 0-9, '_' runs collapsed), "ENTRY" when
// both are empty, at most 100 characters.
func ImportKeyName(prefix string, k *Key) string {
	parts := []string{}
	if p := keyPart(k.Issuer); p != "" {
		parts = append(parts, p)
	}
	if p := keyPart(k.Account); p != "" {
		parts = append(parts, p)
	}
	n := strings.Join(parts, "_")
	if n == "" {
		n = "ENTRY"
	}
	n = prefix + n
	if len(n) > 100 {
		n = strings.TrimRight(n[:100], "_")
	}
	return n
}
