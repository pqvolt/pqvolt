package iconpack

import (
	"unicode"
	"unicode/utf8"

	"github.com/iluxav/nvolt/pkg/core/otp"
)

// Source says where an OTP entry's icon came from (Resolve).
type Source string

// The icon sources, in the order Resolve tries them.
const (
	// SourceImage: the entry's own image (image=, an inline PNG).
	SourceImage Source = "image"
	// SourceIcon: the entry's icon= reference ("<pack uuid>/<filename>" or an issuer).
	SourceIcon Source = "icon"
	// SourceIssuer: the first installed pack whose icon matches the entry's issuer.
	SourceIssuer Source = "issuer"
	// SourceLetter: no icon: draw Letter on a coloured circle.
	SourceLetter Source = "letter"
)

// Resolved is the icon to show for an OTP entry.
type Resolved struct {
	Source Source
	// PNG is the image to show (nil for SourceLetter). For SourceImage it
	// is the entry's own PNG as stored (at most 128 x 128 px); for the pack
	// sources it is size x size.
	PNG []byte
	// Letter is the first letter of the issuer (else the account), upper
	// case, "?" when there is none. Set for every source, so a caller whose
	// platform decoder fails can still fall back to it.
	Letter string
}

// NewLibrary builds the pack list in the ledger's order: the packs stored as
// secrets in the environment first, then the downloaded or imported ones.
// When the same pack (uuid) is in both, the newer version is kept at the
// first one's place (Library.Add); an older duplicate is left out.
func NewLibrary(vault, downloaded []*Pack) *Library {
	l := &Library{}
	for _, p := range append(append([]*Pack(nil), vault...), downloaded...) {
		if p != nil {
			_ = l.Add(p) // only ErrOlderVersion: the newer copy stays
		}
	}
	return l
}

// Resolve picks the icon of an OTP entry (ledger, custom icons per OTP
// entry): own image (image=) > icon= reference > the first pack in lib
// (see NewLibrary for the order) whose icon matches the issuer > letter.
// A step that gives nothing (no such pack or icon, an icon that cannot be
// rendered) falls through to the next. lib may be nil (no packs). size is
// the PNG size of pack icons (MinSize..MaxSize).
func Resolve(lib *Library, k *otp.Key, size int) Resolved {
	if k == nil {
		return Resolved{Source: SourceLetter, Letter: "?"}
	}
	r := Resolved{Source: SourceLetter, Letter: letter(k.Issuer, k.Account)}
	if len(k.Image) > 0 && otp.CheckImage(k.Image) == nil {
		r.Source, r.PNG = SourceImage, k.Image
		return r
	}
	if lib == nil {
		return r
	}
	if k.Icon != "" {
		if b, err := lib.PNG(k.Icon, size); err == nil {
			r.Source, r.PNG = SourceIcon, b
			return r
		}
	}
	if k.Issuer != "" {
		if b, err := lib.PNG(k.Issuer, size); err == nil {
			r.Source, r.PNG = SourceIssuer, b
			return r
		}
	}
	return r
}

// letter is the first letter or digit of issuer, else of account, upper case.
func letter(issuer, account string) string {
	for _, s := range []string{issuer, account} {
		for len(s) > 0 {
			r, n := utf8.DecodeRuneInString(s)
			s = s[n:]
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return string(unicode.ToUpper(r))
			}
		}
	}
	return "?"
}
