// Package pqvalue is the one place that knows the "pqvolt:" prefix of special
// secret values (rc2). A vault secret is an ordinary secret; when its value
// starts with "pqvolt:" it is a typed value, prefixed ONLY at rest:
//
//	pqvolt:otp:<otpauth URI>                      type "otp"
//	pqvolt:iconpack:v1;base64,<ZIP bytes>         type "iconpack", version v1
//	pqvolt:file:v1;name=<escaped name>;base64,<bytes>   type "file", version v1
//
// Everything that shows, copies or exports a value strips the prefix first
// (Unwrap); everything that saves one adds it (Wrap*). The skip rule (Filter)
// keeps every pqvolt: value away from programs: `pqvolt run`, `pull --write`
// and the apps' Copy as .env use it. Plain values, even a plain otpauth://
// URI, are never touched.
//
// Compatibility: upstream nvolt and older pqvolt see prefixed values as
// ordinary text and pass them through run; nothing breaks, they are just not
// hidden there.
//
// Unknown types (or unknown versions of a known type) are never decoded or
// handed out: Unwrap returns ErrUnknownType ("update pqvolt") and Filter skips
// them. Payload checks beyond the framing (OTP URI syntax, icon pack ZIP
// structure) are added by the packages that own those types through
// RegisterValidator; this package has no dependency on them.
//
// Pure Go, standard library only (it is compiled into the mobile library).
package pqvalue

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"unicode/utf8"
)

// Prefix starts every typed value.
const Prefix = "pqvolt:"

// The registered types.
const (
	TypeOTP      = "otp"
	TypeIconPack = "iconpack"
	TypeFile     = "file"
)

// Versions of the versioned types.
const (
	VersionIconPack = "v1"
	VersionFile     = "v1"
)

// Size limits (decoded bytes). Mac's calls where the ledger gives none.
const (
	// MaxIconPackBytes: ledger (user, 2026-12-11): a vault icon pack is at most 10 MB.
	MaxIconPackBytes = 10 << 20
	// MaxFileBytes: same cap as a pack (a secret lives in git history on every device).
	MaxFileBytes = 10 << 20
	// MaxOTPBytes: an otpauth URI with its own icon (image=, a PNG of at most
	// 16 KB, ~22 KB in base64, up to 3x that percent-encoded) fits.
	MaxOTPBytes = 80 << 10
	// MaxNameBytes: longest stored file name (decoded).
	MaxNameBytes = 255
	// InlineMaxBytes: a file larger than this (Linux refuses a single env variable over 128 KB)
	// is stored in the file form by `push -k KEY=@file`.
	InlineMaxBytes = 128 << 10
)

var (
	// ErrUnknownType: a pqvolt: value of a type or version this build does not know.
	ErrUnknownType = errors.New("unknown pqvolt value type, update pqvolt")
	// ErrMalformed: a value of a known type whose framing or payload is wrong.
	ErrMalformed = errors.New("malformed pqvolt value")
	// ErrTooLarge: a payload over its size limit.
	ErrTooLarge = errors.New("pqvolt value too large")
)

// Value is a decoded typed value.
type Value struct {
	// Type is TypeOTP, TypeIconPack or TypeFile.
	Type string
	// Name is the original file name (TypeFile only).
	Name string
	// Data is the plain content: the otpauth URI text, the ZIP, or the file bytes.
	Data []byte
}

// Info is what Type reports about a value without decoding the payload.
type Info struct {
	// Typed: the value starts with "pqvolt:". The other fields are zero otherwise.
	Typed bool
	// Type is the type token as written ("otp", "iconpack", "file" or anything else, "" if missing).
	Type string
	// Version is the version token of versioned types ("v1"), "" for otp or unknown.
	Version string
	// Known: this build can decode the value (a registered type and version).
	Known bool
}

// Is reports whether value is a typed value (starts with "pqvolt:").
func Is(value string) bool { return strings.HasPrefix(value, Prefix) }

// Type classifies value without decoding it. Safe on any string.
func Type(value string) Info {
	if !Is(value) {
		return Info{}
	}
	rest := value[len(Prefix):]
	typ, after, hasColon := strings.Cut(rest, ":")
	if !validToken(typ) || !hasColon {
		return Info{Typed: true}
	}
	info := Info{Typed: true, Type: typ}
	switch typ {
	case TypeOTP:
		info.Known = true
	case TypeIconPack, TypeFile:
		ver, _, _ := strings.Cut(after, ";")
		info.Version = ver
		info.Known = ver == "v1" // the only version of both today (VersionIconPack, VersionFile)
	}
	return info
}

