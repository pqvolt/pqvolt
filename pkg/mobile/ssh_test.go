package mobile

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"golang.org/x/crypto/ssh"
)

// SSH repos (rc2 package K) against a real git over SSH, never the network:
// an x/crypto/ssh server in the test runs `git upload-pack` /
// `git receive-pack` on the bare test repos; host names are routed to it
// through gitssh.DefaultSSHConfig (nil outside tests: the system ssh_config
// is never read).

// fakeSSHConfig routes host names to local listeners ("Hostname", "Port").
type fakeSSHConfig map[string][2]string

func (f fakeSSHConfig) Get(alias, key string) string {
	r, ok := f[alias]
	if !ok {
		return ""
	}
	switch key {
	case "Hostname":
		return r[0]
	case "Port":
		return r[1]
	}
	return ""
}

func routeSSH(t *testing.T, routes fakeSSHConfig) {
	t.Helper()
	gitssh.DefaultSSHConfig = routes
	t.Cleanup(func() { gitssh.DefaultSSHConfig = nil })
}

type sshGitServer struct {
	root string // dir holding owner/<name>.git
	addr string
	mu   sync.Mutex
	host ssh.Signer
	keys map[string]bool // authorized client keys (Marshal)
	reqs []uploadReq     // upload-pack requests (wants/haves/filter)
	cmds []string        // exec payloads
	odd  []string        // other channel/global request types seen
}

func (s *sshGitServer) setHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sg, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.host = sg
	s.mu.Unlock()
	return sg.PublicKey()
}

func (s *sshGitServer) authorize(pub string) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pub))
	if err != nil {
		panic(err)
	}
	s.mu.Lock()
	s.keys[string(k.Marshal())] = true
	s.mu.Unlock()
}

func (s *sshGitServer) uploads() []uploadReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uploadReq(nil), s.reqs...)
}

// settled waits until no new request was noted for 100 ms.
func (s *sshGitServer) settled() []uploadReq {
	last := -1
	for i := 0; i < 50; i++ {
		u := s.uploads()
		if len(u) == last {
			return u
		}
		last = len(u)
		time.Sleep(100 * time.Millisecond)
	}
	return s.uploads()
}

// uploadsAtLeast waits (the server notes a request when git exits, which
// can be after the client already has its pack) for n requests.
func (s *sshGitServer) uploadsAtLeast(t *testing.T, n int) []uploadReq {
	t.Helper()
	for i := 0; i < 200; i++ {
		if u := s.uploads(); len(u) >= n {
			return u
		}
		time.Sleep(10 * time.Millisecond)
	}
	return s.uploads()
}

// serveSSHGit serves the bare repos under the root of fileURL (newRemote's
// <base>/owner/<name>.git) over SSH; host names in hosts are routed to it.
func serveSSHGit(t *testing.T, fileURL string, hosts ...string) *sshGitServer {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	bare := strings.TrimPrefix(fileURL, "file://")
	cliGit(t, bare, "config", "uploadpack.allowFilter", "true")
	cliGit(t, bare, "config", "uploadpack.allowReachableSHA1InWant", "true")
	cliGit(t, bare, "config", "receive.autogc", "false")
	cliGit(t, bare, "config", "gc.auto", "0")
	s := &sshGitServer{root: filepath.Dir(filepath.Dir(bare)), keys: map[string]bool{}}
	s.setHostKey(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s.addr = ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(c)
		}
	}()
	_, port, _ := net.SplitHostPort(s.addr)
	routes := fakeSSHConfig{}
	for _, h := range hosts {
		routes[h] = [2]string{"127.0.0.1", port}
	}
	routeSSH(t, routes)
	return s
}

func (s *sshGitServer) handle(c net.Conn) {
	defer c.Close()
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			s.mu.Lock()
			ok := s.keys[string(k.Marshal())]
			s.mu.Unlock()
			if !ok {
				return nil, errors.New("key not authorized")
			}
			return &ssh.Permissions{}, nil
		},
	}
	s.mu.Lock()
	cfg.AddHostKey(s.host)
	s.mu.Unlock()
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go func() {
		for r := range reqs {
			s.mu.Lock()
			s.odd = append(s.odd, "global:"+r.Type)
			s.mu.Unlock()
			if r.WantReply {
				r.Reply(false, nil)
			}
		}
	}()
	for nc := range chans {
		if nc.ChannelType() != "session" {
			s.mu.Lock()
			s.odd = append(s.odd, "channel:"+nc.ChannelType())
			s.mu.Unlock()
			nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go s.session(ch, creqs)
	}
}

