package mobile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"golang.org/x/crypto/ssh"
)

// SSH deploy keys (rc2 package K, ledger "Post-rc2 item: SSH deploy keys in
// the apps"; Mac's call: ONE KEY PER REPO, GitHub refuses one deploy key on
// two repos). The apps keep each repo's Ed25519 private key in the
// Keychain/Keystore behind their unlock and hand it to the Client with
// SetSSHKey: it lives in memory only (never written to the clone, the data
// directory or any log or error text). The server's host key is pinned per
// repo in repos.json, only after the user accepted it: SSHHostKey shows it
// (no key is sent), AcceptSSHHostKey takes the accepted key, and the next
// AddRepo of that URL connects only to a server presenting exactly that key
// and stores the pin with the repo. A changed host key is refused; there is
// no way to replace a pin except removing and adding the repo again. No
// system known_hosts, no ssh_config, no ssh-agent, no agent forwarding.

const (
	sshDefaultPort = 22
	sshTimeout     = 30 * time.Second
	sshKeyComment  = "pqvolt"
	sshKeyLabel    = "SSH key"
)

func init() {
	// The system's ssh_config (Hostname/Port) and ssh-agent are never used:
	// every SSH connection gets its address from the repo URL and its key
	// from SetSSHKey (Client.auth never returns nil for an ssh URL; the
	// builder below is the second line).
	gitssh.DefaultSSHConfig = nil
	gitssh.DefaultAuthBuilder = func(string) (gitssh.AuthMethod, error) {
		return nil, errors.New("no SSH key set for this repo")
	}
}

