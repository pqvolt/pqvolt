//go:build windows

package libtrust

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// trustedInstaller is the NT SERVICE\TrustedInstaller SID, owner of the
// Windows system folders.
const trustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

// TrustedRoots is the fixed allowlist of folders an autodetected library may
// be loaded from on Windows: Program Files, Program Files (x86) and System32,
// as the known-folder API reports them (not the environment variables, which
// any process can set). A folder the API cannot report is left out.
func TrustedRoots() []string {
	var out []string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_System} {
		if p, err := windows.KnownFolderPath(id, 0); err == nil && p != "" {
			out = append(out, p)
		}
	}
	return out
}

// finalPath is the path Windows itself resolves p to (GetFinalPathNameByHandle):
// every symbolic link, junction and mount point followed, 8.3 short names
// expanded. A network location comes back in UNC form.
func finalPath(p string) (string, error) {
	u, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(u, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", fmt.Errorf("%s: %w", p, err)
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // VOLUME_NAME_DOS
		if err != nil {
			return "", fmt.Errorf("%s: %w", p, err)
		}
		if int(n) < len(buf) {
			s := windows.UTF16ToString(buf[:n])
			if rest, ok := strings.CutPrefix(s, `\\?\UNC\`); ok {
				return `\\` + rest, nil
			}
			return strings.TrimPrefix(s, `\\?\`), nil
		}
		buf = make([]uint16, n+1)
	}
}

// Check reports an error for a UNC path, a path on a network drive, a
// library whose final path is outside TrustedRoots (the error wraps
// ErrOutsideTrusted), or a library (or a directory above it) whose owner is
// not SYSTEM, Administrators, TrustedInstaller or the current user.
// Directory write permissions (the DACL) are not inspected: the allowlisted
// folders are writable by administrators only by default.
func Check(path string) error { return CheckUnder(path, TrustedRoots()) }

// CheckUnder is Check with the allowlist given (tests use temporary folders).
func CheckUnder(path string, roots []string) error {
	if IsUNC(path) {
		return fmt.Errorf("%s is a network path", path)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%s is not an absolute path", path)
	}
	real, err := finalPath(path)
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
	resolved := make([]string, len(roots))
	for i, r := range roots {
		resolved[i] = resolveRoot(r, finalPath)
	}
	if !UnderRoots(real, resolved, true) {
		return outsideError(real, roots)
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
