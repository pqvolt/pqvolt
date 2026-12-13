package mobile

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A repo's own token wins over the host token (and the GitHub token), is
// sent only for exactly that repo (".git" optional) on its host and port
// over https, and the host token stays the fallback for every other repo.
func TestRepoTokenAuthOrder(t *testing.T) {
	c := NewClient(t.TempDir(), "ghtok")
	if err := c.SetHostToken("gitlab.com", "", "hosttok"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetRepoToken("https://gitlab.com/grp/sub/vault.git", "", "repotok"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetRepoToken("acme/secret", "bob", "ghrepotok"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetRepoToken("https://git.example.com:8443/t/v", "", "porttok"); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ raw, req, want string }{
		// the repo's own token, both spellings of the repo
		{"https://gitlab.com/grp/sub/vault.git", "https://gitlab.com/grp/sub/vault.git/info/refs", basic("oauth2", "repotok")},
		{"https://gitlab.com/grp/sub/vault", "https://gitlab.com/grp/sub/vault/git-upload-pack", basic("oauth2", "repotok")},
		{"https://GitLab.com:443/grp/sub/vault", "https://gitlab.com/grp/sub/vault.git/info/refs", basic("oauth2", "repotok")},
		{"https://github.com/acme/secret", "https://github.com/acme/secret/info/refs", basic("bob", "ghrepotok")},
		{"https://git.example.com:8443/t/v.git", "https://git.example.com:8443/t/v.git/info/refs", basic("oauth2", "porttok")},
		// another repo of the same host: the host token / GitHub token
		{"https://gitlab.com/grp/sub/other", "https://gitlab.com/grp/sub/other/info/refs", basic("oauth2", "hosttok")},
		{"https://gitlab.com/grp/sub", "https://gitlab.com/grp/sub/info/refs", basic("oauth2", "hosttok")},
		{"https://gitlab.com/grp/sub/vault2", "https://gitlab.com/grp/sub/vault2/info/refs", basic("oauth2", "hosttok")},
		{"https://github.com/acme/public", "https://github.com/acme/public/info/refs", basic("x-access-token", "ghtok")},
		// no host token and not the repo: nothing
		{"https://git.example.com:8443/t/w", "https://git.example.com:8443/t/w/info/refs", ""},
		{"https://git.example.com/t/v", "https://git.example.com/t/v/info/refs", ""},
		// never over http or another scheme
		{"http://gitlab.com/grp/sub/vault", "http://gitlab.com/grp/sub/vault/info/refs", ""},
		{"file:///gitlab.com/grp/sub/vault", "file:///gitlab.com/grp/sub/vault", ""},
	}
	for _, tc := range cases {
		if got := authHeader(t, c, tc.raw, tc.req); got != tc.want {
			t.Errorf("auth(%s) on %s = %q, want %q", tc.raw, tc.req, decodeBasic(got), decodeBasic(tc.want))
		}
	}
	// the repo token's auth is bound to its host, port, https and path
	for _, other := range []string{
		"https://evil.example.com/grp/sub/vault/info/refs",
		"http://gitlab.com/grp/sub/vault/info/refs",
		"https://gitlab.com:8443/grp/sub/vault/info/refs",
		"https://gitlab.com/grp/sub/other/info/refs",
		"https://gitlab.com/grp/sub/vault2/info/refs",
		"https://gitlab.com/grp/sub/info/refs",
		"https://user@gitlab.com/grp/sub/vault/info/refs",
	} {
		if got := authHeader(t, c, "https://gitlab.com/grp/sub/vault", other); strings.Contains(decodeBasic(got), "repotok") {
			t.Errorf("repo token set on a request to %s", other)
		}
	}
	if !c.HasRepoToken("https://gitlab.com/grp/sub/vault") || !c.HasRepoToken("https://github.com/acme/secret.git") {
		t.Fatal("HasRepoToken false for a stored repo token")
	}
	if c.HasRepoToken("https://gitlab.com/grp/sub/other") || c.HasRepoToken("git@gitlab.com:grp/sub/vault.git") || c.HasRepoToken("junk") {
		t.Fatal("HasRepoToken true for a repo without one")
	}
	if got := c.tokenLabel("https://gitlab.com/grp/sub/vault.git"); got != "repo token for https://gitlab.com/grp/sub/vault" {
		t.Fatalf("label %q", got)
	}
	if got := c.tokenLabel("https://gitlab.com/grp/sub/other"); got != "token for gitlab.com" {
		t.Fatalf("label %q", got)
	}

	// "" removes it: back to the host token
	if err := c.SetRepoToken("https://gitlab.com/grp/sub/vault", "", ""); err != nil {
		t.Fatal(err)
	}
	if c.HasRepoToken("https://gitlab.com/grp/sub/vault.git") {
		t.Fatal("removed repo token still listed")
	}
	if got := authHeader(t, c, "https://gitlab.com/grp/sub/vault.git", "https://gitlab.com/grp/sub/vault.git/info/refs"); got != basic("oauth2", "hosttok") {
		t.Fatalf("after removing the repo token: %q", decodeBasic(got))
	}
	// a GitHub repo without a repo token uses NewClient's token as before
	if err := c.SetRepoToken("https://github.com/acme/secret", "", ""); err != nil {
		t.Fatal(err)
	}
	if got := authHeader(t, c, "https://github.com/acme/secret", "https://github.com/acme/secret/info/refs"); got != basic("x-access-token", "ghtok") {
		t.Fatalf("GitHub fallback: %q", decodeBasic(got))
	}
	// without a GitHub token, a GitHub repo token still works
	c2 := NewClient(t.TempDir(), "")
	if err := c2.SetRepoToken("https://github.com/acme/secret", "", "only"); err != nil {
		t.Fatal(err)
	}
	if got := authHeader(t, c2, "https://github.com/acme/secret", "https://github.com/acme/secret/info/refs"); got != basic("x-access-token", "only") {
		t.Fatalf("GitHub repo token: %q", decodeBasic(got))
	}
	if got := authHeader(t, c2, "https://github.com/acme/other", "https://github.com/acme/other/info/refs"); got != "" {
		t.Fatalf("GitHub repo token sent for another repo: %q", decodeBasic(got))
	}
}

func TestSetRepoTokenRefusals(t *testing.T) {
	c := NewClient(t.TempDir(), "")
	const tok = "SECRET-repo-tok"
	bad := []struct{ repo, user, token string }{
		{"git@gitlab.com:grp/vault.git", "", tok},       // SSH: the deploy key
		{"ssh://git@gitlab.com/grp/vault.git", "", tok}, // SSH
		{"http://gitlab.com/grp/vault", "", tok},        // not https
		{"https://gitlab.com/vault", "", tok},           // not a repo path
		{"https://user@gitlab.com/grp/vault", "", tok},  // no userinfo
		{"https://localhost/grp/vault", "", tok},        // not a public host
		{"file:///tmp/vault", "", tok},
		{"", "", tok},
		{"https://gitlab.com/grp/vault", "a:b", tok},                          // ':' in a Basic user name
		{"https://gitlab.com/grp/vault", "a\nb", tok},                         // control characters
		{"https://gitlab.com/grp/vault", "", tok + "\nx"},                     // control characters
		{"https://gitlab.com/grp/vault", "", tok + "\tx"},                     // whitespace
		{"https://gitlab.com/grp/vault", "", tok + " x"},                      // space
		{"https://gitlab.com/grp/vault", "", tok + " x"},                      // non-ASCII space
		{"https://gitlab.com/grp/vault", "", tok + strings.Repeat("x", 4096)}, // too long
		{"https://gitlab.com/grp/vault", strings.Repeat("u", 257), tok},       // too long
	}
	for _, b := range bad {
		err := c.SetRepoToken(b.repo, b.user, b.token)
		if err == nil {
			t.Errorf("SetRepoToken(%q, %q, <token>) accepted", b.repo, b.user)
			continue
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("SetRepoToken error shows the token: %v", err)
		}
	}
	if err := c.SetRepoToken("git@gitlab.com:grp/vault.git", "", tok); err != errRepoTokenSSH {
		t.Errorf("SSH repo error = %v", err)
	}
	if len(c.repoCreds) != 0 {
		t.Fatalf("refused SetRepoToken stored %d entries", len(c.repoCreds))
	}
	// removing a token that was never set is fine
	if err := c.SetRepoToken("https://gitlab.com/grp/vault", "", ""); err != nil {
		t.Fatal(err)
	}
}

// https test repo under hosts' git.example.com, served by git http-backend
// requiring user:token; returns the repo URL and the file:// remote.
func repoTokenServer(t *testing.T, hosts *tlsHosts, user, token string, rec *recorder) (string, string) {
	t.Helper()
	_, lm := laptop(t)
	fileURL := newRemote(t, "vault", func(dir string) { seedVault(t, dir, false, lm) })
	bare := strings.TrimPrefix(fileURL, "file://")
	root := filepath.Dir(filepath.Dir(bare))
	if out, err := exec.Command("git", "--git-dir", bare, "config", "http.receivepack", "true").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v %s", err, out)
	}
	hosts.serve(t, "git.example.com", gitHTTPBackend(t, root, user, token, rec))
	return "https://git.example.com/owner/vault.git", fileURL
}

// End to end: the repo token is used over the host token for clone, push and
// sync; it is not sent for another repo of the host; errors never show it;
// RemoveRepo forgets it.
func TestRepoTokenCloneSyncPush(t *testing.T) {
	refuseLocal(t)
	hosts := newTLSHosts(t)
	var rec recorder
	repoURL, fileURL := repoTokenServer(t, hosts, "alice", "SECRET-repo", &rec)

	c := NewClient(t.TempDir(), "SECRET-gh")
	if err := c.SetHostToken("git.example.com", "alice", "SECRET-host"); err != nil {
		t.Fatal(err)
	}
	// a wrong repo token: refused by the server, the error names the repo
	// token and never shows a value
	if err := c.SetRepoToken(repoURL, "alice", "SECRET-wrong"); err != nil {
		t.Fatal(err)
	}
	_, err := c.AddRepo(repoURL)
	if err == nil {
		t.Fatal("AddRepo with a wrong repo token succeeded")
	}
	if !strings.Contains(err.Error(), "repo token for https://git.example.com/owner/vault") || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("AddRepo error: %v", err)
	}
	if rec.sawToken("SECRET-host") {
		t.Fatal("the host token was sent although the repo has its own")
	}

	if err := c.SetRepoToken("https://git.example.com/owner/vault", "alice", "SECRET-repo"); err != nil {
		t.Fatal(err)
	}
	id, err := c.AddRepo(repoURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.repoDir(id), "NOTE.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Push(id, "note"); err != nil {
		t.Fatal(err)
	}
	obs := fresh(t, fileURL)
	if b, err := os.ReadFile(filepath.Join(obs, "NOTE.md")); err != nil || string(b) != "hi\n" {
		t.Fatalf("push did not reach the remote: %q %v", b, err)
	}
	if err := c.Sync(id); err != nil {
		t.Fatal(err)
	}
	if rec.sawToken("SECRET-host") || rec.sawToken("SECRET-gh") {
		t.Fatal("the host or GitHub token was sent for a repo with its own token")
	}

	// another repo of the same host gets the host token, never the repo token
	rec.mu.Lock()
	n := len(rec.auths)
	rec.mu.Unlock()
	if _, err := c.AddRepo("https://git.example.com/owner/other.git"); err == nil {
		t.Fatal("AddRepo of a missing repo succeeded")
	}
	rec.mu.Lock()
	for i := n; i < len(rec.auths); i++ {
		if strings.Contains(decodeBasic(rec.auths[i]), "SECRET-repo") {
			t.Errorf("repo token sent for another repo: %s", rec.paths[i])
		}
	}
	sawHost := false
	for i := n; i < len(rec.auths); i++ {
		sawHost = sawHost || strings.Contains(decodeBasic(rec.auths[i]), "SECRET-host")
	}
	rec.mu.Unlock()
	if !sawHost {
		t.Error("another repo of the host did not get the host token")
	}

	// RemoveRepo forgets the repo token
	if err := c.RemoveRepo(id); err != nil {
		t.Fatal(err)
	}
	if c.HasRepoToken(repoURL) {
		t.Fatal("RemoveRepo kept the repo token")
	}
}

