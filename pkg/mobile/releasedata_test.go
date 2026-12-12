package mobile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/iluxav/nvolt/internal/selfupdate"
	"github.com/iluxav/nvolt/pkg/core/release"
	"github.com/iluxav/nvolt/pkg/core/sign"
	releasedata "github.com/iluxav/nvolt/release"
)

// Signed release data in the apps (rc2 K2 + IC3) and the changed-host-key
// path (user ruling "Changed SSH host key: biometric confirm"): local
// servers only, TEST-ONLY keys (update_test.go's updReleaseKey/updDevKey).

// useTestDataKeys makes the release data trust the test keys.
func useTestDataKeys(t *testing.T) {
	t.Helper()
	old := releaseDataKeys
	releaseDataKeys = func(f release.Family) ([]sign.PublicKey, error) {
		switch f {
		case release.FamilyRelease:
			return []sign.PublicKey{updReleaseKey.Public()}, nil
		case release.FamilyDev:
			return []sign.PublicKey{updDevKey.Public()}, nil
		}
		return nil, fmt.Errorf("unknown family %q", f)
	}
	t.Cleanup(func() { releaseDataKeys = old })
}

// setBaseline replaces the built-in baseline for the test.
func setBaseline(t *testing.T, hosts map[string][]string, packs []release.IconPackEntry) {
	t.Helper()
	old := baseReleaseData
	d := &release.ReleaseData{SSHHostKeys: hosts, IconPacks: packs}
	if hosts == nil {
		d.SSHHostKeys = map[string][]string{}
	}
	// It must be valid base data.
	if _, err := release.ParseBaseData(d.Marshal()); err != nil {
		t.Fatal(err)
	}
	baseReleaseData = func() (*release.ReleaseData, error) { return d, nil }
	t.Cleanup(func() { baseReleaseData = old })
}

func TestEmbeddedBaselineInMobile(t *testing.T) {
	d, err := releasedata.Base()
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(t.TempDir(), "")
	for raw, want := range map[string]bool{
		"git@github.com:o/r.git":               true,
		"ssh://git@ssh.github.com:443/o/r.git": true,
		"git@gitlab.com:g/r.git":               true,
		"ssh://git@altssh.gitlab.com:443/g/r":  true,
		"git@git.example.com:o/r.git":          false,
	} {
		u, _ := canonicalSSH(raw)
		ks, err := c.listedHostKeys(u)
		if err != nil {
			t.Fatal(err)
		}
		if (len(ks) > 0) != want || (want && len(ks) != len(d.SSHHostKeys[release.HostKey(u.host, u.port)])) {
			t.Errorf("%s: %d listed keys", raw, len(ks))
		}
	}
}

// sshListedEnv: setupSSHOrg's vault served as github.com (a listed host).
func sshListedEnv(t *testing.T) (*sshEnv, string) {
	t.Helper()
	se := setupSSHOrg(t) // phone added git.example.com (unlisted) already
	_, port, _ := splitHostPort(se.ssrv.addr)
	routeSSH(t, fakeSSHConfig{"github.com": {"127.0.0.1", port}, sshTestHost: {"127.0.0.1", port}})
	return se, "git@github.com:owner/vault.git"
}

func splitHostPort(a string) (string, string, error) {
	i := strings.LastIndexByte(a, ':')
	return a[:i], a[i+1:], nil
}

type hostKeyInfo struct {
	Key, Fingerprint, Pinned, PinnedType, PinnedFingerprint, Accept string
	Listed, InList                                                  bool
}

func hostKeyOf(t *testing.T, c *Client, url string) hostKeyInfo {
	t.Helper()
	var raw map[string]any
	s := mustStr(t)(c.SSHHostKey(url))
	decodeJSON(t, s, &raw)
	var hk hostKeyInfo
	hk.Key, _ = raw["key"].(string)
	hk.Fingerprint, _ = raw["fingerprint"].(string)
	hk.Pinned, _ = raw["pinned"].(string)
	hk.PinnedType, _ = raw["pinned_type"].(string)
	hk.PinnedFingerprint, _ = raw["pinned_fingerprint"].(string)
	hk.Listed, _ = raw["listed"].(bool)
	hk.InList, _ = raw["in_list"].(bool)
	hk.Accept, _ = raw["accept"].(string)
	return hk
}

