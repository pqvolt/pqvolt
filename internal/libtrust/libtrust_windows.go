//go:build windows

package libtrust

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// trustedInstaller is the NT SERVICE\TrustedInstaller SID, owner of the
// Windows system folders.
const trustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

// Check reports an error for a UNC path, a path on a network drive, or a
// library (or a directory above it) whose owner is not SYSTEM, Administrators,
// TrustedInstaller or the current user. Directory write permissions (the DACL)
// are not inspected: Program Files and the other install roots are writable
// by administrators only by default.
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
	if IsUNC(real) {
		return fmt.Errorf("%s resolves to a network path", real)
	}
	if vol := filepath.VolumeName(real); vol != "" {
		if p, err := windows.UTF16PtrFromString(vol + `\`); err == nil && windows.GetDriveType(p) == windows.DRIVE_REMOTE {
			return fmt.Errorf("%s is on a network drive", real)
		}
	}
	trusted := map[string]bool{trustedInstaller: true}
	for _, id := range []windows.WELL_KNOWN_SID_TYPE{windows.WinLocalSystemSid, windows.WinBuiltinAdministratorsSid} {
		sid, err := windows.CreateWellKnownSid(id)
		if err != nil {
			return err
		}
		trusted[sid.String()] = true
	}
	tok := windows.GetCurrentProcessToken()
	if u, err := tok.GetTokenUser(); err == nil {
		trusted[u.User.Sid.String()] = true
	}
	var entries []Entry
	for p := real; ; p = filepath.Dir(p) {
		sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		owner, _, err := sd.Owner()
		if err != nil || owner == nil {
			return fmt.Errorf("cannot read the owner of %s", p)
		}
		entries = append(entries, Entry{Path: p, Owner: owner.String()})
		if parent := filepath.Dir(p); parent == p {
			break
		}
	}
	return checkEntries(entries, func(o string) bool { return trusted[o] })
}
