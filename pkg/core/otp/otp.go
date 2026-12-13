// Package otp is pqvolt's one-time-password core (rc2): the otpauth://totp
// URI (parser and generator, following draft-andesco-otpauth-uri-01), TOTP
// codes (RFC 6238 with SHA1/SHA256/SHA512, 6-8 digits, any period), Steam
// Guard codes, the Google Authenticator otpauth-migration:// payload (import
// and export) and the Aegis JSON export (import, unencrypted only).
//
// Only TOTP is supported. HOTP (a counter would mean one git write per code,
// and merge conflicts between devices), mOTP and Yandex are refused with a
// clear message.
//
// An OTP entry is stored as an ordinary secret whose value is
// "pqvolt:otp:<otpauth URI>" (package pqvalue). Importing this package
// registers the URI check as the pqvalue validator of the otp type.
//
// Pure Go, standard library only (it is compiled into the mobile library).
// Errors never contain the secret.
package otp

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// Algorithm is the HMAC hash of a TOTP entry.
type Algorithm string

// The supported algorithms.
const (
	SHA1   Algorithm = "SHA1"
	SHA256 Algorithm = "SHA256"
	SHA512 Algorithm = "SHA512"
)

// Limits and defaults.
const (
	DefaultPeriod = 30
	DefaultDigits = 6
	// MinSecretBytes: 80 bits, the shortest seed Google Authenticator accepts
	// (16 base32 characters); the draft lets a consumer refuse below 128 bits,
	// but many sites still issue 80-bit seeds.
	MinSecretBytes = 10
	// MaxSecretBytes: far above any real seed (SHA512 keys are 64 bytes).
	MaxSecretBytes = 256
	// MaxPeriod: one day.
	MaxPeriod = 86400
	// MaxLabelBytes: issuer or account name, decoded.
	MaxLabelBytes = 255
	// SteamDigits: a Steam Guard code has 5 characters.
	SteamDigits = 5
)

// steamAlphabet is Steam Guard's 26-character code alphabet.
const steamAlphabet = "23456789BCDFGHJKMNPQRTVWXY"

var (
	// ErrUnsupported: a valid OTP kind pqvolt does not support (HOTP, mOTP, Yandex).
	ErrUnsupported = errors.New("unsupported OTP type")
	// ErrInvalid: not a usable otpauth://totp URI.
	ErrInvalid = errors.New("invalid OTP URI")
)

// Key is one TOTP entry.
type Key struct {
	// Issuer is the service (the issuer parameter, else the label prefix).
	Issuer string
	// Account is the account name of the label.
	Account string
	// Secret is the decoded seed. Never print it.
	Secret []byte
	// Algorithm is SHA1, SHA256 or SHA512.
	Algorithm Algorithm
	// Digits is 6, 7 or 8 (5 for Steam).
	Digits int
	// Period is the time step in seconds.
	Period int
	// Steam: a Steam Guard entry (5 characters from Steam's alphabet).
	Steam bool
	// Icon is the icon= reference: "<pack uuid>/<filename>" or an issuer
	// name of an installed icon pack ("" = none). See icon.go.
	Icon string
	// Image is the entry's own image (image=, a checked PNG; nil = none).
	Image []byte
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// refusedType is the message for an OTP type pqvolt does not support.
func refusedType(t string) error {
	switch strings.ToLower(t) {
	case "hotp":
		return fmt.Errorf("%w: HOTP (counter-based) codes are not supported: every code would change the vault (a git write per code, conflicts between devices); use TOTP", ErrUnsupported)
	case "motp":
		return fmt.Errorf("%w: mOTP is not supported (no published standard)", ErrUnsupported)
	case "yandex", "yaotp":
		return fmt.Errorf("%w: Yandex OTP is not supported (no published standard)", ErrUnsupported)
	}
	return fmt.Errorf("%w: OTP type %q is not supported (only totp)", ErrUnsupported, t)
}

// IsURI reports whether s looks like an OTP URI of any kind (otpauth://,
// otpauth-migration://, motp://), so callers can route or warn.
func IsURI(s string) bool {
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "otpauth://") || strings.HasPrefix(l, "otpauth-migration://") || strings.HasPrefix(l, "motp://")
}

// IsMigrationURI reports whether s is a Google Authenticator export URI.
func IsMigrationURI(s string) bool {
	return strings.HasPrefix(strings.ToLower(s), "otpauth-migration://")
}

// knownParams are the parameters this package reads; each may appear once.
var knownParams = map[string]bool{"secret": true, "issuer": true, "algorithm": true, "digits": true, "period": true, "counter": true, "icon": true, "image": true}

