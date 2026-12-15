// Package libtrust decides whether a shared library found by searching may be
// loaded (review L21, user ruling 2026-12-15 "option 1"). Autodetected
// PKCS#11 modules and libfido2 are loaded only from a short fixed allowlist of
// system folders that only administrators can write by default
// (TrustedRoots), compared on the final path after every symbolic link,
// junction and short name is resolved. On top of that, the library and every
// directory above it must be owned by root (SYSTEM, Administrators or
// TrustedInstaller on Windows) or by the current user, and a UNC or network
// path is refused (OpenSSH StrictModes style).
//
// A library found anywhere else is never loaded automatically: callers only
// show where it is, so the user can pick it explicitly. Paths the user names
// explicitly (--pkcs11-module, NVOLT_PKCS11_MODULE, LIBFIDO2_PATH) are the
// user's own decision and are not checked here.
package libtrust

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
)

// ErrOutsideTrusted is wrapped by Check when the library resolves to a path
// outside TrustedRoots: it was found, but it is not loaded unless the user
// picks it explicitly.
var ErrOutsideTrusted = errors.New("outside the trusted system folders")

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

// UnderRoots reports whether the absolute path p lies strictly below one of
// roots. Both are cleaned first, so ".." cannot climb out. A root whose last
// element ends in "*" matches every directory with that prefix (ssh-agent -P
// style: "/usr/lib*" covers /usr/lib, /usr/lib64 and so
// /usr/lib/x86_64-linux-gnu). windows selects Windows rules: either
// separator, a drive letter is required, case is ignored. p must already be
// the final, resolved path (Check resolves it); UnderRoots does not touch the
// disk.
func UnderRoots(p string, roots []string, windows bool) bool {
	np, ok := normAbs(p, windows)
	if !ok {
		return false
	}
	for _, r := range roots {
		nr, ok := normAbs(r, windows)
		if !ok || nr == "/" {
			continue // never a whole drive or the file system root
		}
		dir, last := path.Split(nr)
		rest, ok := strings.CutPrefix(np, dir)
		if !ok {
			continue
		}
		first, tail, found := strings.Cut(rest, "/")
		if !found || tail == "" {
			continue // the root itself, or not below it
		}
		if prefix, glob := strings.CutSuffix(last, "*"); glob {
			if prefix != "" && strings.HasPrefix(first, prefix) {
				return true
			}
		} else if first == last {
			return true
		}
	}
	return false
}

// normAbs cleans an absolute path to slash form (lower-cased
// "c:/program files/x" on Windows), or reports false for anything that is
// not a plain local absolute path (relative, UNC, the \\?\ forms).
func normAbs(p string, windows bool) (string, bool) {
	if windows {
		p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
		if len(p) < 3 || p[0] < 'a' || p[0] > 'z' || p[1] != ':' || p[2] != '/' {
			return "", false
		}
		c := path.Clean(p)
		if !strings.HasPrefix(c, p[:3]) {
			return "", false // ".." climbed over the drive letter
		}
		return c, true
	}
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return "", false
	}
	return path.Clean(p), true
}

// resolveRoot resolves a root folder with eval (symbolic links, junctions,
// short names) so it compares like the resolved library path; a last element
// ending in "*" is kept as is and only its parent is resolved. A root that
// cannot be resolved (a missing folder) is kept cleaned.
func resolveRoot(r string, eval func(string) (string, error)) string {
	dir, last := r, ""
	if strings.HasSuffix(r, "*") {
		dir, last = filepath.Dir(r), filepath.Base(r)
	}
	if d, err := eval(dir); err == nil {
		dir = d
	}
	if last != "" {
		return filepath.Join(dir, last)
	}
	return filepath.Clean(dir)
}

// outsideError is the Check error for a library outside the roots.
func outsideError(real string, roots []string) error {
	return fmt.Errorf("%s is %w (%s)", real, ErrOutsideTrusted, strings.Join(roots, ", "))
}

// checkEntries is the platform-independent ownership policy. trusted reports
// whether an owner id may own a library or a directory on its path. Every
// entry must be owned by a trusted owner; on Unix none may be writable by
// "other" (a sticky directory such as /tmp is tolerated: only the owner can
// replace entries). Group write is accepted: Homebrew's default is
// group-writable by admin.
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