var sshUser = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]{0,31}$`)

// sshURL is a checked SSH repo URL.
type sshURL struct {
	canon string // ssh://<user>@<host>[:port]/<path>
	user  string
	host  string // NormalizeHost form, no port
	port  int
	path  string // without the leading "/"
}

func isSSHURL(raw string) bool {
	if strings.HasPrefix(strings.ToLower(raw), "ssh://") {
		return true
	}
	// scp form: user@host:path (no "://")
	at, colon := strings.IndexByte(raw, '@'), strings.IndexByte(raw, ':')
	return !strings.Contains(raw, "://") && at > 0 && colon > at
}

const sshURLHint = "use git@<host>:<owner>/<repo>.git or ssh://git@<host>[:port]/<owner>/<repo>.git"

func sshURLError(reason string) error {
	return fmt.Errorf("invalid SSH repo URL: %s; %s", reason, sshURLHint)
}

// parseSSHURL checks git@host:path and ssh://user@host[:port]/path. The
// canonical form is always ssh://user@host[:port]/path (":22" dropped). A
// user name is required (git for every known host); the host follows
// NormalizeHost (no IP literals, no single-label names); the path is 2-20
// plain segments (GitHub: exactly <owner>/<repo>, optional .git).
func parseSSHURL(raw string) (sshURL, error) {
	for _, r := range raw {
		if r <= ' ' || r == 0x7f || r > 0x7e {
			return sshURL{}, sshURLError("spaces, control and non-ASCII characters are not allowed")
		}
	}
	if strings.ContainsAny(raw, "?#%\\") {
		return sshURL{}, sshURLError("a query, fragment, escape or backslash is not allowed")
	}
	var userHost, hostport, path string
	if strings.HasPrefix(strings.ToLower(raw), "ssh://") {
		rest := raw[len("ssh://"):]
		j := strings.IndexByte(rest, '/')
		if j < 0 {
			return sshURL{}, sshURLError("no repo path")
		}
		userHost, path = rest[:j], rest[j+1:]
		hostport = userHost
	} else {
		if strings.Contains(raw, "://") {
			return sshURL{}, sshURLError("not an SSH URL")
		}
		colon := strings.IndexByte(raw, ':')
		userHost, path = raw[:colon], raw[colon+1:]
		if strings.HasPrefix(path, "/") {
			return sshURL{}, sshURLError("an absolute path is not allowed")
		}
		hostport = userHost
		if strings.Contains(hostport, ":") {
			return sshURL{}, sshURLError("a port needs the ssh:// form")
		}
	}
	at := strings.IndexByte(hostport, '@')
	if at < 0 {
		return sshURL{}, sshURLError("a user name is required (git@...)")
	}
	user, hostport := hostport[:at], hostport[at+1:]
	if !sshUser.MatchString(user) {
		return sshURL{}, sshURLError("invalid user name")
	}
	if strings.ContainsAny(hostport, "@[]") {
		return sshURL{}, sshURLError("invalid host")
	}
	name, port := hostport, sshDefaultPort
	if i := strings.IndexByte(hostport, ':'); i >= 0 {
		name = hostport[:i]
		n, err := strconv.Atoi(hostport[i+1:])
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != hostport[i+1:] {
			return sshURL{}, sshURLError("invalid port")
		}
		port = n
	}
	host := strings.ToLower(name)
	if host == "ssh.github.com" {
		// GitHub's SSH-over-443 host (NormalizeHost refuses every
		// github.com subdomain): only on port 443
		if port != 443 {
			return sshURL{}, sshURLError("ssh.github.com is GitHub's SSH host on port 443: ssh://git@ssh.github.com:443/<owner>/<repo>.git")
		}
	} else {
		h, err := NormalizeHost(name)
		if err != nil {
			return sshURL{}, sshURLError(err.Error())
		}
		host = h
	}
	path = strings.TrimSuffix(path, "/")
	segs := strings.Split(path, "/")
	if len(segs) < 2 || len(segs) > 20 {
		return sshURL{}, sshURLError("the path must be <owner>/<repo> (GitLab subgroups are fine)")
	}
	for _, s := range segs {
		if !pathSegment.MatchString(s) {
			return sshURL{}, sshURLError(fmt.Sprintf("invalid path segment %q", s))
		}
	}
	if last := segs[len(segs)-1]; strings.EqualFold(last, ".git") {
		return sshURL{}, sshURLError("the path must be <owner>/<repo>")
	}
	if sshIDHost(host) == githubHost && len(segs) != 2 {
		return sshURL{}, sshURLError("GitHub SSH URLs are git@github.com:<owner>/<repo>.git")
	}
	canon := "ssh://" + user + "@" + host
	if port != sshDefaultPort {
		canon += ":" + strconv.Itoa(port)
	}
	canon += "/" + path
	return sshURL{canon: canon, user: user, host: host, port: port, path: path}, nil
}

// sshIDHost is the host a repo ID is derived from: the 443 front doors of
// GitHub and GitLab name the same repos as their main hosts.
func sshIDHost(host string) string {
	switch host {
	case "ssh.github.com":
		return githubHost
	case "altssh.gitlab.com":
		return "gitlab.com"
	}
	return host
}

// canonicalSSH returns the canonical form of an SSH repo URL.
func canonicalSSH(raw string) (sshURL, error) {
	raw = strings.TrimSpace(raw)
	if !isSSHURL(raw) {
		return sshURL{}, sshURLError("not an SSH URL")
	}
	return parseSSHURL(raw)
}

// SSHKey is a new deploy key: PublicKey is the authorized_keys line
// ("ssh-ed25519 AAAA... pqvolt-<name>") for the host's deploy-key page,
// PrivatePEM the OpenSSH private key (no passphrase: the app keeps it in
// the Keychain/Keystore behind its unlock and never writes it elsewhere).
type SSHKey struct {
	PublicKey  string
	PrivatePEM []byte
}

// GenerateSSHKey makes a new Ed25519 deploy key for one repo (one key per
// repo: GitHub refuses the same deploy key on two repos). name (the repo,
// e.g. its ID) goes into the comment "pqvolt-<name>"; characters outside
// A-Z a-z 0-9 . _ - become "-", at most 64 are kept.
func GenerateSSHKey(name string) (*SSHKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	comment := sshKeyComment
	if n := strings.Trim(idUnsafe.ReplaceAllString(strings.TrimSpace(name), "-"), "-"); n != "" {
		if len(n) > 64 {
			n = n[:64]
		}
		comment += "-" + n
	}
	blk, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return nil, err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp))) + " " + comment
	return &SSHKey{PublicKey: line, PrivatePEM: pem.EncodeToMemory(blk)}, nil
}

// parseSSHPrivateKey accepts only an unencrypted OpenSSH/PKCS8 Ed25519
// private key. Errors never quote the input.
func parseSSHPrivateKey(privPEM []byte) (ssh.Signer, error) {
	s, err := ssh.ParsePrivateKey(privPEM)
	var pm *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &pm):
		return nil, errors.New("SSH key: a key with a passphrase is not supported (the app protects the key)")
	case err != nil:
		return nil, errors.New("SSH key: not a valid private key")
	case s.PublicKey().Type() != ssh.KeyAlgoED25519:
		return nil, fmt.Errorf("SSH key: only Ed25519 keys are supported, not %s", s.PublicKey().Type())
	}
	return s, nil
}

// SetSSHKey sets (in memory only: the app keeps the key in the
// Keychain/Keystore and sets it again after each unlock and for every new
// Client) the Ed25519 private key used for the SSH repo url. An empty
// privPEM removes it. Only unencrypted Ed25519 keys are accepted. The key is
// used for exactly that repo URL (canonical form), never for another repo
// or host.
func (c *Client) SetSSHKey(url string, privPEM []byte) error {
	u, err := canonicalSSH(url)
	if err != nil {
		return err
	}
	c.credMu.Lock()
	defer c.credMu.Unlock()
	if len(privPEM) == 0 {
		delete(c.sshKeys, u.canon)
		return nil
	}
	s, err := parseSSHPrivateKey(privPEM)
	if err != nil {
		return err
	}
	c.sshKeys[u.canon] = s
	return nil
}

// Host key types a server may present, in the order asked for. RSA only
// with SHA-2 signatures; no certificates.
var sshHostKeyAlgos = []string{
	ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256,
}

// sshKex: x/crypto's defaults (the hybrid post-quantum
// mlkem768x25519-sha256 first) without diffie-hellman-group14-sha1.
var sshKex = []string{
	ssh.KeyExchangeMLKEM768X25519, ssh.KeyExchangeCurve25519,
	ssh.KeyExchangeECDHP256, ssh.KeyExchangeECDHP384, ssh.KeyExchangeECDHP521,
	ssh.KeyExchangeDH14SHA256,
}

// hostKeyAlgos lists the algorithms that verify with a pinned key of type typ.
func hostKeyAlgos(typ string) []string {
	if typ == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{typ}
}

// checkHostKeyType refuses key types that are not pinned.
func checkHostKeyType(k ssh.PublicKey) error {
	switch k.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		return nil
	case ssh.KeyAlgoRSA:
		if ck, ok := k.(ssh.CryptoPublicKey); ok {
			if rk, ok := ck.CryptoPublicKey().(interface{ Size() int }); ok && rk.Size()*8 >= 2048 {
				return nil
			}
		}
		return errors.New("the host's RSA key is shorter than 2048 bits: refused")
	}
	return fmt.Errorf("host key type %s is not supported", k.Type())
}

// sshAddr is the address for host and port (the system's ssh_config is
// never read; tests route host names with gitssh.DefaultSSHConfig, which
// go-git's transport consults the same way).
func sshAddr(host string, port int) string {
	if cfg := gitssh.DefaultSSHConfig; cfg != nil {
		if h := cfg.Get(host, "Hostname"); h != "" {
			if p, err := strconv.Atoi(cfg.Get(host, "Port")); err == nil {
				port = p
			}
			host = h
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

type sshHostKeyJSON struct {
	URL         string `json:"url"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	Key         string `json:"key"`
	// Pinned is "" for a repo not added yet, else "same" or "changed"
	// (the pin of the added repo; a changed key is refused by every sync).
	Pinned string `json:"pinned"`
}

