package pkcs11

import (
	"path/filepath"
	"testing"
)

func TestCheckModulePath(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "mod.so")
	for _, bad := range []string{"", "opensc-pkcs11.so", "./mod.so", "../mod.so", "lib/mod.so", `\\host\share\mod.dll`, "//host/share/mod.so"} {
		if err := CheckModulePath(bad); err == nil {
			t.Errorf("CheckModulePath(%q) accepted", bad)
		}
	}
	for _, ok := range []string{abs, embeddedModuleSentinel} {
		if err := CheckModulePath(ok); err != nil {
			t.Errorf("CheckModulePath(%q) = %v", ok, err)
		}
	}
}