func (s *sshGitServer) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for r := range reqs {
		if r.Type != "exec" {
			s.mu.Lock()
			s.odd = append(s.odd, "request:"+r.Type)
			s.mu.Unlock()
			if r.WantReply {
				r.Reply(false, nil)
			}
			continue
		}
		var p struct{ Cmd string }
		if err := ssh.Unmarshal(r.Payload, &p); err != nil {
			r.Reply(false, nil)
			return
		}
		s.mu.Lock()
		s.cmds = append(s.cmds, p.Cmd)
		s.mu.Unlock()
		verb, arg, ok := strings.Cut(p.Cmd, " ")
		path := strings.Trim(arg, "'")
		dir := filepath.Join(s.root, filepath.FromSlash(path))
		if !ok || (verb != "git-upload-pack" && verb != "git-receive-pack") || strings.Contains(path, "..") || strings.Contains(path, "'") {
			r.Reply(false, nil)
			return
		}
		if _, err := os.Stat(dir); err != nil {
			r.Reply(true, nil)
			fmt.Fprintf(ch.Stderr(), "fatal: '%s' does not appear to be a git repository\n", path)
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{128}))
			return
		}
		r.Reply(true, nil)
		cmd := exec.Command("git", strings.TrimPrefix(verb, "git-"), dir)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+s.root)
		in, err := cmd.StdinPipe()
		if err != nil {
			return
		}
		cmd.Stdout = ch
		cmd.Stderr = ch.Stderr()
		var buf bytes.Buffer
		if err := cmd.Start(); err != nil {
			return
		}
		go func() {
			io.Copy(in, io.TeeReader(ch, &buf))
			in.Close()
		}()
		code := 0
		if err := cmd.Wait(); err != nil {
			code = 1
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			}
		}
		if verb == "git-upload-pack" {
			s.mu.Lock()
			s.reqs = append(s.reqs, parseUploadReq(buf.Bytes()))
			s.mu.Unlock()
		}
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{uint32(code)}))
		return
	}
}

const sshTestHost = "git.example.com"

type sshEnv struct {
	*partialEnv
	ssrv   *sshGitServer
	sshURL string
	key    *SSHKey
}

// setupSSHOrg: setupPartialOrg's laptop history (API_KEY in three
// versions), the phone added over SSH with its own deploy key and the
// accepted host key.
func setupSSHOrg(t *testing.T) *sshEnv {
	t.Helper()
	li, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) { seedVault(t, d, false, lm) })
	e := &orgEnv{url: url, lapI: li}
	e.lap = NewClient(t.TempDir(), "")
	var err error
	if e.lapID, err = e.lap.AddRepo(url); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Unlock(e.lapID, "demo", "default", li.id, li.ck, li.s, li.blob); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v2", "v3"} {
		if err := e.lap.Put(e.lapID, "demo", "default", "API_KEY", v); err != nil {
			t.Fatal(err)
		}
		if err := e.lap.Push(e.lapID, "API_KEY "+v); err != nil {
			t.Fatal(err)
		}
	}
	srv := serveSSHGit(t, url, sshTestHost)
	key, err := GenerateSSHKey("owner_vault")
	if err != nil {
		t.Fatal(err)
	}
	srv.authorize(key.PublicKey)
	se := &sshEnv{partialEnv: &partialEnv{orgEnv: e, srv: &gitServer{bare: strings.TrimPrefix(url, "file://")}},
		ssrv: srv, sshURL: "git@" + sshTestHost + ":owner/vault.git", key: key}
	e.phone = NewClient(t.TempDir(), "")
	se.acceptAndAdd(t)
	return se
}

func (se *sshEnv) acceptAndAdd(t *testing.T) {
	t.Helper()
	var hk struct {
		Key, Fingerprint, Pinned string
	}
	decodeJSON(t, mustStr(t)(se.phone.SSHHostKey(se.sshURL)), &hk)
	if err := se.phone.AcceptSSHHostKey(se.sshURL, hk.Key); err != nil {
		t.Fatal(err)
	}
	if err := se.phone.SetSSHKey(se.sshURL, se.key.PrivatePEM); err != nil {
		t.Fatal(err)
	}
	var err error
	if se.phID, err = se.phone.AddRepo(se.sshURL); err != nil {
		t.Fatal(err)
	}
}