// A redirect from the repo's host to another host or to plain http never
// carries the repo token.
func TestRedirectNeverCarriesTheRepoToken(t *testing.T) {
	refuseLocal(t)
	hosts := newTLSHosts(t)
	var evil, origin recorder
	hosts.serve(t, "evil.example.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evil.note(r)
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		http.Error(w, "auth", http.StatusUnauthorized)
	}))
	hosts.serve(t, "git.example.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin.note(r)
		http.Redirect(w, r, "https://evil.example.com"+r.URL.RequestURI(), http.StatusFound)
	}))
	c := NewClient(t.TempDir(), "")
	if err := c.SetRepoToken("https://git.example.com/acme/vault", "", "SECRET-rt"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddRepo("https://git.example.com/acme/vault.git"); err == nil {
		t.Fatal("clone through a redirect to another host succeeded")
	} else if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error shows the token: %v", err)
	}
	if !origin.sawToken("SECRET-rt") {
		t.Fatalf("the repo's own host never got the token (requests %v)", origin.paths)
	}
	if len(evil.paths) == 0 {
		t.Fatal("the redirect was not followed at all: the test proves nothing")
	}
	if evil.anyAuth() {
		t.Fatalf("credentials sent to the redirect target: %v", evil.auths)
	}
	var plain recorder
	ps := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain.note(r)
		http.Error(w, "no", http.StatusNotFound)
	}))
	defer ps.Close()
	hosts.serve(t, "down.example.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, ps.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	if err := c.SetRepoToken("https://down.example.com/acme/vault", "", "SECRET-down"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddRepo("https://down.example.com/acme/vault.git"); err == nil {
		t.Fatal("clone through an https -> http redirect succeeded")
	}
	if plain.anyAuth() {
		t.Fatalf("credentials sent over http: %v", plain.auths)
	}
}
