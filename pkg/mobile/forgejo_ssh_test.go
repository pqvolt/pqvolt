package mobile

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSH deploy keys against a real Forgejo (rc2 package K): scripts/forgejo-test.sh
// turns the container's built-in SSH server on and sets
//
//	PQVOLT_FORGEJO_TEST_SSH_URL       ssh://git@<host>:<port>/<owner>/<repo>.git, a private repo without any commit
//	PQVOLT_FORGEJO_TEST_SSH_ADDR      host:port the test dials for that host
//	PQVOLT_FORGEJO_TEST_SSH_KEY_FILE  OpenSSH Ed25519 private key of a deploy key with write access on that repo
//
// The address is routed through gitssh.DefaultSSHConfig (this test only);
// the host key is read with SSHHostKey and accepted as the app would after
// the user confirmed it. Skips without the variables.
func TestForgejoSSH(t *testing.T) {
	url := os.Getenv("PQVOLT_FORGEJO_TEST_SSH_URL")
	if url == "" {
		t.Skip("PQVOLT_FORGEJO_TEST_SSH_URL not set (scripts/forgejo-test.sh runs this against a Forgejo container)")
	}
	addr := os.Getenv("PQVOLT_FORGEJO_TEST_SSH_ADDR")
	keyFile := os.Getenv("PQVOLT_FORGEJO_TEST_SSH_KEY_FILE")
	if addr == "" || keyFile == "" {
		t.Fatal("PQVOLT_FORGEJO_TEST_SSH_URL needs PQVOLT_FORGEJO_TEST_SSH_ADDR and _SSH_KEY_FILE")
	}
	refuseLocal(t)
	priv, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	u, err := canonicalSSH(url)
	if err != nil {
		t.Fatal(err)
	}
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	routeSSH(t, fakeSSHConfig{u.host: {h, p}})
	const limit = 2 * time.Minute
	secrets := []string{string(priv), strings.TrimSpace(string(priv))}
	k := &SSHKey{PrivatePEM: priv}

	newSSHClient := func(key []byte) (*Client, string) {
		c := NewClient(t.TempDir(), "")
		s, err := within(t, limit, "host key", func() (string, error) { return c.SSHHostKey(url) })
		if err != nil {
			t.Fatal(err)
		}
		var hk struct{ Type, Fingerprint, Key string }
		if err := json.Unmarshal([]byte(s), &hk); err != nil {
			t.Fatal(err)
		}
		t.Logf("Forgejo SSH host key %s %s", hk.Type, hk.Fingerprint)
		if err := c.AcceptSSHHostKey(url, hk.Key); err != nil {
			t.Fatal(err)
		}
		if err := c.SetSSHKey(url, key); err != nil {
			t.Fatal(err)
		}
		return c, hk.Key
	}

	// a key the repo does not know: refused, nothing added, no key text
	other, err := GenerateSSHKey("other")
	if err != nil {
		t.Fatal(err)
	}
	w, _ := newSSHClient(other.PrivatePEM)
	_, err = within(t, limit, "add with a wrong key", func() (string, error) { return w.AddRepo(url) })
	wantErr(t, "AddRepo with a wrong key", err, append(secrets, string(other.PrivatePEM)), "deploy key")
	if keyLeaks(t, other, err.Error()) != "" {
		t.Fatal("wrong key in the error")
	}
	noRepos(t, w)

	// a host key other than the server's: refused at the clone
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	fake, _ := ssh.NewPublicKey(pub)
	f := NewClient(t.TempDir(), "")
	if err := f.AcceptSSHHostKey(url, authorizedLine(fake)); err != nil {
		t.Fatal(err)
	}
	if err := f.SetSSHKey(url, priv); err != nil {
		t.Fatal(err)
	}
	_, err = within(t, limit, "add with another host key", func() (string, error) { return f.AddRepo(url) })
	if err == nil || !errors.Is(err, errHostKeyChanged) {
		t.Fatalf("AddRepo with another accepted host key: %v", err)
	}
	noRepos(t, f)

	// the deploy key: start the empty repo (push), join (push), a second
	// device clones and sees the machine
	a, pin := newSSHClient(priv)
	aID, err := within(t, limit, "add", func() (string, error) { return a.AddRepo(url) })
	if err != nil {
		t.Fatalf("AddRepo: %s", redact(err.Error(), secrets))
	}
	if r := mustRepo(t, a, aID); r.SSHHostKey != pin {
		t.Fatalf("pin %q, want %q", r.SSHHostKey, pin)
	}
	// (an empty repo is started locally: never a partial clone)
	pi := &identity{id: "forgejo-ssh-0a1b2c3d", ck: newP256(t), s: softSealer(t)}
	if _, err := within(t, limit, "join", func() ([]byte, error) { return a.Join(aID, pi.id, "Pixel", pi.ck, pi.s) }); err != nil {
		t.Fatalf("Join: %s", redact(err.Error(), secrets))
	}
	b, _ := newSSHClient(priv)
	bID, err := within(t, limit, "second add", func() (string, error) { return b.AddRepo(url) })
	if err != nil {
		t.Fatal(err)
	}
	// Forgejo serves blobs by id over SSH: a partial clone (checked 17.0.3)
	if !repoPartial(t, b, bID) {
		t.Fatal("second device: not a partial clone over SSH")
	}
	ms, err := b.ListMachines(bID)
	if err != nil || !strings.Contains(ms, pi.id) {
		t.Fatalf("second device machines %s, %v", ms, err)
	}
	if err := do(t, limit, "sync", func() error { return a.Sync(aID) }); err != nil {
		t.Fatal(err)
	}
	checkNoKeyOnDisk(t, k, a.dataDir)
}