// keyLeaks reports where the private key shows up in s.
func keyLeaks(t *testing.T, key *SSHKey, s string) string {
	t.Helper()
	blk, _ := pem.Decode(key.PrivatePEM)
	raw, err := ssh.ParseRawPrivateKey(key.PrivatePEM)
	if err != nil {
		t.Fatal(err)
	}
	seed := (*raw.(*ed25519.PrivateKey)).Seed()
	body := strings.ReplaceAll(string(pem.EncodeToMemory(blk)), "\n", "")
	for name, needle := range map[string]string{
		"PEM header": "PRIVATE KEY",
		"PEM body":   body[40:100],
		"seed hex":   hex.EncodeToString(seed),
		"seed raw":   string(seed),
	} {
		if strings.Contains(s, needle) {
			return name
		}
	}
	return ""
}

// checkNoKeyOnDisk: no file under dir holds the private key.
func checkNoKeyOnDisk(t *testing.T, key *SSHKey, dir string) {
	t.Helper()
	n := 0
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil || !fi.Mode().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		n++
		if w := keyLeaks(t, key, string(b)); w != "" {
			t.Fatalf("%s of the SSH private key found in %s", w, p)
		}
		return nil
	})
	if err != nil || n == 0 {
		t.Fatalf("walk %s: %v (%d files)", dir, err, n)
	}
}