func notices(t *testing.T, c *Client) []string {
	t.Helper()
	var n []string
	decodeJSON(t, mustStr(t)(c.TakeSSHNotices()), &n)
	return n
}

func TestSSHListedHost(t *testing.T) {
	se, url := sshListedEnv(t)
	k1 := authorizedLine(se.ssrv.host.PublicKey())
	setBaseline(t, map[string][]string{"github.com": {k1}}, nil)

	// First connect: in the list, so no accept step.
	c := NewClient(t.TempDir(), "")
	if err := c.SetSSHKey(url, se.key.PrivatePEM); err != nil {
		t.Fatal(err)
	}
	if hk := hostKeyOf(t, c, url); !hk.Listed || !hk.InList || hk.Pinned != "" {
		t.Fatalf("SSHHostKey: %+v", hk)
	}
	id, err := c.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustRepo(t, c, id).SSHHostKey; got != k1 {
		t.Fatalf("pin %q, want the listed key", got)
	}
	if err := c.Sync(id); err != nil {
		t.Fatal(err)
	}
	if n := notices(t, c); len(n) != 0 {
		t.Fatalf("notices: %v", n)
	}

	// Rotation to a key in the list: re-pinned during the sync, a notice.
	k2pub := se.ssrv.setHostKey(t)
	k2 := authorizedLine(k2pub)
	setBaseline(t, map[string][]string{"github.com": sortedPair(k1, k2)}, nil)
	if err := c.Sync(id); err != nil {
		t.Fatalf("sync after a listed rotation: %v", err)
	}
	if got := mustRepo(t, c, id).SSHHostKey; got != k2 {
		t.Fatal("not re-pinned")
	}
	n := notices(t, c)
	if len(n) != 1 || !strings.Contains(n[0], "github.com's SSH host key changed (confirmed by the signed release)") ||
		!strings.Contains(n[0], ssh.FingerprintSHA256(k2pub)) {
		t.Fatalf("notices: %v", n)
	}
	if n := notices(t, c); len(n) != 0 {
		t.Fatalf("notices not cleared: %v", n)
	}

	// Rotation to a key NOT in the list: the sync stops; biometric path.
	k3pub := se.ssrv.setHostKey(t)
	err = c.Sync(id)
	var ce *hostKeyChangedError
	if err == nil || !errors.Is(err, errHostKeyChanged) || !errors.As(err, &ce) || !ce.listed ||
		!strings.Contains(err.Error(), "NOT in the signed list") || !strings.Contains(err.Error(), ssh.FingerprintSHA256(k3pub)) {
		t.Fatalf("sync with an unlisted new key: %v", err)
	}
	hk := hostKeyOf(t, c, url)
	if hk.Pinned != "changed" || !hk.Listed || hk.InList || hk.PinnedFingerprint != ssh.FingerprintSHA256(k2pub) || hk.Fingerprint != ssh.FingerprintSHA256(k3pub) {
		t.Fatalf("SSHHostKey: %+v", hk)
	}
	if err := c.AcceptSSHHostKey(url, hk.Key); err == nil || !errors.Is(err, errHostKeyChanged) {
		t.Fatalf("AcceptSSHHostKey over a pin: %v", err)
	}
	if err := c.AcceptChangedSSHHostKey(url, hk.Key); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(id); err != nil {
		t.Fatalf("sync after the confirmed change: %v", err)
	}

	if !mustRepo(t, c, id).SSHHostKeyOverride {
		t.Fatal("biometric accept not recorded")
	}

	// A new repo on a listed host whose key is not in the list (2026-12-13
	// answer 2): the same typed error, AcceptSSHHostKey cannot widen the
	// list, only the biometric AcceptChangedSSHHostKey can.
	c2 := NewClient(t.TempDir(), "")
	_ = c2.SetSSHKey(url, se.key.PrivatePEM)
	_, err = c2.AddRepo(url)
	if !errors.As(err, &ce) || ce.pinned != nil || !errors.Is(err, errHostKeyNotInList) || !errors.Is(err, errHostKeyChanged) ||
		!strings.Contains(err.Error(), "FetchReleaseData") || !strings.Contains(err.Error(), ssh.FingerprintSHA256(k3pub)) {
		t.Fatalf("add with an unlisted key: %v", err)
	}
	if hk2 := hostKeyOf(t, c2, url); hk2.Accept != "biometric" || hk2.Pinned != "" || hk2.InList {
		t.Fatalf("SSHHostKey: %+v", hk2)
	}
	if err := c2.AcceptSSHHostKey(url, hk.Key); !errors.Is(err, errHostKeyNotInList) {
		t.Fatalf("accept an unlisted key for a listed host: %v", err)
	}
	if _, err := c2.AddRepo(url); !errors.Is(err, errHostKeyNotInList) {
		t.Fatalf("AddRepo after AcceptSSHHostKey: %v", err)
	}
	if rs, _ := c2.loadRepos(); len(rs) != 0 {
		t.Fatal("repo added")
	}
	if err := c2.AcceptChangedSSHHostKey(url, authorizedLine(newTestHostKey(t))); err == nil {
		t.Fatal("biometric accept of a key the server does not present")
	}
	if err := c2.AcceptChangedSSHHostKey(url, hk.Key); err != nil {
		t.Fatal(err)
	}
	id2, err := c2.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustRepo(t, c2, id2); e.SSHHostKey != hk.Key || !e.SSHHostKeyOverride {
		t.Fatalf("pin %+v", e)
	}
	if err := c2.Sync(id2); err != nil {
		t.Fatal(err)
	}
}

