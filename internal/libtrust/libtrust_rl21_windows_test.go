package libtrust

// R-L21 / B9 verification on a real Windows host (opt-in: NVOLT_TEST_RL21=1).
// Touches only its own t.TempDir (icacls grants on that folder). A path owned
// by another account is machine-specific, so it comes from
// NVOLT_RL21_FOREIGN (skipped when unset).

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRL21WindowsCheck(t *testing.T) {
	if os.Getenv("NVOLT_TEST_RL21") != "1" {
		t.Skip("set NVOLT_TEST_RL21=1")
	}
	dir := filepath.Join(t.TempDir(), "mods")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dll := filepath.Join(dir, "fake-pkcs11.dll")
	if err := os.WriteFile(dll, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	mustOK := func(name, p string) {
		t.Helper()
		err := Check(p)
		t.Logf("%s: Check(%s) = %v", name, p, err)
		if err != nil {
			t.Errorf("%s: want accepted", name)
		}
	}
	mustRefuse := func(name, p, want string) {
		t.Helper()
		err := Check(p)
		t.Logf("%s: Check(%s) = %v", name, p, err)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want a refusal containing %q", name, want)
		}
	}
	icacls := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("icacls", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("icacls %v: %v\n%s", args, err, out)
		}
		return string(out)
	}

	// Admin / TrustedInstaller / SYSTEM owned system locations: accepted.
	mustOK("system dll (TrustedInstaller)", `C:\Windows\System32\kernel32.dll`)
	mustOK("Program Files dir", os.Getenv("ProgramFiles"))

	// Scratch folder owned by the current user: accepted (owner rule).
	mustOK("own scratch dll", dll)

	// The same folder and file made writable by BUILTIN\Users and Everyone.
	icacls(dir, "/grant", "*S-1-5-32-545:(OI)(CI)M")
	icacls(dll, "/grant", "*S-1-1-0:M")
	t.Logf("scratch ACL after grants:\n%s%s", icacls(dir), icacls(dll))
	err := Check(dll)
	t.Logf("Users/Everyone-writable scratch dll: Check = %v (refused=%v)", err, err != nil)

	// Owned by another account: refused.
	if f := os.Getenv("NVOLT_RL21_FOREIGN"); f != "" {
		mustRefuse("foreign-owned path", f, "owned by another account")
	}

	// UNC / network forms: refused before any file access.
	mustRefuse("UNC backslash", `\\localhost\C$\Windows\System32\kernel32.dll`, "network path")
	mustRefuse("UNC slash", `//localhost/C$/Windows/System32/kernel32.dll`, "network path")
	mustRefuse("UNC extended", `\\?\UNC\localhost\C$\Windows\System32\kernel32.dll`, "network path")
	if IsUNC(`\\?\C:\Windows\System32\kernel32.dll`) {
		t.Error(`\\?\C:\ is local, not UNC`)
	}
}