func TestSSHURLs(t *testing.T) {
	for raw, want := range map[string]string{
		"git@github.com:owner/repo.git":              "ssh://git@github.com/owner/repo.git",
		"ssh://git@github.com/owner/repo":            "ssh://git@github.com/owner/repo",
		"ssh://git@ssh.github.com:443/o/r.git":       "ssh://git@ssh.github.com:443/o/r.git",
		"ssh://git@GitLab.com:22/g/sub/r.git/":       "ssh://git@gitlab.com/g/sub/r.git",
		"git@codeberg.org:me/vault.git":              "ssh://git@codeberg.org/me/vault.git",
		"ssh://forgejo@git.example.com:2222/o/r.git": "ssh://forgejo@git.example.com:2222/o/r.git",
	} {
		got, err := checkRepoURL(raw)
		if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"github.com:owner/repo.git",             // no user: owner/repo shorthand fails too
		"ssh://github.com/owner/repo.git",       // no user
		"git@127.0.0.1:o/r.git",                 // IP
		"git@localhost:o/r.git",                 // single label
		"git@github.com:/owner/repo.git",        // absolute
		"git@github.com:22:owner/repo.git",      // port in scp form
		"ssh://git@github.com/a/b/c.git",        // GitHub: exactly owner/repo
		"ssh://git@github.com/owner",            // one segment
		"ssh://git@github.com/o/r.git?x=1",      // query
		"ssh://git@gitlab.com.evil.example/o/r", // look-alike
		"ssh://git@host.example:0/o/r",          // port
		"ssh://git@host.example/o/../r",         // segment
		"ssh://g it@host.example/o/r",           // space
		"git@host.example:o/~r",                 // segment
	} {
		if got, err := checkRepoURL(raw); err == nil {
			t.Errorf("%s accepted as %q", raw, got)
		}
	}
	var info struct {
		URL, Host, Username string
		GitHub, SSH         bool
		Port                int
	}
	decodeJSON(t, mustStr(t)(RepoURLInfo("git@github.com:o/r.git")), &info)
	if !info.SSH || info.GitHub || info.Host != "github.com" || info.Port != 22 || info.URL != "ssh://git@github.com/o/r.git" || info.Username != "" {
		t.Fatalf("RepoURLInfo: %+v", info)
	}
	for raw, want := range map[string]string{
		"git@github.com:o/r.git":               "ssh://git@ssh.github.com:443/o/r.git",
		"ssh://git@gitlab.com/g/s/r.git":       "ssh://git@altssh.gitlab.com:443/g/s/r.git",
		"ssh://git@ssh.github.com:443/o/r.git": "",
		"git@codeberg.org:o/r.git":             "",
	} {
		if got, err := SSHAlternativeURL(raw); err != nil || got != want {
			t.Errorf("SSHAlternativeURL(%s) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if _, err := SSHAlternativeURL("https://github.com/o/r"); err == nil {
		t.Error("SSHAlternativeURL accepted https")
	}
	// IDs: the 443 front doors name the same repos as the main hosts
	c := NewClient(t.TempDir(), "")
	for raw, want := range map[string]string{
		"git@github.com:o/r.git":               "o_r",
		"ssh://git@ssh.github.com:443/o/r.git": "o_r",
		"ssh://git@altssh.gitlab.com:443/g/r":  "gitlab.com_g_r",
		"git@git.example.com:o/r.git":          "git.example.com_o_r",
	} {
		// Refused before any clone: no host key accepted (unlisted hosts) or
		// no deploy key (listed hosts need no accept step: rc2 K2;
		// altssh.gitlab.com:443 listed since the 2026-12-13 answers).
		_, err := c.AddRepo(raw)
		wantErr := "not accepted yet"
		if strings.Contains(raw, "github.com") || strings.Contains(raw, "gitlab.com") {
			wantErr = "no SSH key set"
		}
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: %v", raw, err)
		}
		u, _ := canonicalSSH(raw)
		id, _ := repoIDFromURL(u.canon)
		if h := sshIDHost(u.host); h != githubHost {
			id = h + "_" + id
		}
		if id != want {
			t.Errorf("%s: id %q, want %q", raw, id, want)
		}
	}
}

func TestGenerateAndSetSSHKey(t *testing.T) {
	k, err := GenerateSSHKey("git.example.com_owner/vault x")
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(k.PublicKey)
	if len(f) != 3 || f[0] != "ssh-ed25519" || f[2] != "pqvolt-git.example.com_owner-vault-x" {
		t.Fatalf("public key line %q", k.PublicKey)
	}
	if !bytes.HasPrefix(k.PrivatePEM, []byte("-----BEGIN OPENSSH PRIVATE KEY-----")) {
		t.Fatal("private key is not an OpenSSH PEM")
	}
	sg, err := parseSSHPrivateKey(k.PrivatePEM)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sg.PublicKey()))); got != f[0]+" "+f[1] {
		t.Fatal("public key does not match the private key")
	}
	if k2, _ := GenerateSSHKey(""); !strings.HasSuffix(k2.PublicKey, " pqvolt") || bytes.Equal(k2.PrivatePEM, k.PrivatePEM) {
		t.Fatalf("second key %q", k2.PublicKey)
	}

	c := NewClient(t.TempDir(), "")
	url := "git@git.example.com:owner/vault.git"
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecBlk, _ := ssh.MarshalPrivateKey(ec, "")
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	encBlk, _ := ssh.MarshalPrivateKeyWithPassphrase(edPriv, "", []byte("pw"))
	for name, pemb := range map[string][]byte{
		"ecdsa":      pem.EncodeToMemory(ecBlk),
		"passphrase": pem.EncodeToMemory(encBlk),
		"garbage":    []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----\n"),
	} {
		err := c.SetSSHKey(url, pemb)
		if err == nil {
			t.Errorf("%s key accepted", name)
			continue
		}
		if strings.Contains(err.Error(), "AAAA") || strings.Contains(err.Error(), "BEGIN") {
			t.Errorf("%s: error quotes the key: %v", name, err)
		}
	}
	if err := c.SetSSHKey("https://github.com/o/r", k.PrivatePEM); err == nil {
		t.Error("SetSSHKey accepted an https URL")
	}
	if err := c.SetSSHKey(url, k.PrivatePEM); err != nil || !c.hasSSHKey("ssh://git@git.example.com/owner/vault.git") {
		t.Fatalf("set: %v", err)
	}
	// the key is bound to exactly that repo URL
	if c.hasSSHKey("ssh://git@git.example.com/owner/other.git") {
		t.Fatal("key used for another repo")
	}
	if a := c.auth("ssh://git@git.example.com/owner/vault.git"); a == nil || keyLeaks(t, k, a.String()) != "" {
		t.Fatalf("auth String: %v", a)
	}
	if err := c.SetSSHKey(url, nil); err != nil || c.hasSSHKey("ssh://git@git.example.com/owner/vault.git") {
		t.Fatalf("remove: %v", err)
	}
	// no key: the auth fails before dialing, never nil (no agent fallback)
	a, ok := c.auth("ssh://git@git.example.com/owner/vault.git").(*sshAuth)
	if !ok {
		t.Fatal("auth for an ssh URL is not sshAuth")
	}
	if _, err := a.ClientConfig(); err == nil || !strings.Contains(err.Error(), "no SSH key set") {
		t.Fatalf("ClientConfig without key: %v", err)
	}
}