// Newer signed data replaces the built-in list (2026-12-13 answer 3): a key
// it removes is no longer trusted, also for an existing pin (biometric
// path); data not newer than the app's build is not used.
func TestReleaseDataReplacesBaseline(t *testing.T) {
	useTestDataKeys(t)
	se, url := sshListedEnv(t)
	k1 := authorizedLine(se.ssrv.host.PublicKey())
	other := authorizedLine(newTestHostKey(t))
	setBaseline(t, map[string][]string{"github.com": {k1}}, nil)
	c := NewClient(t.TempDir(), "")
	if err := c.SetAppFamily("release", "40"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetAppFamily("release", "4x"); err == nil {
		t.Fatal("bad build accepted")
	}
	_ = c.SetAppFamily("release", "40")
	_ = c.SetSSHKey(url, se.key.PrivatePEM)
	id, err := c.AddRepo(url)
	if err != nil {
		t.Fatal(err)
	}
	// Data of build 30 (older than the app's 40) without k1: kept, not used.
	newFakeDataGitHub(t, dataRelease{tag: "v1.0.25.3", n: 30, signer: updReleaseKey, hosts: map[string][]string{"github.com": {other}}})
	r, err := fetch(t, c, "stable")
	if err != nil || !r.Updated || r.Active != "built-in" {
		t.Fatalf("%+v %v", r, err)
	}
	if err := c.Sync(id); err != nil {
		t.Fatalf("older data took effect: %v", err)
	}
	// Build 50 without k1: replaces the baseline (no union).
	newFakeDataGitHub(t, dataRelease{tag: "v1.0.25.4", n: 50, signer: updReleaseKey, hosts: map[string][]string{"github.com": {other}}})
	if r, err = fetch(t, c, "stable"); err != nil || !r.Updated || r.Active != "fetched" {
		t.Fatalf("%+v %v", r, err)
	}
	u, _ := canonicalSSH(url)
	if ks, _ := c.listedHostKeys(u); len(ks) != 1 || authorizedLine(ks[0]) != other {
		t.Fatal("fetched list did not replace the baseline")
	}
	// The pin k1 is no longer in the active list: the sync stops.
	err = c.Sync(id)
	var ce *hostKeyChangedError
	if !errors.As(err, &ce) || ce.pinned == nil || !errors.Is(err, errHostKeyNotInList) || !strings.Contains(err.Error(), "no longer has it") {
		t.Fatalf("sync with a removed key: %v", err)
	}
	if hk := hostKeyOf(t, c, url); hk.Pinned != "same" || hk.InList || hk.Accept != "biometric" {
		t.Fatalf("SSHHostKey: %+v", hk)
	}
	// A new Client on the same data dir, same family/build: still stopped.
	c3 := NewClient(c.dataDir, "")
	_ = c3.SetAppFamily("release", "40")
	_ = c3.SetSSHKey(url, se.key.PrivatePEM)
	if err := c3.Sync(id); !errors.Is(err, errHostKeyNotInList) {
		t.Fatalf("new client: %v", err)
	}
	// The biometric accept of the same key: trusted again (override).
	if err := c.AcceptChangedSSHHostKey(url, k1); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(id); err != nil {
		t.Fatal(err)
	}
	if hk := hostKeyOf(t, c, url); hk.Accept != "" {
		t.Fatalf("after override: %+v", hk)
	}
	// An app build newer than the kept data: the baseline is active again.
	c4 := NewClient(c.dataDir, "")
	_ = c4.SetAppFamily("release", "60")
	if ks, _ := c4.listedHostKeys(u); len(ks) != 1 || authorizedLine(ks[0]) != k1 {
		t.Fatal("kept data used although the app is newer")
	}
	// Icon packs follow the active data too.
	setBaseline(t, map[string][]string{"github.com": {k1}}, []release.IconPackEntry{{UUID: "c1018b93-4e8c-490a-b575-30dde62a833e", Name: "P", Version: 1,
		Homepage: "https://example.com/", Licence: "CC0-1.0", URL: "https://example.com/p.zip", SHA256: strings.Repeat("a", 64), Size: 1}})
	var rows []struct{ UUID string }
	decodeJSON(t, mustStr(t)(c4.ListDownloadableIconPacks()), &rows)
	if len(rows) != 1 {
		t.Fatalf("baseline packs: %+v", rows)
	}
	decodeJSON(t, mustStr(t)(c.ListDownloadableIconPacks()), &rows)
	if len(rows) != 0 {
		t.Fatalf("fetched (empty) packs: %+v", rows)
	}
}

func sortedPair(a, b string) []string {
	if a > b {
		a, b = b, a
	}
	return []string{a, b}
}

// Unlisted host, changed key: the sync stops, the explicit (biometric-gated)
// call re-pins only the key the server presents now.
func TestSSHAcceptChangedHostKey(t *testing.T) {
	se := setupSSHOrg(t)
	setBaseline(t, nil, nil)
	oldPin := mustRepo(t, se.phone, se.phID).SSHHostKey
	newPub := se.ssrv.setHostKey(t)
	err := se.phone.Sync(se.phID)
	var ce *hostKeyChangedError
	if !errors.As(err, &ce) || ce.listed || strings.Contains(err.Error(), "signed list") {
		t.Fatalf("sync: %v", err)
	}
	hk := hostKeyOf(t, se.phone, se.sshURL)
	if hk.Pinned != "changed" || hk.Listed || hk.InList || hk.PinnedType != "ssh-ed25519" {
		t.Fatalf("SSHHostKey: %+v", hk)
	}
	// Another key than the server's: refused, pin unchanged.
	other := authorizedLine(newTestHostKey(t))
	if err := se.phone.AcceptChangedSSHHostKey(se.sshURL, other); err == nil || !strings.Contains(err.Error(), "not the key you confirmed") {
		t.Fatalf("accept a key the server does not present: %v", err)
	}
	if got := mustRepo(t, se.phone, se.phID).SSHHostKey; got != oldPin {
		t.Fatal("pin changed")
	}
	// Garbage, a not-added repo: refused.
	if err := se.phone.AcceptChangedSSHHostKey(se.sshURL, "nope"); err == nil {
		t.Fatal("garbage accepted")
	}
	// A repo not added yet: the biometric accept is an accept like
	// AcceptSSHHostKey, after the same fresh check of the server's key.
	otherURL := "git@" + sshTestHost + ":owner/other.git"
	if err := se.phone.AcceptChangedSSHHostKey(otherURL, other); err == nil {
		t.Fatal("not-added repo: accepted a key the server does not present")
	}
	if err := se.phone.AcceptChangedSSHHostKey(otherURL, hk.Key); err != nil || se.phone.acceptedHostKey("ssh://git@"+sshTestHost+"/owner/other.git") != hk.Key {
		t.Fatalf("not-added repo: %v", err)
	}
	// Sync never re-pins by itself.
	if err := se.phone.Sync(se.phID); err == nil {
		t.Fatal("sync re-pinned")
	}
	if err := se.phone.AcceptChangedSSHHostKey(se.sshURL, hk.Key); err != nil {
		t.Fatal(err)
	}
	if got := mustRepo(t, se.phone, se.phID).SSHHostKey; got != authorizedLine(newPub) {
		t.Fatal("not re-pinned")
	}
	if err := se.phone.Sync(se.phID); err != nil {
		t.Fatal(err)
	}
	if err := se.phone.AcceptChangedSSHHostKey(se.sshURL, hk.Key); err != nil {
		t.Fatalf("same key again: %v", err)
	}
	if n := notices(t, se.phone); len(n) != 0 {
		t.Fatalf("notices: %v", n)
	}
}

func newTestHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	s := &sshGitServer{}
	return s.setHostKey(t)
}

