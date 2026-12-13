package mobile

import (
	"errors"
	"strings"
)

// Per-repo https tokens (25.3 rc2, user ruling 2026-12-14: "is ssh support
// per repo why not the same for tokens" -> "yes build it"). A repo's https
// requests use the repo's own token (SetRepoToken), else the host token
// (SetHostToken; github.com: NewClient's token), else none. A repo token is
// bound to its repo's host (and port) and path, over https only, and never
// follows a redirect to another origin (hostAuth).

// repoCred is one repo's token.
type repoCred struct {
	host     string // NormalizeHost form
	path     string // the repo's path without ".git"
	username string
	token    string
}

// repoTokenKey is the key a repo's token is stored under: the canonical
// https URL (parseRepoURL) without a trailing ".git", so
// https://host/o/v and https://host/o/v.git name the same repo. "" for
// anything that is not a valid https repo URL (SSH URLs included).
func repoTokenKey(raw string) string {
	k, _, _, err := parseRepoTokenURL(raw)
	if err != nil {
		return ""
	}
	return k
}

var errRepoTokenSSH = errors.New("an SSH repo URL uses its deploy key (SetSSHKey), not a token")

// parseRepoTokenURL returns the key, host and path of an https repo URL.
func parseRepoTokenURL(raw string) (key, host, path string, err error) {
	r, err := parseRepoURL(strings.TrimSpace(raw))
	if err != nil {
		return "", "", "", err
	}
	if r.SSH {
		return "", "", "", errRepoTokenSSH
	}
	key = r.URL
	if strings.HasSuffix(strings.ToLower(key), ".git") {
		key = key[:len(key)-len(".git")]
	}
	path = strings.TrimPrefix(key, "https://"+r.Host)
	if !strings.HasPrefix(key, "https://"+r.Host+"/") || path == "" {
		return "", "", "", repoURLError("not an https repo URL")
	}
	return key, r.Host, path, nil
}

// SetRepoToken stores (in memory only: the apps keep it in the Keychain /
// Keystore and set it again for every new Client) the token sent for the
// https repo repo (any form AddRepo accepts; https://host/o/v and
// https://host/o/v.git are the same repo). It is used before the host's
// token (SetHostToken, or NewClient's token for github.com) and only for
// https requests to that repo on exactly its host and port. username ""
// means DefaultTokenUsername(host of repo). token "" removes the repo's
// token. Refused: SSH repo URLs (they use SetSSHKey), invalid repo URLs,
// control characters or spaces, over-long values. Errors never quote the
// token.
func (c *Client) SetRepoToken(repo, username, token string) error {
	key, host, path, err := parseRepoTokenURL(repo)
	if err != nil {
		return err
	}
	username, token, err = checkCred(username, token)
	if err != nil {
		return err
	}
	c.credMu.Lock()
	defer c.credMu.Unlock()
	if token == "" {
		delete(c.repoCreds, key)
		return nil
	}
	if username == "" {
		username = DefaultTokenUsername(host)
	}
	c.repoCreds[key] = repoCred{host: host, path: path, username: username, token: token}
	return nil
}

// HasRepoToken reports whether a token is stored for the https repo repo
// (SetRepoToken). It never returns the token; false for invalid or SSH URLs.
func (c *Client) HasRepoToken(repo string) bool {
	return c.hasRepoTokenFor(repo)
}

func (c *Client) hasRepoTokenFor(raw string) bool {
	k := repoTokenKey(raw)
	if k == "" {
		return false
	}
	c.credMu.Lock()
	defer c.credMu.Unlock()
	_, ok := c.repoCreds[k]
	return ok
}

// repoAuth is the repo token's auth for raw (host h: urlHost(raw)), or nil.
func (c *Client) repoAuth(raw, h string) *hostAuth {
	k := repoTokenKey(raw)
	if k == "" {
		return nil
	}
	c.credMu.Lock()
	cred, ok := c.repoCreds[k]
	c.credMu.Unlock()
	if !ok || cred.host != h {
		return nil
	}
	return &hostAuth{host: cred.host, path: cred.path, username: cred.username, token: cred.token}
}

// dropRepoToken forgets the repo token of the repo URL raw (RemoveRepo).
func (c *Client) dropRepoToken(raw string) {
	k := repoTokenKey(raw)
	if k == "" {
		return
	}
	c.credMu.Lock()
	defer c.credMu.Unlock()
	delete(c.repoCreds, k)
}

// underRepoPath: reqPath is the repo path p (".git" optional) or below it.
func underRepoPath(reqPath, p string) bool {
	for _, base := range []string{p, p + ".git"} {
		if reqPath == base || strings.HasPrefix(reqPath, base+"/") {
			return true
		}
	}
	return false
}
