package pkcs11

import (
	"fmt"
	"path/filepath"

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
