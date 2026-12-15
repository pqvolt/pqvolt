package mobile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
)

// Partial clone (rc2 PC1, user ruling "Partial clone moves to rc2"): the
// apps' clones are blob:none partial clones made with go-git's low-level
// upload-pack session. A clone or sync downloads commits and trees, never the
// file contents (blobs) of old versions; a blob is fetched when it is read
// (one more upload-pack request that wants exactly the missing blob ids):
//
//   - the full history of commits and trees is always there, so S0's
//     ancestry check (rewritten history) and every diff of trees work
//     without blobs; never shallow;
//   - the worktree holds the files of HEAD, so before go-git writes a tree
//     into it (clone, Discard, Accept rewrite, branch switch) the missing
//     blobs of that tree are fetched in one request (ensureCommitBlobs);
//   - every read of a file from a commit goes through gitRepo.blob ("get
//     blob, fetch if missing"): a blob that is absent and cannot be fetched
//     is an error, never "file absent" (go-git's Tree.File reports a missing
//     blob as ErrFileNotFound, which must never turn into a deletion);
//   - a server that does not offer the filter capability gets a full fetch
//     (Client.lastFullFetch, SyncWithSummary "full_fetch"): never an error;
//   - push packs only the objects the remote lacks (go-git's revlist lists
//     blob ids from trees without reading them), all created on the phone.
//
// Fetched objects are verified by go-git (the pack parser stores each object
// under the hash of its content); a blob that does not arrive is an error.
// A blob read for a vault file is size-capped as before (maxBlobBytes, also
// on the download of that one blob).

// partialConfigSection and partialConfigOption mark a clone that holds a
// blob:none fetch (some blobs may be absent): `[pqvolt] partialclone = true`
// in the clone's git config. Not git's own extensions.partialclone: go-git
// refuses to open a repository with an extension it does not know.
const (
	partialConfigSection = "pqvolt"
	partialConfigOption  = "partialclone"
)

// packSlack is the room a pack needs around one blob (headers, zlib
// framing, the trailer) on a capped download.
const packSlack = 64 << 10

// wantChunk caps the wants of one blob request (a big tree is fetched in
// several requests).
const wantChunk = 2000

var errPackTooLarge = errors.New("the remote sent more data than the files it was asked for can hold: refused")

// openUploadPack opens an upload-pack session on url and reads the
// advertised references.
func (c *Client) openUploadPack(url string) (transport.UploadPackSession, *packp.AdvRefs, error) {
	ep, err := transport.NewEndpoint(url)
	if err != nil {
		return nil, nil, err
	}
	cl, err := client.NewClient(ep)
	if err != nil {
		return nil, nil, err
	}
	sess, err := cl.NewUploadPackSession(ep, c.auth(url))
	if err != nil {
		return nil, nil, err
	}
	ar, err := sess.AdvertisedReferences()
	if err != nil {
		sess.Close()
		return nil, nil, err
	}
	return sess, ar, nil
}

// supportsFilter reports whether the server offers partial clone filters.
func supportsFilter(ar *packp.AdvRefs) bool {
	return ar.Capabilities.Supports(capability.Filter)
}

// canPartial reports whether a blob:none fetch from url is safe: the server
// offers the filter and will later serve a missing blob by id. Over smart
// HTTP (stateless requests) git serves any reachable object; over SSH
// (one stateful session, protocol v0) git upload-pack refuses a want that
// is not a ref tip ("not our ref") unless it advertises
// allow-reachable-sha1-in-want (uploadpack.allowReachableSHA1InWant or
// allowAnySHA1InWant). Without it: a full fetch, as for a server without
// filter.
func canPartial(ar *packp.AdvRefs, url string) bool {
	if !supportsFilter(ar) {
		return false
	}
	return !isSSHURL(url) || ar.Capabilities.Supports(capability.AllowReachableSHA1InWant)
}

