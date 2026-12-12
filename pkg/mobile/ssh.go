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
// and stores the pin with the repo. No system known_hosts, no ssh_config,
// no ssh-agent, no agent forwarding.
//
// Listed hosts (rc2 K2, user ruling "SSH host keys in the signed
// release.json"): for github.com, ssh.github.com:443 and gitlab.com the
// signed release-data.json (or the baseline built into the app,
// releasedata.go) lists the host keys. A first connect to a listed host
// pins the presented key without the confirm step when it is in that list
// and is refused otherwise (AcceptSSHHostKey cannot override the list). A
// pinned key that changes to another key in the list is re-pinned during
// the sync, with a notice (TakeSSHNotices).
//
// A changed host key that is not in a list (any unlisted host, or a listed
// host whose new key the app's list does not have) stops every sync with
// an error wrapping errHostKeyChanged (user ruling "Changed SSH host key:
// biometric confirm, no remove/re-add"). SSHHostKey shows the old and new
// key; AcceptChangedSSHHostKey re-pins, only after it has checked that the
// server still presents exactly that key. The app gates that call behind a
// biometric confirm; no other call (AddRepo, Sync, AcceptSSHHostKey) ever
// replaces a pin.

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
	// (the pin of the added repo; a changed key stops every sync until
	// AcceptChangedSSHHostKey).
	Pinned string `json:"pinned"`
	// PinnedType and PinnedFingerprint: the pinned key, when "changed".
	PinnedType        string `json:"pinned_type,omitempty"`
	PinnedFingerprint string `json:"pinned_fingerprint,omitempty"`
	// Listed: the signed release data (or the app's built-in copy) lists
	// this host's keys. InList: the presented key is one of them, so a
	// new repo is pinned without the confirm step (AddRepo directly) and a
	// rotation is re-pinned with a notice. Listed and not InList: refused
	// for a new repo; for an added repo the changed-key path above.
	Listed bool `json:"listed"`
	InList bool `json:"in_list"`
}

var errGotHostKey = errors.New("host key read")

// readHostKey connects to u's SSH server and returns its host key without
// logging in (aborts in the host key callback; no key is sent). algos
// orders the host key algorithms asked for.
func readHostKey(u sshURL, algos []string) (ssh.PublicKey, error) {
	addr := sshAddr(u.host, u.port)
	conn, err := net.DialTimeout("tcp", addr, sshTimeout)
	if err != nil {
		return nil, sshDialErr(u, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(sshTimeout))
	var got ssh.PublicKey
	cfg := &ssh.ClientConfig{
		Config:            ssh.Config{KeyExchanges: sshKex},
		User:              u.user,
		HostKeyAlgorithms: algos,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			got = k
			return errGotHostKey
		},
		Timeout: sshTimeout,
	}
	if _, _, _, err := ssh.NewClientConn(conn, addr, cfg); got == nil {
		return nil, fmt.Errorf("read the SSH host key of %s: %w", u.host, err)
	}
	if err := checkHostKeyType(got); err != nil {
		return nil, err
	}
	return got, nil
}

// algosPreferring is sshHostKeyAlgos with the algorithms of key type typ
// first ("" = unchanged).
func algosPreferring(typ string) []string {
	if typ == "" {
		return sshHostKeyAlgos
	}
	first := hostKeyAlgos(typ)
	out := append([]string(nil), first...)
	for _, a := range sshHostKeyAlgos {
		if !containsString(first, a) {
			out = append(out, a)
		}
	}
	return out
}

func containsString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// SSHHostKey connects to the SSH server of url and returns its host key
// without logging in (no key is sent) as JSON {"url","host","port","type",
// "fingerprint","key","pinned","pinned_type","pinned_fingerprint","listed",
// "in_list"}: fingerprint "SHA256:...", key the "<type> <base64>" line to
// pass to AcceptSSHHostKey after the user confirmed the fingerprint (not
// needed when in_list), or to AcceptChangedSSHHostKey for an added repo
// whose pin is "changed"; pinned "" (not added), "same" or "changed".
// When the port is unreachable and the host serves SSH on port 443 too
// (github.com, gitlab.com), the error names that URL (SSHAlternativeURL).
func (c *Client) SSHHostKey(url string) (string, error) {
	u, err := canonicalSSH(url)
	if err != nil {
		return "", err
	}
	pin, pinned, err := c.registeredPin(u.canon)
	if err != nil {
		return "", err
	}
	typ := ""
	if pinned {
		typ = pin.Type()
	}
	got, err := readHostKey(u, algosPreferring(typ))
	if err != nil {
		return "", err
	}
	listed, err := c.listedHostKeys(u)
	if err != nil {
		return "", err
	}
	out := sshHostKeyJSON{URL: u.canon, Host: u.host, Port: u.port, Type: got.Type(),
		Fingerprint: ssh.FingerprintSHA256(got), Key: authorizedLine(got),
		Listed: len(listed) > 0, InList: keyIn(listed, got)}
	if pinned {
		out.Pinned = "changed"
		if bytes.Equal(pin.Marshal(), got.Marshal()) {
			out.Pinned = "same"
		} else {
			out.PinnedType, out.PinnedFingerprint = pin.Type(), ssh.FingerprintSHA256(pin)
		}
	}
	return jsonString(out)
}