// Clone (blob:none), on-demand blob, join (push), sync and push over SSH;
// the host key is pinned only after the accept step; the private key is
// never on disk; no agent forwarding or other requests.
func TestSSHCloneSyncPush(t *testing.T) {
	li, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) { seedVault(t, d, false, lm) })
	srv := serveSSHGit(t, url, sshTestHost)
	key, err := GenerateSSHKey("vault")
	if err != nil {
		t.Fatal(err)
	}
	srv.authorize(key.PublicKey)
	sshURL := "git@" + sshTestHost + ":owner/vault.git"
	phone := NewClient(t.TempDir(), "")
	var errs []string
	note := func(err error) error {
		if err != nil {
			errs = append(errs, err.Error())
		}
		return err
	}
	// 1. nothing accepted: refused before any connection
	if _, err := phone.AddRepo(sshURL); note(err) == nil || !strings.Contains(err.Error(), "not accepted yet") {
		t.Fatalf("add without accepted host key: %v", err)
	}
	if _, err := phone.ListRemoteBranches(sshURL); note(err) == nil {
		t.Fatal("ls-remote without key and accepted host key")
	}
	if len(srv.cmds) != 0 {
		t.Fatalf("commands ran before the accept step: %v", srv.cmds)
	}
	// 2. preview: the server's key, no login
	var hk struct {
		URL, Host, Type, Fingerprint, Key, Pinned string
		Port                                      int
	}
	decodeJSON(t, mustStr(t)(phone.SSHHostKey(sshURL)), &hk)
	want := srv.host.PublicKey()
	if hk.Type != "ssh-ed25519" || hk.Fingerprint != ssh.FingerprintSHA256(want) || hk.Key != authorizedLine(want) ||
		hk.Host != sshTestHost || hk.Port != 22 || hk.Pinned != "" || hk.URL != "ssh://git@git.example.com/owner/vault.git" {
		t.Fatalf("SSHHostKey: %+v", hk)
	}
	if err := phone.AcceptSSHHostKey(sshURL, "ssh-ed25519 AAAA"); note(err) == nil {
		t.Fatal("bad host key accepted")
	}
	if err := phone.AcceptSSHHostKey(sshURL, hk.Key); err != nil {
		t.Fatal(err)
	}
	// 3. no deploy key yet
	if _, err := phone.AddRepo(sshURL); note(err) == nil || !strings.Contains(err.Error(), "no SSH key set") {
		t.Fatalf("add without key: %v", err)
	}
	if err := phone.SetSSHKey(sshURL, key.PrivatePEM); err != nil {
		t.Fatal(err)
	}
	var br struct{ Default string }
	decodeJSON(t, mustStr(t)(phone.ListRemoteBranches(sshURL)), &br)
	if br.Default == "" {
		t.Fatal("ListRemoteBranches over SSH: no default branch")
	}
	phID, err := phone.AddRepo(sshURL)
	if err != nil {
		t.Fatal(err)
	}
	if phID != "git.example.com_owner_vault" {
		t.Fatalf("id %q", phID)
	}
	// the pin is in the registry, the clone is partial
	r, err := phone.findRepo(phID)
	if err != nil || r.SSHHostKey != hk.Key || r.URL != hk.URL {
		t.Fatalf("registry entry %+v, %v", r, err)
	}
	if !repoPartial(t, phone, phID) {
		t.Fatal("not a partial clone over SSH")
	}
	ups := srv.uploadsAtLeast(t, 3)
	if len(ups) < 3 || ups[len(ups)-2].filter != "blob:none" || ups[len(ups)-1].filter != "" {
		t.Fatalf("upload-pack requests %+v (want ls-remote, blob:none fetch, head blobs)", ups)
	}
	if got, head := cloneObjects(t, phone, phID, plumbing.BlobObject), headBlobs(t, strings.TrimPrefix(url, "file://"), "HEAD"); len(got) != len(head) {
		t.Fatalf("phone has %d blobs, head %d", len(got), len(head))
	}
	// adding again returns the same ID
	if id, err := phone.AddRepo("ssh://git@git.example.com/owner/vault.git"); err != nil || id != phID {
		t.Fatalf("add again: %q, %v", id, err)
	}

	// 4. join pushes over SSH; the laptop grants; sync; push; laptop reads
	lap := NewClient(t.TempDir(), "")
	lapID, err := lap.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	if err := lap.Unlock(lapID, "demo", "default", li.id, li.ck, li.s, li.blob); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v2", "v3"} {
		if err := lap.Put(lapID, "demo", "default", "API_KEY", v); err != nil {
			t.Fatal(err)
		}
		if err := lap.Push(lapID, "API_KEY "+v); err != nil {
			t.Fatal(err)
		}
	}
	pi := &identity{id: "wvanl-pixel-abcdef12", ck: newP256(t), s: softSealer(t)}
	if pi.blob, err = phone.Join(phID, pi.id, "Pixel", pi.ck, pi.s); err != nil {
		t.Fatal(err)
	}
	if err := lap.Sync(lapID); err != nil {
		t.Fatal(err)
	}
	if err := lap.Grant(lapID, "demo", "default", pi.id); err != nil {
		t.Fatal(err)
	}
	if err := lap.Push(lapID, "grant phone"); err != nil {
		t.Fatal(err)
	}
	if err := phone.Sync(phID); err != nil {
		t.Fatal(err)
	}
	if err := phone.Unlock(phID, "demo", "default", pi.id, pi.ck, pi.s, pi.blob); err != nil {
		t.Fatal(err)
	}
	if v := mustStr(t)(phone.Reveal(phID, "demo", "default", "API_KEY")); v != "v3" {
		t.Fatalf("API_KEY = %q", v)
	}
	if err := phone.Put(phID, "demo", "default", "FROM_PHONE", "ssh"); err != nil {
		t.Fatal(err)
	}
	if err := phone.Push(phID, "from phone"); err != nil {
		t.Fatal(err)
	}
	if err := lap.Sync(lapID); err != nil {
		t.Fatal(err)
	}
	if v := mustStr(t)(lap.Reveal(lapID, "demo", "default", "FROM_PHONE")); v != "ssh" {
		t.Fatalf("laptop FROM_PHONE = %q", v)
	}
	cliGit(t, strings.TrimPrefix(url, "file://"), "fsck", "--connectivity-only")
	// an old version is fetched on demand over SSH (one blob)
	g, err := phone.open(phone.repoDir(phID))
	if err != nil {
		t.Fatal(err)
	}
	bare := strings.TrimPrefix(url, "file://")
	// (the v2 commit was never the phone's HEAD: its API_KEY blob is not here)
	v2 := cliGit(t, bare, "log", "--format=%H", "--grep", "API_KEY v2")
	fc, err := g.r.CommitObject(plumbing.NewHash(v2))
	if err != nil {
		t.Fatal(err)
	}
	p := apiKeyPath(t, bare, v2)
	n := len(srv.settled())
	data, _, ok, err := g.fileAt(fc, p)
	if err != nil || !ok || strings.TrimSpace(string(data)) != cliGit(t, bare, "show", v2+":"+p) {
		t.Fatalf("old version over SSH: ok=%v err=%v", ok, err)
	}
	if u := srv.uploadsAtLeast(t, n+1)[n:]; len(u) != 1 || u[0].wants != 1 || u[0].filter != "" {
		t.Fatalf("blob request %+v", u)
	}

	// 5. never: agent forwarding, pty, env, shell, other channels
	srv.mu.Lock()
	odd := append([]string(nil), srv.odd...)
	cmds := append([]string(nil), srv.cmds...)
	srv.mu.Unlock()
	if len(odd) != 0 {
		t.Fatalf("unexpected SSH requests: %v", odd)
	}
	for _, c := range cmds {
		if c != "git-upload-pack '/owner/vault.git'" && c != "git-receive-pack '/owner/vault.git'" {
			t.Fatalf("command %q", c)
		}
	}
	// 6. the private key is nowhere on disk and in no error
	checkNoKeyOnDisk(t, key, phone.dataDir)
	for _, e := range errs {
		if w := keyLeaks(t, key, e); w != "" {
			t.Fatalf("%s in error %q", w, e)
		}
	}
}

