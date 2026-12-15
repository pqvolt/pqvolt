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