// Parse reads an otpauth://totp URI (also otpauth://steam and a totp URI with
// issuer Steam, which are Steam Guard entries). Unknown parameters are
// ignored (they are reported by UnknownParams). icon= and image= are kept
// (see icon.go): an image= that is not a data: URI is dropped (never
// fetched), an image= data: URI that is not a PNG within the caps is refused. HOTP, mOTP and Yandex are
// refused with ErrUnsupported; anything malformed with ErrInvalid.
func Parse(uri string) (*Key, error) {
	if len(uri) > pqvalue.MaxOTPBytes || !utf8.ValidString(uri) || strings.ContainsAny(uri, "\r\n\x00\t") {
		return nil, invalid("not one line of text, at most %d bytes", pqvalue.MaxOTPBytes)
	}
	if strings.HasPrefix(strings.ToLower(uri), "motp://") {
		return nil, refusedType("motp")
	}
	if IsMigrationURI(uri) {
		return nil, invalid("this is a Google Authenticator export (otpauth-migration://): import it with pqvolt otp import")
	}
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok || !strings.EqualFold(scheme, "otpauth") {
		return nil, invalid("not an otpauth:// URI")
	}
	typ, rest, _ := strings.Cut(rest, "/")
	rawLabel, rawQuery, _ := strings.Cut(rest, "?")
	if i := strings.IndexByte(rawQuery, '#'); i >= 0 {
		rawQuery = rawQuery[:i]
	}
	steam := false
	switch strings.ToLower(typ) {
	case "totp":
	case "steam":
		steam = true
	default:
		return nil, refusedType(typ)
	}

	params := map[string]string{}
	if rawQuery != "" {
		for _, kv := range strings.Split(rawQuery, "&") {
			if kv == "" {
				continue
			}
			k, v, _ := strings.Cut(kv, "=")
			k = strings.ToLower(k)
			if !knownParams[k] {
				continue
			}
			if _, dup := params[k]; dup {
				return nil, invalid("parameter %s appears more than once", k)
			}
			dv, err := url.PathUnescape(v)
			if err != nil {
				return nil, invalid("bad percent-encoding in %s", k)
			}
			params[k] = dv
		}
	}

	k := &Key{Algorithm: SHA1, Digits: DefaultDigits, Period: DefaultPeriod, Steam: steam}
	labelIssuer, account, err := splitLabel(rawLabel)
	if err != nil {
		return nil, err
	}
	k.Account = account
	k.Issuer = labelIssuer
	if v, ok := params["issuer"]; ok {
		// The issuer parameter is authoritative; a different label prefix
		// is not an error (draft: MUST NOT reject only because they differ).
		if strings.Contains(v, ":") {
			// not forbidden by the draft, but it could not round-trip as a label prefix
			return nil, invalid("issuer contains a colon")
		}
		k.Issuer = v
	}
	if err := checkText("issuer", k.Issuer); err != nil {
		return nil, err
	}
	if err := checkText("account", k.Account); err != nil {
		return nil, err
	}
	if strings.EqualFold(k.Issuer, "steam") {
		k.Steam = true
	}

	sec, ok := params["secret"]
	if !ok {
		return nil, invalid("no secret")
	}
	if k.Secret, err = DecodeSecret(sec); err != nil {
		return nil, err
	}
	if v, ok := params["algorithm"]; ok {
		switch strings.ToUpper(v) {
		case "SHA1":
			k.Algorithm = SHA1
		case "SHA256":
			k.Algorithm = SHA256
		case "SHA512":
			k.Algorithm = SHA512
		default:
			return nil, invalid("algorithm %q is not supported (SHA1, SHA256, SHA512)", short(v))
		}
	}
	if v, ok := params["digits"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > 8 || (n == 5) != k.Steam {
			if k.Steam {
				return nil, invalid("a Steam Guard entry has 5 characters, not digits=%s", short(v))
			}
			return nil, invalid("digits must be 6, 7 or 8")
		}
		k.Digits = n
	}
	if v, ok := params["period"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > MaxPeriod || strconv.Itoa(n) != v {
			return nil, invalid("period must be a whole number of seconds from 1 to %d", MaxPeriod)
		}
		k.Period = n
	}
	if k.Steam {
		if k.Algorithm != SHA1 || k.Period != DefaultPeriod {
			return nil, invalid("a Steam Guard entry uses SHA1 and a 30 second period")
		}
		k.Digits = SteamDigits
	}
	if v, ok := params["icon"]; ok {
		if err := CheckIcon(v); err != nil {
			return nil, err
		}
		k.Icon = v
	}
	if v, ok := params["image"]; ok && isImageData(v) {
		if k.Image, err = parseImageData(v); err != nil {
			return nil, err
		}
	}
	// counter is ignored for totp (draft: NOT USED parameters are ignored).
	return k, nil
}

