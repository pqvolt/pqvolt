package pkcs11

import (
	"os"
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

func withCandidates(t *testing.T, paths ...string) {
	t.Helper()
	old := moduleCandidates
	t.Cleanup(func() { moduleCandidates = old })
	moduleCandidates = func() []string { return paths }
}

func TestResolveModuleArg(t *testing.T) {
	d := t.TempDir()
	real := filepath.Join(d, "libreal.so")
	if err := os.WriteFile(real, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	withCandidates(t, real)

	t.Run("bare name found among the autodetected modules", func(t *testing.T) {
		got, err := ResolveModuleArg("libreal.so")
		if err != nil || got != real {
			t.Fatalf("got %q, %v; want %q", got, err, real)
		}
	})
	t.Run("bare name missing: never searched in the current directory", func(t *testing.T) {
		planted := filepath.Join(d, "planted.so")
		if err := os.WriteFile(planted, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Chdir(d)
		if got, err := ResolveModuleArg("planted.so"); err == nil {
			t.Fatalf("bare name resolved to %q from the current directory", got)
		}
	})
	t.Run("relative path becomes absolute against the current directory", func(t *testing.T) {
		t.Chdir(d)
		got, err := ResolveModuleArg("./libreal.so")
		want, _ := filepath.Abs(real)
		if err != nil || got != want || !filepath.IsAbs(got) {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	})
	t.Run("relative path that does not exist", func(t *testing.T) {
		t.Chdir(d)
		if _, err := ResolveModuleArg("./nope.so"); err == nil {
			t.Fatal("missing relative path accepted")
		}
	})
	t.Run("absolute path must exist", func(t *testing.T) {
		if got, err := ResolveModuleArg(real); err != nil || got != real {
			t.Fatalf("got %q, %v", got, err)
		}
		if _, err := ResolveModuleArg(filepath.Join(d, "gone.so")); err == nil {
			t.Fatal("missing absolute path accepted")
		}
	})
	t.Run("symlink: the absolute path of the link is stored", func(t *testing.T) {
		link := filepath.Join(d, "link.so")
		if err := os.Symlink(real, link); err != nil {
			t.Skip("no symlinks here")
		}
		t.Chdir(d)
		got, err := ResolveModuleArg("link.so") // bare: not an autodetected module
		if err == nil {
			t.Fatalf("bare symlink name resolved to %q", got)
		}
		got, err = ResolveModuleArg("./link.so")
		want, _ := filepath.Abs(link)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	})
	t.Run("directory refused", func(t *testing.T) {
		if _, err := ResolveModuleArg(d); err == nil {
			t.Fatal("a folder was accepted")
		}
	})
	t.Run("UNC refused, empty refused, embedded kept", func(t *testing.T) {
		for _, bad := range []string{`\\host\share\m.dll`, "//host/share/m.so", ""} {
			if _, err := ResolveModuleArg(bad); err == nil {
				t.Errorf("%q accepted", bad)
			}
		}
		if got, err := ResolveModuleArg(embeddedModuleSentinel); err != nil || got != embeddedModuleSentinel {
			t.Fatalf("embedded: %q, %v", got, err)
		}
	})
}

func TestResolveStoredModule(t *testing.T) {
	d := t.TempDir()
	real := filepath.Join(d, "libreal.so")
	if err := os.WriteFile(real, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	withCandidates(t, real)
	if got, err := ResolveStoredModule("libreal.so"); err != nil || got != real {
		t.Fatalf("stored bare name: %q, %v", got, err)
	}
	if got, err := ResolveStoredModule(real); err != nil || got != real {
		t.Fatalf("stored absolute: %q, %v", got, err)
	}
	if got, err := ResolveStoredModule(embeddedModuleSentinel); err != nil || got != embeddedModuleSentinel {
		t.Fatalf("stored embedded: %q, %v", got, err)
	}
	t.Chdir(d)
	if got, err := ResolveStoredModule("./libreal.so"); err == nil {
		t.Fatalf("a stored relative path was re-read against the current directory: %q", got)
	}
}
