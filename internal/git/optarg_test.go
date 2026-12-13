package git

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// optionRepo is a repository with one commit, and a marker path a git option
// such as --output would create.
func optionRepo(t *testing.T) (dir, marker string) {
	t.Helper()
	dir = t.TempDir()
	run(t, dir, "init", "-q")
	run(t, dir, "config", "user.name", "t")
	run(t, dir, "config", "user.email", "t@example.invalid")
	run(t, dir, "config", "commit.gpgsign", "false")
	write(t, filepath.Join(dir, "a"), "a\n")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-qm", "a")
	return dir, filepath.Join(t.TempDir(), "pwned")
}

// Aikido A7: a revision, ref, URL or path that starts with '-' is refused
// before git runs (git would read it as an option).
func TestOptionLikeArgumentsRefused(t *testing.T) {
	dir, marker := optionRepo(t)
	vals := []string{"--output=" + marker, "--upload-pack=touch " + marker, "-oProxyCommand=touch " + marker, "-"}
	for _, v := range vals {
		calls := map[string]error{
			"Clone url":            Clone(v, filepath.Join(t.TempDir(), "c")),
			"Clone path":           Clone(dir, v),
			"ResetHard":            ResetHard(dir, v),
			"MarkSeen":             MarkSeen(dir, v),
			"CheckTreeNoLinks":     CheckTreeNoLinks(dir, v),
			"AcceptRewrite":        AcceptRewrite(dir, v),
			"ProjectAcceptRewrite": ProjectAcceptRewrite(dir, v),
		}
		_, calls["ShowFile"] = ShowFile(dir, v, "a")
		_, calls["TreeFiles"] = TreeFiles(dir, v, ".")
		for name, err := range calls {
			if !errors.Is(err, ErrOptionArg) {
				t.Errorf("%s(%q): err = %v, want ErrOptionArg", name, v, err)
			}
		}
		if isAncestor(dir, v, "HEAD") || isAncestor(dir, "HEAD", v) {
			t.Errorf("isAncestor(%q) = true", v)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("an option-like value ran as a git option")
	}
	// the refusal never repeats the value
	if err := ResetHard(dir, "--secret-looking-value"); err == nil || strings.Contains(err.Error(), "secret-looking") {
		t.Fatalf("error repeats the value: %v", err)
	}
}

// Normal values still work after the check.
func TestOptionCheckKeepsNormalRevisions(t *testing.T) {
	dir, _ := optionRepo(t)
	head, err := HeadCommit(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := ShowFile(dir, head, "a"); err != nil || string(b) != "a\n" {
		t.Fatalf("ShowFile: %q, %v", b, err)
	}
	if err := ResetHard(dir, head); err != nil {
		t.Fatal(err)
	}
	if err := CheckTreeNoLinks(dir, head); err != nil {
		t.Fatal(err)
	}
	if !isAncestor(dir, head, head) {
		t.Fatal("isAncestor(head, head) = false")
	}
}