func validToken(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Validator checks the plain payload of one type (the URI text, the ZIP bytes).
// name is the file name for TypeFile, "" otherwise.
type Validator func(payload []byte, name string) error

var (
	vmu        sync.RWMutex
	validators = map[string]Validator{}
)

// RegisterValidator installs the payload check of a type, normally from an
// init() of the package that owns the type (pkg/core/otp for TypeOTP, the icon
// pack package for TypeIconPack). It runs inside Wrap* (before the prefix is
// added); Unwrap only checks the framing, so a stored value can always be
// read back, exported and removed. A later registration replaces an earlier
// one. TypeFile has a built-in check (name rules); a registered validator for
// it runs in addition.
func RegisterValidator(typ string, v Validator) {
	vmu.Lock()
	defer vmu.Unlock()
	if v == nil {
		delete(validators, typ)
		return
	}
	validators[typ] = v
}

func validate(typ string, payload []byte, name string) error {
	vmu.RLock()
	v := validators[typ]
	vmu.RUnlock()
	if v == nil {
		return nil
	}
	if err := v(payload, name); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrMalformed, typ, err)
	}
	return nil
}

// WrapOTP returns the at-rest form of an otpauth URI (or other OTP URI text).
func WrapOTP(uri string) (string, error) {
	if uri == "" || len(uri) > MaxOTPBytes || !utf8.ValidString(uri) || strings.ContainsAny(uri, "\r\n\x00") {
		return "", fmt.Errorf("%w: otp: empty, too long or not one line of text", ErrMalformed)
	}
	if err := validate(TypeOTP, []byte(uri), ""); err != nil {
		return "", err
	}
	return Prefix + TypeOTP + ":" + uri, nil
}

// WrapIconPack returns the at-rest form of an icon pack ZIP (at most MaxIconPackBytes).
func WrapIconPack(zip []byte) (string, error) {
	if len(zip) == 0 {
		return "", fmt.Errorf("%w: iconpack: empty", ErrMalformed)
	}
	if len(zip) > MaxIconPackBytes {
		return "", fmt.Errorf("%w: icon pack is %d bytes, the limit is %d", ErrTooLarge, len(zip), MaxIconPackBytes)
	}
	if err := validate(TypeIconPack, zip, ""); err != nil {
		return "", err
	}
	return Prefix + TypeIconPack + ":" + VersionIconPack + ";base64," + base64.StdEncoding.EncodeToString(zip), nil
}

// WrapFile returns the at-rest form of a file (at most MaxFileBytes). name is the
// file name only (no directory), kept so a later save can suggest it.
func WrapFile(name string, data []byte) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	if len(data) > MaxFileBytes {
		return "", fmt.Errorf("%w: file is %d bytes, the limit is %d", ErrTooLarge, len(data), MaxFileBytes)
	}
	if err := validate(TypeFile, data, name); err != nil {
		return "", err
	}
	return Prefix + TypeFile + ":" + VersionFile + ";name=" + url.PathEscape(name) + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func checkName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > MaxNameBytes || !utf8.ValidString(name) {
		return fmt.Errorf("%w: file: bad file name", ErrMalformed)
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f || c == '/' || c == '\\' {
			return fmt.Errorf("%w: file: bad file name", ErrMalformed)
		}
	}
	return nil
}

// Unwrap decodes a typed value (framing, base64, size limits; the registered
// validators do not run). A plain value (no prefix) is an error: check Is
// first. An unknown type or version gives ErrUnknownType and no data.
func Unwrap(value string) (Value, error) {
	info := Type(value)
	if !info.Typed {
		return Value{}, fmt.Errorf("%w: not a pqvolt value", ErrMalformed)
	}
	if !info.Known {
		return Value{}, ErrUnknownType
	}
	rest := value[len(Prefix)+len(info.Type)+1:]
	switch info.Type {
	case TypeOTP:
		if rest == "" || len(rest) > MaxOTPBytes {
			return Value{}, fmt.Errorf("%w: otp", ErrMalformed)
		}
		return Value{Type: TypeOTP, Data: []byte(rest)}, nil
	case TypeIconPack:
		// rest = "v1;base64,<data>"
		b64, ok := strings.CutPrefix(rest, VersionIconPack+";base64,")
		if !ok {
			return Value{}, fmt.Errorf("%w: iconpack", ErrMalformed)
		}
		data, err := decode(b64, MaxIconPackBytes)
		if err != nil {
			return Value{}, err
		}
		return Value{Type: TypeIconPack, Data: data}, nil
	case TypeFile:
		// rest = "v1;name=<escaped>;base64,<data>"
		r, ok := strings.CutPrefix(rest, VersionFile+";name=")
		if !ok {
			return Value{}, fmt.Errorf("%w: file", ErrMalformed)
		}
		esc, b64, ok := strings.Cut(r, ";base64,")
		if !ok {
			return Value{}, fmt.Errorf("%w: file", ErrMalformed)
		}
		name, err := url.PathUnescape(esc)
		if err != nil {
			return Value{}, fmt.Errorf("%w: file: bad file name", ErrMalformed)
		}
		if err := checkName(name); err != nil {
			return Value{}, err
		}
		data, err := decode(b64, MaxFileBytes)
		if err != nil {
			return Value{}, err
		}
		return Value{Type: TypeFile, Name: name, Data: data}, nil
	}
	return Value{}, ErrUnknownType
}

