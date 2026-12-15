package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
)

// Disk space (user ruling 2026-12-15: "can the app check free space so we
// dont run out", instead of a fixed cap on the total size of the clones):
//
//   - RepoSize: what a clone takes on the device, after AddRepo or a sync;
//   - EstimateRepoSize: before AddRepo, GitHub's own size of a github.com
//     repo (best effort, -1 = unknown);
//   - FreeSpace: the free bytes of the data dir's volume;
//   - every download (clone, sync, a missing file) refuses to start, and
//     stops, before the free space would drop below MinFreeBytes. A stopped
//     first clone is removed (AddRepo); a stopped sync leaves the clone as it
//     was (refs move only after a complete download; the partial pack file
//     is removed).

// MinFreeBytes is the free space a download always leaves on the device
// (500 MiB).
const MinFreeBytes int64 = 500 << 20

// spaceCheckEvery is how many downloaded bytes go between two free space
// checks (and the room the next chunk needs).
const spaceCheckEvery int64 = 4 << 20

// errLowSpace starts every "not enough free space" error (the apps match
// this text).
var errLowSpace = errors.New("not enough free space on this device")

// freeSpaceFunc returns the free bytes of the volume holding dir: a test
// seam (volumeFree in production).
var freeSpaceFunc = volumeFree

// GitHub REST API for EstimateRepoSize: the host the app's update check
// already uses. Test seams.
var (
	githubAPIBase   = "https://api.github.com"
	estimateClient  *http.Client
	estimateTimeout = 10 * time.Second
)

// FreeSpace returns the bytes still free (for this app) on the volume of the
// data directory.
func (c *Client) FreeSpace() (int64, error) {
	return freeSpaceFunc(c.dataDir)
}

// checkFree refuses when the volume of dir would keep less than
// MinFreeBytes after need more bytes. Free space that cannot be read is not
// an error (the download goes on, as before this check).
func checkFree(dir string, need int64) error {
	free, err := freeSpaceFunc(dir)
	if err != nil {
		return nil
	}
	if need < 0 {
		need = 0
	}
	if free < MinFreeBytes+need {
		what := ""
		if need > 0 {
			what = fmt.Sprintf(", about %d MiB more is needed", (need+(1<<20)-1)>>20)
		}
		return fmt.Errorf("%w: %d MiB free%s and %d MiB must stay free; free up space and try again",
			errLowSpace, free>>20, what, MinFreeBytes>>20)
	}
	return nil
}

// spaceReader stops a download before the free space of dir's volume would
// drop below MinFreeBytes: checked every spaceCheckEvery bytes, not per read.
type spaceReader struct {
	r     io.Reader
	dir   string
	since int64
	err   error
}

func (s *spaceReader) Read(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.r.Read(p)
	s.since += int64(n)
	if s.since >= spaceCheckEvery {
		s.since = 0
		if e := checkFree(s.dir, spaceCheckEvery); e != nil {
			s.err = e
			return n, e
		}
	}
	return n, err
}

// removeTmpPacks removes the temporary pack files a download that failed
// halfway leaves in the clone dir (go-git keeps them on a broken pack).
func removeTmpPacks(dir string) {
	ms, _ := filepath.Glob(filepath.Join(dir, ".git", "objects", "pack", "tmp_pack_*"))
	for _, m := range ms {
		os.Remove(m)
	}
}

// checkCheckoutSpace refuses a checkout of commit cm (every blob is in the
// store) that would leave less than MinFreeBytes: the files are written
// uncompressed, sizes are read from the object headers.
func checkCheckoutSpace(g *gitRepo, cm plumbing.Hash) error {
	sizer, ok := g.r.Storer.(interface {
		EncodedObjectSize(plumbing.Hash) (int64, error)
	})
	if !ok {
		return nil
	}
	co, err := g.r.CommitObject(cm)
	if err != nil {
		return err
	}
	hs, err := commitBlobs(g.r.Storer, co)
	if err != nil {
		return err
	}
	var total int64
	for _, h := range hs {
		n, err := sizer.EncodedObjectSize(h)
		if err != nil {
			return err
		}
		total += n
	}
	return checkFree(g.dir, total)
}

// RepoSize returns the bytes the clone of repoID takes on the device (its
// files and git objects; links are counted, never followed). It reads the
// clone dir only, no network: call it after AddRepo and after a sync.
func (c *Client) RepoSize(repoID string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.findRepo(repoID)
	if err != nil {
		return 0, err
	}
	return dirSize(c.repoDir(r.ID))
}

func dirSize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() || d.Type()&fs.ModeSymlink != 0 {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	return total, err
}

// EstimateRepoSize returns, before AddRepo, the size GitHub reports for an
// https github.com repo (bytes; the whole history, so the partial clone is
// usually smaller), asked with the repo's token or the GitHub token. -1 when
// unknown: another host, an SSH URL, no access, a timeout or any other
// failure (never an error: the add goes on without an estimate). An error
// only for a URL AddRepo would refuse. AddRepo of the same URL then also
// refuses to start when the free space is below MinFreeBytes plus this
// estimate.
func (c *Client) EstimateRepoSize(url string) (int64, error) {
	u, err := parseRepoURL(strings.TrimSpace(url))
	if err != nil {
		return -1, err
	}
	if !u.GitHub || u.SSH {
		return -1, nil
	}
	_, _, path, err := parseRepoTokenURL(u.URL)
	if err != nil {
		return -1, nil
	}
	n := c.githubSize(u.URL, path)
	c.fetchMu.Lock()
	if c.estimates == nil {
		c.estimates = map[string]int64{}
	}
	c.estimates[repoTokenKey(u.URL)] = n
	c.fetchMu.Unlock()
	return n, nil
}

// estimateFor is the last EstimateRepoSize result for url (-1: none).
func (c *Client) estimateFor(url string) int64 {
	k := repoTokenKey(url)
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	if n, ok := c.estimates[k]; ok && k != "" {
		return n
	}
	return -1
}

// githubSize asks GET /repos/<owner>/<repo> for its "size" (KiB); -1 on
// any failure. No redirect is followed (the token stays on the API host).
func (c *Client) githubSize(repoURL, path string) int64 {
	token := c.token
	if a := c.repoAuth(repoURL, githubHost); a != nil {
		token = a.token
	}
	ctx, cancel := context.WithTimeout(context.Background(), estimateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPIBase+"/repos"+path, nil)
	if err != nil {
		return -1
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	cl := estimateClient
	if cl == nil {
		cl = &http.Client{}
	}
	nc := *cl
	nc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := nc.Do(req)
	if err != nil {
		return -1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return -1
	}
	return parseGitHubSize(io.LimitReader(resp.Body, 1<<20))
}

// parseGitHubSize reads the "size" (KiB) of a GitHub repo JSON as bytes;
// -1 when absent or invalid.
func parseGitHubSize(r io.Reader) int64 {
	var v struct {
		Size *int64 `json:"size"`
	}
	if err := json.NewDecoder(r).Decode(&v); err != nil || v.Size == nil || *v.Size < 0 || *v.Size > 1<<40 {
		return -1
	}
	return *v.Size << 10
}
