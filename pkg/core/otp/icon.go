package otp

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"unicode/utf8"
)

// Custom icons per OTP entry (ledger 2026-12-11, "custom icons per OTP
// entry"): two extra query parameters in the stored otpauth:// URI, which
// other apps ignore.
//
//   - icon=<pack uuid>/<filename> or an issuer name: pick an icon from an
//     installed icon pack.
//   - image=data:image/png;base64,<PNG>: the entry's own image, inline PNG
//     only, at most MaxImageBytes and MaxImageSide x MaxImageSide pixels.
//
// An image= value that is not a data: URI (FreeOTP stores an image URL
// there) is never fetched and never stored: Parse drops it and
// UnknownParams reports it. A data: value that is not a PNG within the caps
// is refused.
//
// Reveal and pull show the full URI (Key.URI); Show as QR and the
// otpauth-migration export leave both out (Key.ShareURI, BuildMigration).
const (
	// MaxImageBytes: decoded PNG bytes of an image= value (ledger: ~16 KB).
	MaxImageBytes = 16 << 10
	// MaxImageSide: width and height of an image= PNG (ledger: 128 px).
	MaxImageSide = 128
	// MaxIconBytes: an icon= reference ("<uuid>/<filename>" or an issuer).
	MaxIconBytes = 512
	// imagePrefix is the only accepted form of an image= value.
	imagePrefix = "data:image/png;base64,"
)

// pngSignature starts every PNG file.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// CheckImage checks an entry's own image: a PNG of at most MaxImageBytes
// and MaxImageSide pixels per side. The size and the header's pixel size are
// checked before the image is decoded.
func CheckImage(b []byte) error {
	if len(b) == 0 {
		return invalid("empty image")
	}
	if len(b) > MaxImageBytes {
		return invalid("the image is larger than %d KB (scale it to %d x %d px)", MaxImageBytes>>10, MaxImageSide, MaxImageSide)
	}
	if !bytes.HasPrefix(b, pngSignature) {
		return invalid("the image is not a PNG")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return invalid("the image is not a valid PNG")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageSide || cfg.Height > MaxImageSide {
		return invalid("the image is %d x %d px; at most %d x %d px", cfg.Width, cfg.Height, MaxImageSide, MaxImageSide)
	}
	if _, err := png.Decode(bytes.NewReader(b)); err != nil {
		return invalid("the image is not a valid PNG")
	}
	return nil
}

// CheckIcon checks an icon= reference: text of at most MaxIconBytes, no
// control characters, not a URL.
func CheckIcon(s string) error {
	if s == "" {
		return invalid("empty icon reference")
	}
	if len(s) > MaxIconBytes || !utf8.ValidString(s) {
		return invalid("icon reference too long or not text")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return invalid("icon reference contains control characters")
		}
	}
	if strings.Contains(s, "://") {
		return invalid("icon= names an icon of an installed icon pack (<pack uuid>/<filename> or an issuer), never a URL")
	}
	return nil
}

// isImageData reports whether an image= value is a data: URI (anything else,
// such as a FreeOTP image URL, is dropped).
func isImageData(v string) bool {
	return len(v) >= 5 && strings.EqualFold(v[:5], "data:")
}

// parseImageData decodes and checks an image= data: URI. Only
// "data:image/png;base64," is accepted; the encoded length is checked
// before decoding.
func parseImageData(v string) ([]byte, error) {
	b64, ok := strings.CutPrefix(v, imagePrefix)
	if !ok {
		return nil, invalid("image= must be an inline PNG (data:image/png;base64,...)")
	}
	if len(b64) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
		return nil, invalid("the image is larger than %d KB (scale it to %d x %d px)", MaxImageBytes>>10, MaxImageSide, MaxImageSide)
	}
	b, err := base64.StdEncoding.Strict().DecodeString(b64)
	if err != nil {
		return nil, invalid("image= is not valid base64")
	}
	if err := CheckImage(b); err != nil {
		return nil, err
	}
	return b, nil
}

// ImageData is the image= value of a PNG: "data:image/png;base64,...".
func ImageData(b []byte) string {
	return imagePrefix + base64.StdEncoding.EncodeToString(b)
}
