// Package projectname holds the CLI's project-name rule (`pqvolt push -p`,
// project detection), shared with the apps' "New project".
package projectname

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/iluxav/nvolt/pkg/core/machineid"
)

// MaxNameLen bounds an environment or project name (a directory name in git).
const MaxNameLen = 64

// machinesDir is the org vault's machine directory, never a project name.
const machinesDir = "machines"

// validDirName is the rule both ValidateEnvironment and ValidateProject
// share: the name becomes a directory name in the vault on every platform.
// Refused: empty, longer than 64 bytes, invalid UTF-8, spaces at either end,
// a leading '.' (also "." and ".."), '/', '\\', ':' (NTFS streams), control
// characters, a trailing '.', a Windows reserved device name. The errors
// never repeat the name (it is untrusted input).
func validDirName(art, what, name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%s %s name is required", art, what)
	case len(name) > MaxNameLen:
		return fmt.Errorf("%s %s name has at most %d characters", art, what, MaxNameLen)
	case !utf8.ValidString(name):
		return fmt.Errorf("the %s name is not valid text", what)
	case strings.TrimSpace(name) != name:
		return fmt.Errorf("%s %s name cannot start or end with a space", art, what)
	case strings.HasPrefix(name, "."):
		return fmt.Errorf("%s %s name cannot start with '.'", art, what)
	case strings.HasSuffix(name, "."):
		return fmt.Errorf("%s %s name cannot end with '.'", art, what)
	case strings.ContainsAny(name, `/\:`):
		return fmt.Errorf("%s %s name cannot contain '/', '\\' or ':'", art, what)
	case machineid.IsWindowsReserved(name):
		return fmt.Errorf("%s %s name cannot be a Windows reserved device name (CON, PRN, AUX, NUL, COM1-9, LPT1-9)", art, what)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s %s name cannot contain control characters", art, what)
		}
	}
	return nil
}

// ValidateEnvironment checks an environment name (CLI -e, the apps' new
// environment).
func ValidateEnvironment(name string) error {
	return validDirName("an", "environment", name)
}

// ValidateProject checks a project name given with `-p` (an org vault's
// project directory). Names the CLI itself derives (Sanitize) always pass,
// except "machines", which is the machine directory.
func ValidateProject(name string) error {
	if err := validDirName("a", "project", name); err != nil {
		return err
	}
	if strings.EqualFold(name, machinesDir) {
		return errors.New("a project name cannot be \"machines\" (the machine directory)")
	}
	return nil
}

// Sanitize cleans a project name as the CLI does: trimmed, every character
// other than ASCII letters, digits, '-' and '_' becomes '-', runs of '-'
// collapse, leading and trailing '-' are dropped, then lowercased. The result
// may be "".
func Sanitize(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, name)
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	name = strings.Trim(name, "-")
	return strings.ToLower(name)
}
