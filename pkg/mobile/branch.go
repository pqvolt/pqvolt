package mobile

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"

	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/memory"
)

// Branches and empty repos (rc2 AP1, AP2; user rulings 2026-12-12):
//
//   - An empty repo (no commit) is started by AddRepo: a local repository
//     with one empty commit pushed to the remote, then an empty org vault.
//   - Org vault repos use the remote's default branch. Per-repo (project)
//     vaults get a branch picker: the default branch is preselected the
//     first time; the clone stays on the branch last used (ListRepos
//     "branch", ListBranches "current"), until SwitchBranch moves it.
//   - S0 (refuse rewritten history) holds per branch: the mark
//     refs/pqvolt/remote-seen/<branch> stays in the clone when the branch
//     changes, so a branch used before is checked against what this device
//     last accepted on it; a branch used for the first time is a first
//     contact (as a fresh clone). Clones fetch one branch, no tags, the full
//     history (never shallow: S0 needs ancestry).

// errEmptyRemote: the remote repository has no commit.
var errEmptyRemote = errors.New("remote repository is empty")

// defaultNewBranch is the branch an empty repo is started on when none is given.
const defaultNewBranch = "main"

// checkBranchName refuses names git refuses (plumbing.ReferenceName.Validate)
// and a leading '-', control characters, or more than 200 bytes.
func checkBranchName(b string) error {
	bad := fmt.Errorf("invalid branch name %q", b)
	if b == "" || len(b) > 200 || strings.HasPrefix(b, "-") || b == "HEAD" {
		return bad
	}
	for _, r := range b {
		if unicode.IsControl(r) {
			return bad
		}
	}
	if plumbing.NewBranchReferenceName(b).Validate() != nil {
		return bad
	}
	return nil
}

// remoteBranches lists the branches of the remote at repoURL and its
// default branch (the remote's HEAD; "" when it does not say). An empty
// repo gives empty=true and no error.
func (c *Client) remoteBranches(repoURL string) (branches []string, def string, empty bool, err error) {
	rem := git.NewRemote(memory.NewStorage(), &gitconfig.RemoteConfig{Name: remoteName, URLs: []string{repoURL}})
	refs, err := rem.List(&git.ListOptions{Auth: c.auth(repoURL), Timeout: 30})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return []string{}, "", true, nil
	}
	if err != nil {
		return nil, "", false, fmt.Errorf("list branches of %s: %w", repoURL, gitErr(err, false, c.tokenLabel(repoURL)))
	}
	branches = []string{}
	for _, r := range refs {
		switch {
		case r.Name() == plumbing.HEAD && r.Type() == plumbing.SymbolicReference && r.Target().IsBranch():
			def = r.Target().Short()
		case r.Name().IsBranch() && checkBranchName(r.Name().Short()) == nil:
			branches = append(branches, r.Name().Short())
		}
	}
	sort.Strings(branches)
	return branches, def, len(branches) == 0, nil
}

type branchesJSON struct {
	Default  string   `json:"default"`
	Branches []string `json:"branches"`
	Empty    bool     `json:"empty"`
	Current  string   `json:"current,omitempty"`
	Kind     string   `json:"kind,omitempty"`
}

// ListRemoteBranches lists the branches of a repo before it is added (the
// branch picker of Add repo), as JSON {"default","branches":[...],"empty"}:
// default is the remote's default branch (preselect it), empty is true for
// a repo without any commit (AddRepo starts it). Same URL rules and tokens
// as AddRepo; nothing is cloned.
func (c *Client) ListRemoteBranches(url string) (string, error) {
	// Under the repo lock like every git connection: an SSH rotation re-pin
	// (ssh.go) writes repos.json from inside the connection.
	c.mu.Lock()
	defer c.mu.Unlock()
	u, err := checkRepoURL(strings.TrimSpace(url))
	if err != nil {
		return "", err
	}
	bs, def, empty, err := c.remoteBranches(u)
	if err != nil {
		return "", err
	}
	return jsonString(branchesJSON{Default: def, Branches: bs, Empty: empty})
}

// ListBranches is ListRemoteBranches for a registered repo, plus "current"
// (the branch the clone is on: the branch last used) and "kind" ("org"
// vaults always use the default branch: show the picker for "project"
// vaults only).
func (c *Client) ListBranches(repoID string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.findRepo(repoID)
	if err != nil {
		return "", err
	}
	bs, def, empty, err := c.remoteBranches(r.URL)
	if err != nil {
		return "", err
	}
	out := branchesJSON{Default: def, Branches: bs, Empty: empty, Kind: detectKind(c.repoDir(r.ID))}
	out.Current = currentBranch(c.repoDir(r.ID))
	return jsonString(out)
}

// currentBranch is the branch the clone at dir is on ("" when unknown).
func currentBranch(dir string) string {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return ""
	}
	h, err := r.Head()
	if err != nil || !h.Name().IsBranch() {
		return ""
	}
	return h.Name().Short()
}

// cloneOrStart clones branch of url into dir ("" = default), or starts an
// empty remote (startEmpty). An explicit branch of an org vault must be the
// remote's default branch.
func (c *Client) cloneOrStart(url, dir, branch string) error {
	err := c.clone(url, dir, branch)
	if errors.Is(err, errEmptyRemote) {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		err = c.startEmpty(url, dir, branch)
		if errors.Is(err, errSyncConflict) {
			// someone else started it meanwhile: clone what is there now
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			return c.cloneOrStartOnce(url, dir, branch)
		}
		return err
	}
	if err != nil {
		return err
	}
	return c.checkOrgBranch(url, dir, branch)
}

