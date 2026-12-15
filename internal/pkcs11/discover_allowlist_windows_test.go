//go:build pkcs11 && windows

package pkcs11

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/iluxav/nvolt/internal/libtrust"
)

// The registry install-dir fallback: the paths derived from the install
// folders (a fake reader, no registry access).
func TestRegistryCandidatesFrom(t *testing.T) {
	dirs := map[string]string{
		`SOFTWARE\OpenSC Project\OpenSC`:  `C:\OpenSC`,
		`SOFTWARE\Yubico\Yubico PIV Tool`: `C:\Program Files\Yubico\Yubico PIV Tool`,
	}
	got := registryCandidatesFrom(func(k string) (string, bool) { d, ok := dirs[k]; return d, ok })
	for _, want := range []string{`C:\OpenSC\pkcs11\opensc-pkcs11.dll`, `C:\Program Files\Yubico\Yubico PIV Tool\bin\libykcs11.dll`} {
		if !slices.Contains(got, want) {
			t.Errorf("candidates %v lack %s", got, want)
		}
	}
}

// Discovery with the real check: a registry install folder outside the
// allowlist (a C:\OpenSC-style scratch folder under %TEMP%) is shown, not
// offered; System32 and a module next to the binary are offered. Nothing is
// loaded (opening a module is a separate step this test never takes).
func TestDetectModulesWindowsAllowlist(t *testing.T) {
	scratch := filepath.Join(t.TempDir(), "OpenSC-pqvolt-test")
	if err := os.MkdirAll(filepath.Join(scratch, "pkcs11"), 0o700); err != nil {
		t.Fatal(err)
	}
	reg := registryCandidatesFrom(func(k string) (string, bool) {
		return scratch, k == `SOFTWARE\OpenSC Project\OpenSC`
	})
	if err := os.WriteFile(reg[0], []byte("not a dll"), 0o600); err != nil {
		t.Fatal(err)
	}
	sys32, err := windows.KnownFolderPath(windows.FOLDERID_System, 0)
	if err != nil {
		t.Fatal(err)
	}
	k32 := filepath.Join(sys32, "kernel32.dll") // stands in for a module under the allowlist
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("NVOLT_CONFIG", "")
	t.Setenv("PQVOLT_CONFIG", "")
	// The folder the code itself uses (os.Executable can give an 8.3 short path
	// on the runners; BinaryDir resolves the final long path).
	dir := libtrust.BinaryDir()
	if dir == "" {
		t.Fatal("binary dir unknown")
	}
	next := filepath.Join(dir, "pqvolt-test-any-hsm.dll")
	if err := os.WriteFile(next, []byte("not a dll"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(next) })

	s := detectModulesWindows(reg, []string{k32}, binaryDirModuleCandidates())
	t.Logf("offered: %+v", s.mods)
	t.Logf("outside: %v", s.outside)
	if !slices.Equal(s.outside, []string{reg[0]}) {
		t.Errorf("outside = %v, want [%s]", s.outside, reg[0])
	}
	offered := func(p string) bool {
		return slices.ContainsFunc(s.mods, func(m DiscoveredModule) bool { return strings.EqualFold(m.Path, p) })
	}
	if offered(reg[0]) {
		t.Errorf("C:\\OpenSC-style module offered for loading")
	}
	if !offered(k32) {
		t.Errorf("System32 module not offered")
	}
	if !offered(next) {
		t.Errorf("module next to the binary not offered")
	}
	note := OutsideModulesNote(s.outside)
	t.Logf("note: %s", note)
	if !strings.Contains(note, "--pkcs11-module "+reg[0]) && !strings.Contains(note, `--pkcs11-module "`+reg[0]+`"`) {
		t.Errorf("note %q lacks the flag for %s", note, reg[0])
	}
	// The user's explicit pick of the same file is accepted (stored and
	// loaded as given; loading this dummy would then fail).
	if got, err := ResolveModuleArg(reg[0]); err != nil || got != reg[0] {
		t.Errorf("explicit --pkcs11-module %s: %q, %v", reg[0], got, err)
	}
}
