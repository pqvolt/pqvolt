package mobile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// emptyBare is a bare repo without any commit whose HEAD names head.
func emptyBare(t *testing.T, name, head string) string {
	t.Helper()
	skipFileRemotesOnWindows(t)
	bare := filepath.Join(t.TempDir(), "owner", name+".git")
	r, err := git.PlainInit(bare, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName(head))); err != nil {
		t.Fatal(err)
	}
	return "file://" + bare
}

func remoteBranchHash(t *testing.T, url, branch string) plumbing.Hash {
	t.Helper()
	r, err := git.PlainOpen(strings.TrimPrefix(url, "file://"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := r.Reference(plumbing.NewBranchReferenceName(branch), true)
	if err != nil {
		t.Fatalf("branch %s: %v", branch, err)
	}
	return ref.Hash()
}

type repoRow struct{ ID, URL, Kind, Branch string }

func repoRowOf(t *testing.T, c *Client, id string) repoRow {
	t.Helper()
	var rs []repoRow
	decodeJSON(t, mustStr(t)(c.ListRepos()), &rs)
	for _, r := range rs {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("%s not listed", id)
	return repoRow{}
}

// AP1: AddRepo on a repo without commits starts it (init + first push).
func TestAddRepoStartsEmptyRepo(t *testing.T) {
	url := emptyBare(t, "fresh", "main")
	var bl branchesJSON
	decodeJSON(t, mustStr(t)(NewClient(t.TempDir(), "").ListRemoteBranches(url)), &bl)
	if !bl.Empty || len(bl.Branches) != 0 {
		t.Fatalf("%+v", bl)
	}
	phone := NewClient(t.TempDir(), "")
	id, err := phone.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	if r := repoRowOf(t, phone, id); r.Kind != kindOrg || r.Branch != "main" {
		t.Fatalf("%+v", r)
	}
	h := remoteBranchHash(t, url, "main")
	pi := &identity{id: "phone", ck: newP256(t), s: softSealer(t)}
	if pi.blob, err = phone.Join(id, pi.id, "Pixel", pi.ck, pi.s); err != nil {
		t.Fatal(err)
	}
	if remoteBranchHash(t, url, "main") == h {
		t.Fatal("join not pushed")
	}
	// a second device clones the started repo and sees the phone
	other := NewClient(t.TempDir(), "")
	oid, err := other.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mustStr(t)(other.ListMachines(oid)), `"phone"`) {
		t.Fatal("phone not listed")
	}
	// the started commit is the S0 mark: a rewrite is refused
	rewriteRemote(t, url, []string{"reset", "-q", "--hard", "HEAD~1"})
	checkRefused(t, phone.Sync(id))

	// an explicit branch name starts the repo on that branch
	url2 := emptyBare(t, "fresh2", "main")
	id2, err := NewClient(t.TempDir(), "").AddRepoOnBranch(url2, "vault")
	if err != nil || id2 == "" {
		t.Fatal(err)
	}
	remoteBranchHash(t, url2, "vault")
}

// startEmpty on a remote that got a commit meanwhile is a conflict (the
// caller clones instead); nothing is forced.
func TestStartEmptyRaceRefused(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "taken", func(d string) { seedVault(t, d, false, lm) })
	before := remoteBranchHash(t, url, "master")
	c := NewClient(t.TempDir(), "")
	err := c.startEmpty(url, filepath.Join(t.TempDir(), "x"), "master")
	if !errors.Is(err, errSyncConflict) {
		t.Fatalf("%v", err)
	}
	if remoteBranchHash(t, url, "master") != before {
		t.Fatal("remote changed")
	}
}

// projectWithDev: a project vault remote (default branch master) with a
// branch dev; returns the url and the bare path.
func projectWithDev(t *testing.T) (string, *identity) {
	t.Helper()
	li, lm := laptop(t)
	url := newRemote(t, "proj", func(d string) { seedVault(t, d, true, lm) })
	bare := strings.TrimPrefix(url, "file://")
	work := filepath.Join(t.TempDir(), "w")
	cliGit(t, filepath.Dir(work), "clone", "-q", bare, work)
	cliGit(t, bare, "config", "receive.autogc", "false")
	cliGit(t, work, "checkout", "-q", "-b", "dev")
	cliGit(t, work, "commit", "-q", "--allow-empty", "-m", "dev")
	cliGit(t, work, "push", "-q", "origin", "dev")
	cliGit(t, work, "checkout", "-q", "-b", "docs")
	cliGit(t, work, "rm", "-q", "-r", ".nvolt")
	cliGit(t, work, "commit", "-q", "-m", "no vault")
	cliGit(t, work, "push", "-q", "origin", "docs")
	cliGit(t, work, "tag", "v1")
	cliGit(t, work, "push", "-q", "origin", "v1")
	return url, li
}

func listBranches(t *testing.T, c *Client, id string) branchesJSON {
	t.Helper()
	var b branchesJSON
	decodeJSON(t, mustStr(t)(c.ListBranches(id)), &b)
	return b
}

// AP2 + R-L17: branch picker of a project vault; one branch, no tags per
// clone; S0 per branch.
func TestBranchPickerProjectVault(t *testing.T) {
	url, li := projectWithDev(t)
	var rb branchesJSON
	decodeJSON(t, mustStr(t)(NewClient(t.TempDir(), "").ListRemoteBranches(url)), &rb)
	if rb.Default != "master" || strings.Join(rb.Branches, ",") != "dev,docs,master" || rb.Empty {
		t.Fatalf("%+v", rb)
	}

	lap := NewClient(t.TempDir(), "")
	lapID, err := lap.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	// R-L17: single branch, no tags
	r, _ := git.PlainOpen(lap.repoDir(lapID))
	refs, _ := r.References()
	refs.ForEach(func(ref *plumbing.Reference) error {
		if ref.Name().IsTag() || (ref.Name().IsRemote() && ref.Name().Short() != "origin/master" && ref.Name().Short() != "origin/HEAD") {
			t.Errorf("unexpected ref %s", ref.Name())
		}
		return nil
	})
	if b := listBranches(t, lap, lapID); b.Current != "master" || b.Default != "master" || b.Kind != kindProject {
		t.Fatalf("%+v", b)
	}
	if err := lap.SwitchBranch(lapID, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := lap.Unlock(lapID, "", "default", li.id, li.ck, li.s, li.blob); err != nil {
		t.Fatal(err)
	}
	if err := lap.Put(lapID, "", "default", "DEV_ONLY", "d"); err != nil {
		t.Fatal(err)
	}
	// local changes block a switch
	if err := lap.SwitchBranch(lapID, "master"); err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("dirty switch: %v", err)
	}
	if err := lap.Push(lapID, "dev secret"); err != nil {
		t.Fatal(err)
	}
	if remoteBranchHash(t, url, "master") == remoteBranchHash(t, url, "dev") {
		t.Fatal("pushed to master")
	}

	phone := NewClient(t.TempDir(), "")
	phID, err := phone.AddRepoOnBranch(url, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if rr := repoRowOf(t, phone, phID); rr.Branch != "dev" {
		t.Fatalf("%+v", rr)
	}
	if k := js(t)(phone.ListKeys(phID, "", "default")); strings.Join(k, ",") != "API_KEY,DEV_ONLY" {
		t.Fatalf("dev keys %v", k)
	}
	if err := phone.SwitchBranch(phID, "master"); err != nil {
		t.Fatal(err)
	}
	if k := js(t)(phone.ListKeys(phID, "", "default")); strings.Join(k, ",") != "API_KEY" {
		t.Fatalf("master keys %v", k)
	}
	if b := listBranches(t, phone, phID); b.Current != "master" {
		t.Fatalf("%+v", b)
	}
	// refusals
	for _, b := range []string{"", "-x", "a..b", "nope", "docs", "HEAD"} {
		if err := phone.SwitchBranch(phID, b); err == nil {
			t.Errorf("switch to %q accepted", b)
		}
	}
	if rr := repoRowOf(t, phone, phID); rr.Branch != "master" {
		t.Fatalf("after refusals: %+v", rr)
	}
	if _, err := NewClient(t.TempDir(), "").AddRepoOnBranch(url, "nope"); err == nil {
		t.Fatal("missing branch added")
	}

	// S0 per branch: dev was pulled before; a rewrite of dev while the phone
	// is on master is refused when it comes back
	bare := strings.TrimPrefix(url, "file://")
	work := filepath.Join(t.TempDir(), "rw")
	cliGit(t, filepath.Dir(work), "clone", "-q", "-b", "dev", bare, work)
	cliGit(t, work, "commit", "-q", "--amend", "-m", "rewritten")
	cliGit(t, work, "push", "-q", "--force", "origin", "dev")
	checkRefused(t, phone.SwitchBranch(phID, "dev"))
	if rr := repoRowOf(t, phone, phID); rr.Branch != "dev" {
		t.Fatalf("not on dev after the switch: %+v", rr)
	}
	checkRefused(t, phone.Sync(phID))
	var rs rewriteInfo
	decodeJSON(t, mustStr(t)(phone.RewriteStatus(phID)), &rs)
	if !rs.Rewritten || rs.Branch != "dev" {
		t.Fatalf("%+v", rs)
	}
	if err := phone.AcceptRewrite(phID, rs.Remote); err != nil {
		t.Fatal(err)
	}
	if err := phone.Sync(phID); err != nil {
		t.Fatal(err)
	}
}

func TestBranchPickerOrgVault(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "org", func(d string) { seedVault(t, d, false, lm) })
	bare := strings.TrimPrefix(url, "file://")
	work := filepath.Join(t.TempDir(), "w")
	cliGit(t, filepath.Dir(work), "clone", "-q", bare, work)
	cliGit(t, bare, "config", "receive.autogc", "false")
	cliGit(t, work, "checkout", "-q", "-b", "other")
	cliGit(t, work, "commit", "-q", "--allow-empty", "-m", "other")
	cliGit(t, work, "push", "-q", "origin", "other")
	c := NewClient(t.TempDir(), "")
	if _, err := c.AddRepoOnBranch(url, "other"); err == nil || !strings.Contains(err.Error(), "default branch") {
		t.Fatalf("org on another branch: %v", err)
	}
	if rs := mustStr(t)(c.ListRepos()); rs != "[]" {
		t.Fatalf("registered: %s", rs)
	}
	id, err := c.AddRepoOnBranch(url, "master")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SwitchBranch(id, "other"); err == nil || !strings.Contains(err.Error(), "default branch") {
		t.Fatalf("org switch: %v", err)
	}
	if b := listBranches(t, c, id); b.Kind != kindOrg || b.Current != "master" || b.Default != "master" {
		t.Fatalf("%+v", b)
	}
	if _, err := os.Stat(filepath.Join(c.repoDir(id), ".git")); err != nil {
		t.Fatal(err)
	}
}
