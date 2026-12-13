package mobile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
)

// cliCommit clones url with the git CLI, runs the git args lists and pushes.
func cliCommit(t *testing.T, url string, steps ...[]string) {
	t.Helper()
	bare := strings.TrimPrefix(url, "file://")
	work := filepath.Join(t.TempDir(), "c")
	cliGit(t, filepath.Dir(work), "clone", "-q", bare, work)
	cliGit(t, bare, "config", "receive.autogc", "false")
	for _, s := range steps {
		cliGit(t, work, s...)
	}
	cliGit(t, work, "push", "-q", "origin", "HEAD")
}

// R-L16: a project vault's code repo may change symlinks, submodules and
// any file outside .nvolt/: sync skips them, push never touches them.
func TestProjectVaultSyncSkipsCodeOutsideVault(t *testing.T) {
	skipNoSymlinks(t)
	li, lm := laptop(t)
	url := newRemote(t, "code", func(d string) { seedVault(t, d, true, lm) })
	phone := NewClient(t.TempDir(), "")
	id, err := phone.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	sub := strings.Repeat("ab", 20)
	cliCommit(t, url,
		[]string{"-c", "core.symlinks=true", "update-index", "--add", "--cacheinfo", "120000," + blobOf(t, url, "/etc") + ",code/link"},
		[]string{"update-index", "--add", "--cacheinfo", "160000," + sub + ",vendor/sub"},
		[]string{"commit", "-q", "-m", "code: link and submodule"},
	)
	cliCommit(t, url, []string{"rm", "-q", "README.md"}, []string{"commit", "-q", "-m", "code: drop readme"})
	if err := phone.Sync(id); err != nil {
		t.Fatalf("sync over code changes: %v", err)
	}
	if err := phone.Unlock(id, "", "default", li.id, li.ck, li.s, li.blob); err != nil {
		t.Fatal(err)
	}
	if err := phone.Put(id, "", "default", "NEW", "n"); err != nil {
		t.Fatal(err)
	}
	var s syncSummary
	decodeJSON(t, mustStr(t)(phone.SyncWithSummary(id)), &s)
	if s.LocalUnpushed != 1 {
		t.Fatalf("local_unpushed %d (code files counted?)", s.LocalUnpushed)
	}
	if err := phone.Push(id, "new secret"); err != nil {
		t.Fatal(err)
	}
	// the pushed tree still has the code changes (nothing reverted)
	r, _ := git.PlainOpen(strings.TrimPrefix(url, "file://"))
	head, _ := r.Reference(plumbing.NewBranchReferenceName("master"), true)
	cm, _ := r.CommitObject(head.Hash())
	tree, _ := cm.Tree()
	if e, err := tree.FindEntry("code/link"); err != nil || e.Mode != filemode.Symlink {
		t.Fatalf("link: %v", err)
	}
	if e, err := tree.FindEntry("vendor/sub"); err != nil || e.Mode != filemode.Submodule {
		t.Fatalf("submodule: %v", err)
	}
	if _, err := tree.FindEntry("README.md"); err == nil {
		t.Fatal("README.md came back")
	}
	if _, err := tree.FindEntry(".nvolt/.nvolt/secrets/default/NEW.enc.json"); err != nil {
		t.Fatal("secret not pushed")
	}
	// a link inside .nvolt/ is still refused
	cliCommit(t, url,
		[]string{"update-index", "--add", "--cacheinfo", "120000," + blobOf(t, url, "/etc") + ",.nvolt/.nvolt/evil"},
		[]string{"commit", "-q", "-m", "vault link"},
	)
	if err := phone.Sync(id); !errors.Is(err, errLink) {
		t.Fatalf("link in the vault area: %v", err)
	}
}

// blobOf writes content as a blob into the bare repo of url and returns its hash.
func blobOf(t *testing.T, url, content string) string {
	t.Helper()
	bare := strings.TrimPrefix(url, "file://")
	f := filepath.Join(t.TempDir(), "blob")
	os.WriteFile(f, []byte(content), 0o644)
	return cliGit(t, bare, "hash-object", "-w", f)
}

// R-L17: a vault file over the blob cap is refused at clone and at sync; a
// big file outside a project vault's .nvolt/ is not read.
func TestBlobSizeCap(t *testing.T) {
	old := maxBlobBytes
	maxBlobBytes = 4096
	defer func() { maxBlobBytes = old }()
	_, lm := laptop(t)
	big := strings.Repeat("x", 5000)

	org := newRemote(t, "bigorg", func(d string) {
		seedVault(t, d, false, lm)
		os.WriteFile(filepath.Join(d, "demo", "secrets", "default", "BIG.enc.json"), []byte(big), 0o644)
	})
	if _, err := NewClient(t.TempDir(), "").AddRepo(org); err == nil || !strings.Contains(err.Error(), "over the limit") {
		t.Fatalf("clone with a big vault file: %v", err)
	}

	proj := newRemote(t, "bigproj", func(d string) {
		seedVault(t, d, true, lm)
		os.WriteFile(filepath.Join(d, "big.bin"), []byte(big), 0o644) // code, not vault
	})
	c := NewClient(t.TempDir(), "")
	id, err := c.AddRepo(proj)
	if err != nil {
		t.Fatalf("big code file refused: %v", err)
	}
	remoteCommit(t, proj, "more code", func(d string) { os.WriteFile(filepath.Join(d, "big2.bin"), []byte(big+"y"), 0o644) })
	if err := c.Sync(id); err != nil {
		t.Fatalf("sync with a big code file: %v", err)
	}
	remoteCommit(t, proj, "big secret", func(d string) {
		os.WriteFile(filepath.Join(d, ".nvolt", ".nvolt", "secrets", "default", "BIG.enc.json"), []byte(big), 0o644)
	})
	if err := c.Sync(id); err == nil || !strings.Contains(err.Error(), "over the limit") {
		t.Fatalf("sync with a big vault file: %v", err)
	}
}
