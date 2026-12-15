package mobile

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// stubFree replaces the free space of every volume for one test.
func stubFree(t *testing.T, fn func(dir string) (int64, error)) {
	t.Helper()
	old := freeSpaceFunc
	freeSpaceFunc = fn
	t.Cleanup(func() { freeSpaceFunc = old })
}

// plentyThenLow reports plenty of free space for the first n checks, then
// exactly the reserve (below what the next chunk needs).
func plentyThenLow(n int) func(string) (int64, error) {
	calls := 0
	return func(string) (int64, error) {
		calls++
		if calls <= n {
			return 1 << 40, nil
		}
		return MinFreeBytes, nil
	}
}

func writeRandom(t *testing.T, p string, n int) {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFreeSpaceReal(t *testing.T) {
	c := NewClient(t.TempDir(), "")
	n, err := c.FreeSpace()
	if err != nil {
		t.Skipf("free space unknown here: %v", err)
	}
	if n <= 0 {
		t.Fatalf("free space %d", n)
	}
}

func TestDirSizeKnownTree(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "a", "b"), 0o755)
	os.WriteFile(filepath.Join(d, "x"), make([]byte, 100), 0o644)
	os.WriteFile(filepath.Join(d, "a", "y"), make([]byte, 2000), 0o644)
	os.WriteFile(filepath.Join(d, "a", "b", "z"), make([]byte, 30000), 0o644)
	out := t.TempDir()
	writeRandom(t, filepath.Join(out, "huge"), 1<<20)
	link := filepath.Join(d, "l")
	if err := os.Symlink(filepath.Join(out, "huge"), link); err != nil {
		t.Fatal(err)
	}
	li, _ := os.Lstat(link)
	n, err := dirSize(d)
	if err != nil {
		t.Fatal(err)
	}
	if want := 32100 + li.Size(); n != want { // the link itself, never its target
		t.Fatalf("size %d, want %d", n, want)
	}
}

func TestRepoSize(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) {
		seedVault(t, d, false, lm)
		writeRandom(t, filepath.Join(d, "blob.bin"), 1<<20)
	})
	c := NewClient(t.TempDir(), "")
	id, err := c.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	n, err := c.RepoSize(id)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := dirSize(c.repoDir(id))
	if n != want || n < 2<<20 { // the file in the worktree and in the pack
		t.Fatalf("RepoSize %d, dir %d", n, want)
	}
	if _, err := c.RepoSize("nope"); err == nil {
		t.Fatal("RepoSize of an unknown repo")
	}
}

func TestSpaceReaderChecksEveryFewMiB(t *testing.T) {
	calls := 0
	stubFree(t, func(string) (int64, error) { calls++; return 1 << 40, nil })
	sr := &spaceReader{r: bytes.NewReader(make([]byte, 10<<20)), dir: t.TempDir()}
	if n, err := io.CopyBuffer(io.Discard, sr, make([]byte, 32<<10)); err != nil || n != 10<<20 {
		t.Fatalf("%d %v", n, err)
	}
	if calls != 2 {
		t.Fatalf("%d free space checks for 10 MiB, want 2", calls)
	}
	// unknown free space never stops a download
	stubFree(t, func(string) (int64, error) { return 0, errors.New("unknown") })
	sr = &spaceReader{r: bytes.NewReader(make([]byte, 10<<20)), dir: t.TempDir()}
	if _, err := io.Copy(io.Discard, sr); err != nil {
		t.Fatal(err)
	}
}

