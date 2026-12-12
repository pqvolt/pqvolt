package mobile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/iluxav/nvolt/internal/selfupdate"
	"github.com/iluxav/nvolt/pkg/core/iconpack"
	"github.com/iluxav/nvolt/pkg/core/release"
	releasedata "github.com/iluxav/nvolt/release"
)

// Signed release data (rc2 K2 + IC3; spec release-data-spec.md): every
// release publishes release-data.json + .sig, signed like release.json with
// the family's key (label pqvolt/release-data/v1). The app trusts:
//   - the baseline built into it (release/release-data.base.json), and
//   - the newest verified release-data.json it fetched (FetchReleaseData,
//     on the user's request only), kept per family under the data dir and
//     verified again every time it is read.
//
// One of the two is active (user ruling 2026-12-13, "Newest signed data
// replaces"): the fetched data when its build number is above the app's
// own build (SetAppFamily), else the built-in baseline. Its ssh_host_keys
// and icon_packs are used INSTEAD of the other's (no union), so a key
// removed in newer data is no longer trusted. A fetched file with a build
// number not above the kept one is ignored (no rollback).

const (
	releaseDataDir     = "release-data"
	releaseDataTimeout = 2 * time.Minute
	iconPackTimeout    = 10 * time.Minute
)

// Test seams, nil in production: the release source (GitHub) and the HTTP
// client for icon pack downloads.
var (
	releaseDataSource selfupdate.Source
	iconPackClient    *http.Client
	releaseDataKeys   = release.KeysFor
	baseReleaseData   = releasedata.Base
)

func dataSource() selfupdate.Source {
	if releaseDataSource != nil {
		return releaseDataSource
	}
	return selfupdate.NewGitHub()
}

// SetAppFamily sets the app's family ("release" or "dev") and build number
// (decimal, "" or "0" for a local build), from its build config: the same
// values it passes to CheckUpdate. The family selects which signed release
// data the Client fetches and trusts; the build decides whether the kept
// data is newer than the baseline built into the app (only then it
// replaces it). Until it is set only the built-in baseline is used.
// Families never mix: a release app never trusts dev-signed data and the
// reverse.
func (c *Client) SetAppFamily(family, build string) error {
	fam := release.Family(family)
	if fam != release.FamilyRelease && fam != release.FamilyDev {
		return fmt.Errorf("unknown app family %q", family)
	}
	n := 0
	if build != "" {
		var err error
		if n, err = strconv.Atoi(build); err != nil || n < 0 || strconv.Itoa(n) != build {
			return fmt.Errorf("app build %q is not a decimal build number", build)
		}
	}
	c.credMu.Lock()
	defer c.credMu.Unlock()
	c.appFamily, c.appBuild = family, n
	return nil
}

func (c *Client) family() release.Family {
	f, _ := c.familyBuild()
	return f
}

func (c *Client) familyBuild() (release.Family, int) {
	c.credMu.Lock()
	defer c.credMu.Unlock()
	return release.Family(c.appFamily), c.appBuild
}

func (c *Client) storedDataPath(fam release.Family) string {
	return filepath.Join(c.dataDir, releaseDataDir, string(fam)+".json")
}

// storedData is the kept release-data of family fam, verified again (nil
// when there is none or it does not verify: then it is not trusted).
func (c *Client) storedData(fam release.Family) *release.ReleaseData {
	if fam == "" {
		return nil
	}
	p := c.storedDataPath(fam)
	data, err := readRegular(p, release.MaxDataSize)
	if err != nil {
		return nil
	}
	sig, err := readRegular(p+".sig", release.MaxSigSize)
	if err != nil {
		return nil
	}
	keys, err := releaseDataKeys(fam)
	if err != nil {
		return nil
	}
	d, err := release.VerifyDataWithKeys(keys, data, sig, fam, "")
	if err != nil {
		return nil
	}
	return d
}

// activeData is the release data the Client trusts now: the kept verified
// data of its family when its build is above the app's own, else the
// built-in baseline. fetched reports which.
func (c *Client) activeData() (d *release.ReleaseData, fetched bool, err error) {
	base, err := baseReleaseData()
	if err != nil {
		return nil, false, fmt.Errorf("the app's built-in release data: %w", err)
	}
	fam, build := c.familyBuild()
	if kept := c.storedData(fam); kept != nil && kept.Build.N > build {
		return kept, true, nil
	}
	return base, false, nil
}

