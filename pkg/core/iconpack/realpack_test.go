package iconpack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealPacks renders every icon of real Aegis packs. Opt-in: set
// PQVOLT_ICONPACK_ZIPS to a list of pack ZIPs (separated by the OS path list
// separator), e.g. aegis-icons.zip and aegis-simple-icons-v274.zip from their
// GitHub releases. PQVOLT_ICONPACK_OUT=dir also writes the PNGs there.
func TestRealPacks(t *testing.T) {
	list := os.Getenv("PQVOLT_ICONPACK_ZIPS")
	if list == "" {
		t.Skip("set PQVOLT_ICONPACK_ZIPS to run against real icon packs")
	}
	out := os.Getenv("PQVOLT_ICONPACK_OUT")
	for _, zp := range filepath.SplitList(list) {
		data, err := os.ReadFile(zp)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		p, err := Parse(data, MaxImportZipBytes)
		if err != nil {
			t.Fatalf("%s: %v", zp, err)
		}
		parsed := time.Since(start)
		start = time.Now()
		var failed []string
		var slowest time.Duration
		var slowName string
		for _, ic := range p.Icons {
			t0 := time.Now()
			png, err := p.PNG(ic.Filename, DefaultSize)
			if d := time.Since(t0); d > slowest {
				slowest, slowName = d, ic.Filename
			}
			if err != nil {
				failed = append(failed, ic.Filename+": "+err.Error())
				continue
			}
			if out != "" {
				name := strings.NewReplacer("/", "_", " ", "_").Replace(ic.Filename) + ".png"
				_ = os.WriteFile(filepath.Join(out, name), png, 0o600)
			}
		}
		t.Logf("%s: %s v%d, %d icons, parse %v, render all %v (slowest %v %s), %d failed",
			filepath.Base(zp), p.Name, p.Version, len(p.Icons), parsed, time.Since(start), slowest, slowName, len(failed))
		for _, f := range failed {
			t.Errorf("render failed: %s", f)
		}
	}
}