func TestAddRepoRefusedBelowReserve(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) { seedVault(t, d, false, lm) })
	c := NewClient(t.TempDir(), "")
	stubFree(t, func(string) (int64, error) { return MinFreeBytes - 1, nil })
	_, err := c.AddRepo(url)
	if !errors.Is(err, errLowSpace) || !strings.HasPrefix(err.Error(), "not enough free space") {
		t.Fatalf("got %v", err)
	}
	if ents, _ := os.ReadDir(c.reposDir()); len(ents) != 0 {
		t.Fatalf("clone dir left: %v", ents)
	}
	if s, _ := c.ListRepos(); s != "[]" {
		t.Fatal(s)
	}
	// enough for the reserve: added
	stubFree(t, func(string) (int64, error) { return MinFreeBytes + 64<<20, nil })
	if _, err := c.AddRepo(url); err != nil {
		t.Fatal(err)
	}
}

func TestAddRepoRefusedBelowReservePlusEstimate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"size": 20480}`) // 20 MiB
	}))
	defer srv.Close()
	oldBase := githubAPIBase
	githubAPIBase = srv.URL
	t.Cleanup(func() { githubAPIBase = oldBase })
	c := NewClient(t.TempDir(), "")
	if n, err := c.EstimateRepoSize("https://github.com/o/big"); err != nil || n != 20<<20 {
		t.Fatalf("%d %v", n, err)
	}
	stubFree(t, func(string) (int64, error) { return MinFreeBytes + 10<<20, nil })
	// refused before any git request (no network: the check comes first)
	_, err := c.AddRepo("https://github.com/o/big.git")
	if !errors.Is(err, errLowSpace) || !strings.Contains(err.Error(), "about 20 MiB more") {
		t.Fatalf("got %v", err)
	}
}

func TestCloneStoppedByGuardLeavesNoDir(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) {
		seedVault(t, d, false, lm)
		writeRandom(t, filepath.Join(d, "big.bin"), 12<<20)
	})
	c := NewClient(t.TempDir(), "")
	stubFree(t, plentyThenLow(2)) // AddRepo's and the download's start checks pass
	_, err := c.AddRepo(url)
	if !errors.Is(err, errLowSpace) {
		t.Fatalf("got %v", err)
	}
	if ents, _ := os.ReadDir(c.reposDir()); len(ents) != 0 {
		t.Fatalf("partial clone left: %v", ents)
	}
	if s, _ := c.ListRepos(); s != "[]" {
		t.Fatal(s)
	}
}

func TestSyncStoppedByGuardKeepsOldState(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) { seedVault(t, d, false, lm) })
	c := NewClient(t.TempDir(), "")
	id, err := c.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	dir := c.repoDir(id)
	r, _ := git.PlainOpen(dir)
	head0, _ := r.Head()
	remRef := plumbing.NewRemoteReferenceName(remoteName, head0.Name().Short())
	rem0, _ := r.Reference(remRef, true)
	projects0, err := c.ListProjects(id)
	if err != nil {
		t.Fatal(err)
	}
	remoteCommit(t, url, "big", func(d string) { writeRandom(t, filepath.Join(d, "big.bin"), 12<<20) })

	// below the reserve: not even started
	stubFree(t, func(string) (int64, error) { return MinFreeBytes - 1, nil })
	if err := c.Sync(id); !errors.Is(err, errLowSpace) {
		t.Fatalf("got %v", err)
	}
	// stopped halfway
	stubFree(t, plentyThenLow(1))
	if err := c.Sync(id); !errors.Is(err, errLowSpace) {
		t.Fatalf("got %v", err)
	}
	r, _ = git.PlainOpen(dir)
	head1, _ := r.Head()
	rem1, _ := r.Reference(remRef, true)
	if head1.Hash() != head0.Hash() || rem1.Hash() != rem0.Hash() {
		t.Fatalf("refs moved: head %s -> %s, remote %s -> %s", head0.Hash(), head1.Hash(), rem0.Hash(), rem1.Hash())
	}
	if _, err := r.CommitObject(head1.Hash()); err != nil {
		t.Fatal(err)
	}
	if ms, _ := filepath.Glob(filepath.Join(dir, ".git", "objects", "pack", "tmp_pack_*")); len(ms) != 0 {
		t.Fatalf("partial pack left: %v", ms)
	}
	if _, err := os.Stat(filepath.Join(dir, "big.bin")); !os.IsNotExist(err) {
		t.Fatalf("big.bin in the worktree: %v", err)
	}
	if p, err := c.ListProjects(id); err != nil || p != projects0 {
		t.Fatalf("%q %v", p, err)
	}
	// space again: the same sync completes
	stubFree(t, func(string) (int64, error) { return 1 << 40, nil })
	if err := c.Sync(id); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "big.bin")); err != nil || fi.Size() != 12<<20 {
		t.Fatalf("%v %v", fi, err)
	}
}

func TestEstimateRepoSize(t *testing.T) {
	var gotAuth, gotPath string
	status, body, delay := 200, `{"id":1,"size":1234}`, time.Duration(0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		time.Sleep(delay)
		if status == http.StatusFound {
			http.Redirect(w, r, "/elsewhere", status)
			return
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	oldBase, oldTimeout := githubAPIBase, estimateTimeout
	githubAPIBase, estimateTimeout = srv.URL, 200*time.Millisecond
	t.Cleanup(func() { githubAPIBase, estimateTimeout = oldBase, oldTimeout })

	c := NewClient(t.TempDir(), "ghtok")
	if n, err := c.EstimateRepoSize(" https://github.com/Owner/Repo.git "); err != nil || n != 1234<<10 {
		t.Fatalf("%d %v", n, err)
	}
	if gotPath != "/repos/Owner/Repo" || gotAuth != "Bearer ghtok" {
		t.Fatalf("path %q auth %q", gotPath, gotAuth)
	}
	if c.estimateFor("https://github.com/Owner/Repo") != 1234<<10 {
		t.Fatal("estimate not kept for AddRepo")
	}
	// the repo's own token goes first
	if err := c.SetRepoToken("https://github.com/Owner/Repo", "", "repotok"); err != nil {
		t.Fatal(err)
	}
	c.EstimateRepoSize("Owner/Repo")
	if gotAuth != "Bearer repotok" {
		t.Fatalf("auth %q", gotAuth)
	}
	// every failure is "unknown", never an error
	for name, set := range map[string]func(){
		"404":      func() { status, body = 404, `{"message":"Not Found"}` },
		"no size":  func() { status, body = 200, `{"id":1}` },
		"bad json": func() { status, body = 200, `{` },
		"negative": func() { status, body = 200, `{"size":-5}` },
		"redirect": func() { status = http.StatusFound },
		"timeout":  func() { status, body, delay = 200, `{"size":1}`, time.Second },
	} {
		set()
		if n, err := c.EstimateRepoSize("https://github.com/o/r"); err != nil || n != -1 {
			t.Fatalf("%s: %d %v", name, n, err)
		}
		status, body, delay = 200, `{"size":1}`, 0
	}
	// not GitHub over https: unknown, nothing asked
	gotPath = ""
	for _, u := range []string{"https://gitlab.com/o/r", "git@github.com:o/r.git"} {
		if n, err := c.EstimateRepoSize(u); err != nil || n != -1 {
			t.Fatalf("%s: %d %v", u, n, err)
		}
	}
	if gotPath != "" {
		t.Fatalf("asked %q", gotPath)
	}
	if _, err := c.EstimateRepoSize("http://github.com/o/r"); err == nil {
		t.Fatal("a URL AddRepo refuses")
	}
}

func TestParseGitHubSize(t *testing.T) {
	for in, want := range map[string]int64{
		`{"size":0}`:    0,
		`{"size":2}`:    2048,
		`{"size":"2"}`:  -1,
		`{"size":2.5}`:  -1,
		`{}`:            -1,
		`null`:          -1,
		``:              -1,
		`{"size":1e30}`: -1,
		`{"size":-1}`:   -1,
	} {
		if got := parseGitHubSize(strings.NewReader(in)); got != want {
			t.Errorf("%q: %d, want %d", in, got, want)
		}
	}
}