func keyIn(list []ssh.PublicKey, k ssh.PublicKey) bool {
	for _, x := range list {
		if bytes.Equal(x.Marshal(), k.Marshal()) {
			return true
		}
	}
	return false
}

func authorizedLine(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// AcceptSSHHostKey records that the user accepted host key key (the "key"
// of SSHHostKey) for the SSH repo url: the next AddRepo / AddRepoOnBranch /
// ListRemoteBranches of url connects only to a server presenting exactly
// that key, and AddRepo stores it as the repo's pin. Held in memory until
// then. For a repo already added, the same key is a no-op and another key
// is refused (a changed key: AcceptChangedSSHHostKey). For a listed host
// (SSHHostKey "listed") only a key in the list is accepted; no accept step
// is needed for those.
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
	listed, err := c.listedHostKeys(u)
	if err != nil {
		return err
	}
	if ok {
		if !bytes.Equal(pin.Marshal(), k.Marshal()) {
			return &hostKeyChangedError{host: u.host, pinned: pin, got: k, listed: len(listed) > 0}
		}
		return nil
	}
	if len(listed) > 0 && !keyIn(listed, k) {
		return notInListErr(u.host, k)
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

// hostKeyChangedError: an added repo's server presented another host key
// than the pinned one, and the key is in no signed list (wraps
// errHostKeyChanged). The sync stops; SSHHostKey shows both keys and
// AcceptChangedSSHHostKey re-pins after the user confirmed.
type hostKeyChangedError struct {
	host        string
	pinned, got ssh.PublicKey
	listed      bool // the host has a signed key list, and got is not in it
}

func (e *hostKeyChangedError) Error() string {
	why := ""
	if e.listed {
		why = " The new key is NOT in the signed list of this host's keys (update the app's release data, or check the fingerprint with the host)."
	}
	return fmt.Sprintf("%s: %s presented %s %s, but this repo pinned %s %s; the sync stopped.%s Accept the new key only after checking its fingerprint with the host (SSHHostKey, then AcceptChangedSSHHostKey).",
		errHostKeyChanged, e.host, e.got.Type(), ssh.FingerprintSHA256(e.got), e.pinned.Type(), ssh.FingerprintSHA256(e.pinned), why)
}

func (e *hostKeyChangedError) Unwrap() error { return errHostKeyChanged }

func notInListErr(host string, k ssh.PublicKey) error {
	return fmt.Errorf("SSH host key of %s (%s %s) is not in the signed list of its host keys: refused", host, k.Type(), ssh.FingerprintSHA256(k))
}

// sshAuth is go-git's SSH auth for one repo: the repo's own key, the pinned
// host key (or the listed keys), nothing else (no agent, no known_hosts, no
// other method).
type sshAuth struct {
	c      *Client
	canon  string
	user   string
	host   string
	signer ssh.Signer
	pin    ssh.PublicKey   // the added repo's pin, or the accepted key; nil: listed host, first connect
	pinned bool            // pin is the added repo's (repos.json)
	listed []ssh.PublicKey // the verified-or-built-in keys of this host (nil: unlisted)
	err    error           // why no connection may be made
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
	var algos []string
	if a.pin != nil {
		algos = hostKeyAlgos(a.pin.Type())
	}
	for _, k := range a.listed {
		for _, x := range hostKeyAlgos(k.Type()) {
			if !containsString(algos, x) {
				algos = append(algos, x)
			}
		}
	}
	return &ssh.ClientConfig{
		Config:            ssh.Config{KeyExchanges: sshKex},
		User:              a.user,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(a.signer)},
		HostKeyAlgorithms: algos,
		HostKeyCallback:   func(_ string, _ net.Addr, k ssh.PublicKey) error { return a.checkHostKey(k) },
		Timeout:           sshTimeout,
	}, nil
}

// checkHostKey is the one host key decision of a git connection.
func (a *sshAuth) checkHostKey(k ssh.PublicKey) error {
	inList := keyIn(a.listed, k)
	switch {
	case !a.pinned && len(a.listed) > 0:
		// First connect to a listed host: the list decides (an accepted key
		// cannot widen it).
		if !inList {
			return notInListErr(a.host, k)
		}
		a.c.setAccepted(a.canon, k)
		return nil
	case a.pin != nil && bytes.Equal(k.Marshal(), a.pin.Marshal()):
		return nil
	case a.pinned && inList:
		// A listed host rotated to a key in the signed list.
		if err := a.c.repinListed(a.canon, a.host, a.pin, k); err != nil {
			return err
		}
		a.pin = k
		return nil
	case a.pinned:
		return &hostKeyChangedError{host: a.host, pinned: a.pin, got: k, listed: len(a.listed) > 0}
	}
	// A repo not added yet: the server is not the one the user accepted.
	return fmt.Errorf("%w: %s presented %s %s, not the accepted %s %s; refused",
		errHostKeyChanged, a.host, k.Type(), ssh.FingerprintSHA256(k), a.pin.Type(), ssh.FingerprintSHA256(a.pin))
}

// setAccepted records the listed key a first connect saw (AddRepo pins it).
func (c *Client) setAccepted(canon string, k ssh.PublicKey) {
	c.credMu.Lock()
	defer c.credMu.Unlock()
	c.sshAccepted[canon] = authorizedLine(k)
}

// repinListed replaces the pin of the added repo canon with k (a key in the
// verified list) and queues a notice. Runs inside a git connection, while
// the operation holds c.mu (every SSH connection of an added repo does).
func (c *Client) repinListed(canon, host string, old, k ssh.PublicKey) error {
	if err := c.setPin(canon, k); err != nil {
		return err
	}
	c.credMu.Lock()
	defer c.credMu.Unlock()
	c.sshNotices = append(c.sshNotices, fmt.Sprintf("%s's SSH host key changed (confirmed by the signed release): pinned %s %s, now %s %s",
		host, old.Type(), ssh.FingerprintSHA256(old), k.Type(), ssh.FingerprintSHA256(k)))
	return nil
}

// setPin writes k as the pin of the added repo with URL canon.
func (c *Client) setPin(canon string, k ssh.PublicKey) error {
	rs, err := c.loadRepos()
	if err != nil {
		return err
	}
	for i := range rs {
		if sameURL(rs[i].URL, canon) {
			rs[i].SSHHostKey = authorizedLine(k)
			return c.saveRepos(rs)
		}
	}
	return fmt.Errorf("%s is not an added repo", canon)
}

// TakeSSHNotices returns and clears the notices of host key rotations that
// were re-pinned because the new key is in the signed list (JSON list of
// strings, [] when none). The app shows them after a sync.
func (c *Client) TakeSSHNotices() (string, error) {
	c.credMu.Lock()
	n := c.sshNotices
	c.sshNotices = nil
	c.credMu.Unlock()
	if n == nil {
		n = []string{}
	}
	return jsonString(n)
}

// AcceptChangedSSHHostKey replaces the pinned host key of the added SSH
// repo url with key (the "key" SSHHostKey showed with pinned "changed"),
// after the user confirmed the new fingerprint. The app MUST gate this call
// behind a biometric confirm (user ruling "Changed SSH host key: biometric
// confirm"). It connects again and re-pins only when the server presents
// exactly key (no login; nothing else is sent); otherwise nothing changes.
// The same key as the pin is a no-op. No other call replaces a pin.
func (c *Client) AcceptChangedSSHHostKey(url, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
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
	if !ok {
		return errors.New("this SSH repo is not added: use AcceptSSHHostKey for a new repo")
	}
	if bytes.Equal(pin.Marshal(), k.Marshal()) {
		return nil
	}
	got, err := readHostKey(u, hostKeyAlgos(k.Type()))
	if err != nil {
		return err
	}
	if !bytes.Equal(got.Marshal(), k.Marshal()) {
		return fmt.Errorf("%s now presents %s %s, not the key you confirmed (%s %s); the pin was not changed",
			u.host, got.Type(), ssh.FingerprintSHA256(got), k.Type(), ssh.FingerprintSHA256(k))
	}
	return c.setPin(u.canon, k)
}

// sshAuthFor builds the auth for SSH repo URL raw; a missing key or host
// key pin makes every connection fail before dialing.
func (c *Client) sshAuthFor(raw string) *sshAuth {
	u, err := canonicalSSH(raw)
	if err != nil {
		return &sshAuth{err: err}
	}
	a := &sshAuth{c: c, canon: u.canon, user: u.user, host: u.host}
	c.credMu.Lock()
	a.signer = c.sshKeys[u.canon]
	c.credMu.Unlock()
	if a.signer == nil {
		a.err = fmt.Errorf("no SSH key set for %s (the app sets the repo's deploy key with SetSSHKey after unlock)", u.canon)
		return a
	}
	if a.listed, a.err = c.listedHostKeys(u); a.err != nil {
		return a
	}
	if a.pin, a.pinned, a.err = c.registeredPin(u.canon); a.err != nil || a.pinned {
		return a
	}
	if line := c.acceptedHostKey(u.canon); line != "" {
		a.pin, a.err = parseHostKey(line)
	} else if len(a.listed) == 0 {
		a.err = errNotAccepted
	}
	return a
}

var errNotAccepted = errors.New("the SSH host key of this server was not accepted yet (SSHHostKey, then AcceptSSHHostKey)")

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
