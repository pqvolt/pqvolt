package mobile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// Aikido A8: the conflict check reads a worktree file through safeRepoPath,
// so a link in the clone (to a file with the same content elsewhere) is
// refused, not followed.
func TestSameAsCommitRefusesLink(t *testing.T) {
	skipNoSymlinks(t)
	dir := t.TempDir()
	r, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "secrets", "prod"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := "secrets/prod/K.enc.json"
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(p)), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt, _ := r.Worktree()
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		t.Fatal(err)
	}
	h, err := wt.Commit("c", &git.CommitOptions{Author: &object.Signature{Name: "t", Email: "t@t", When: time.Now()}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.CommitObject(h)
	if err != nil {
		t.Fatal(err)
	}
	g := &gitRepo{r: r, wt: wt, dir: dir}
	if same, err := g.sameAsCommit(dir, p, c); err != nil || !same {
		t.Fatalf("plain file: %v, %v", same, err)
	}
	// the env directory becomes a link to a directory outside the clone
	// that holds the same file
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "K.enc.json"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "secrets", "prod")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "secrets", "prod")); err != nil {
		t.Fatal(err)
	}
	if _, err := g.sameAsCommit(dir, p, c); !errors.Is(err, errLink) {
		t.Fatalf("linked directory: err = %v, want errLink", err)
	}
}
