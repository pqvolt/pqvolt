package libtrust

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIsUNC(t *testing.T) {
	for p, want := range map[string]bool{
		`\\host\share\x.dll`:     true,
		`//host/share/x.dll`:     true,
		`\\?\UNC\host\share\x`:   true,
		`\\?\unc\host\share\x`:   true,
		`\\?\C:\Program Files\x`: false,
		`\\.\C:\x`:               false,
		`C:\Program Files\x.dll`: false,
		`/usr/lib/x.so`:          false,
		``:                       false,
	} {
		if got := IsUNC(p); got != want {
			t.Errorf("IsUNC(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestCheckEntriesPolicy(t *testing.T) {
	trusted := func(o string) bool { return o == "0" || o == "501" }
	dir := fs.ModeDir | 0o755
	cases := []struct {
		name    string
		entries []Entry
		wantErr bool
	}{
		{"all trusted", []Entry{{"/a/lib.so", "501", 0o644}, {"/a", "0", dir}}, false},
		{"foreign file", []Entry{{"/a/lib.so", "502", 0o644}}, true},
		{"foreign directory", []Entry{{"/a/lib.so", "0", 0o644}, {"/a", "502", dir}}, true},
		{"world-writable dir", []Entry{{"/a", "0", fs.ModeDir | 0o777}}, true},
		{"world-writable file", []Entry{{"/a/lib.so", "0", 0o666}}, true},
		{"sticky world-writable dir ok", []Entry{{"/tmp", "0", fs.ModeDir | fs.ModeSticky | 0o777}}, false},
		{"group-writable dir ok", []Entry{{"/opt/homebrew/lib", "501", fs.ModeDir | 0o775}}, false},
	}
	for _, c := range cases {
		if err := checkEntries(c.entries, trusted); (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
		}
	}
}

func TestUnderRoots(t *testing.T) {
	linux := []string{"/usr/lib*", "/usr/local/lib*"}
	darwin := []string{"/usr/local/lib", "/usr/local/Cellar", "/opt/homebrew/lib", "/opt/homebrew/Cellar", "/Library"}
	win := []string{`C:\Program Files`, `C:\Program Files (x86)`, `C:\Windows\System32`}
	cases := []struct {
		p     string
		roots []string
		win   bool
		want  bool
	}{
		// Linux: ssh-agent style /usr/lib*/*, /usr/local/lib*/*.
		{"/usr/lib/x86_64-linux-gnu/opensc-pkcs11.so", linux, false, true},
		{"/usr/lib/x86_64-linux-gnu/pkcs11/p11-kit-client.so", linux, false, true},
		{"/usr/lib64/libfido2.so.1", linux, false, true},
		{"/usr/lib/libfido2.so.1", linux, false, true},
		{"/usr/local/lib/libykcs11.so", linux, false, true},
		{"/usr/local/lib64/libykcs11.so", linux, false, true},
		{"/usr/lib", linux, false, false},        // the root itself
		{"/usr/libx.so", linux, false, false},    // a file directly in /usr
		{"/usr/share/x.so", linux, false, false}, // other /usr folders
		{"/home/linuxbrew/.linuxbrew/lib/libfido2.so", linux, false, false},
		{"/opt/opensc/lib/opensc-pkcs11.so", linux, false, false},
		{"/tmp/x.so", linux, false, false},
		{"/usr/lib/../../home/u/x.so", linux, false, false},       // .. escape
		{"/usr/local/lib/../../../tmp/x.so", linux, false, false}, // .. escape
		{"/usr/lib/./a/../b.so", linux, false, true},
		{"usr/lib/x.so", linux, false, false},              // relative
		{"//host/share/usr/lib/x.so", linux, false, false}, // UNC form
		{"/USR/LIB/x.so", linux, false, false},             // Unix is case-sensitive
		// macOS.
		{"/opt/homebrew/lib/opensc-pkcs11.so", darwin, false, true},
		{"/opt/homebrew/Cellar/libfido2/1.15.0/lib/libfido2.1.dylib", darwin, false, true},
		{"/Library/OpenSC/lib/opensc-pkcs11.so", darwin, false, true},
		{"/usr/local/lib/libykcs11.dylib", darwin, false, true},
		{"/opt/local/lib/libfido2.dylib", darwin, false, false},
		{"/opt/homebrew/libexec/x.dylib", darwin, false, false},
		{"/Users/u/Library/x.dylib", darwin, false, false},
		// Windows: case-insensitive, either separator, drive letter required.
		{`C:\Program Files\OpenSC Project\OpenSC\pkcs11\opensc-pkcs11.dll`, win, true, true},
		{`c:\program files\opensc project\opensc\pkcs11\opensc-pkcs11.dll`, win, true, true},
		{`C:/PROGRAM FILES/Yubico/x.dll`, win, true, true},
		{`C:\Program Files (x86)\Yubico\x.dll`, win, true, true},
		{`C:\Windows\System32\kernel32.dll`, win, true, true},
		{`C:\WINDOWS\system32\kernel32.dll`, win, true, true},
		{`C:\Program Files`, win, true, false},                   // the root itself
		{`C:\Program Files Evil\x.dll`, win, true, false},        // prefix, not a folder below
		{`C:\Program Files\..\OpenSC\x.dll`, win, true, false},   // .. escape
		{`C:\OpenSC\pkcs11\opensc-pkcs11.dll`, win, true, false}, // C:\OpenSC style
		{`C:\Windows\SysWOW64\kernel32.dll`, win, true, false},
		{`C:\Windows\x.dll`, win, true, false},
		{`D:\Program Files\x.dll`, win, true, false},           // other drive
		{`\\host\share\Program Files\x.dll`, win, true, false}, // UNC
		{`\\?\C:\Program Files\x.dll`, win, true, false},       // only plain final paths
		{`\\?\UNC\host\share\x.dll`, win, true, false},
		{`C:..\Program Files\x.dll`, win, true, false},
		{`Program Files\x.dll`, win, true, false},
	}
	for _, c := range cases {
		if got := UnderRoots(c.p, c.roots, c.win); got != c.want {
			t.Errorf("UnderRoots(%q, win=%v) = %v, want %v", c.p, c.win, got, c.want)
		}
	}
	// A root of / or of a bare drive allows nothing.
	if UnderRoots("/usr/lib/x.so", []string{"/"}, false) || UnderRoots(`C:\x\y.dll`, []string{`C:\`}, true) {
		t.Error("a file system root used as an allowlist root")
	}
}

func TestCheckRealFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	d := t.TempDir()
	roots := []string{d}
	Check := func(p string) error { return CheckUnder(p, roots) } // d stands in for a trusted root
	lib := filepath.Join(d, "lib.so")
	if err := os.WriteFile(lib, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Check(lib); err != nil {
		t.Fatalf("own file in an allowlisted temp dir refused: %v", err)
	}
	if err := Check("relative.so"); err == nil {
		t.Fatal("relative path accepted")
	}
	if err := Check(`//host/share/x.so`); err == nil {
		t.Fatal("UNC path accepted")
	}
	// The same kind of file outside the allowlist: refused as outside.
	out := filepath.Join(t.TempDir(), "lib.so")
	if err := os.WriteFile(out, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Check(out); !errors.Is(err, ErrOutsideTrusted) {
		t.Fatalf("file outside the allowlist: err = %v, want ErrOutsideTrusted", err)
	}
	// A symbolic link inside the allowlist that points outside: refused.
	esc := filepath.Join(d, "escape.so")
	if err := os.Symlink(out, esc); err != nil {
		t.Fatal(err)
	}
	if err := Check(esc); !errors.Is(err, ErrOutsideTrusted) {
		t.Fatalf("symlink escape: err = %v, want ErrOutsideTrusted", err)
	}
	// ".." out of the allowlist: refused.
	if err := Check(filepath.Join(d, "..", filepath.Base(filepath.Dir(out)), "lib.so")); err == nil {
		t.Fatal(".. escape accepted")
	}
	// The real allowlist does not contain the temp dir.
	if err := CheckUnder(lib, TrustedRoots()); !errors.Is(err, ErrOutsideTrusted) {
		t.Fatalf("temp file with the real allowlist: err = %v, want ErrOutsideTrusted", err)
	}
	wd := filepath.Join(d, "wd")
	if err := os.Mkdir(wd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wd, 0o777); err != nil { // defeat umask
		t.Fatal(err)
	}
	l2 := filepath.Join(wd, "lib.so")
	if err := os.WriteFile(l2, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Check(l2); err == nil {
		t.Fatal("file in a world-writable directory accepted")
	}
	if err := Check(filepath.Join(d, "missing.so")); err == nil {
		t.Fatal("missing file accepted")
	}
}

// fakeExe makes executable report exe for the rest of the test.
func fakeExe(t *testing.T, exe string) {
	t.Helper()
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return exe, nil }
}

func writeFile(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// A library directly in the running binary's folder is accepted (user ruling
// 2026-12-15), one in a subfolder is not, and the real system allowlist
// still applies elsewhere.
func TestCheckBinaryDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits; Windows: TestRL21AllowlistWindows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("NVOLT_CONFIG", "")
	t.Setenv("PQVOLT_CONFIG", "")
	bin := filepath.Join(t.TempDir(), "bin")
	fakeExe(t, writeFile(t, filepath.Join(bin, "pqvolt")))
	// BinaryDir resolves symlinks; macOS temp dirs sit behind /var -> /private/var.
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		bin = r
	}
	if got := BinaryDir(); got != bin {
		t.Fatalf("BinaryDir = %q, want %q", got, bin)
	}
	if err := Check(writeFile(t, filepath.Join(bin, "any-module.so"))); err != nil {
		t.Fatalf("library next to the binary refused: %v", err)
	}
	if err := Check(writeFile(t, filepath.Join(bin, "sub", "x.so"))); !errors.Is(err, ErrOutsideTrusted) {
		t.Fatalf("library in a subfolder of the binary folder: err = %v, want ErrOutsideTrusted", err)
	}
	// Owner checks still apply next to the binary.
	ww := writeFile(t, filepath.Join(bin, "ww.so"))
	if err := os.Chmod(ww, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := Check(ww); err == nil || errors.Is(err, ErrOutsideTrusted) {
		t.Fatalf("world-writable library next to the binary: err = %v, want an owner/permission refusal", err)
	}
}

// A symbolic link to the binary counts as the folder the binary really is in.
func TestCheckBinaryDirSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlinks")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("NVOLT_CONFIG", "")
	t.Setenv("PQVOLT_CONFIG", "")
	realDir := filepath.Join(t.TempDir(), "real")
	linkDir := filepath.Join(t.TempDir(), "link")
	exe := writeFile(t, filepath.Join(realDir, "pqvolt"))
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(linkDir, "pqvolt")); err != nil {
		t.Fatal(err)
	}
	fakeExe(t, filepath.Join(linkDir, "pqvolt"))
	if got, want := BinaryDir(), mustEval(t, realDir); got != want {
		t.Fatalf("BinaryDir = %q, want the resolved %q", got, want)
	}
	if err := Check(writeFile(t, filepath.Join(realDir, "m.so"))); err != nil {
		t.Fatalf("library next to the real binary refused: %v", err)
	}
	if err := Check(writeFile(t, filepath.Join(linkDir, "m.so"))); !errors.Is(err, ErrOutsideTrusted) {
		t.Fatalf("library next to the symlink: err = %v, want ErrOutsideTrusted", err)
	}
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The pqvolt data folders never count as the binary folder: ~/.nvolt and
// anything below it, NVOLT_CONFIG, any .nvolt folder; a binary in the parent
// of ~/.nvolt does not open ~/.nvolt either.
func TestCheckBinaryDirNeverDataDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PQVOLT_CONFIG", "")
	cfg := filepath.Join(t.TempDir(), "cfg")
	t.Setenv("NVOLT_CONFIG", cfg)
	for _, dir := range []string{
		filepath.Join(home, ".nvolt"),
		filepath.Join(home, ".nvolt", "orgs", "acme", "repo"),
		cfg,
		filepath.Join(cfg, "bin"),
		filepath.Join(t.TempDir(), "work", ".nvolt", "bin"),
	} {
		fakeExe(t, writeFile(t, filepath.Join(dir, "pqvolt")))
		if got := BinaryDir(); got != "" {
			t.Errorf("binary in %s: BinaryDir = %q, want \"\"", dir, got)
		}
		if err := Check(writeFile(t, filepath.Join(dir, "m.so"))); !errors.Is(err, ErrOutsideTrusted) {
			t.Errorf("library next to a binary in %s: err = %v, want ErrOutsideTrusted", dir, err)
		}
	}
	// Binary in the home folder, the parent of ~/.nvolt.
	fakeExe(t, writeFile(t, filepath.Join(home, "pqvolt")))
	if err := Check(writeFile(t, filepath.Join(home, ".nvolt", "m.so"))); !errors.Is(err, ErrOutsideTrusted) {
		t.Errorf("~/.nvolt library with the binary in ~: err = %v, want ErrOutsideTrusted", err)
	}
	if err := Check(writeFile(t, filepath.Join(home, "m.so"))); err != nil {
		t.Errorf("library next to a binary in ~: %v", err)
	}
	// Pure: a data folder is refused even when it is the binary folder.
	if inBinaryDir("/h/.nvolt/m.so", "/h/.nvolt", nil) || inBinaryDir("/c/m.so", "/c", []string{"/c"}) {
		t.Error("inBinaryDir accepted a data folder")
	}
	if !inBinaryDir("/h/bin/m.so", "/h/bin", []string{"/h/.nvolt"}) {
		t.Error("inBinaryDir refused a plain binary folder")
	}
}
