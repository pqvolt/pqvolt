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

// windowsRules selects UnderRoots' Windows rules on this OS.
const windowsRules = false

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

// TrustedRoots is the fixed allowlist of system folders an autodetected
// library may be loaded from on this OS (the running binary's own folder is
// allowed besides these, see BinaryDir).
func TrustedRoots() []string {
	if runtime.GOOS == "darwin" {
		return darwinRoots
	}
	return linuxRoots
}

// resolvePath is p with every symbolic link resolved.
func resolvePath(p string) (string, error) { return filepath.EvalSymlinks(p) }

// checkOwners refuses real (a resolved library path) when it or a directory
// above it is owned by an account other than root or the current user, or is
// writable by every account.
func checkOwners(real string) error {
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