// uploadPack runs one upload-pack request on sess and stores the pack in st:
// side-band(-64k) demuxed (progress dropped, a server error returned), no
// thin pack (a thin pack may hold deltas against blobs a partial clone does
// not have), filter "" = everything. limit > 0 caps the pack bytes. dir is
// the clone: the download refuses to start, and stops, before the free space
// of its volume would drop below MinFreeBytes (spaceReader); a download that
// fails leaves no temporary pack file behind.
func uploadPack(sess transport.UploadPackSession, ar *packp.AdvRefs, st storer.Storer, dir string,
	wants, haves []plumbing.Hash, filter packp.Filter, limit int64) (err error) {
	if err := checkFree(dir, 0); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			removeTmpPacks(dir)
		}
	}()
	req := packp.NewUploadPackRequestFromCapabilities(ar.Capabilities)
	req.Capabilities.Delete(capability.ThinPack)
	if ar.Capabilities.Supports(capability.NoProgress) {
		if err := req.Capabilities.Set(capability.NoProgress); err != nil {
			return err
		}
	}
	if filter != "" {
		if !supportsFilter(ar) {
			return errors.New("the remote does not support partial clone filters")
		}
		if err := req.Capabilities.Set(capability.Filter); err != nil {
			return err
		}
		req.Filter = filter
	}
	req.Wants = wants
	req.Haves = haves
	resp, err := sess.UploadPack(context.Background(), req)
	if errors.Is(err, transport.ErrEmptyUploadPackRequest) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = resp.Close() }()
	var rd io.Reader = resp
	switch {
	case req.Capabilities.Supports(capability.Sideband64k):
		rd = sideband.NewDemuxer(sideband.Sideband64k, rd)
	case req.Capabilities.Supports(capability.Sideband):
		rd = sideband.NewDemuxer(sideband.Sideband, rd)
	}
	if limit > 0 {
		rd = &cappedReader{r: rd, left: limit}
	}
	sr := &spaceReader{r: rd, dir: dir}
	if err := packfile.UpdateObjectStorage(st, sr); err != nil {
		if errors.Is(err, errPackTooLarge) {
			return errPackTooLarge
		}
		if sr.err != nil {
			return sr.err
		}
		return err
	}
	return nil
}

// cappedReader fails once more than left bytes were read.
type cappedReader struct {
	r    io.Reader
	left int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left < 0 {
		return 0, errPackTooLarge
	}
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		return n, errPackTooLarge
	}
	return n, err
}

func hasObject(s storer.EncodedObjectStorer, h plumbing.Hash) bool {
	return s.HasEncodedObject(h) == nil
}

// localHaves lists the commits this clone's refs point at (branches,
// remote-tracking refs, S0 marks): the server then sends only what is newer.
func localHaves(r *git.Repository) ([]plumbing.Hash, error) {
	it, err := r.Storer.IterReferences()
	if err != nil {
		return nil, err
	}
	seen := map[plumbing.Hash]bool{}
	var out []plumbing.Hash
	err = it.ForEach(func(ref *plumbing.Reference) error {
		h := ref.Hash()
		if ref.Type() != plumbing.HashReference || seen[h] {
			return nil
		}
		seen[h] = true
		if _, err := r.CommitObject(h); err == nil {
			out = append(out, h)
		}
		return nil
	})
	return out, err
}

// markPartial records that r holds a blob:none fetch.
func markPartial(r *git.Repository) error {
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	if cfg.Raw.Section(partialConfigSection).Option(partialConfigOption) == "true" {
		return nil
	}
	cfg.Raw.Section(partialConfigSection).SetOption(partialConfigOption, "true")
	return r.SetConfig(cfg)
}

// isPartialClone reports whether the clone at dir is a partial clone
// (ListRepos "partial_clone").
func isPartialClone(dir string) bool {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return false
	}
	cfg, err := r.Config()
	if err != nil {
		return false
	}
	return cfg.Raw.Section(partialConfigSection).Option(partialConfigOption) == "true"
}