func apiKeyPath(t *testing.T, bare, rev string) string {
	t.Helper()
	for _, f := range strings.Split(cliGit(t, bare, "ls-tree", "-r", "--name-only", rev), "\n") {
		if strings.Contains(f, "API_KEY") {
			return f
		}
	}
	t.Fatal("no API_KEY file")
	return ""
}

// A changed host key is refused by every operation, shown as "changed" by
// SSHHostKey, and cannot be accepted over the pin.
func TestSSHChangedHostKeyRefused(t *testing.T) {
	se := setupSSHOrg(t)
	pin := mustRepo(t, se.phone, se.phID).SSHHostKey
	newKey := se.ssrv.setHostKey(t)
	n := len(se.ssrv.uploads())
	err := se.phone.Sync(se.phID)
	t.Logf("sync: %v", err)
	if err == nil || !errors.Is(err, errHostKeyChanged) || !strings.Contains(err.Error(), ssh.FingerprintSHA256(newKey)) {
		t.Fatalf("sync with a changed host key: %v", err)
	}
	if w := keyLeaks(t, se.key, err.Error()); w != "" {
		t.Fatalf("%s in %v", w, err)
	}
	if err := se.phone.Push(se.phID, "x"); err == nil || !errors.Is(err, errHostKeyChanged) {
		t.Fatalf("push with a changed host key: %v", err)
	}
	if len(se.ssrv.uploads()) != n {
		t.Fatal("upload-pack ran with a changed host key")
	}
	var hk struct{ Key, Pinned string }
	decodeJSON(t, mustStr(t)(se.phone.SSHHostKey(se.sshURL)), &hk)
	if hk.Pinned != "changed" {
		t.Fatalf("SSHHostKey pinned = %q", hk.Pinned)
	}
	if err := se.phone.AcceptSSHHostKey(se.sshURL, hk.Key); err == nil || !errors.Is(err, errHostKeyChanged) {
		t.Fatalf("accept over a pin: %v", err)
	}
	if got := mustRepo(t, se.phone, se.phID).SSHHostKey; got != pin {
		t.Fatal("pin replaced")
	}
	// a new Client on the same data dir still refuses (the pin is on disk)
	c2 := NewClient(se.phone.dataDir, "")
	if err := c2.SetSSHKey(se.sshURL, se.key.PrivatePEM); err != nil {
		t.Fatal(err)
	}
	if err := c2.Sync(se.phID); err == nil || !errors.Is(err, errHostKeyChanged) {
		t.Fatalf("new client: %v", err)
	}
	// a host key accepted for a not-yet-added repo is enforced at the clone
	c3 := NewClient(t.TempDir(), "")
	if err := c3.AcceptSSHHostKey(se.sshURL, pin); err != nil {
		t.Fatal(err)
	}
	if err := c3.SetSSHKey(se.sshURL, se.key.PrivatePEM); err != nil {
		t.Fatal(err)
	}
	if _, err := c3.AddRepo(se.sshURL); err == nil || !errors.Is(err, errHostKeyChanged) {
		t.Fatalf("add with another accepted key: %v", err)
	}
	if rs, _ := c3.loadRepos(); len(rs) != 0 {
		t.Fatal("repo added")
	}
}

