package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iluxav/nvolt/internal/errors"
	"github.com/iluxav/nvolt/internal/validation"
	"github.com/iluxav/nvolt/pkg/core/machineid"
)

// R-L10: -e and -p cannot escape the vault or name a special file, and the
// error never repeats the value (R-I1).
func TestCheckEnvProjectRefuses(t *testing.T) {
	bad := []string{"../x", "a/b", `a\b`, "..", ".hidden", "a:stream", "nul.json", "com1.txt", "lpt9.x", "con.txt", "x\x1b[2J", "", "trail.", " pad"}
	for _, v := range bad {
		if err := checkEnvProject(v); err == nil {
			t.Errorf("environment %q accepted", v)
		} else if v != "" && strings.Contains(err.Error(), v) {
			t.Errorf("environment error repeats the value %q: %v", v, err)
		}
		if v == "" {
			continue // an empty -p means auto-detect
		}
		if err := checkEnvProject("default", v); err == nil {
			t.Errorf("project %q accepted", v)
		} else if strings.Contains(err.Error(), v) {
			t.Errorf("project error repeats the value %q: %v", v, err)
		}
	}
	if err := checkEnvProject("default", "machines"); err == nil {
		t.Error("project \"machines\" accepted")
	}
	for _, v := range []string{"default", "prod", "staging-2", "my_env", "v1.2", "Prod"} {
		if err := checkEnvProject(v, v); err != nil {
			t.Errorf("%q refused: %v", v, err)
		}
	}
	if err := checkEnvProject("default", "", "ok"); err != nil {
		t.Errorf("empty project must be skipped: %v", err)
	}
}

func TestNewInvalidInputDoesNotEchoValue(t *testing.T) {
	e := errors.NewInvalidInput("environment", "a reason")
	if !strings.Contains(e.Error(), "environment") || !strings.Contains(e.FullMessage(), "a reason") {
		t.Fatalf("%q / %q", e.Error(), e.FullMessage())
	}
	err := validation.ValidateEnvironmentName("super-secret-value/../")
	if err == nil || strings.Contains(err.Error(), "super-secret-value") {
		t.Fatalf("err = %v", err)
	}
}

func TestMachineIDValidateRC2(t *testing.T) {
	for _, n := range []string{"a:b", "nul.x", "nul", "Com3", "LPT1.txt", "aux.y", "x.", "x "} {
		if err := machineid.Validate(n); err == nil {
			t.Errorf("machine name %q accepted", n)
		} else if strings.Contains(err.Error(), n) && len(n) > 4 {
			t.Errorf("error repeats %q: %v", n, err)
		}
	}
	for _, n := range []string{"", "ci-server", "alice_laptop", "build.01", "computer", "com10", "nullable"} {
		if err := machineid.Validate(n); err != nil {
			t.Errorf("machine name %q refused: %v", n, err)
		}
	}
}

// R-L11
func TestSafeTextStripsControlCharacters(t *testing.T) {
	in := "host\x1b[2K\rMachine code: FAKE‮ x\x07"
	out := machineid.SafeText(in)
	for _, r := range out {
		if r < 0x20 || r == 0x7f || r == '‮' || r == ' ' {
			t.Fatalf("control character %q left in %q", r, out)
		}
	}
	if strings.ContainsAny(out, "\r\n\x1b") {
		t.Fatalf("out = %q", out)
	}
	if machineid.SafeText("plain host-1 ünï") != "plain host-1 ünï" {
		t.Fatal("clean text changed")
	}
}

// R-L12
func TestPickGlobalVaultAmbiguous(t *testing.T) {
	orgs := filepath.Join(t.TempDir(), "orgs")
	a, b := filepath.Join(orgs, "acme", "vault"), filepath.Join(orgs, "zeta", "vault")

	got, err := pickGlobalVault(orgs, []string{a}, "")
	if err != nil || got != a {
		t.Fatalf("one clone: %q %v", got, err)
	}
	_, err = pickGlobalVault(orgs, []string{a, b}, "")
	if err == nil || !strings.Contains(err.Error(), "--repo") || !strings.Contains(err.Error(), "acme/vault") || !strings.Contains(err.Error(), "zeta/vault") {
		t.Fatalf("several clones, no --repo: %v", err)
	}
	if _, ok := err.(*repoChoiceError); !ok {
		t.Fatalf("not a repoChoiceError: %T", err)
	}
	got, err = pickGlobalVault(orgs, []string{a, b}, "zeta/vault")
	if err != nil || got != b {
		t.Fatalf("--repo zeta/vault: %q %v", got, err)
	}
	if _, err = pickGlobalVault(orgs, []string{a, b}, "other/vault"); err == nil {
		t.Fatal("unknown --repo accepted")
	}
	if _, err = pickGlobalVault(orgs, []string{a, b}, "../x"); err == nil {
		t.Fatal("bad --repo accepted")
	}
	if _, err = pickGlobalVault(orgs, nil, ""); err == nil {
		t.Fatal("no clones accepted")
	}
}

// R-L12 end to end: findGlobalVault with two real clone directories.
func TestFindGlobalVaultTwoClones(t *testing.T) {
	orgs := t.TempDir()
	for _, p := range []string{"acme/vault", "zeta/vault"} {
		if err := os.MkdirAll(filepath.Join(orgs, p, "machines"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := selectedRepo
	defer func() { selectedRepo = old }()
	selectedRepo = ""
	if _, err := findGlobalVault(orgs); err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Fatalf("err = %v", err)
	}
	selectedRepo = "acme/vault"
	got, err := findGlobalVault(orgs)
	if err != nil || got != filepath.Join(orgs, "acme", "vault") {
		t.Fatalf("%q %v", got, err)
	}
	if rootCmd.PersistentFlags().Lookup("repo") == nil {
		t.Fatal("no persistent --repo flag")
	}
}

// R-I1: --out writes a generated key to a new 0600 file and prints no key.
func TestMachineAddOutFile(t *testing.T) {
	newLocalUpgradeFixture(t)
	out := filepath.Join(t.TempDir(), "ci.pem")
	text, err := captureStdout(func() error { return runMachineAdd("ci", machineAddSource{out: out}) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "PRIVATE KEY") {
		t.Fatalf("key printed despite --out:\n%s", text)
	}
	b, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(b), "PRIVATE KEY") {
		t.Fatalf("key file: %v", err)
	}
	if st, _ := os.Stat(out); st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("key file mode %v", st.Mode())
	}
	// An existing file is never overwritten.
	if _, err := captureStdout(func() error { return runMachineAdd("ci2", machineAddSource{out: out}) }); err == nil {
		t.Fatal("overwrote an existing key file")
	}
	// Without --out the key is printed, with a warning.
	text, err = captureStdout(func() error { return runMachineAdd("ci3", machineAddSource{}) })
	if err != nil || !strings.Contains(text, "PRIVATE KEY") || !strings.Contains(text, "--out") {
		t.Fatalf("default output: %v\n%s", err, text)
	}
	// --out with an external key source is refused.
	if err := runMachineAdd("ci4", machineAddSource{out: out, pkcs11: true}); err == nil {
		t.Fatal("--out with --pkcs11 accepted")
	}
}
