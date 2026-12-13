// Package libtrust decides whether a shared library found in a well-known
// search location may be loaded (review L21). A library in a directory that
// another account owns or can write to lets that account run code as the
// user, so autodetected PKCS#11 modules and libfido2 are loaded only from
// locations owned by root (or Administrators on Windows) or by the current
// user, and never through a UNC path.
//
// Paths the user names explicitly (--pkcs11-module, NVOLT_PKCS11_MODULE,
// LIBFIDO2_PATH) are the user's own decision and are not checked here.
package libtrust

import (
	"fmt"
	"io/fs"
	"strings"
)

// Entry is what Check needs to know about one path component (the library
// file and each directory above it).
type Entry struct {
	Path  string
	Owner string // platform owner id: a numeric uid on Unix, a SID string on Windows
	Mode  fs.FileMode
}

// IsUNC reports whether p is a UNC or other network path (\\host\share, //host/share).
// The extended-length local form \\?\C:\ is not a network path.
func IsUNC(p string) bool {
	if !(strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")) {
		return false
	}
	rest := p[2:]
	if strings.HasPrefix(rest, `?\`) || strings.HasPrefix(rest, "?/") || strings.HasPrefix(rest, `.\`) || strings.HasPrefix(rest, "./") {
		// \\?\C:\... and \\.\... are local; \\?\UNC\host\share is not.
		return strings.HasPrefix(strings.ToUpper(rest[2:]), `UNC\`) || strings.HasPrefix(strings.ToUpper(rest[2:]), "UNC/")
	}
	return true
}

// checkEntries is the platform-independent policy. trusted reports whether an
// owner id may own a library or a directory on its path. Every entry must be
// owned by a trusted owner; on Unix none may be writable by "other" (a sticky
// directory such as /tmp is tolerated: only the owner can replace entries).
// Group write is accepted: Homebrew's default is group-writable by admin.
func checkEntries(entries []Entry, trusted func(owner string) bool) error {
	for _, e := range entries {
		if !trusted(e.Owner) {
			return fmt.Errorf("%s is owned by another account (owner %s): refusing to load a library from it", e.Path, e.Owner)
		}
		if e.Mode&0o002 != 0 && !(e.Mode.IsDir() && e.Mode&fs.ModeSticky != 0) {
			return fmt.Errorf("%s is writable by every account: refusing to load a library from it", e.Path)
		}
	}
	return nil
}
