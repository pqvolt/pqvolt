// Package machineid is the one machine-ID rule shared by the CLI
// (internal/vault) and the mobile apps (pkg/mobile). Stdlib only: no cgo, no
// exec, no internal/ imports.
//
// A machine ID names files in the vault (machines/<id>.json,
// wrapped_keys/<env>/<id>.json, se/<id>.key, pq/<id>.sealed), so it is
// "<name>-<suffix>" where suffix is the first 7 characters of the public-key
// fingerprint's base64 (after "SHA256:"), with '/', '\' and ':' replaced by
// '_'. Without a name the CLI default is "m-<hostname>-<suffix>".
package machineid

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Validate rejects a machine name (or ID) that could escape the directories
// its machine ID names files in or name a special file: path separators,
// ':' (NTFS alternate data streams), "..", control characters, a Windows
// reserved device name (CON, PRN, AUX, NUL, COM1-9, LPT1-9, with or without
// an extension) and a trailing '.' or space. The empty name (auto-generated)
// is fine. The messages never repeat the name (it may be hostile text).
func Validate(name string) error {
	if strings.ContainsAny(name, `/\:`) || strings.Contains(name, "..") {
		return fmt.Errorf("invalid machine name: must not contain '/', '\\', ':' or '..'")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("invalid machine name: must not contain control characters")
		}
	}
	if name != "" && (strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ")) {
		return fmt.Errorf("invalid machine name: must not end with '.' or a space")
	}
	if IsWindowsReserved(name) {
		return fmt.Errorf("invalid machine name: a Windows reserved device name (CON, PRN, AUX, NUL, COM1-9, LPT1-9)")
	}
	return nil
}

// IsWindowsReserved reports whether name (up to its first '.') is a Windows
// reserved device name, case-insensitive.
func IsWindowsReserved(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
		return true
	}
	return false
}

// SafeText makes a string from a vault file (hostname, description, machine
// ID) safe to print on a terminal: control characters, line and paragraph
// separators and bidirectional/format characters (escape sequences, "\r"
// overwrites, right-to-left tricks) become '?'. A hostile machine file cannot
// hide or rewrite a line such as "Machine code:".
func SafeText(s string) string {
	clean := true
	for _, r := range s {
		if unsafeRune(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	return strings.Map(func(r rune) rune {
		if unsafeRune(r) {
			return '?'
		}
		return r
	}, s)
}

func unsafeRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

// Suffix is the 7-character fingerprint suffix of a machine ID, or "" when
// fingerprint ("SHA256:<base64>") is too short.
func Suffix(fingerprint string) string {
	if len(fingerprint) <= 7 {
		return ""
	}
	h := fingerprint[7:] // skip "SHA256:"
	if len(h) < 7 {
		return ""
	}
	var b strings.Builder
	for _, ch := range h[:7] {
		if ch == '/' || ch == '\\' || ch == ':' {
			b.WriteByte('_')
		} else {
			b.WriteRune(ch)
		}
	}
	return b.String()
}

// Generate returns the machine ID for customName, hostname and fingerprint:
// "<customName>-<suffix>", or "m-<hostname>-<suffix>" without a name
// ("m-<suffix>" when hostname is "" or "unknown"). A fingerprint too short
// for a suffix falls back to a numeric timestamp suffix.
func Generate(customName, hostname, fingerprint string) string {
	suffix := Suffix(fingerprint)
	if suffix == "" {
		suffix = fmt.Sprintf("%d", time.Now().Unix()%1000000)
	}
	if customName != "" {
		return customName + "-" + suffix
	}
	if hostname == "" || hostname == "unknown" {
		return "m-" + suffix
	}
	return "m-" + hostname + "-" + suffix
}

// SuggestPrefix returns the naming prefix the repo's machines share, for
// prefilling a new machine's name: the first segment of the IDs up to and
// including the first '-', when at least two distinct non-empty IDs all have
// the same one. It returns "" when there are fewer than two such IDs, an ID
// has no '-', the first segments differ, the shared segment is the CLI
// default "m-", or the prefix fails Validate.
//
// Only the first segment is used (not the full longest common prefix), so two
// machines named wvanl-pixel-* suggest "wvanl-", never "wvanl-pixel-".
func SuggestPrefix(ids []string) string {
	seen := map[string]bool{}
	prefix := ""
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		i := strings.IndexByte(id, '-')
		if i <= 0 {
			return ""
		}
		p := id[:i+1]
		if prefix == "" {
			prefix = p
		} else if p != prefix {
			return ""
		}
	}
	if len(seen) < 2 || prefix == "m-" || Validate(prefix) != nil {
		return ""
	}
	return prefix
}

// maxDevice bounds a sanitized device label.
const maxDevice = 32

// SanitizeDevice turns a device's display name ("Pixel 10", "iPhone") into a
// machine-name label: lowercase ASCII letters, digits and single '-' (every
// other run of characters becomes one '-'), no leading or trailing '-', at
// most 32 characters. It may return "".
func SanitizeDevice(raw string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(raw) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := b.String()
	if len(s) > maxDevice {
		s = s[:maxDevice]
	}
	return strings.Trim(s, "-")
}

// SuggestName is the name to prefill for a new device: SuggestPrefix(ids) +
// SanitizeDevice(device) when the repo has a prefix, else the CLI default
// "m-" + SanitizeDevice(device). An empty label becomes "device".
func SuggestName(ids []string, device string) string {
	label := SanitizeDevice(device)
	if label == "" {
		label = "device"
	}
	if p := SuggestPrefix(ids); p != "" {
		return p + label
	}
	return "m-" + label
}
