package libtrust

import (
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

func TestCheckRealFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	d := t.TempDir()
	lib := filepath.Join(d, "lib.so")
	if err := os.WriteFile(lib, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Check(lib); err != nil {
		t.Fatalf("own file in own temp dir refused: %v", err)
	}
	if err := Check("relative.so"); err == nil {
		t.Fatal("relative path accepted")
	}
	if err := Check(`//host/share/x.so`); err == nil {
		t.Fatal("UNC path accepted")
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
