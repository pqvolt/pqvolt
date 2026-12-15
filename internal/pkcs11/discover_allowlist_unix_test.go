//go:build pkcs11 && !windows

package pkcs11

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/iluxav/nvolt/internal/libtrust"
)

// detectTrusted runs detectModulesUnix with dir as the only trusted folder.
func detectTrusted(t *testing.T, dir string, proxy, paths []string) []DiscoveredModule {
	t.Helper()
	trustDirs(t, dir)
	return detectModulesUnix(proxy, paths).mods
}

// A module outside the trusted folders is shown (outside), never offered for
// loading; one in a trusted folder next to it still is (user ruling
// 2026-12-15).
func TestDetectModulesUnixOutsideShownNotLoaded(t *testing.T) {
	trusted, other := t.TempDir(), t.TempDir()
	good := writeTempModule(t, trusted, "libykcs11.so")
	proxy := writeTempModule(t, other, "p11-kit-proxy.so")
	bad := writeTempModule(t, other, "opensc-pkcs11.so")
	link := filepath.Join(trusted, "escape.so") // a link in the trusted folder pointing out of it
	if err := os.Symlink(bad, link); err != nil {
		t.Fatal(err)
	}
	trustDirs(t, trusted)
	s := detectModulesUnix([]string{proxy}, []string{bad, link, good})
	if len(s.mods) != 1 || s.mods[0].Path != good {
		t.Fatalf("mods = %+v, want only %s", s.mods, good)
	}
	if len(s.outside) != 2 || s.outside[0] != proxy || s.outside[1] != bad {
		t.Fatalf("outside = %v, want [%s %s] (the link deduped onto its target)", s.outside, proxy, bad)
	}
}

// Any library next to the pqvolt binary (here the test binary) is a
// candidate and passes the real check, except the libfido2 family.
func TestBinaryDirModuleCandidates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("NVOLT_CONFIG", "")
	t.Setenv("PQVOLT_CONFIG", "")
	dir := libtrust.BinaryDir()
	if dir == "" {
		t.Fatal("BinaryDir is empty for the test binary")
	}
	mod := writeTempModule(t, dir, "pqvolt-test-any-hsm.so")
	t.Cleanup(func() { _ = os.Remove(mod) })
	fido := writeTempModule(t, dir, "libfido2.so.1")
	t.Cleanup(func() { _ = os.Remove(fido) })
	var got []string
	for _, c := range binaryDirModuleCandidates() {
		if filepath.Dir(c) != dir {
			t.Errorf("candidate %s not directly in %s", c, dir)
		}
		got = append(got, filepath.Base(c))
	}
	if !slices.Contains(got, "pqvolt-test-any-hsm.so") || slices.Contains(got, "libfido2.so.1") {
		t.Fatalf("candidates = %v, want the module and not libfido2", got)
	}
	if err := libtrust.Check(mod); err != nil {
		t.Fatalf("module next to the binary refused: %v", err)
	}
	s := detectModulesUnix(nil, binaryDirModuleCandidates())
	if !slices.ContainsFunc(s.mods, func(m DiscoveredModule) bool { return m.Path == mod }) {
		t.Fatalf("module next to the binary not offered: %+v (outside %v)", s.mods, s.outside)
	}
}
