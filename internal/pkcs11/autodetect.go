package pkcs11

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/iluxav/nvolt/internal/libtrust"
)

// cleanModuleKey returns a canonical key for a module path used to dedupe
// DetectModules results: the resolved (symlink-followed) absolute path, so a
// symlink (e.g. /usr/lib/x86_64-linux-gnu/opensc-pkcs11.so) and its target
// (e.g. /usr/lib/x86_64-linux-gnu/pkcs11/opensc-pkcs11.so) collapse to the
// same key instead of listing the same physical module twice. Falls back to
// the cleaned absolute path (or cleaned original path) when the path doesn't
// exist or can't be resolved, so a not-yet-verified candidate still gets a
// stable key.
func cleanModuleKey(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	if abs, err := filepath.Abs(path); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(path)
}

// linuxModuleCandidates lists the common install paths for PKCS#11 provider
// libraries on Linux, covering p11-kit, OpenSC and YubiKey's ykcs11.
var linuxModuleCandidates = []string{
	"/usr/lib/x86_64-linux-gnu/pkcs11/p11-kit-client.so",
	"/usr/lib/x86_64-linux-gnu/opensc-pkcs11.so",
	"/usr/lib/x86_64-linux-gnu/pkcs11/opensc-pkcs11.so",
	"/usr/lib/pkcs11/opensc-pkcs11.so",
	"/usr/local/lib/opensc-pkcs11.so",
	"/usr/lib/x86_64-linux-gnu/pkcs11/ykcs11.so",
	"/usr/local/lib/libykcs11.so",
}

// darwinModuleCandidates lists the common install paths for PKCS#11 provider
// libraries on macOS, covering Homebrew (both Apple Silicon and Intel
// prefixes), the OpenSC.org installer and YubiKey's ykcs11.
var darwinModuleCandidates = []string{
	"/opt/homebrew/lib/opensc-pkcs11.so",
	"/usr/local/lib/opensc-pkcs11.so",
	"/Library/OpenSC/lib/opensc-pkcs11.so",
	"/usr/local/lib/libykcs11.dylib",
	"/opt/homebrew/lib/libykcs11.dylib",
}

// windowsModuleCandidates lists the common install paths for PKCS#11 provider
// libraries on Windows, covering the OpenSC installer and Yubico's PIV tools.
var windowsModuleCandidates = []string{
	`C:\Program Files\OpenSC Project\OpenSC\pkcs11\opensc-pkcs11.dll`,
	`C:\Program Files\Yubico\Yubico PIV Tool\bin\libykcs11.dll`,
	`C:\Program Files\Yubico\YubiKey PIV Manager\ykcs11.dll`,
}

// candidatesForOS returns the module search list for the current GOOS.
func candidatesForOS() []string {
	switch runtime.GOOS {
	case "darwin":
		return darwinModuleCandidates
	case "windows":
		return windowsModuleCandidates
	default:
		return linuxModuleCandidates
	}
}

// defaultModulePathFrom returns the first candidate that exists on disk and
// passes moduleTrusted, or an error: with modules found outside the trusted
// folders it names them and the flag that picks them (they are never loaded
// automatically), else it lists every candidate probed. Split out from
// DefaultModulePath so tests can probe a synthetic candidate list instead of
// the real per-OS paths.
func defaultModulePathFrom(candidates, outside []string) (string, error) {
	var s moduleScan
	for _, path := range candidates {
		if s.add(path, DiscoveredModule{}) {
			return path, nil
		}
	}
	outside = append(outside, s.outside...)
	if len(outside) > 0 {
		return "", fmt.Errorf("no PKCS#11 module found in the trusted folders\n%s", OutsideModulesNote(dedupePaths(outside)))
	}
	return "", fmt.Errorf("no PKCS#11 module found; looked in: %s (pass --pkcs11-module or set NVOLT_PKCS11_MODULE)", strings.Join(candidates, ", "))
}

// dedupePaths drops repeated paths (by resolved path), keeping the order.
func dedupePaths(paths []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, p := range paths {
		if k := cleanModuleKey(p); !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	return out
}

// moduleTrusted is the check an autodetected module must pass before it is
// offered or loaded (libtrust.Check: the fixed system-folder allowlist or the
// running binary's folder, plus the owner and UNC checks); tests replace it.
var moduleTrusted = libtrust.Check

// moduleScan is what one discovery pass found: the modules that may be
// loaded, and the existing candidates outside the trusted folders, which are
// only shown (user ruling 2026-12-15: the user picks them with
// --pkcs11-module).
type moduleScan struct {
	mods    []DiscoveredModule
	outside []string
	seen    map[string]bool
}

// add vets one candidate: missing files are skipped, a file outside the
// trusted folders is remembered in outside, any other refusal (owner, UNC) is
// skipped silently as before, and a trusted file is added once (deduped by
// resolved path). It reports whether the candidate was added.
func (s *moduleScan) add(path string, mod DiscoveredModule) bool {
	if path == "" {
		return false
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return false
	}
	key := cleanModuleKey(path)
	if s.seen == nil {
		s.seen = make(map[string]bool)
	}
	if s.seen[key] {
		return false
	}
	if err := moduleTrusted(path); err != nil {
		if errors.Is(err, libtrust.ErrOutsideTrusted) {
			s.seen[key] = true
			s.outside = append(s.outside, path)
		}
		return false
	}
	s.seen[key] = true
	mod.Path = path
	s.mods = append(s.mods, mod)
	return true
}

// pathModule is the DiscoveredModule for a module found by path.
func pathModule(path, source string) DiscoveredModule {
	return DiscoveredModule{Name: friendlyModuleName(path), Label: filepath.Base(path), Source: source}
}

// binaryDirModuleCandidates lists every shared library directly in the
// running pqvolt binary's folder (libtrust.BinaryDir; user ruling
// 2026-12-15 "any lib in the binary folder"), except libfido2 and the
// libraries Yubico's libfido2 zip ships next to it, which are not PKCS#11
// modules. Empty when the folder is unknown or a pqvolt data folder.
func binaryDirModuleCandidates() []string {
	dir := libtrust.BinaryDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !isModuleFileName(e.Name()) {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

// isModuleFileName reports whether name looks like a shared library that may
// be a PKCS#11 module (.so, .so.N, .dylib, .dll), leaving out the libfido2
// family (fido2, libcbor, zlib, libcrypto, libssl).
func isModuleFileName(name string) bool {
	n := strings.ToLower(name)
	lib := strings.HasSuffix(n, ".so") || strings.Contains(n, ".so.") ||
		strings.HasSuffix(n, ".dylib") || strings.HasSuffix(n, ".dll")
	if !lib {
		return false
	}
	for _, p := range []string{"fido2", "libfido2", "cbor", "libcbor", "zlib", "libz.", "libcrypto", "libssl"} {
		if strings.HasPrefix(n, p) {
			return false
		}
	}
	return true
}

// OutsideModulesNote is the short note for modules found outside the trusted
// folders: where each is and the exact flag that picks it. Empty when there
// are none.
func OutsideModulesNote(outside []string) string {
	var b strings.Builder
	for _, p := range outside {
		fmt.Fprintf(&b, "found %s at %s, outside the trusted folders; to use it pass --pkcs11-module %s (or set NVOLT_PKCS11_MODULE)\n",
			p[strings.LastIndexAny(p, `/\`)+1:], p, quoteArg(p)) // either separator: the same text on every OS
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// quoteArg quotes a path with spaces for copying into a shell command.
func quoteArg(p string) string {
	if strings.ContainsAny(p, " \t'\"") {
		return `"` + p + `"`
	}
	return p
}
