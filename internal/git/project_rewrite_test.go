package git

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// S0 in CLI project vaults (user ruling 2026-12-11): the project repo is the
// user's own; pqvolt never fetches there. It checks the default branch's
// remote-tracking ref against the same mark the apps and org clones use.

// userFollows is the user's own git following the remote whatever it did
// (fetch + reset, as an IDE "sync" or pull.rebase could).
func userFollows(t *testing.T, repo string) {
	t.Helper()
	run(t, repo, "fetch", "-q")
	run(t, repo, "reset", "-q", "--hard", "origin/main")
}

func TestProjectHistoryNotAGitRepo(t *testing.T) {
	newRaceFixture(t, false) // git config isolation
	if err := CheckProjectHistory(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestProjectHistoryNoRemote(t *testing.T) {
	newRaceFixture(t, false)
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	if err := CheckProjectHistory(dir); err != nil {
		t.Fatal(err)
	}
	if readRef(dir, markRef) != "" {
		t.Fatal("mark written without a remote")
	}
}

func TestProjectHistoryFirstContactSetsMark(t *testing.T) {
	f := newRaceFixture(t, false)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	if out(t, f.a, "rev-parse", markRef) != out(t, f.a, "rev-parse", "origin/main") {
		t.Fatal("mark not at origin/main")
	}
}

func TestProjectHistoryForwardMovesMark(t *testing.T) {
	f := newRaceFixture(t, false)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	f.otherPush(t, "app/prod/k2", "2\n")
	run(t, f.a, "pull", "-q", "--rebase")
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	if out(t, f.a, "rev-parse", markRef) != out(t, f.bare, "rev-parse", "HEAD") {
		t.Fatal("mark did not move forward")
	}
}

func TestProjectHistoryRefusesFollowedRewrite(t *testing.T) {
	f := newRaceFixture(t, false)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	mark := out(t, f.a, "rev-parse", markRef)
	amendSeed(t, f)
	userFollows(t, f.a)
	for i := 0; i < 2; i++ {
		err := CheckProjectHistory(f.a)
		if !errors.Is(err, ErrHistoryRewritten) || !strings.HasPrefix(err.Error(), "history rewritten") ||
			!strings.Contains(err.Error(), "pqvolt vault accept-rewrite") {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if out(t, f.a, "rev-parse", markRef) != mark {
		t.Fatal("mark moved on a refusal")
	}
}

// pqvolt does not fetch: a rewrite the user has not fetched is not seen yet.
func TestProjectHistoryDoesNotFetch(t *testing.T) {
	f := newRaceFixture(t, false)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	tracking := out(t, f.a, "rev-parse", "origin/main")
	amendSeed(t, f)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	if out(t, f.a, "rev-parse", "origin/main") != tracking {
		t.Fatal("pqvolt fetched")
	}
}

// Normal work in the user's own repo never trips the check: local commits,
// amends, branch switches, and a rewritten + force-pushed feature branch.
func TestProjectHistoryAllowsNormalWork(t *testing.T) {
	f := newRaceFixture(t, false)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.a, "local"), "1\n")
	run(t, f.a, "add", "-A")
	run(t, f.a, "commit", "-qm", "local")
	run(t, f.a, "commit", "-q", "--amend", "-m", "local amended")
	run(t, f.a, "checkout", "-q", "-b", "feature")
	write(t, filepath.Join(f.a, "feat"), "1\n")
	run(t, f.a, "add", "-A")
	run(t, f.a, "commit", "-qm", "feat")
	run(t, f.a, "push", "-q", "-u", "origin", "feature")
	run(t, f.a, "commit", "-q", "--amend", "-m", "feat rebased")
	run(t, f.a, "push", "-q", "--force", "origin", "feature")
	run(t, f.a, "fetch", "-q")
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	run(t, f.a, "checkout", "-q", "main")
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
}

// The check also works from a subdirectory (the project dir holding .nvolt
// may sit below the repo root) and finds the same mark.
func TestProjectHistoryFromSubdirectory(t *testing.T) {
	f := newRaceFixture(t, false)
	sub := filepath.Join(f.a, "app")
	if err := CheckProjectHistory(sub); err != nil {
		t.Fatal(err)
	}
	amendSeed(t, f)
	userFollows(t, f.a)
	if err := CheckProjectHistory(sub); !errors.Is(err, ErrHistoryRewritten) {
		t.Fatalf("got %v", err)
	}
}

// A repo made with git init + remote add + push has no origin/HEAD: the check
// falls back to origin/main.
func TestProjectHistoryWithoutOriginHEAD(t *testing.T) {
	f := newRaceFixture(t, false)
	run(t, f.a, "remote", "set-head", "origin", "-d")
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	amendSeed(t, f)
	userFollows(t, f.a)
	if err := CheckProjectHistory(f.a); !errors.Is(err, ErrHistoryRewritten) {
		t.Fatalf("got %v", err)
	}
}

// A shallow clone (CI checkouts) cannot prove ancestry: no check, no mark.
func TestProjectHistoryShallowSkipped(t *testing.T) {
	f := newRaceFixture(t, false)
	f.otherPush(t, "app/prod/k2", "2\n")
	sh := filepath.Join(t.TempDir(), "sh")
	run(t, filepath.Dir(sh), "clone", "-q", "--depth", "1", "file://"+filepath.ToSlash(f.bare), sh)
	if err := CheckProjectHistory(sh); err != nil {
		t.Fatal(err)
	}
	if readRef(sh, markRef) != "" {
		t.Fatal("mark written in a shallow clone")
	}
}

func TestProjectAcceptRewriteMovesOnlyTheMark(t *testing.T) {
	f := newRaceFixture(t, false)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	old := out(t, f.a, "rev-parse", markRef)
	amendSeed(t, f)
	userFollows(t, f.a)
	write(t, filepath.Join(f.a, "untracked"), "keep\n")
	write(t, filepath.Join(f.a, "app", "prod", "k"), "local edit\n")
	head := out(t, f.a, "rev-parse", "HEAD")

	info, found, err := ProjectRewriteStatus(f.a)
	if err != nil || !found {
		t.Fatalf("found %v err %v", found, err)
	}
	if !info.Rewritten || info.Branch != "main" || info.Seen != old || len(info.Dropped) != 1 ||
		!strings.HasSuffix(info.Dropped[0], "seed") || info.LocalChanges != 0 {
		t.Fatalf("info %+v", info)
	}
	if err := ProjectAcceptRewrite(f.a, old); err == nil || !strings.Contains(err.Error(), "moved again") {
		t.Fatalf("stale accept: %v", err)
	}
	if err := ProjectAcceptRewrite(f.a, info.Remote); err != nil {
		t.Fatal(err)
	}
	if out(t, f.a, "rev-parse", markRef) != info.Remote {
		t.Fatal("mark not moved")
	}
	if out(t, f.a, "rev-parse", "HEAD") != head {
		t.Fatal("accept moved HEAD")
	}
	for _, p := range []string{"untracked", filepath.Join("app", "prod", "k")} {
		b, err := os.ReadFile(filepath.Join(f.a, p))
		if err != nil || (p == "untracked" && string(b) != "keep\n") || (p != "untracked" && string(b) != "local edit\n") {
			t.Fatalf("%s changed: %q %v", p, b, err)
		}
	}
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
}

func TestProjectRewriteStatusNotRewritten(t *testing.T) {
	f := newRaceFixture(t, false)
	if err := CheckProjectHistory(f.a); err != nil {
		t.Fatal(err)
	}
	info, found, err := ProjectRewriteStatus(f.a)
	if err != nil || !found || info.Rewritten {
		t.Fatalf("info %+v found %v err %v", info, found, err)
	}
	if _, found, err := ProjectRewriteStatus(t.TempDir()); err != nil || found {
		t.Fatalf("not a repo: found %v err %v", found, err)
	}
}

// R-I2: a caller's GIT_DIR/GIT_WORK_TREE/GIT_INDEX_FILE (a git hook) must not
// redirect the project check to the hook's repository.
func TestProjectGitIgnoresCallersGitEnv(t *testing.T) {
	newRaceFixture(t, false)
	other := t.TempDir()
	run(t, other, "init", "-q")
	mine := t.TempDir()
	run(t, mine, "init", "-q")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	top, err := projectGit(mine, "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err, top)
	}
	want, _ := filepath.EvalSymlinks(mine)
	got, _ := filepath.EvalSymlinks(top)
	if got != want {
		t.Fatalf("projectGit inspected %q, want %q", got, want)
	}
}

func TestGetRepoPathRefusesDangerousParts(t *testing.T) {
	for _, s := range []string{"../x", "org/..", "./repo", "-o/repo", "org/-r", "org/.hid", "a b/repo", "org/re:po", "org/repo/x"} {
		if _, _, err := GetRepoPath(s); err == nil {
			t.Errorf("GetRepoPath(%q) accepted", s)
		}
		if u, err := ParseRepoURL(s); err == nil && !strings.HasPrefix(s, "git@") {
			t.Errorf("ParseRepoURL(%q) accepted: %s", s, u)
		}
	}
	if org, repo, err := GetRepoPath("my-org/my_repo.v2"); err != nil || org != "my-org" || repo != "my_repo.v2" {
		t.Fatalf("%q %q %v", org, repo, err)
	}
}