var errGotHostKey = errors.New("host key read")

// SSHHostKey connects to the SSH server of url and returns its host key
// without logging in (no key is sent) as JSON {"url","host","port","type",
// "fingerprint","key","pinned"}: fingerprint "SHA256:...", key the
// "<type> <base64>" line to pass to AcceptSSHHostKey after the user
// confirmed the fingerprint, pinned "" (not added), "same" or "changed".
// When the port is unreachable and the host serves SSH on port 443 too
// (github.com, gitlab.com), the error names that URL (SSHAlternativeURL).
func (c *Client) SSHHostKey(url string) (string, error) {
	u, err := canonicalSSH(url)
	if err != nil {
		return "", err
	}
	addr := sshAddr(u.host, u.port)
	conn, err := net.DialTimeout("tcp", addr, sshTimeout)
	if err != nil {
		return "", sshDialErr(u, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(sshTimeout))
	var got ssh.PublicKey
	cfg := &ssh.ClientConfig{
		Config:            ssh.Config{KeyExchanges: sshKex},
		User:              u.user,
		HostKeyAlgorithms: sshHostKeyAlgos,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			got = k
			return errGotHostKey
		},
		Timeout: sshTimeout,
	}
	if _, _, _, err := ssh.NewClientConn(conn, addr, cfg); got == nil {
		return "", fmt.Errorf("read the SSH host key of %s: %w", u.host, err)
	}
	if err := checkHostKeyType(got); err != nil {
		return "", err
	}
	out := sshHostKeyJSON{URL: u.canon, Host: u.host, Port: u.port, Type: got.Type(),
		Fingerprint: ssh.FingerprintSHA256(got), Key: authorizedLine(got)}
	if pin, ok, err := c.registeredPin(u.canon); err != nil {
		return "", err
	} else if ok {
		out.Pinned = "changed"
		if bytes.Equal(pin.Marshal(), got.Marshal()) {
			out.Pinned = "same"
		}
	}
	return jsonString(out)
}