// noteFetch records whether the last fetch of the clone at dir was a full
// fetch because the server offers no filter (SyncWithSummary "full_fetch").
func (c *Client) noteFetch(dir string, full bool) {
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	if c.fullFetch == nil {
		c.fullFetch = map[string]bool{}
	}
	c.fullFetch[filepath.Clean(dir)] = full
}

// lastFullFetch reports and forgets noteFetch's record for dir.
func (c *Client) lastFullFetch(dir string) bool {
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	k := filepath.Clean(dir)
	full := c.fullFetch[k]
	delete(c.fullFetch, k)
	return full
}

// fetchTip fetches the commit tip (and every commit and tree it reaches that
// r does not have) from the open session: blob:none when partial (canPartial),
// else everything (full=true). Nothing is fetched when r already has tip.
func fetchTip(sess transport.UploadPackSession, ar *packp.AdvRefs, r *git.Repository, dir string, tip plumbing.Hash, partial bool) (full bool, err error) {
	full = !partial
	if hasObject(r.Storer, tip) {
		return full, nil
	}
	haves, err := localHaves(r)
	if err != nil {
		return full, err
	}
	var filter packp.Filter
	if !full {
		filter = packp.FilterBlobNone()
	}
	if err := uploadPack(sess, ar, r.Storer, dir, []plumbing.Hash{tip}, haves, filter, 0); err != nil {
		return full, err
	}
	if _, err := r.CommitObject(tip); err != nil {
		return full, fmt.Errorf("the remote did not send commit %s: %w", tip, err)
	}
	if !full {
		if err := markPartial(r); err != nil {
			return full, err
		}
	}
	return full, nil
}

// fetchBranch fetches branch of the clone's remote into its remote-tracking
// ref (forced: S0 compares the moved ref with the mark), that branch only,
// no tags (R-L17), blob:none when the server offers it. A branch missing on
// the remote is not an error (the remote-tracking ref stays as it was).
func (c *Client) fetchBranch(g *gitRepo, branch string) error {
	sess, ar, err := c.openUploadPack(g.url)
	if err != nil {
		// a remote emptied since the clone is an error, as before
		return fmt.Errorf("fetch: %w", gitErr(err, false, c.tokenLabel(g.url)))
	}
	defer sess.Close()
	refs, err := ar.AllReferences()
	if err != nil {
		return fmt.Errorf("fetch: %w", err)
	}
	ref, ok := refs[plumbing.NewBranchReferenceName(branch)]
	if !ok || ref.Type() != plumbing.HashReference {
		return nil
	}
	full, err := fetchTip(sess, ar, g.r, g.dir, ref.Hash(), canPartial(ar, g.url))
	c.noteFetch(g.dir, full)
	if err != nil {
		return fmt.Errorf("fetch: %w", gitErr(err, false, c.tokenLabel(g.url)))
	}
	return g.r.Storer.SetReference(plumbing.NewHashReference(plumbing.NewRemoteReferenceName(remoteName, branch), ref.Hash()))
}

// fetchBlobs fetches the blobs of hs that the clone does not have, in
// requests of at most wantChunk wants (no filter, no haves: exactly those
// blobs). perBlobCap > 0 caps each request's pack at perBlobCap plus
// packSlack per wanted blob. Every wanted blob must then be in the store.
func (c *Client) fetchBlobs(g *gitRepo, hs []plumbing.Hash, perBlobCap int64) error {
	var missing []plumbing.Hash
	seen := map[plumbing.Hash]bool{}
	for _, h := range hs {
		if !seen[h] && !hasObject(g.r.Storer, h) {
			missing = append(missing, h)
		}
		seen[h] = true
	}
	for len(missing) > 0 {
		n := min(len(missing), wantChunk)
		chunk := missing[:n]
		missing = missing[n:]
		var limit int64
		if perBlobCap > 0 {
			limit = int64(n) * (perBlobCap + packSlack)
		}
		if err := c.fetchBlobChunk(g, chunk, limit); err != nil {
			return fmt.Errorf("fetch the missing file contents from the remote: %w", gitErr(err, false, c.tokenLabel(g.url)))
		}
		for _, h := range chunk {
			if _, err := g.r.Storer.EncodedObject(plumbing.BlobObject, h); err != nil {
				return fmt.Errorf("fetch the missing file contents from the remote: the remote did not send blob %s", h)
			}
		}
	}
	return nil
}