// listedHostKeys are the active host keys of u's host and port (nil: the
// host is not listed).
func (c *Client) listedHostKeys(u sshURL) ([]ssh.PublicKey, error) {
	d, _, err := c.activeData()
	if err != nil {
		return nil, err
	}
	hk := release.HostKey(u.host, u.port)
	var out []ssh.PublicKey
	for _, line := range d.SSHHostKeys[hk] {
		k, err := parseHostKey(line)
		if err != nil {
			return nil, fmt.Errorf("release data: host key of %s: %w", hk, err)
		}
		if !keyIn(out, k) {
			out = append(out, k)
		}
	}
	return out, nil
}

type releaseDataJSON struct {
	Updated   bool   `json:"updated"`
	Release   string `json:"release"`    // the release the data came from ("" when none has any)
	Build     int    `json:"build"`      // its build.n
	Kept      int    `json:"kept"`       // build.n of the data kept now (0: only the built-in baseline)
	Active    string `json:"active"`     // "fetched" (the kept data is in use) or "built-in" (it is not newer than the app)
	Hosts     int    `json:"hosts"`      // listed SSH hosts in the kept data
	IconPacks int    `json:"icon_packs"` // icon packs in the kept data
	Message   string `json:"message,omitempty"`
}

// FetchReleaseData (on the user's request only: never automatic) reads the
// signed release-data.json of the newest release of the app's family
// (SetAppFamily) and channel (stable or rc, release family; ignored for
// dev) from pqvolt/pqvolt's GitHub releases, checks release-data.json.sig
// with the family's compiled-in keys BEFORE reading any field, then the
// data itself (strict) and that it is for that release, and keeps it when
// its build number is higher than the kept one (an older or equal one is
// ignored). Releases without release-data.json (older than rc2) are
// skipped; the newest one that has it must verify, else the whole fetch
// fails (nothing older is tried). Returns JSON {"updated","release",
// "build","kept","hosts","icon_packs","message"}.
func (c *Client) FetchReleaseData(channel string) (string, error) {
	fam := c.family()
	if fam == "" {
		return "", errors.New("the app family is not set (SetAppFamily)")
	}
	setting := release.Stable
	if fam == release.FamilyRelease {
		var err error
		if setting, err = release.ParseChannelSetting(channel); err != nil {
			return "", err
		}
	}
	keys, err := releaseDataKeys(fam)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), releaseDataTimeout)
	defer cancel()
	src := dataSource()
	rels, err := src.Releases(ctx)
	if err != nil {
		return "", err
	}
	var todo []selfupdate.Release
	seen := map[string]bool{}
	for _, r := range rels {
		if r.Draft || seen[r.Tag] {
			continue
		}
		seen[r.Tag] = true
		if ch, _, ok := release.ParseTag(r.Tag); ok && release.Follows(fam, setting, ch) {
			todo = append(todo, r)
		}
	}
	sort.SliceStable(todo, func(i, j int) bool { return release.CompareTags(todo[i].Tag, todo[j].Tag) > 0 })

	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.storedData(fam)
	out := releaseDataJSON{}
	setKept := func(d *release.ReleaseData) {
		if d != nil {
			out.Kept, out.Hosts, out.IconPacks = d.Build.N, len(d.SSHHostKeys), len(d.IconPacks)
		}
	}
	setKept(kept)
	for _, r := range todo {
		da, ok := r.Asset(release.DataName)
		if !ok {
			continue
		}
		sa, ok := r.Asset(release.DataSigName)
		if !ok {
			return "", fmt.Errorf("release %s: %v: the release has no %s", r.Tag, release.ErrBadReleaseDataSig, release.DataSigName)
		}
		var data, sig bytes.Buffer
		if err := src.Download(ctx, da.URL, release.MaxDataSize, &data); err != nil {
			return "", err
		}
		if err := src.Download(ctx, sa.URL, release.MaxSigSize, &sig); err != nil {
			return "", err
		}
		d, err := release.VerifyDataWithKeys(keys, data.Bytes(), sig.Bytes(), fam, r.Tag)
		if err != nil {
			return "", fmt.Errorf("release %s: %w", r.Tag, err)
		}
		out.Release, out.Build = r.Tag, d.Build.N
		if kept != nil && d.Build.N <= kept.Build.N {
			out.Message = fmt.Sprintf("the kept release data (build %d) is as new or newer; nothing changed", kept.Build.N)
			return c.withActive(out)
		}
		p := c.storedDataPath(fam)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", err
		}
		// .sig first: a half-written pair does not verify and is ignored.
		if err := writeFileAtomic(p+".sig", sig.Bytes(), 0o600); err != nil {
			return "", err
		}
		if err := writeFileAtomic(p, data.Bytes(), 0o600); err != nil {
			return "", err
		}
		out.Updated = true
		setKept(d)
		return c.withActive(out)
	}
	out.Message = "no release of this channel has release data yet"
	return c.withActive(out)
}