// UnknownParams lists the parameters of uri that Parse ignores, including
// an image= that is not an inline PNG (a FreeOTP image URL: never fetched,
// not stored). Callers that store a canonical URI can tell the user.
func UnknownParams(uri string) []string {
	_, q, _ := strings.Cut(uri, "?")
	if i := strings.IndexByte(q, '#'); i >= 0 {
		q = q[:i]
	}
	var out []string
	seen := map[string]bool{}
	for _, kv := range strings.Split(q, "&") {
		k, v, _ := strings.Cut(kv, "=")
		lk := strings.ToLower(k)
		if lk == "image" && !seen[lk] {
			if dv, err := url.PathUnescape(v); err == nil && !isImageData(dv) {
				seen[lk] = true
				out = append(out, "image (not an inline PNG: never fetched, not stored)")
			}
			continue
		}
		if k == "" || knownParams[lk] || seen[lk] {
			continue
		}
		seen[lk] = true
		out = append(out, short(k))
	}
	return out
}

func short(s string) string {
	if len(s) > 32 {
		return s[:32] + "..."
	}
	return s
}

func checkText(what, s string) error {
	if len(s) > MaxLabelBytes || !utf8.ValidString(s) {
		return invalid("%s too long or not text", what)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return invalid("%s contains control characters", what)
		}
	}
	return nil
}

// splitLabel splits the raw (still percent-encoded) label at the first ':'
// or %3A, then decodes both parts. A colon inside either part is refused.
func splitLabel(raw string) (issuer, account string, err error) {
	sep := -1
	sepLen := 0
	if i := strings.IndexByte(raw, ':'); i >= 0 {
		sep, sepLen = i, 1
	}
	if i := strings.Index(strings.ToUpper(raw), "%3A"); i >= 0 && (sep < 0 || i < sep) {
		sep, sepLen = i, 3
	}
	rawIss, rawAcc := "", raw
	if sep >= 0 {
		rawIss, rawAcc = raw[:sep], raw[sep+sepLen:]
	}
	if issuer, err = url.PathUnescape(rawIss); err != nil {
		return "", "", invalid("bad percent-encoding in the label")
	}
	if account, err = url.PathUnescape(rawAcc); err != nil {
		return "", "", invalid("bad percent-encoding in the label")
	}
	account = strings.TrimLeft(account, " ")
	if strings.Contains(issuer, ":") || strings.Contains(account, ":") {
		return "", "", invalid("the label has more than one colon")
	}
	return issuer, account, nil
}

// DecodeSecret decodes an RFC 4648 base32 seed: case-insensitive, padding
// optional. Spaces are not accepted (a URI has none). The length must be
// MinSecretBytes..MaxSecretBytes.
func DecodeSecret(s string) ([]byte, error) {
	if s == "" {
		return nil, invalid("empty secret")
	}
	b, err := decodeBase32(s)
	if err != nil {
		return nil, invalid("the secret is not base32")
	}
	if len(b) < MinSecretBytes {
		return nil, invalid("the secret is shorter than %d bits", MinSecretBytes*8)
	}
	if len(b) > MaxSecretBytes {
		return nil, invalid("the secret is longer than %d bytes", MaxSecretBytes)
	}
	return b, nil
}

// decodeBase32 is RFC 4648 base32, case-insensitive, padding optional.
func decodeBase32(s string) ([]byte, error) {
	return base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(strings.ToUpper(s), "="))
}

// EncodeSecret is the unpadded uppercase base32 form of a seed.
func EncodeSecret(b []byte) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

// Validate checks k as Parse would have (for keys built from an import).
func (k *Key) Validate() error {
	if err := checkText("issuer", k.Issuer); err != nil {
		return err
	}
	if err := checkText("account", k.Account); err != nil {
		return err
	}
	if strings.Contains(k.Issuer, ":") || strings.Contains(k.Account, ":") {
		return invalid("issuer or account contains a colon")
	}
	if len(k.Secret) < MinSecretBytes || len(k.Secret) > MaxSecretBytes {
		return invalid("the secret must be %d to %d bytes", MinSecretBytes, MaxSecretBytes)
	}
	switch k.Algorithm {
	case SHA1, SHA256, SHA512:
	default:
		return invalid("algorithm %q is not supported", short(string(k.Algorithm)))
	}
	if k.Period <= 0 || k.Period > MaxPeriod {
		return invalid("period must be from 1 to %d seconds", MaxPeriod)
	}
	if k.Icon != "" {
		if err := CheckIcon(k.Icon); err != nil {
			return err
		}
	}
	if k.Image != nil {
		if err := CheckImage(k.Image); err != nil {
			return err
		}
	}
	if k.Steam {
		if k.Digits != SteamDigits || k.Algorithm != SHA1 || k.Period != DefaultPeriod {
			return invalid("a Steam Guard entry is SHA1, 30 seconds, 5 characters")
		}
		return nil
	}
	if k.Digits < 6 || k.Digits > 8 {
		return invalid("digits must be 6, 7 or 8")
	}
	return nil
}