func mustRepo(t *testing.T, c *Client, id string) *repoEntry {
	t.Helper()
	r, err := c.findRepo(id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A server that no longer has a key of the pinned type: refused as a
// changed host key.
func TestSSHPinnedTypeGone(t *testing.T) {
	se := setupSSHOrg(t)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sg, err := ssh.NewSignerFromKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	se.ssrv.mu.Lock()
	se.ssrv.host = sg
	se.ssrv.mu.Unlock()
	if err := se.phone.Sync(se.phID); err == nil || !errors.Is(err, errHostKeyChanged) {
		t.Fatalf("sync: %v", err)
	}
}

// A key the server does not know is refused, with a deploy-key hint and
// no key material in the error.
func TestSSHWrongKeyRefused(t *testing.T) {
	se := setupSSHOrg(t)
	other, err := GenerateSSHKey("other")
	if err != nil {
		t.Fatal(err)
	}
	if err := se.phone.SetSSHKey(se.sshURL, other.PrivatePEM); err != nil {
		t.Fatal(err)
	}
	err = se.phone.Sync(se.phID)
	t.Logf("sync: %v", err)
	if err == nil || !strings.Contains(err.Error(), "deploy key") {
		t.Fatalf("sync with a wrong key: %v", err)
	}
	for _, k := range []*SSHKey{se.key, other} {
		if w := keyLeaks(t, k, err.Error()); w != "" {
			t.Fatalf("%s in %v", w, err)
		}
	}
	// a fresh add with the wrong key fails and leaves nothing
	c := NewClient(t.TempDir(), "")
	var hk struct{ Key string }
	decodeJSON(t, mustStr(t)(c.SSHHostKey(se.sshURL)), &hk)
	if err := c.AcceptSSHHostKey(se.sshURL, hk.Key); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSSHKey(se.sshURL, other.PrivatePEM); err != nil {
		t.Fatal(err)
	}
	_, err = c.AddRepo(se.sshURL)
	if err == nil || !strings.Contains(err.Error(), "deploy key") || keyLeaks(t, other, err.Error()) != "" {
		t.Fatalf("add with a wrong key: %v", err)
	}
	if rs, _ := c.loadRepos(); len(rs) != 0 {
		t.Fatal("repo added")
	}
	if _, err := os.Stat(c.repoDir("git.example.com_owner_vault")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("clone left behind: %v", err)
	}
}

// S0 over SSH: a rewritten remote history is refused, then accepted.
func TestSSHRewriteRefused(t *testing.T) {
	se := setupSSHOrg(t)
	rewriteRemote(t, se.url, amendLast)
	checkRefused(t, se.phone.Sync(se.phID))
	var st struct {
		Rewritten bool   `json:"rewritten"`
		Remote    string `json:"remote"`
	}
	decodeJSON(t, mustStr(t)(se.phone.RewriteStatus(se.phID)), &st)
	if !st.Rewritten {
		t.Fatal("RewriteStatus: not rewritten")
	}
	if err := se.phone.AcceptRewrite(se.phID, st.Remote); err != nil {
		t.Fatal(err)
	}
	if err := se.phone.Sync(se.phID); err != nil {
		t.Fatal(err)
	}
}

// A server that stops serving blobs by id: reading an old version is an
// error, never "absent".
func TestSSHMissingBlobIsAnError(t *testing.T) {
	se := setupSSHOrg(t)
	bare := strings.TrimPrefix(se.url, "file://")
	cliGit(t, bare, "config", "uploadpack.allowReachableSHA1InWant", "false")
	g, err := se.phone.open(se.phone.repoDir(se.phID))
	if err != nil {
		t.Fatal(err)
	}
	first := cliGit(t, bare, "rev-list", "--max-parents=0", "HEAD")
	fc, err := g.r.CommitObject(plumbing.NewHash(first))
	if err != nil {
		t.Fatal(err)
	}
	_, _, ok, err := g.fileAt(fc, apiKeyPath(t, bare, first))
	t.Logf("read: %v", err)
	if err == nil || ok || !strings.Contains(err.Error(), "fetch the missing file contents") {
		t.Fatalf("refused blob: ok=%v err=%v, want an error", ok, err)
	}
}

// An SSH server that does not serve blobs by id (no
// allow-reachable-sha1-in-want): a full clone, never a partial one that
// could not read its files later.
func TestSSHFullCloneWithoutBlobWants(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) { seedVault(t, d, false, lm) })
	srv := serveSSHGit(t, url, sshTestHost)
	bare := strings.TrimPrefix(url, "file://")
	cliGit(t, bare, "config", "uploadpack.allowReachableSHA1InWant", "false")
	key, err := GenerateSSHKey("vault")
	if err != nil {
		t.Fatal(err)
	}
	srv.authorize(key.PublicKey)
	se := &sshEnv{partialEnv: &partialEnv{orgEnv: &orgEnv{url: url, phone: NewClient(t.TempDir(), "")}},
		ssrv: srv, sshURL: "ssh://git@" + sshTestHost + "/owner/vault.git", key: key}
	se.acceptAndAdd(t)
	if repoPartial(t, se.phone, se.phID) {
		t.Fatal("partial clone from a server that refuses blob wants")
	}
	if got, all := cloneObjects(t, se.phone, se.phID, plumbing.BlobObject), bareObjects(t, bare, "blob"); len(got) != len(all) {
		t.Fatalf("phone %d blobs, remote %d", len(got), len(all))
	}
	for _, u := range srv.settled() {
		if u.filter != "" {
			t.Fatalf("filter sent: %+v", u)
		}
	}
	if err := se.phone.Sync(se.phID); err != nil {
		t.Fatal(err)
	}
}

// Port 22 unreachable on github.com: the error names the port-443 URL.
func TestSSHUnreachableSuggests443(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close() // nothing listens there now
	routeSSH(t, fakeSSHConfig{"github.com": {"127.0.0.1", port}, "git.example.com": {"127.0.0.1", port}})
	c := NewClient(t.TempDir(), "")
	_, err = c.SSHHostKey("git@github.com:o/r.git")
	if err == nil || !strings.Contains(err.Error(), "ssh://git@ssh.github.com:443/o/r.git") {
		t.Fatalf("unreachable github.com: %v", err)
	}
	_, err = c.SSHHostKey("git@git.example.com:o/r.git")
	if err == nil || strings.Contains(err.Error(), ":443/") {
		t.Fatalf("unreachable other host: %v", err)
	}
	if _, err := strconv.Atoi(port); err != nil {
		t.Fatal(err)
	}
}