func (c *Client) withActive(out releaseDataJSON) (string, error) {
	out.Active = "built-in"
	if _, fetched, err := c.activeData(); err != nil {
		return "", err
	} else if fetched {
		out.Active = "fetched"
	}
	return jsonString(out)
}

// iconPacks is the active icon pack list.
func (c *Client) iconPacks() ([]release.IconPackEntry, error) {
	d, _, err := c.activeData()
	if err != nil {
		return nil, err
	}
	return d.IconPacks, nil
}

type downloadablePackJSON struct {
	release.IconPackEntry
	// Installed is the version of this pack on the device (0: none).
	Installed int64 `json:"installed"`
}

// ListDownloadableIconPacks returns the curated icon packs of the trusted
// release data as JSON [{"uuid","name","version","homepage","licence",
// "url","sha256","size","installed"}] (installed: the device pack's
// version, 0 when not installed). No network.
func (c *Client) ListDownloadableIconPacks() (string, error) {
	packs, err := c.iconPacks()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	installed, _ := c.devicePacks()
	c.mu.Unlock()
	out := []downloadablePackJSON{}
	for _, p := range packs {
		e := downloadablePackJSON{IconPackEntry: p}
		for _, ip := range installed {
			if ip.UUID == p.UUID {
				e.Installed = ip.Version
			}
		}
		out = append(out, e)
	}
	return jsonString(out)
}

// httpsOnlyRedirect: at most 5 redirects, https only.
func iconPackRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("stopped after %d redirects", len(via))
	}
	if req.URL.Scheme != "https" || req.URL.User != nil {
		return fmt.Errorf("refusing a redirect to %s (not https)", req.URL.Redacted())
	}
	return nil
}

func packHTTPClient() *http.Client {
	if iconPackClient != nil {
		return iconPackClient
	}
	return &http.Client{Timeout: iconPackTimeout, CheckRedirect: iconPackRedirect}
}

// DownloadIconPack (on the user's tap only) downloads the listed icon pack
// uuid from its https URL, checks its size and sha256 against the trusted
// release data and that it is that pack (uuid and version), then imports it
// as a device pack (ImportDeviceIconPack rules). Returns the import's JSON.
func (c *Client) DownloadIconPack(uuid string) (string, error) {
	packs, err := c.iconPacks()
	if err != nil {
		return "", err
	}
	var e *release.IconPackEntry
	for i := range packs {
		if packs[i].UUID == uuid {
			e = &packs[i]
		}
	}
	if e == nil {
		return "", fmt.Errorf("icon pack %q is not in the app's list", uuid)
	}
	if err := release.CheckHTTPSURL(e.URL); err != nil {
		return "", err
	}
	if e.Size <= 0 || e.Size > iconpack.MaxImportZipBytes {
		return "", fmt.Errorf("icon pack %s: listed size %d is out of range", e.Name, e.Size)
	}
	ctx, cancel := context.WithTimeout(context.Background(), iconPackTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := packHTTPClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("downloading icon pack %s: %w", e.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading icon pack %s: HTTP %d", e.Name, resp.StatusCode)
	}
	if resp.ContentLength > e.Size {
		return "", fmt.Errorf("icon pack %s: larger than the listed %d bytes", e.Name, e.Size)
	}
	zip, err := io.ReadAll(io.LimitReader(resp.Body, e.Size+1))
	if err != nil {
		return "", fmt.Errorf("downloading icon pack %s: %w", e.Name, err)
	}
	if int64(len(zip)) != e.Size {
		return "", fmt.Errorf("icon pack %s: %d bytes, the signed list says %d", e.Name, len(zip), e.Size)
	}
	sum := sha256.Sum256(zip)
	if hex.EncodeToString(sum[:]) != e.SHA256 {
		return "", fmt.Errorf("icon pack %s: sha256 does not match the signed list; refused", e.Name)
	}
	p, err := parsePackLimit(zip, iconpack.MaxImportZipBytes)
	if err != nil {
		return "", err
	}
	if p.UUID != e.UUID || p.Version != int64(e.Version) {
		return "", fmt.Errorf("icon pack %s: the ZIP is pack %s version %d, the list says %s version %d", e.Name, p.UUID, p.Version, e.UUID, e.Version)
	}
	return c.ImportDeviceIconPack(zip)
}
