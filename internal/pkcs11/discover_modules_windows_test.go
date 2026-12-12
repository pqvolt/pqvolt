//go:build pkcs11 && windows

package pkcs11

import "testing"

func TestLooksLikePathRefusesUNC(t *testing.T) {
	for v, want := range map[string]bool{
		`C:\Program Files\OpenSC Project\OpenSC`: true,
		`D:/tools/opensc`:                        true,
		`\\host\share\opensc`:                    false,
		`//host/share/opensc`:                    false,
		`opensc`:                                 false,
		``:                                       false,
	} {
		if got := looksLikePath(v); got != want {
			t.Errorf("looksLikePath(%q) = %v, want %v", v, got, want)
		}
	}
}