func decode(b64 string, max int) ([]byte, error) {
	if base64.StdEncoding.DecodedLen(len(b64)) > max+3 {
		return nil, fmt.Errorf("%w: over the limit of %d bytes", ErrTooLarge, max)
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("%w: bad base64", ErrMalformed)
	}
	if len(data) > max {
		return nil, fmt.Errorf("%w: over the limit of %d bytes", ErrTooLarge, max)
	}
	return data, nil
}

// Plain returns what a user may see, copy or export for ANY secret value:
// the value itself when it is plain, the prefix-stripped content for a known
// typed value (URI text, ZIP bytes, file bytes), an error for an unknown type.
// name is the stored file name for a file value, "" otherwise.
func Plain(value string) (data []byte, name string, err error) {
	if !Is(value) {
		return []byte(value), "", nil
	}
	v, err := Unwrap(value)
	if err != nil {
		return nil, "", err
	}
	return v.Data, v.Name, nil
}

// NeedsFileForm reports whether data must be stored as a file secret by
// `push -k KEY=@file`: it is binary (not valid UTF-8, or has a NUL or a
// control character other than tab, CR, LF) or larger than InlineMaxBytes.
// A small text file (PEM, kubeconfig) stays a normal value.
func NeedsFileForm(data []byte) bool {
	if len(data) > InlineMaxBytes || !utf8.Valid(data) {
		return true
	}
	for _, b := range data {
		if b < 0x20 && b != '\t' && b != '\r' && b != '\n' || b == 0x7f {
			return true
		}
	}
	return false
}

// Skipped counts the values Filter left out.
type Skipped struct {
	OTP, IconPack, File, Unknown int
	// Keys are the skipped secret names (unsorted).
	Keys []string
}

// Total is the number of skipped values.
func (s Skipped) Total() int { return s.OTP + s.IconPack + s.File + s.Unknown }

// Note is the one-line message for the user, "" when nothing was skipped, e.g.
// "skipped 2 OTP entries (use pqvolt otp KEY), 1 icon pack and 1 file (use pqvolt pull -k KEY -o FILE)".
func (s Skipped) Note() string {
	var parts []string
	if s.OTP > 0 {
		parts = append(parts, plural(s.OTP, "OTP entry", "OTP entries")+" (use pqvolt otp KEY)")
	}
	if s.IconPack > 0 {
		parts = append(parts, plural(s.IconPack, "icon pack", "icon packs"))
	}
	if s.File > 0 {
		parts = append(parts, plural(s.File, "file", "files")+" (use pqvolt pull -k KEY -o FILE)")
	}
	if s.Unknown > 0 {
		parts = append(parts, plural(s.Unknown, "value of an unknown pqvolt type", "values of an unknown pqvolt type")+" (update pqvolt)")
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return "skipped " + parts[0]
	}
	return "skipped " + strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Filter is THE skip rule: it returns the secrets without every value that
// starts with "pqvolt:" (known or unknown type), plus what was left out. The
// input map is not changed. Use it in `pqvolt run`, `pull --write` and Copy as
// .env, before the values go to a program or a file.
func Filter(secrets map[string]string) (map[string]string, Skipped) {
	kept := make(map[string]string, len(secrets))
	var sk Skipped
	for k, v := range secrets {
		if !Is(v) {
			kept[k] = v
			continue
		}
		sk.Keys = append(sk.Keys, k)
		info := Type(v)
		switch {
		case !info.Known:
			sk.Unknown++
		case info.Type == TypeOTP:
			sk.OTP++
		case info.Type == TypeIconPack:
			sk.IconPack++
		case info.Type == TypeFile:
			sk.File++
		}
	}
	return kept, sk
}
