//go:build pkcs11 || tpm_static

package pkcs11

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/internal/libtrust"
)

// TestResolveModulePathFlagPrecedence asserts an explicit --module flag value
// wins over NVOLT_PKCS11_MODULE, even when the env var is also set.
func TestResolveModulePathFlagPrecedence(t *testing.T) {
	dir := t.TempDir()
	flagMod, envMod := filepath.Join(dir, "flag.so"), filepath.Join(dir, "env.so")
	for _, f := range []string{flagMod, envMod} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("NVOLT_PKCS11_MODULE", envMod)

	got, err := ResolveModulePath(flagMod)
	if err != nil {
		t.Fatalf("ResolveModulePath: %v", err)
	}
	if got != flagMod {
		t.Fatalf("got %q, want flag value %q", got, flagMod)
	}
}

// TestResolveModulePathEnvFallback asserts NVOLT_PKCS11_MODULE is used when
// no --module flag value is given.
func TestResolveModulePathEnvFallback(t *testing.T) {
	envMod := filepath.Join(t.TempDir(), "env.so")
	if err := os.WriteFile(envMod, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NVOLT_PKCS11_MODULE", envMod)

	got, err := ResolveModulePath("")
	if err != nil {
		t.Fatalf("ResolveModulePath: %v", err)
	}
	if got != envMod {
		t.Fatalf("got %q, want env value %q", got, envMod)
	}
}

// TestResolveModulePathAutodetectFallback asserts that with neither a flag
// value nor the env var set, resolution falls through to DefaultModulePath
// (i.e. either a real module is found, or the "no module found" error is
// returned - never a value pulled out of thin air).
func TestResolveModulePathAutodetectFallback(t *testing.T) {
	t.Setenv("NVOLT_PKCS11_MODULE", "")

	got, err := ResolveModulePath("")
	if err != nil {
		if !strings.Contains(err.Error(), "no PKCS#11 module found") {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	if got == "" {
		t.Fatal("expected a non-empty module path when err is nil")
	}
}

// TestDefaultModulePathFromFound asserts a candidate list containing a path
// that exists on disk resolves to that path.
func TestDefaultModulePathFromFound(t *testing.T) {
	dir := t.TempDir()
	modulePath := filepath.Join(dir, "fake-pkcs11.so")
	if err := os.WriteFile(modulePath, []byte("not a real module"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	candidates := []string{
		filepath.Join(dir, "does-not-exist.so"),
		modulePath,
	}

	trustDirs(t, dir)
	got, err := defaultModulePathFrom(candidates, nil)
	if err != nil {
		t.Fatalf("defaultModulePathFrom: %v", err)
	}
	if got != modulePath {
		t.Fatalf("got %q, want %q", got, modulePath)
	}
}

// trustDirs makes moduleTrusted treat dirs as the trusted folders (with the
// real owner checks) for the rest of the test.
func trustDirs(t *testing.T, dirs ...string) {
	t.Helper()
	old := moduleTrusted
	t.Cleanup(func() { moduleTrusted = old })
	moduleTrusted = func(p string) error { return libtrust.CheckUnder(p, dirs) }
}

// A candidate outside the trusted folders is never returned: the error names
// it and the exact flag that picks it (user ruling 2026-12-15).
func TestDefaultModulePathFromOutsideShownNotLoaded(t *testing.T) {
	trusted, other := t.TempDir(), filepath.Join(t.TempDir(), "OpenSC", "pkcs11")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(other, "opensc-pkcs11.so")
	if err := os.WriteFile(mod, []byte("not a real module"), 0o644); err != nil {
		t.Fatal(err)
	}
	trustDirs(t, trusted)
	got, err := defaultModulePathFrom([]string{filepath.Join(trusted, "missing.so"), mod}, nil)
	if err == nil {
		t.Fatalf("module outside the trusted folders returned for loading: %q", got)
	}
	for _, want := range []string{"no PKCS#11 module found", "found opensc-pkcs11.so at " + mod, "outside the trusted folders", "--pkcs11-module " + mod, "NVOLT_PKCS11_MODULE"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	// Outside candidates from discovery are named the same way, once.
	_, err = defaultModulePathFrom(nil, []string{mod, mod})
	if err == nil || strings.Count(err.Error(), "found opensc-pkcs11.so") != 1 {
		t.Fatalf("err = %v, want the outside module named once", err)
	}
}

func TestOutsideModulesNoteQuotes(t *testing.T) {
	n := OutsideModulesNote([]string{`C:\Program Data\OpenSC\opensc-pkcs11.dll`})
	if !strings.Contains(n, `--pkcs11-module "C:\Program Data\OpenSC\opensc-pkcs11.dll"`) {
		t.Fatalf("note = %q, want the path quoted", n)
	}
	if OutsideModulesNote(nil) != "" {
		t.Fatal("note for nothing found is not empty")
	}
}

func TestIsModuleFileName(t *testing.T) {
	for n, want := range map[string]bool{
		"opensc-pkcs11.so": true, "libykcs11.so.2": true, "libykcs11.dylib": true, "OpenSC-PKCS11.DLL": true,
		"my-hsm.dll": true, "pqvolt": false, "pqvolt.exe": false, "README.md": false,
		"fido2.dll": false, "libfido2.so.1": false, "libfido2.1.dylib": false, "cbor.dll": false,
		"zlib1.dll": false, "libcrypto-3-x64.dll": false,
	} {
		if got := isModuleFileName(n); got != want {
			t.Errorf("isModuleFileName(%q) = %v, want %v", n, got, want)
		}
	}
}

// TestDefaultModulePathFromNotFound asserts an empty (or all-missing)
// candidate list returns a deterministic "not found" error listing the
// candidates that were checked.
func TestDefaultModulePathFromNotFound(t *testing.T) {
	_, err := defaultModulePathFrom(nil, nil)
	if err == nil {
		t.Fatal("expected an error for an empty candidate list")
	}
	if !strings.Contains(err.Error(), "no PKCS#11 module found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestCleanModuleKeyResolvesSymlinks asserts a symlink and its target collapse
// to the same dedupe key, so DetectModules doesn't list the same physical
// PKCS#11 module twice just because one common-path candidate happens to be a
// symlink to another (e.g. opensc-pkcs11.so symlinked into pkcs11/).
func TestCleanModuleKeyResolvesSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real-pkcs11.so")
	if err := os.WriteFile(target, []byte("not a real module"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	link := filepath.Join(dir, "symlink-pkcs11.so")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			// Needs SeCreateSymbolicLinkPrivilege (admin or Developer Mode).
			t.Skipf("Symlink: %v", err)
		}
		t.Fatalf("Symlink: %v", err)
	}

	targetKey := cleanModuleKey(target)
	linkKey := cleanModuleKey(link)
	if targetKey != linkKey {
		t.Fatalf("cleanModuleKey(target) = %q, cleanModuleKey(link) = %q, want equal", targetKey, linkKey)
	}
}

// TestCleanModuleKeyFallsBackWhenPathMissing asserts a nonexistent path (which
// EvalSymlinks cannot resolve) still gets a stable, non-empty key via the
// filepath.Abs/Clean fallback rather than an error or empty string.
func TestCleanModuleKeyFallsBackWhenPathMissing(t *testing.T) {
	key := cleanModuleKey("/definitely/does/not/exist/pkcs11.so")
	if key == "" {
		t.Fatal("expected a non-empty fallback key for a nonexistent path")
	}
}

// TestDefaultModulePathCandidatesForOS asserts every supported GOOS has a
// non-empty candidate list wired up (guards against a typo dropping an OS's
// list entirely).
func TestDefaultModulePathCandidatesForOS(t *testing.T) {
	if len(linuxModuleCandidates) == 0 {
		t.Error("linuxModuleCandidates is empty")
	}
	if len(darwinModuleCandidates) == 0 {
		t.Error("darwinModuleCandidates is empty")
	}
	if len(windowsModuleCandidates) == 0 {
		t.Error("windowsModuleCandidates is empty")
	}
}
