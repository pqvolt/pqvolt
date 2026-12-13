package cli

import (
	"bytes"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// The credentials pqvolt itself consumes (SSH key passphrase, PKCS#11 PIN,
// with their PQVOLT_ aliases) never reach the command `run` starts; vault
// secrets and the rest of the environment do.
func TestRunChildEnvScrubsCredentials(t *testing.T) {
	base := []string{
		"PATH=/usr/bin", "HOME=/h",
		"NVOLT_SSH_KEY_PASSPHRASE=pw", "PQVOLT_SSH_KEY_PASSPHRASE=pw",
		"NVOLT_PKCS11_PIN=1234", "PQVOLT_PKCS11_PIN=1234",
		"NVOLT_PKCS11_NEW_PIN=5678", "pqvolt_pkcs11_new_pin=5678",
		"NVOLT_GITHUB_TOKEN=ghp_x", "PQVOLT_GITHUB_TOKEN=ghp_x",
	}
	env, _ := childEnv(base, map[string]string{"FOO": "bar"}, nil)
	got := strings.Join(env, "\n")
	for _, n := range scrubbedChildEnv {
		if strings.Contains(strings.ToUpper(got), n+"=") {
			t.Fatalf("%s reaches the child:\n%s", n, got)
		}
	}
	for _, want := range []string{"PATH=/usr/bin", "HOME=/h", "FOO=bar"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s:\n%s", want, got)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	// And a real child process started with that environment sees nothing.
	cmd := exec.Command("sh", "-c", `printf '%s|%s|%s|%s|%s' "$NVOLT_SSH_KEY_PASSPHRASE" "$PQVOLT_SSH_KEY_PASSPHRASE" "$NVOLT_PKCS11_PIN" "$PQVOLT_PKCS11_PIN" "$FOO"`)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "||||bar" {
		t.Fatalf("child sees %q", out)
	}
}

// M6: a vault value always wins over an inherited variable of the same name;
// the replaced name is reported (never its value) unless --allow-env names it;
// nothing is reported for a variable that was not inherited.
func TestRunChildEnvVaultWinsAndWarns(t *testing.T) {
	base := []string{"PATH=/usr/bin", "API_URL=old", "TOKEN=inherited-secret", "KEEP=1"}
	secrets := map[string]string{"API_URL": "vault", "TOKEN": "vault-token", "NEW": "n"}

	env, replaced := childEnv(base, secrets, nil)
	got := strings.Join(env, "\n")
	for _, want := range []string{"API_URL=vault", "TOKEN=vault-token", "NEW=n", "PATH=/usr/bin", "KEEP=1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s:\n%s", want, got)
		}
	}
	for _, bad := range []string{"API_URL=old", "inherited-secret"} {
		if strings.Contains(got, bad) {
			t.Fatalf("inherited value %q survived:\n%s", bad, got)
		}
	}
	if strings.Count(got, "API_URL=") != 1 || strings.Count(got, "TOKEN=") != 1 {
		t.Fatalf("duplicate entries:\n%s", got)
	}
	if strings.Join(replaced, ",") != "API_URL,TOKEN" {
		t.Fatalf("replaced = %v", replaced)
	}
	var buf bytes.Buffer
	warnReplacedEnv(&buf, replaced)
	w := buf.String()
	if !strings.Contains(w, "API_URL") || !strings.Contains(w, "--allow-env") {
		t.Fatalf("warning = %q", w)
	}
	for _, leak := range []string{"old", "vault-token", "inherited-secret"} {
		if strings.Contains(w, leak) {
			t.Fatalf("warning leaks a value (%q): %q", leak, w)
		}
	}

	// --allow-env silences one name, the value still wins.
	env, replaced = childEnv(base, secrets, []string{"API_URL"})
	if strings.Join(replaced, ",") != "TOKEN" || !strings.Contains(strings.Join(env, "\n"), "API_URL=vault") {
		t.Fatalf("allow-env: replaced = %v env = %v", replaced, env)
	}
	_, replaced = childEnv(base, secrets, []string{"API_URL", "TOKEN"})
	if len(replaced) != 0 {
		t.Fatalf("both allowed, replaced = %v", replaced)
	}

	// Nothing inherited, nothing to warn about.
	_, replaced = childEnv([]string{"PATH=/usr/bin"}, secrets, nil)
	if len(replaced) != 0 {
		t.Fatalf("not inherited, replaced = %v", replaced)
	}

	// A scrubbed credential that the vault also defines is not "replaced":
	// pqvolt's own value never reached the child anyway.
	_, replaced = childEnv([]string{"NVOLT_GITHUB_TOKEN=x"}, map[string]string{"NVOLT_GITHUB_TOKEN": "v"}, nil)
	if len(replaced) != 0 {
		t.Fatalf("scrubbed credential reported: %v", replaced)
	}
}

func TestRunHasAllowEnvFlag(t *testing.T) {
	f := runCmd.Flags().Lookup("allow-env")
	if f == nil || f.Value.Type() != "stringArray" {
		t.Fatal("run needs a repeatable --allow-env")
	}
	if !strings.Contains(runCmd.Long, "--allow-env") {
		t.Fatal("run help does not mention --allow-env")
	}
}