func (c *Client) cloneOrStartOnce(url, dir, branch string) error {
	if err := c.clone(url, dir, branch); err != nil {
		return err
	}
	return c.checkOrgBranch(url, dir, branch)
}

// checkOrgBranch refuses an org vault cloned on a branch that is not the
// remote's default branch (user ruling: org vault repos use the default
// branch).
func (c *Client) checkOrgBranch(url, dir, branch string) error {
	if branch == "" || detectKind(dir) != kindOrg {
		return nil
	}
	_, def, _, err := c.remoteBranches(url)
	if err != nil {
		return err
	}
	if branch != def {
		return fmt.Errorf("%s is an org vault: org vaults use the default branch (%s), not %q", url, def, branch)
	}
	return nil
}

// startEmpty starts an empty remote repository (AP1): a local repository on
// branch (default "main") with one empty commit, pushed (never forced). The
// pushed commit is the S0 mark. A remote that got a commit meanwhile gives
// an error wrapping errSyncConflict (the caller clones it instead).
func (c *Client) startEmpty(url, dir, branch string) error {
	if branch == "" {
		branch = defaultNewBranch
	}
	ref := plumbing.NewBranchReferenceName(branch)
	r, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: ref}})
	if err != nil {
		return err
	}
	if _, err := r.CreateRemote(&gitconfig.RemoteConfig{Name: remoteName, URLs: []string{url},
		Fetch: []gitconfig.RefSpec{branchRefSpec(branch)}}); err != nil {
		return err
	}
	wt, err := r.Worktree()
	if err != nil {
		return err
	}
	h, err := wt.Commit("pqvolt: start the vault repository", &git.CommitOptions{AllowEmptyCommits: true, Author: mobileAuthor()})
	if err != nil {
		return err
	}
	err = r.Push(&git.PushOptions{RemoteName: remoteName, Auth: c.auth(url),
		RefSpecs: []gitconfig.RefSpec{gitconfig.RefSpec(ref.String() + ":" + ref.String())}})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("start the empty repo %s: %w", url, gitErr(err, true, c.tokenLabel(url)))
	}
	if err := r.Storer.SetReference(plumbing.NewHashReference(plumbing.NewRemoteReferenceName(remoteName, branch), h)); err != nil {
		return err
	}
	g, err := c.open(dir)
	if err != nil {
		return err
	}
	return setSeen(g, h)
}

// SwitchBranch moves a project vault's clone to branch (the branch picker;
// remembered: the clone stays there). Refused for org vaults (default branch
// only) and while the vault has local changes not pushed (Push or Discard
// first). A branch used before on this device returns to the state last
// accepted on it and is then synced with the S0 check (a rewritten branch
// gives the "history rewritten" error, Review rewrite applies to it as the
// current branch); a branch used for the first time is a first contact.
// The repo's unlocked keys are dropped. The branch must have a project
// vault (.nvolt/). Errors after the switch (sync, rewrite, signed vault
// checks) are returned with the clone already on branch.
func (c *Client) SwitchBranch(repoID, branch string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	branch = strings.TrimSpace(branch)
	if err := checkBranchName(branch); err != nil {
		return err
	}
	r, err := c.findRepo(repoID)
	if err != nil {
		return err
	}
	dir := c.repoDir(r.ID)
	if detectKind(dir) != kindProject || recordedKind(r, dir) != kindProject {
		return errors.New("org vaults use the default branch: no branch switch")
	}
	g, err := c.open(dir)
	if err != nil {
		return err
	}
	if g.branch.Short() == branch {
		return nil
	}
	dirty, err := dirtyPaths(g)
	if err != nil {
		return err
	}
	for p := range dirty {
		if !strings.HasSuffix(p, ".tmp") {
			return errors.New("this vault has local changes not pushed: push or discard them before switching the branch")
		}
	}
	target := plumbing.NewBranchReferenceName(branch)
	var tip plumbing.Hash
	if ref, err := g.r.Storer.Reference(target); err == nil {
		tip = ref.Hash() // used before: what this device last accepted there
	} else if errors.Is(err, plumbing.ErrReferenceNotFound) {
		if err := c.fetchBranch(g, branch); err != nil {
			return err
		}
		tr, err := g.r.Storer.Reference(plumbing.NewRemoteReferenceName(remoteName, branch))
		if err != nil {
			return fmt.Errorf("no branch %q on the remote", branch)
		}
		tip = tr.Hash()
	} else {
		return err
	}
	cm, err := g.r.CommitObject(tip)
	if err != nil {
		return err
	}
	tree, err := cm.Tree()
	if err != nil {
		return err
	}
	if e, err := tree.FindEntry(".nvolt"); err != nil || e.Mode != filemode.Dir {
		return fmt.Errorf("branch %q has no project vault (.nvolt/): not switched", branch)
	}
	if _, err := g.r.Storer.Reference(target); errors.Is(err, plumbing.ErrReferenceNotFound) {
		if err := g.r.Storer.SetReference(plumbing.NewHashReference(target, tip)); err != nil {
			return err
		}
	}
	c.dropRepoKeys(r.ID)
	if err := c.ensureCommitBlobs(g, tip); err != nil {
		return fmt.Errorf("switch to %s: %w", branch, err)
	}
	if err := g.wt.Checkout(&git.CheckoutOptions{Branch: target, Force: true}); err != nil {
		return fmt.Errorf("switch to %s: %w", branch, err)
	}
	if err := checkVaultArea(dir); err != nil {
		return err
	}
	_, err = c.syncPull(r.ID)
	return err
}
