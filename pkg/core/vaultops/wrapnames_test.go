package vaultops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Aikido A8: an environment or machine ID that is not one path segment never
// names a wrap file, for reading (Unwrap) or writing (WrapFor,
// Grant), even when a caller forgot its own check.
func TestWrapNamesMustBeOneSegment(t *testing.T) {
	v := newOrgVault(t, "proj")
	f := rsaMachine(t, "m1", false)
	saveMachine(t, v, f.m)
	mk := masterKey(t)
	outside := filepath.Join(filepath.Dir(v.WrappedKeysDir), "outside")
	bad := []string{"", ".", "..", "../outside", "a/b", `a\b`, "a\x00b", "a\nb"}
	for _, b := range bad {
		if _, err := v.Unwrap(b, "m1", f.ck, nil); err == nil || !strings.Contains(err.Error(), "invalid environment name") {
			t.Errorf("Unwrap env %q: %v", b, err)
		}
		if _, err := v.Unwrap("prod", b, f.ck, nil); err == nil || !strings.Contains(err.Error(), "invalid machine name") {
			t.Errorf("Unwrap machine %q: %v", b, err)
		}
		if err := v.WrapFor(f.m, b, mk, "m1"); err == nil {
			t.Errorf("WrapFor env %q succeeded", b)
		}
		if _, err := v.Grant(b, "m1", mk, "m1"); err == nil || !strings.Contains(err.Error(), "invalid environment name") {
			t.Errorf("Grant env %q: %v", b, err)
		}
		if _, err := v.Grant("prod", b, mk, "m1"); err == nil || !strings.Contains(err.Error(), "invalid machine name") {
			t.Errorf("Grant machine %q: %v", b, err)
		}
		evil := *f.m
		evil.ID = b
		if err := v.WrapFor(&evil, "prod", mk, "m1"); err == nil {
			t.Errorf("WrapFor machine %q succeeded", b)
		}
	}
	if _, err := os.Stat(outside + ".json"); err == nil {
		t.Fatal("a wrap file was written outside the environment directory")
	}
	// the error never repeats the value
	if _, err := v.Unwrap("../secret-looking", "m1", f.ck, nil); err == nil || strings.Contains(err.Error(), "secret-looking") {
		t.Fatalf("error repeats the value: %v", err)
	}
	// normal names still work
	if err := v.WrapFor(f.m, "prod", mk, "m1"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Unwrap("prod", "m1", f.ck, nil); err != nil {
		t.Fatal(err)
	}
}
