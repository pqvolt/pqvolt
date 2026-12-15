//go:build !windows

package libtrust

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
)

// linuxRoots are the folders an autodetected library may load from on Linux
// (and other Unix systems): ssh-agent's -P default, /usr/lib*/* and
// /usr/local/lib*/*. They cover the multiarch folders such as
// /usr/lib/x86_64-linux-gnu, /usr/lib64, and /lib on a merged-/usr system
// (where /lib resolves to /usr/lib).
var linuxRoots = []string{"/usr/lib*", "/usr/local/lib*"}

// darwinRoots are the folders an autodetected library may load from on
// macOS: Homebrew's lib folders (Apple Silicon /opt/homebrew, Intel
// /usr/local) and /Library (the OpenSC.org installer's /Library/OpenSC).
// Homebrew's lib entries are symbolic links into its Cellar, and Check
// compares the resolved path, so the Cellar folders are listed too.
var darwinRoots = []string{
	"/usr/local/lib", "/usr/local/Cellar",
	"/opt/homebrew/lib", "/opt/homebrew/Cellar",
	"/Library",
}

// TrustedRoots is the fixed allowlist of folders an autodetected library may
// be loaded from on this OS.
func TrustedRoots() []string {
	if runtime.GOOS == "darwin" {
		return darwinRoots
	}
	return linuxRoots
}

// Check reports an error when path (a library), after resolving symbolic
// links, is outside TrustedRoots (the error wraps ErrOutsideTrusted), or when
// it or any directory above it is owned by an account other than root or the
// current user, or is writable by every account.
func Check(path string) error { return CheckUnder(path, TrustedRoots()) }

// CheckUnder is Check with the allowlist given (tests use temporary folders).
func CheckUnder(path string, roots []string) error {
	if IsUNC(path) {
		return fmt.Errorf("%s is a network path", path)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%s is not an absolute path", path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	resolved := make([]string, len(roots))
	for i, r := range roots {
		resolved[i] = resolveRoot(r, filepath.EvalSymlinks)
	}
	if !UnderRoots(real, resolved, false) {
		return outsideError(real, roots)
	}
	var entries []Entry
	for p := real; ; p = filepath.Dir(p) {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("cannot read the owner of %s", p)
		}
		entries = append(entries, Entry{Path: p, Owner: strconv.FormatUint(uint64(sys.Uid), 10), Mode: st.Mode()})
		if parent := filepath.Dir(p); parent == p {
			break
		}
	}
	me := strconv.Itoa(os.Geteuid())
	return checkEntries(entries, func(o string) bool { return o == "0" || o == me })
}