func authorizedLine(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// AcceptSSHHostKey records that the user accepted host key key (the "key"
// of SSHHostKey) for the SSH repo url: the next AddRepo / AddRepoOnBranch /
// ListRemoteBranches of url connects only to a server presenting exactly
// that key, and AddRepo stores it as the repo's pin. Held in memory until
// then. For a repo already added, the same key is a no-op and another key
// is refused (a pinned host key is never replaced).
func (c *Client) AcceptSSHHostKey(url, key string) error {
	u, err := canonicalSSH(url)
	if err != nil {
		return err
	}
	k, err := parseHostKey(key)
	if err != nil {
		return err
	}
	pin, ok, err := c.registeredPin(u.canon)
	if err != nil {
		return err
	}
	if ok {
		if !bytes.Equal(pin.Marshal(), k.Marshal()) {
			return hostKeyChangedErr(u.host, pin, k)
		}
		return nil
	}
	c.credMu.Lock()
	defer c.credMu.Unlock()
	c.sshAccepted[u.canon] = authorizedLine(k)
	return nil
}

// parseHostKey parses a "<type> <base64>" host key line (no options,
// a trailing comment is ignored).
func parseHostKey(line string) (ssh.PublicKey, error) {
	k, _, opts, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
	if err != nil || len(opts) > 0 {
		return nil, errors.New("invalid SSH host key (give the \"key\" of SSHHostKey)")
	}
	if err := checkHostKeyType(k); err != nil {
		return nil, err
	}
	return k, nil
}

// registeredPin is the pinned host key of the added repo with URL canon
// (ok false: not added). An added SSH repo without a pin is an error.
func (c *Client) registeredPin(canon string) (ssh.PublicKey, bool, error) {
	rs, err := c.loadRepos()
	if err != nil {
		return nil, false, err
	}
	for _, r := range rs {
		if !sameURL(r.URL, canon) {
			continue
		}
		if r.SSHHostKey == "" {
			return nil, false, fmt.Errorf("repo %s has no pinned SSH host key: remove and add it again", r.ID)
		}
		k, err := parseHostKey(r.SSHHostKey)
		if err != nil {
			return nil, false, fmt.Errorf("repo %s: corrupt pinned SSH host key: %w", r.ID, err)
		}
		return k, true, nil
	}
	return nil, false, nil
}

// hostKeyPin is the key a connection to canon must see: the added repo's
// pin, else the key accepted with AcceptSSHHostKey.
func (c *Client) hostKeyPin(canon string) (ssh.PublicKey, error) {
	pin, ok, err := c.registeredPin(canon)
	if err != nil || ok {
		return pin, err
	}
	c.credMu.Lock()
	line, ok := c.sshAccepted[canon]
	c.credMu.Unlock()
	if !ok {
		return nil, errors.New("the SSH host key of this server was not accepted yet (SSHHostKey, then AcceptSSHHostKey)")
	}
	return parseHostKey(line)
}

// acceptedHostKey is the AcceptSSHHostKey line for canon ("" if none).
func (c *Client) acceptedHostKey(canon string) string {
	c.credMu.Lock()
	defer c.credMu.Unlock()
	return c.sshAccepted[canon]
}

func (c *Client) hasSSHKey(canon string) bool {
	c.credMu.Lock()
	defer c.credMu.Unlock()
	return c.sshKeys[canon] != nil
}

var errHostKeyChanged = errors.New("SSH host key changed")

func hostKeyChangedErr(host string, pinned, got ssh.PublicKey) error {
	return fmt.Errorf("%w: %s presented %s %s, but this repo pinned %s %s; refused (if the host really replaced its key, check the new fingerprint with the host, then remove the repo and add it again)",
		errHostKeyChanged, host, got.Type(), ssh.FingerprintSHA256(got), pinned.Type(), ssh.FingerprintSHA256(pinned))
}

// sshAuth is go-git's SSH auth for one repo: the repo's own key, the pinned
// host key, nothing else (no agent, no known_hosts, no other method).
type sshAuth struct {
	user   string
	host   string
	signer ssh.Signer
	pin    ssh.PublicKey
	err    error // why no connection may be made
}

func (a *sshAuth) Name() string { return gitssh.PublicKeysName }

// String never shows the key.
func (a *sshAuth) String() string {
	return fmt.Sprintf("%s - %s@%s with its deploy key", a.Name(), a.user, a.host)
}

func (a *sshAuth) ClientConfig() (*ssh.ClientConfig, error) {
	if a.err != nil {
		return nil, a.err
	}
	pin, host := a.pin, a.host
	return &ssh.ClientConfig{
		Config:            ssh.Config{KeyExchanges: sshKex},
		User:              a.user,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(a.signer)},
		HostKeyAlgorithms: hostKeyAlgos(pin.Type()),
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if !bytes.Equal(k.Marshal(), pin.Marshal()) {
				return hostKeyChangedErr(host, pin, k)
			}
			return nil
		},
		Timeout: sshTimeout,
	}, nil
}

