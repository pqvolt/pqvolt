package libtrust

// Allowlist checks on a real Windows host (opt-in: NVOLT_TEST_RL21=1, user
// ruling 2026-12-15). Nothing is loaded: Check only resolves paths and reads
// owners. Touches only its own t.TempDir folders and the folder of the test
// binary (one dummy file, removed again).

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRL21AllowlistWindows(t *testing.T) {
	if os.Getenv("NVOLT_TEST_RL21") != "1" {
		t.Skip("set NVOLT_TEST_RL21=1")
	}
	t.Logf("TrustedRoots = %q", TrustedRoots())
	t.Logf("BinaryDir = %q", BinaryDir())
	ok := func(name, p string) {
		t.Helper()
		err := Check(p)
		t.Logf("%s: Check(%s) = %v", name, p, err)
		if err != nil {
			t.Errorf("%s: want accepted", name)
		}
	}
	outside := func(name, p string) {
		t.Helper()
		err := Check(p)
		t.Logf("%s: Check(%s) = %v", name, p, err)
		if !errors.Is(err, ErrOutsideTrusted) {
			t.Errorf("%s: want ErrOutsideTrusted", name)
		}
	}
	refused := func(name, p, want string) {
		t.Helper()
		err := Check(p)
		t.Logf("%s: Check(%s) = %v", name, p, err)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want a refusal containing %q", name, want)
		}
	}

	sys32, err := windows.KnownFolderPath(windows.FOLDERID_System, 0)
	if err != nil {
		t.Fatal(err)
	}
	ok("System32 kernel32.dll", filepath.Join(sys32, "kernel32.dll"))
	ok("System32, other case and slashes", strings.ToUpper(strings.ReplaceAll(filepath.Join(sys32, "kernel32.dll"), `\`, "/")))
	if pf := firstDLL(t, os.Getenv("ProgramFiles")); pf != "" {
		ok("Program Files DLL", pf)
		short := shortName(t, pf)
		if short != "" && short != pf {
			ok("Program Files DLL by 8.3 short name", short)
		}
	} else {
		t.Error("no DLL found under Program Files to test with")
	}
	ok("System32 via ..", filepath.Join(sys32, "drivers", "..", "kernel32.dll"))

	// C:\OpenSC-style folder outside the allowlist (under %TEMP%): shown, not loaded.
	scratch := filepath.Join(t.TempDir(), "OpenSC-pqvolt-test", "pkcs11")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	dummy := filepath.Join(scratch, "opensc-pkcs11.dll")
	if err := os.WriteFile(dummy, []byte("not a dll"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside("OpenSC-style scratch folder", dummy)
	outside("Windows folder (not System32)", filepath.Join(filepath.Dir(sys32), "notepad.exe"))

	// A junction in the scratch folder pointing into System32 resolves to
	// System32 (accepted); the reverse escape needs admin rights to create
	// in an allowlisted folder and is unit-tested with UnderRoots.
	junction := filepath.Join(filepath.Dir(scratch), "sys32-junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, sys32).CombinedOutput(); err != nil {
		t.Logf("mklink /J: %v %s (junction case skipped)", err, out)
	} else {
		t.Cleanup(func() { _ = os.Remove(junction) })
		ok("junction into System32", filepath.Join(junction, "kernel32.dll"))
		outside("junction folder itself is not a library folder", filepath.Join(junction, "..", "pkcs11", "opensc-pkcs11.dll"))
	}

	// A dummy module next to the running (test) binary: accepted.
	if bd := BinaryDir(); bd == "" {
		t.Error("BinaryDir is empty")
	} else {
		next := filepath.Join(bd, "pqvolt-test-dummy-pkcs11.dll")
		if err := os.WriteFile(next, []byte("not a dll"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(next) })
		ok("dummy module next to the binary", next)
		sub := filepath.Join(bd, "sub-pqvolt-test")
		if err := os.Mkdir(sub, 0o700); err == nil {
			t.Cleanup(func() { _ = os.RemoveAll(sub) })
			subf := filepath.Join(sub, "x.dll")
			_ = os.WriteFile(subf, []byte("x"), 0o600)
			outside("subfolder of the binary folder", subf)
		}
	}

	// UNC / network forms: refused before any file access.
	refused("UNC backslash", `\\localhost\C$\Windows\System32\kernel32.dll`, "network path")
	refused("UNC slash", `//localhost/C$/Windows/System32/kernel32.dll`, "network path")
	refused("UNC extended", `\\?\UNC\localhost\C$\Windows\System32\kernel32.dll`, "network path")
}

// The data folder never counts as the binary folder on Windows either.
func TestRL21BinaryDirDataDirWindows(t *testing.T) {
	if os.Getenv("NVOLT_TEST_RL21") != "1" {
		t.Skip("set NVOLT_TEST_RL21=1")
	}
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("NVOLT_CONFIG", "")
	t.Setenv("PQVOLT_CONFIG", "")
	dir := filepath.Join(home, ".nvolt", "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "pqvolt.exe")
	mod := filepath.Join(dir, "m.dll")
	for _, f := range []string{exe, mod} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return exe, nil }
	if bd := BinaryDir(); bd != "" {
		t.Errorf("BinaryDir = %q for a binary in ~/.nvolt, want empty", bd)
	}
	if err := Check(mod); !errors.Is(err, ErrOutsideTrusted) {
		t.Errorf("module next to a binary in ~/.nvolt: %v, want ErrOutsideTrusted", err)
	}
}

func firstDLL(t *testing.T, root string) string {
	t.Helper()
	var found string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".dll") {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func shortName(t *testing.T, p string) string {
	t.Helper()
	u, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	n, err := windows.GetShortPathName(u, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}
