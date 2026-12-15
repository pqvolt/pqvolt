package pkcs11

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iluxav/nvolt/internal/libtrust"
)

// CheckModulePath refuses a PKCS#11 module path that the dynamic loader would
// search for rather than load from one named place (review L20): a bare name
// ("opensc-pkcs11.so") or a relative path makes dlopen and LoadLibraryEx look
// in the current directory (macOS, Windows), so running pqvolt inside a cloned
// repository could load a planted library. Network (UNC) paths are refused
// too. The "embedded" sentinel is not a path and is accepted.
func CheckModulePath(path string) error {
	if path == embeddedModuleSentinel {
		return nil
	}
	if path == "" {
		return fmt.Errorf("PKCS#11 module path is empty")
	}
	if libtrust.IsUNC(path) {
		return fmt.Errorf("PKCS#11 module %q is a network path: copy the module to a local folder and give its absolute path", path)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("PKCS#11 module %q must be an absolute path: a bare or relative name would be searched for in the current directory (for example /opt/homebrew/lib/opensc-pkcs11.so)", path)
	}
	return nil
}

// moduleCandidates lists the autodetected module paths (already checked for
// ownership, libtrust). Set by the loader builds; nil where no loader is
// compiled in.
var moduleCandidates func() []string

// moduleOutside lists the modules found outside the trusted folders (shown,
// never loaded by a bare name). Set by the loader builds like moduleCandidates.
var moduleOutside func() []string

// ResolveModuleArg turns what a user typed for a PKCS#11 module (--pkcs11-module,
// NVOLT_PKCS11_MODULE) into the absolute path pqvolt stores in this machine's
// local config and loads from (ruling 2026-12-12, review L20). It runs once,
// at enrollment, so a later change of directory or a planted file changes
// nothing:
//   - "embedded" stays as it is (the built-in module);
//   - an absolute path must exist;
//   - a relative path (anything with a separator, or a drive letter) is made
//     absolute against the current directory and must exist;
//   - a bare name ("opensc-pkcs11.so") is looked up by file name among the
//     autodetected modules (only the trusted folders: the system-folder
//     allowlist and the pqvolt binary's folder, libtrust); a match found
//     elsewhere is only named in the error, with the full path to pass; the
//     current directory is never searched;
//   - a network (UNC) path is refused.
func ResolveModuleArg(arg string) (string, error) {
	if arg == embeddedModuleSentinel {
		return arg, nil
	}
	if arg == "" {
		return "", fmt.Errorf("PKCS#11 module path is empty")
	}
	if libtrust.IsUNC(arg) {
		return "", fmt.Errorf("PKCS#11 module %q is a network path: copy the module to a local folder and give its path", arg)
	}
	isBare := !strings.ContainsAny(arg, `/`+string(filepath.Separator)) && filepath.VolumeName(arg) == ""
	if !isBare {
		abs, err := filepath.Abs(arg) // joins the current directory for a relative path, cleans both
		if err != nil {
			return "", fmt.Errorf("PKCS#11 module %q: %w", arg, err)
		}
		if libtrust.IsUNC(abs) {
			return "", fmt.Errorf("PKCS#11 module %q is a network path: copy the module to a local folder and give its path", arg)
		}
		st, err := os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("PKCS#11 module %q (%s): %w", arg, abs, err)
		}
		if st.IsDir() {
			return "", fmt.Errorf("PKCS#11 module %q (%s) is a folder, not a library", arg, abs)
		}
		return abs, nil
	}
	if moduleCandidates != nil {
		for _, p := range moduleCandidates() {
			if strings.EqualFold(filepath.Base(p), arg) {
				return p, nil
			}
		}
	}
	if moduleOutside != nil {
		var found []string
		for _, p := range moduleOutside() {
			if strings.EqualFold(filepath.Base(p), arg) {
				found = append(found, p)
			}
		}
		if len(found) > 0 {
			return "", fmt.Errorf("PKCS#11 module %q is not in the trusted folders\n%s", arg, OutsideModulesNote(found))
		}
	}
	return "", fmt.Errorf("PKCS#11 module %q not found in the trusted module folders (or its folder is owned by another account): give its full path, for example --pkcs11-module /opt/homebrew/lib/opensc-pkcs11.so", arg)
}

// ResolveStoredModule is the loading-side counterpart of ResolveModuleArg for
// a module value read from this machine's local config. A bare name (a config
// written before pqvolt stored absolute paths) is resolved like at enrollment;
// an absolute path or "embedded" is returned as is; a stored relative path is
// an error: it must never be re-read against whatever the current directory is.
func ResolveStoredModule(module string) (string, error) {
	if module == "" || module == embeddedModuleSentinel {
		return module, nil
	}
	if filepath.VolumeName(module) == "" && !strings.ContainsAny(module, `/`+string(filepath.Separator)) {
		return ResolveModuleArg(module)
	}
	if err := CheckModulePath(module); err != nil {
		return "", err
	}
	return module, nil
}