// sshAuthFor builds the auth for SSH repo URL raw; a missing key or host
// key pin makes every connection fail before dialing.
func (c *Client) sshAuthFor(raw string) *sshAuth {
	u, err := canonicalSSH(raw)
	if err != nil {
		return &sshAuth{err: err}
	}
	a := &sshAuth{user: u.user, host: u.host}
	c.credMu.Lock()
	a.signer = c.sshKeys[u.canon]
	c.credMu.Unlock()
	if a.signer == nil {
		a.err = fmt.Errorf("no SSH key set for %s (the app sets the repo's deploy key with SetSSHKey after unlock)", u.canon)
		return a
	}
	a.pin, a.err = c.hostKeyPin(u.canon)
	return a
}

// SSHAlternativeURL returns the port-443 SSH URL for an SSH repo URL on
// github.com (ssh.github.com:443) or gitlab.com (altssh.gitlab.com:443),
// for networks that block port 22; "" for other hosts or a URL already on
// port 443. The app decides whether to offer it; the other URL is another
// repo entry with its own host key pin (the same deploy key works).
func SSHAlternativeURL(url string) (string, error) {
	u, err := canonicalSSH(url)
	if err != nil {
		return "", err
	}
	return sshAlternative(u), nil
}

func sshAlternative(u sshURL) string {
	if u.port != sshDefaultPort {
		return ""
	}
	switch u.host {
	case githubHost:
		return "ssh://" + u.user + "@ssh.github.com:443/" + u.path
	case "gitlab.com":
		return "ssh://" + u.user + "@altssh.gitlab.com:443/" + u.path
	}
	return ""
}

func sshDialErr(u sshURL, err error) error {
	if alt := sshAlternative(u); alt != "" {
		return fmt.Errorf("cannot reach %s port %d (%v); port 22 may be blocked on this network: %s also serves SSH on port 443: %s",
			u.host, u.port, err, u.host, alt)
	}
	return fmt.Errorf("cannot reach %s port %d: %w", u.host, u.port, err)
}