func (c *Client) fetchBlobChunk(g *gitRepo, wants []plumbing.Hash, limit int64) error {
	sess, ar, err := c.openUploadPack(g.url)
	if err != nil {
		return err
	}
	defer sess.Close()
	return uploadPack(sess, ar, g.r.Storer, g.dir, wants, nil, "", limit)
}

// blob returns the content of blob h (the file p, for messages), fetching
// it from the remote when the clone does not have it (partial clone): the
// one read of file contents from git objects. Over maxBlobBytes is refused
// (the download of a missing blob is capped too).
func (g *gitRepo) blob(h plumbing.Hash, p string) ([]byte, error) {
	if !hasObject(g.r.Storer, h) {
		if g.c == nil {
			return nil, fmt.Errorf("%s: file content not in the clone", p)
		}
		if err := g.c.fetchBlobs(g, []plumbing.Hash{h}, maxBlobBytes); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	o, err := g.r.Storer.EncodedObject(plumbing.BlobObject, h)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if o.Size() > maxBlobBytes {
		return nil, blobTooLarge(p, o.Size())
	}
	rd, err := o.Reader()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(rd, maxBlobBytes+1))
	if cerr := rd.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBlobBytes {
		return nil, blobTooLarge(p, int64(len(data)))
	}
	return data, nil
}

// entryAt finds the entry of path p in commit c by walking its trees
// (present in every clone, partial or not). ok=false when p does not exist
// in c as a file: no entry, a parent that is not a directory, or p itself a
// directory. A tree that cannot be read is an error.
func entryAt(s storer.EncodedObjectStorer, c *object.Commit, p string) (e object.TreeEntry, ok bool, err error) {
	if err := checkRepoPath(p); err != nil {
		return e, false, err
	}
	tree, err := object.GetTree(s, c.TreeHash)
	if err != nil {
		return e, false, err
	}
	parts := strings.Split(p, "/")
	for i, name := range parts {
		var found *object.TreeEntry
		for j := range tree.Entries {
			if tree.Entries[j].Name == name {
				found = &tree.Entries[j]
				break
			}
		}
		if found == nil {
			return e, false, nil
		}
		if i == len(parts)-1 {
			if found.Mode == filemode.Dir {
				return e, false, nil
			}
			return *found, true, nil
		}
		if found.Mode != filemode.Dir {
			return e, false, nil
		}
		if tree, err = object.GetTree(s, found.Hash); err != nil {
			return e, false, err
		}
	}
	return e, false, nil
}

// commitBlobs lists the blob ids of every file and link in c's tree
// (submodules are commits of another repo: skipped).
func commitBlobs(s storer.EncodedObjectStorer, c *object.Commit) ([]plumbing.Hash, error) {
	tree, err := object.GetTree(s, c.TreeHash)
	if err != nil {
		return nil, err
	}
	w := object.NewTreeWalker(tree, true, nil)
	defer w.Close()
	var out []plumbing.Hash
	for {
		_, e, err := w.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if e.Mode == filemode.Dir || e.Mode == filemode.Submodule {
			continue
		}
		out = append(out, e.Hash)
	}
}

// ensureCommitBlobs fetches every blob of c's tree the clone lacks, before
// go-git writes that tree into the worktree (checkout, hard reset): one
// request (per wantChunk blobs) instead of a failure halfway.
func (c *Client) ensureCommitBlobs(g *gitRepo, cm plumbing.Hash) error {
	co, err := g.r.CommitObject(cm)
	if err != nil {
		return err
	}
	hs, err := commitBlobs(g.r.Storer, co)
	if err != nil {
		return err
	}
	return c.fetchBlobs(g, hs, 0)
}

