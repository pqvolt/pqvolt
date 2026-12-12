package otp

import "testing"

// The parsers take untrusted input (pasted text, scanned QR codes, files):
// they must never panic.
func FuzzParsers(f *testing.F) {
	f.Add("otpauth://totp/GitHub:alice?secret=GEZDGNBVGY3TQOJQ&issuer=GitHub")
	f.Add("otpauth-migration://offline?data=CjEKCkhlbGxvId6tvu8SGEV4YW1wbGU6YWxpY2VAZXhhbXBsZS5jb20aB0V4YW1wbGUgASgBMAI%3D")
	f.Add(`{"version":1,"header":{"slots":null,"params":null},"db":{"version":2,"entries":[]}}`)
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = Parse(s)
		_, _ = ParseMigrationURI(s)
		_, _ = DecodeMigrationPayload([]byte(s))
		_, _ = ParseAegis([]byte(s))
	})
}