// URI is the canonical otpauth://totp form of k as stored and revealed: the
// ShareURI plus icon= and image= when set.
func (k *Key) URI() string {
	u := k.ShareURI()
	if k.Icon != "" {
		u += "&icon=" + queryEscape(k.Icon)
	}
	if len(k.Image) > 0 {
		u += "&image=" + queryEscape(ImageData(k.Image))
	}
	return u
}

// ShareURI is the canonical otpauth://totp form of k WITHOUT icon= and
// image= (for Show as QR: QR size, other apps do not use them): label
// "Issuer:Account" (percent-encoded), secret, issuer, and
// algorithm/digits/period only when they differ from the defaults. A Steam
// entry is written as a totp URI with issuer Steam (as Aegis and others
// store it) and no digits parameter.
func (k *Key) ShareURI() string {
	label := url.PathEscape(k.Account)
	if k.Issuer != "" {
		label = url.PathEscape(k.Issuer) + ":" + label
	}
	q := "secret=" + EncodeSecret(k.Secret)
	issuer := k.Issuer
	if k.Steam && !strings.EqualFold(issuer, "steam") {
		// a Steam entry is recognised by its issuer
		issuer = "Steam"
		label = "Steam:" + url.PathEscape(k.Account)
	}
	if issuer != "" {
		q += "&issuer=" + queryEscape(issuer)
	}
	if !k.Steam {
		if k.Algorithm != SHA1 {
			q += "&algorithm=" + string(k.Algorithm)
		}
		if k.Digits != DefaultDigits {
			q += "&digits=" + strconv.Itoa(k.Digits)
		}
		if k.Period != DefaultPeriod {
			q += "&period=" + strconv.Itoa(k.Period)
		}
	}
	return "otpauth://totp/" + label + "?" + q
}

// queryEscape escapes a parameter value: like PathEscape, plus '&', '=',
// '+' and '#', so it reads back with PathUnescape.
func queryEscape(s string) string {
	e := url.PathEscape(s)
	r := strings.NewReplacer("&", "%26", "=", "%3D", "+", "%2B", "#", "%23")
	return r.Replace(e)
}

// Name is a display name: "Issuer (Account)", "Issuer" or "Account".
func (k *Key) Name() string {
	switch {
	case k.Issuer != "" && k.Account != "":
		return k.Issuer + " (" + k.Account + ")"
	case k.Issuer != "":
		return k.Issuer
	}
	return k.Account
}

func (k *Key) hash() func() hash.Hash {
	switch k.Algorithm {
	case SHA256:
		return sha256.New
	case SHA512:
		return sha512.New
	}
	return sha1.New
}

// Code is the code at time t (RFC 6238; Steam Guard for a Steam entry).
func (k *Key) Code(t time.Time) string {
	period := k.Period
	if period <= 0 {
		period = DefaultPeriod
	}
	sec := t.Unix()
	if sec < 0 {
		sec = 0
	}
	counter := uint64(sec) / uint64(period)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	m := hmac.New(k.hash(), k.Secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	if k.Steam {
		out := make([]byte, SteamDigits)
		for i := range out {
			out[i] = steamAlphabet[bin%uint32(len(steamAlphabet))]
			bin /= uint32(len(steamAlphabet))
		}
		return string(out)
	}
	digits := k.Digits
	if digits < 6 || digits > 8 {
		digits = DefaultDigits
	}
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, bin%mod)
}

// Remaining is the number of seconds the code at t stays valid.
func (k *Key) Remaining(t time.Time) int {
	period := int64(k.Period)
	if period <= 0 {
		period = DefaultPeriod
	}
	return int(period - t.Unix()%period)
}

// validate is the pqvalue validator of the otp type: a stored OTP entry must
// be an otpauth URI this package can use.
func validate(payload []byte, _ string) error {
	_, err := Parse(string(payload))
	return err
}

func init() {
	pqvalue.RegisterValidator(pqvalue.TypeOTP, validate)
}

// FromValue returns the key of a secret value: a "pqvolt:otp:" value or a
// plain otpauth:// URI. ok is false when the value is neither (not an OTP
// entry); err is set when it is one but cannot be used.
func FromValue(value string) (k *Key, ok bool, err error) {
	uri := value
	if pqvalue.Is(value) {
		info := pqvalue.Type(value)
		if info.Type != pqvalue.TypeOTP {
			return nil, false, nil
		}
		v, err := pqvalue.Unwrap(value)
		if err != nil {
			return nil, true, err
		}
		uri = string(v.Data)
	} else if !IsURI(value) {
		return nil, false, nil
	}
	k, err = Parse(uri)
	return k, true, err
}
