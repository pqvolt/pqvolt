//go:build !windows

package libtrust

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// Check reports an error when path (a library) or any directory above it,
// after resolving symbolic links, is owned by an account other than root or
// the current user, or is writable by every account.
func Check(path string) error {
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