// --- FetchReleaseData ---------------------------------------------------------

type dataRelease struct {
	tag    string
	n      int
	signer *sign.PrivateKey // nil: no release-data in this release
	noSig  bool
	tamper bool
	hosts  map[string][]string
	packs  []release.IconPackEntry
}

type fakeDataGitHub struct {
	srv   *httptest.Server
	mu    sync.Mutex
	blobs map[string][]byte
	list  []byte
	gets  []string
}

func newFakeDataGitHub(t *testing.T, rels ...dataRelease) *fakeDataGitHub {
	t.Helper()
	f := &fakeDataGitHub{blobs: map[string][]byte{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.gets = append(f.gets, r.URL.Path)
		f.mu.Unlock()
		if r.URL.Path == "/repos/pqvolt/pqvolt/releases" {
			_, _ = w.Write(f.list)
			return
		}
		b, ok := f.blobs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(f.srv.Close)
	type asset struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	}
	type rel struct {
		Tag    string  `json:"tag_name"`
		Assets []asset `json:"assets"`
	}
	var out []rel
	for _, r := range rels {
		x := rel{Tag: r.tag, Assets: []asset{{Name: "pqvolt-linux-amd64", URL: f.srv.URL + "/download/" + r.tag + "/pqvolt-linux-amd64", Size: 1}}}
		if r.signer != nil {
			b, err := release.ParseBuild(tagBase(r.tag), fmt.Sprint(r.n), strings.Repeat("ab", 20))
			if err != nil {
				t.Fatal(err)
			}
			hosts := r.hosts
			if hosts == nil {
				hosts = map[string][]string{}
			}
			d := (&release.ReleaseData{Release: r.tag, Build: b, SSHHostKeys: hosts, IconPacks: r.packs}).Marshal()
			sig, err := release.SignReleaseData(r.signer, d)
			if err != nil {
				t.Fatal(err)
			}
			if r.tamper {
				d = []byte(strings.Replace(string(d), fmt.Sprintf(`"n": %d`, r.n), fmt.Sprintf(`"n": %d`, r.n+1000), 1))
			}
			p := "/download/" + r.tag + "/" + release.DataName
			f.blobs[p] = d
			x.Assets = append(x.Assets, asset{Name: release.DataName, URL: f.srv.URL + p, Size: int64(len(d))})
			if !r.noSig {
				f.blobs[p+".sig"] = sig
				x.Assets = append(x.Assets, asset{Name: release.DataSigName, URL: f.srv.URL + p + ".sig", Size: int64(len(sig))})
			}
		}
		out = append(out, x)
	}
	f.list, _ = json.Marshal(out)
	old := releaseDataSource
	releaseDataSource = &selfupdate.GitHub{API: f.srv.URL, Repo: selfupdate.Repo, DownloadPrefix: f.srv.URL + "/download/", Client: f.srv.Client()}
	t.Cleanup(func() { releaseDataSource = old })
	return f
}

type fetchResult struct {
	Updated   bool
	Release   string
	Build     int
	Kept      int
	Hosts     int
	IconPacks int `json:"icon_packs"`
	Active    string
	Message   string
}

func fetch(t *testing.T, c *Client, channel string) (fetchResult, error) {
	t.Helper()
	s, err := c.FetchReleaseData(channel)
	var r fetchResult
	if err == nil {
		decodeJSON(t, s, &r)
	}
	return r, err
}

func TestFetchReleaseData(t *testing.T) {
	useTestDataKeys(t)
	setBaseline(t, nil, nil)
	hostLine := authorizedLine(newTestHostKey(t))
	hosts := map[string][]string{"github.com": {hostLine}}

	c := NewClient(t.TempDir(), "")
	if _, err := c.FetchReleaseData("stable"); err == nil {
		t.Fatal("fetch without SetAppFamily")
	}
	if err := c.SetAppFamily("beta", ""); err == nil {
		t.Fatal("unknown family accepted")
	}
	if err := c.SetAppFamily("release", ""); err != nil {
		t.Fatal(err)
	}
	// stable channel: the newest stable with release data (rc2 is newer but
	// not followed; v1.0.25.2 has none).
	newFakeDataGitHub(t,
		dataRelease{tag: "v1.0.25.4-rc1", n: 30, signer: updReleaseKey, hosts: hosts},
		dataRelease{tag: "v1.0.25.3", n: 20, signer: updReleaseKey, hosts: hosts},
		dataRelease{tag: "v1.0.25.2", n: 5},
	)
	r, err := fetch(t, c, "stable")
	if err != nil || !r.Updated || r.Release != "v1.0.25.3" || r.Kept != 20 || r.Hosts != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	u, _ := canonicalSSH("git@github.com:o/r.git")
	if ks, _ := c.listedHostKeys(u); len(ks) != 1 || authorizedLine(ks[0]) != hostLine {
		t.Fatal("fetched host key not trusted")
	}
	// Same build again: ignored.
	if r, err := fetch(t, c, "stable"); err != nil || r.Updated || r.Kept != 20 {
		t.Fatalf("same build: %+v %v", r, err)
	}
	// rc channel: the newer rc.
	if r, err := fetch(t, c, "rc"); err != nil || !r.Updated || r.Kept != 30 {
		t.Fatalf("rc: %+v %v", r, err)
	}
	// An older build (rollback): ignored, the kept data stays.
	newFakeDataGitHub(t, dataRelease{tag: "v1.0.25.4", n: 25, signer: updReleaseKey})
	if r, err := fetch(t, c, "stable"); err != nil || r.Updated || r.Kept != 30 || r.Hosts != 1 {
		t.Fatalf("older n: %+v %v", r, err)
	}

	// Refusals: nothing kept changes, nothing older is tried.
	for name, rel := range map[string]dataRelease{
		"dev-signed":   {tag: "v1.0.25.5", n: 40, signer: updDevKey},
		"other key":    {tag: "v1.0.25.5", n: 40, signer: updOtherKey},
		"tampered":     {tag: "v1.0.25.5", n: 40, signer: updReleaseKey, tamper: true},
		"no signature": {tag: "v1.0.25.5", n: 40, signer: updReleaseKey, noSig: true},
	} {
		newFakeDataGitHub(t, rel, dataRelease{tag: "v1.0.25.4", n: 35, signer: updReleaseKey})
		r, err := fetch(t, c, "stable")
		if err == nil {
			t.Errorf("%s: accepted %+v", name, r)
		}
		t.Logf("%s: %v", name, err)
		if d := c.storedData(release.FamilyRelease); d == nil || d.Build.N != 30 {
			t.Fatalf("%s: kept data changed", name)
		}
	}
	// A release-data signed for another release (served under this tag).
	f := newFakeDataGitHub(t, dataRelease{tag: "v1.0.25.6", n: 50, signer: updReleaseKey})
	f.blobs["/download/v1.0.25.6/"+release.DataName], f.blobs["/download/v1.0.25.6/"+release.DataSigName] = signedData(t, "v1.0.25.5", 50, updReleaseKey)
	if _, err := fetch(t, c, "stable"); err == nil || !strings.Contains(err.Error(), "is for v1.0.25.5") {
		t.Fatalf("other release's data: %v", err)
	}
	// A release.json signature over the data (other label).
	f = newFakeDataGitHub(t, dataRelease{tag: "v1.0.25.6", n: 50, signer: updReleaseKey})
	d, _ := signedData(t, "v1.0.25.6", 50, updReleaseKey)
	f.blobs["/download/v1.0.25.6/"+release.DataSigName], _ = release.SignReleaseJSON(updReleaseKey, d)
	if _, err := fetch(t, c, "stable"); err == nil || !errors.Is(err, release.ErrBadReleaseDataSig) {
		t.Fatalf("release.json label: %v", err)
	}
	// A stored copy that no longer verifies is not trusted.
	p := c.storedDataPath(release.FamilyRelease)
	b, _ := os.ReadFile(p)
	_ = os.WriteFile(p, []byte(strings.Replace(string(b), hostLine, authorizedLine(newTestHostKey(t)), 1)), 0o600)
	if c.storedData(release.FamilyRelease) != nil {
		t.Fatal("tampered stored data trusted")
	}
	if ks, _ := c.listedHostKeys(u); len(ks) != 0 {
		t.Fatal("tampered stored host key trusted")
	}

	// The dev family: only dev-signed data of the dev release.
	cd := NewClient(t.TempDir(), "")
	_ = cd.SetAppFamily("dev", "")
	newFakeDataGitHub(t, dataRelease{tag: "dev", n: 60, signer: updReleaseKey}, dataRelease{tag: "v1.0.25.9", n: 99, signer: updReleaseKey})
	if _, err := fetch(t, cd, ""); err == nil {
		t.Fatal("dev app took release-signed data")
	}
	newFakeDataGitHub(t, dataRelease{tag: "dev", n: 60, signer: updDevKey, hosts: hosts})
	if r, err := fetch(t, cd, ""); err != nil || !r.Updated || r.Kept != 60 {
		t.Fatalf("dev: %+v %v", r, err)
	}
	// The release app ignores the dev app's data even on the same dir.
	if c2 := NewClient(cd.dataDir, ""); c2.SetAppFamily("release", "") == nil {
		if ks, _ := c2.listedHostKeys(u); len(ks) != 0 {
			t.Fatal("release family trusted dev data")
		}
	}
	// No release has data yet.
	newFakeDataGitHub(t, dataRelease{tag: "v1.0.25.3", n: 5})
	if r, err := fetch(t, NewClient(t.TempDir(), "").withFamily("release"), "stable"); err != nil || r.Updated || r.Message == "" {
		t.Fatalf("no data: %+v %v", r, err)
	}
}

func (c *Client) withFamily(f string) *Client { _ = c.SetAppFamily(f, ""); return c }

func tagBase(tag string) string {
	if _, b, _ := release.ParseTag(tag); b != "" {
		return b
	}
	return "1.0.25.3"
}

func signedData(t *testing.T, tag string, n int, k *sign.PrivateKey) ([]byte, []byte) {
	t.Helper()
	b, err := release.ParseBuild(tagBase(tag), fmt.Sprint(n), strings.Repeat("ab", 20))
	if err != nil {
		t.Fatal(err)
	}
	d := (&release.ReleaseData{Release: tag, Build: b, SSHHostKeys: map[string][]string{}}).Marshal()
	sig, err := release.SignReleaseData(k, d)
	if err != nil {
		t.Fatal(err)
	}
	return d, sig
}

// --- icon packs ---------------------------------------------------------------

func TestDownloadIconPack(t *testing.T) {
	const uuid = "c1018b93-4e8c-490a-b575-30dde62a833e"
	zip := testPack(t, uuid, 3, "GitHub")
	sum := sha256.Sum256(zip)
	var mu sync.Mutex
	served := map[string][]byte{"/pack.zip": zip, "/big.zip": append(append([]byte(nil), zip...), 0)}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		b, ok := served[r.URL.Path]
		mu.Unlock()
		if r.URL.Path == "/redirect-http" {
			http.Redirect(w, r, "http://example.com/pack.zip", http.StatusFound)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	cl := srv.Client()
	cl.CheckRedirect = iconPackRedirect
	iconPackClient = cl
	t.Cleanup(func() { iconPackClient = nil })
	entry := func(path string, edit func(*release.IconPackEntry)) release.IconPackEntry {
		e := release.IconPackEntry{UUID: uuid, Name: "Test pack", Version: 3, Homepage: "https://example.com/", Licence: "CC0-1.0",
			URL: srv.URL + path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(zip))}
		if edit != nil {
			edit(&e)
		}
		return e
	}
	c := NewClient(t.TempDir(), "")
	try := func(e release.IconPackEntry) error {
		setBaseline(t, nil, []release.IconPackEntry{e})
		_, err := c.DownloadIconPack(uuid)
		return err
	}
	for name, e := range map[string]release.IconPackEntry{
		"bad sha256":    entry("/pack.zip", func(e *release.IconPackEntry) { e.SHA256 = strings.Repeat("0", 64) }),
		"larger":        entry("/big.zip", nil),
		"smaller":       entry("/pack.zip", func(e *release.IconPackEntry) { e.Size++ }),
		"other version": entry("/pack.zip", func(e *release.IconPackEntry) { e.Version = 4 }),
		"404":           entry("/missing.zip", nil),
		"http redirect": entry("/redirect-http", nil),
	} {
		err := try(e)
		if err == nil {
			t.Errorf("%s: imported", name)
		}
		t.Logf("%s: %v", name, err)
		if _, err := os.Stat(filepath.Join(c.deviceIconDir(), uuid+".zip")); err == nil {
			t.Fatalf("%s: pack on disk", name)
		}
	}
	// An http URL is refused by the strict parser already, and again here.
	baseReleaseData = func() (*release.ReleaseData, error) {
		return &release.ReleaseData{SSHHostKeys: map[string][]string{}, IconPacks: []release.IconPackEntry{entry("/pack.zip", func(e *release.IconPackEntry) {
			e.URL = strings.Replace(e.URL, "https://", "http://", 1)
		})}}, nil
	}
	if _, err := c.DownloadIconPack(uuid); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http URL: %v", err)
	}
	if _, err := c.DownloadIconPack("00000000-0000-4000-8000-000000000000"); err == nil {
		t.Fatal("unlisted pack")
	}

	// The good one.
	setBaseline(t, nil, []release.IconPackEntry{entry("/pack.zip", nil)})
	var rows []struct {
		UUID      string
		Version   int
		Installed int
	}
	decodeJSON(t, mustStr(t)(c.ListDownloadableIconPacks()), &rows)
	if len(rows) != 1 || rows[0].UUID != uuid || rows[0].Installed != 0 {
		t.Fatalf("list: %+v", rows)
	}
	if _, err := c.DownloadIconPack(uuid); err != nil {
		t.Fatal(err)
	}
	decodeJSON(t, mustStr(t)(c.ListDownloadableIconPacks()), &rows)
	if rows[0].Installed != 3 {
		t.Fatalf("after download: %+v", rows)
	}
	// The fetched list replaces the baseline's.
	useTestDataKeys(t)
	_ = c.SetAppFamily("release", "")
	newFakeDataGitHub(t, dataRelease{tag: "v1.0.25.3", n: 7, signer: updReleaseKey})
	if _, err := fetch(t, c, "stable"); err != nil {
		t.Fatal(err)
	}
	decodeJSON(t, mustStr(t)(c.ListDownloadableIconPacks()), &rows)
	if len(rows) != 0 {
		t.Fatalf("fetched list (empty) not used: %+v", rows)
	}
}