// ensurePathBlobs fetches, in one request, the blobs of the paths ps in
// commit cm that the clone lacks (a sync reads exactly those); each is a
// vault file, so the download is capped by maxBlobBytes per blob.
func (c *Client) ensurePathBlobs(g *gitRepo, cm *object.Commit, ps map[string]bool) error {
	var hs []plumbing.Hash
	for p := range ps {
		e, ok, err := entryAt(g.r.Storer, cm, p)
		if err != nil {
			return err
		}
		if ok && e.Mode != filemode.Submodule && e.Mode != filemode.Symlink {
			hs = append(hs, e.Hash)
		}
	}
	return c.fetchBlobs(g, hs, maxBlobBytes)
}

// partialClone clones branch of repoURL ("" = the remote's default branch)
// into dir: commits and trees of that branch (blob:none when the server
// offers it, else everything), no tags, then the blobs of the branch head
// for the checkout.
func (c *Client) partialClone(repoURL, dir, branch string) error {
	sess, ar, err := c.openUploadPack(repoURL)
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return errEmptyRemote
	}
	if err != nil {
		return fmt.Errorf("clone %s: %w", repoURL, gitErr(err, false, c.tokenLabel(repoURL)))
	}
	defer sess.Close()
	refs, err := ar.AllReferences()
	if err != nil {
		return fmt.Errorf("clone %s: %w", repoURL, err)
	}
	anyBranch := false
	for name, r := range refs {
		if name.IsBranch() && r.Type() == plumbing.HashReference {
			anyBranch = true
			break
		}
	}
	if !anyBranch {
		return errEmptyRemote
	}
	if branch == "" {
		head, ok := refs[plumbing.HEAD]
		if !ok || head.Type() != plumbing.SymbolicReference || !head.Target().IsBranch() {
			return fmt.Errorf("clone %s: the remote does not name its default branch", repoURL)
		}
		branch = head.Target().Short()
	}
	if err := checkBranchName(branch); err != nil {
		return fmt.Errorf("clone %s: %w", repoURL, err)
	}
	ref, ok := refs[plumbing.NewBranchReferenceName(branch)]
	if !ok || ref.Type() != plumbing.HashReference {
		return fmt.Errorf("clone %s: no branch %q on the remote", repoURL, branch)
	}
	tip := ref.Hash()
	bref := plumbing.NewBranchReferenceName(branch)
	r, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: bref}})
	if err != nil {
		return err
	}
	if _, err := r.CreateRemote(&gitconfig.RemoteConfig{Name: remoteName, URLs: []string{repoURL},
		Fetch: []gitconfig.RefSpec{branchRefSpec(branch)}}); err != nil {
		return err
	}
	if err := r.CreateBranch(&gitconfig.Branch{Name: branch, Remote: remoteName, Merge: bref}); err != nil {
		return err
	}
	full, err := fetchTip(sess, ar, r, dir, tip, canPartial(ar, repoURL))
	c.noteFetch(dir, full)
	if err != nil {
		return fmt.Errorf("clone %s: %w", repoURL, gitErr(err, false, c.tokenLabel(repoURL)))
	}
	for _, rf := range []*plumbing.Reference{
		plumbing.NewHashReference(plumbing.NewRemoteReferenceName(remoteName, branch), tip),
		plumbing.NewHashReference(bref, tip),
	} {
		if err := r.Storer.SetReference(rf); err != nil {
			return err
		}
	}
	wt, err := r.Worktree()
	if err != nil {
		return err
	}
	g := &gitRepo{r: r, wt: wt, url: repoURL, branch: bref, dir: dir, c: c}
	if err := c.ensureCommitBlobs(g, tip); err != nil {
		return fmt.Errorf("clone %s: %w", repoURL, err)
	}
	if err := checkCheckoutSpace(g, tip); err != nil {
		return fmt.Errorf("clone %s: %w", repoURL, err)
	}
	if err := wt.Reset(&git.ResetOptions{Commit: tip, Mode: git.HardReset}); err != nil {
		return fmt.Errorf("clone %s: checkout: %w", repoURL, err)
	}
	return nil
}
