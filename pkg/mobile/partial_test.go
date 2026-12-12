package mobile

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// Partial clone (rc2 PC1) against a real git server: the bare test repos are
// served over smart HTTP by git http-backend (https through tlsHosts, never
// the network), with uploadpack.allowFilter on (or off: the full-fetch
// fallback). The laptop works on the same bare repo through file://.

// uploadReq is one upload-pack request the server got.
type uploadReq struct {
	wants, haves int
	filter       string
}

type gitServer struct {
	url  string // https URL of the repo
	bare string
	mu   sync.Mutex
	reqs []uploadReq
	// failBlobs makes the server fail every blob request (wants without
	// a filter and without haves: what a partial clone sends for blobs)
	failBlobs bool
}

func (s *gitServer) setFailBlobs(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failBlobs = v
}

func (s *gitServer) uploads() []uploadReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uploadReq(nil), s.reqs...)
}

// parseUploadReq reads the pkt-lines of an upload-pack request body.
func parseUploadReq(b []byte) uploadReq {
	var r uploadReq
	for len(b) >= 4 {
		n, err := strconv.ParseUint(string(b[:4]), 16, 16)
		if err != nil {
			break
		}
		if n < 4 {
			b = b[4:]
			continue
		}
		if int(n) > len(b) {
			break
		}
		line := strings.TrimSuffix(string(b[4:n]), "\n")
		b = b[n:]
		switch {
		case strings.HasPrefix(line, "want "):
			r.wants++
		case strings.HasPrefix(line, "have "):
			r.haves++
		case strings.HasPrefix(line, "filter "):
			r.filter = strings.TrimPrefix(line, "filter ")
		}
	}
	return r
}

// serveGit serves the bare repo of fileURL (newRemote's
// <base>/owner/<name>.git) at https://<host>/owner/<name>.git. filter turns
// uploadpack.allowFilter on. (git upload-pack over smart HTTP serves any
// object reachable from a ref by id, as a partial clone needs: stateless
// requests may want what an earlier advertisement showed.)
func serveGit(t *testing.T, h *tlsHosts, host, fileURL string, filter bool) *gitServer {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skipf("git not available: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git-http-backend not available: %v", err)
	}
	bare := strings.TrimPrefix(fileURL, "file://")
	root := filepath.Dir(filepath.Dir(bare))
	for k, v := range map[string]bool{"uploadpack.allowFilter": filter, "http.receivepack": true} {
		cliGit(t, bare, "config", k, strconv.FormatBool(v))
	}
	cliGit(t, bare, "config", "receive.autogc", "false")
	cliGit(t, bare, "config", "gc.auto", "0")
	s := &gitServer{bare: bare, url: "https://" + host + "/" + filepath.Base(filepath.Dir(bare)) + "/" + filepath.Base(bare)}
	cg := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + root}}
	h.serve(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			u := parseUploadReq(body)
			s.mu.Lock()
			s.reqs = append(s.reqs, u)
			fail := s.failBlobs && u.filter == "" && u.haves == 0
			s.mu.Unlock()
			if fail {
				http.Error(w, "blob requests refused by the test", http.StatusInternalServerError)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		cg.ServeHTTP(w, r)
	}))
	return s
}

// objectSet lists the objects of type typ in the bare repo (git CLI).
func bareObjects(t *testing.T, bare, typ string) map[string]bool {
	t.Helper()
	out := cliGit(t, bare, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)")
	set := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == typ {
			set[f[1]] = true
		}
	}
	return set
}

// cloneObjects lists the objects of type typ in the clone of repo id.
func cloneObjects(t *testing.T, c *Client, id string, typ plumbing.ObjectType) map[string]bool {
	t.Helper()
	g, err := c.open(c.repoDir(id))
	if err != nil {
		t.Fatal(err)
	}
	it, err := g.r.Storer.IterEncodedObjects(typ)
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	if err := it.ForEach(func(o plumbing.EncodedObject) error { set[o.Hash().String()] = true; return nil }); err != nil {
		t.Fatal(err)
	}
	return set
}

// headBlobs lists the blob ids of the bare repo's HEAD tree.
func headBlobs(t *testing.T, bare, rev string) map[string]bool {
	t.Helper()
	set := map[string]bool{}
	for _, l := range strings.Split(cliGit(t, bare, "ls-tree", "-r", rev), "\n") {
		if f := strings.Fields(l); len(f) >= 3 && f[1] == "blob" {
			set[f[2]] = true
		}
	}
	return set
}

type partialEnv struct {
	*orgEnv
	srv *gitServer
}

// setupPartialOrg is setupOrg with the phone on https (served by
// git http-backend) and a history with old file versions: API_KEY is
// rewritten twice by the laptop before the phone adds the repo.
func setupPartialOrg(t *testing.T, filter bool) *partialEnv {
	t.Helper()
	li, lm := laptop(t)
	url := newRemote(t, "vault", func(d string) { seedVault(t, d, false, lm) })
	e := &orgEnv{url: url, lapI: li}
	e.lap = NewClient(t.TempDir(), "")
	var err error
	if e.lapID, err = e.lap.AddRepo(url); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Unlock(e.lapID, "demo", "default", li.id, li.ck, li.s, li.blob); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v2", "v3"} {
		if err := e.lap.Put(e.lapID, "demo", "default", "API_KEY", v); err != nil {
			t.Fatal(err)
		}
		if err := e.lap.Push(e.lapID, "API_KEY "+v); err != nil {
			t.Fatal(err)
		}
	}
	srv := serveGit(t, newTLSHosts(t), "git.example.com", url, filter)
	e.phone = NewClient(t.TempDir(), "")
	if e.phID, err = e.phone.AddRepo(srv.url); err != nil {
		t.Fatal(err)
	}
	return &partialEnv{orgEnv: e, srv: srv}
}

// joinAndGrant joins the phone, grants it on the laptop and unlocks it.
func (e *partialEnv) joinAndGrant(t *testing.T) {
	t.Helper()
	pi := &identity{id: "wvanl-pixel-abcdef12", ck: newP256(t), s: softSealer(t)}
	var err error
	if pi.blob, err = e.phone.Join(e.phID, pi.id, "Pixel", pi.ck, pi.s); err != nil {
		t.Fatal(err)
	}
	e.phoneI = pi
	if err := e.lap.Sync(e.lapID); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Grant(e.lapID, "demo", "default", pi.id); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Push(e.lapID, "grant phone"); err != nil {
		t.Fatal(err)
	}
	if err := e.phone.Sync(e.phID); err != nil {
		t.Fatal(err)
	}
	if err := e.phone.Unlock(e.phID, "demo", "default", pi.id, pi.ck, pi.s, pi.blob); err != nil {
		t.Fatal(err)
	}
}

func repoPartial(t *testing.T, c *Client, id string) bool {
	t.Helper()
	var rs []struct {
		ID      string
		Partial bool `json:"partial_clone"`
	}
	decodeJSON(t, mustStr(t)(c.ListRepos()), &rs)
	for _, r := range rs {
		if r.ID == id {
			return r.Partial
		}
	}
	t.Fatalf("repo %s not listed", id)
	return false
}

// The clone downloads commits and trees with filter blob:none (0 blobs),
// then exactly the blobs of the head tree for the checkout; old versions of
// API_KEY are not on the phone.
func TestPartialCloneBlobNone(t *testing.T) {
	e := setupPartialOrg(t, true)
	ups := e.srv.uploads()
	if len(ups) != 2 || ups[0].filter != "blob:none" || ups[0].wants != 1 || ups[0].haves != 0 || ups[1].filter != "" {
		t.Fatalf("upload-pack requests: %+v (want: one blob:none fetch of the head, one blob request)", ups)
	}
	head := headBlobs(t, e.srv.bare, "HEAD")
	if ups[1].wants != len(head) {
		t.Fatalf("checkout wanted %d blobs, head has %d", ups[1].wants, len(head))
	}
	got := cloneObjects(t, e.phone, e.phID, plumbing.BlobObject)
	all := bareObjects(t, e.srv.bare, "blob")
	if len(got) != len(head) || len(all) <= len(head) {
		t.Fatalf("phone has %d blobs, head %d, remote %d", len(got), len(head), len(all))
	}
	for h := range got {
		if !head[h] {
			t.Fatalf("phone has blob %s that is not in the head tree", h)
		}
	}
	// every commit and tree is there: the full history, never shallow
	for _, typ := range []struct {
		name string
		t    plumbing.ObjectType
	}{{"commit", plumbing.CommitObject}, {"tree", plumbing.TreeObject}} {
		if b, p := bareObjects(t, e.srv.bare, typ.name), cloneObjects(t, e.phone, e.phID, typ.t); len(b) != len(p) {
			t.Fatalf("%ss: remote %d, phone %d", typ.name, len(b), len(p))
		}
	}
	if _, err := os.Stat(filepath.Join(e.phone.repoDir(e.phID), ".git", "shallow")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shallow file: %v", err)
	}
	if !repoPartial(t, e.phone, e.phID) {
		t.Fatal("ListRepos partial_clone = false")
	}
	if got := cliGit(t, e.phone.repoDir(e.phID), "status", "--porcelain"); got != "" {
		t.Fatalf("worktree not clean after the checkout: %q", got)
	}
}

// A read of a file version the phone does not have fetches exactly that
// blob (one request, one want, no filter); an absent blob that cannot be
// fetched is an error, never "file absent" (go-git's Commit.File reports
// it as ErrFileNotFound: that must not reach a sync).
func TestPartialReadFetchesOneBlob(t *testing.T) {
	e := setupPartialOrg(t, true)
	old := cliGit(t, e.srv.bare, "rev-parse", "HEAD~1")
	var p string
	for _, f := range strings.Split(cliGit(t, e.srv.bare, "diff", "--name-only", "HEAD~1", "HEAD"), "\n") {
		if strings.Contains(f, "API_KEY") {
			p = f
		}
	}
	if p == "" {
		t.Fatal("no API_KEY change between HEAD~1 and HEAD")
	}
	want := cliGit(t, e.srv.bare, "show", "HEAD~1:"+p)
	g, err := e.phone.open(e.phone.repoDir(e.phID))
	if err != nil {
		t.Fatal(err)
	}
	cm, err := g.r.CommitObject(plumbing.NewHash(old))
	if err != nil {
		t.Fatal(err)
	}
	// go-git's own read says "not found" for the absent blob
	if _, err := cm.File(p); !errors.Is(err, object.ErrFileNotFound) {
		t.Fatalf("go-git Commit.File on an absent blob: %v", err)
	}
	before := len(e.srv.uploads())
	nBlobs := len(cloneObjects(t, e.phone, e.phID, plumbing.BlobObject))
	data, _, ok, err := g.fileAt(cm, p)
	if err != nil || !ok || strings.TrimSpace(string(data)) != want {
		t.Fatalf("fileAt old version: ok=%v err=%v", ok, err)
	}
	ups := e.srv.uploads()[before:]
	if len(ups) != 1 || ups[0].wants != 1 || ups[0].haves != 0 || ups[0].filter != "" {
		t.Fatalf("blob fetch requests: %+v", ups)
	}
	if n := len(cloneObjects(t, e.phone, e.phID, plumbing.BlobObject)); n != nBlobs+1 {
		t.Fatalf("blobs %d -> %d, want exactly one more", nBlobs, n)
	}
	// a second read needs no request
	if _, _, _, err := g.fileAt(cm, p); err != nil || len(e.srv.uploads()) != before+1 {
		t.Fatalf("second read: %v, %d requests", err, len(e.srv.uploads())-before)
	}
	// the size cap applies to a fetched blob too
	first := cliGit(t, e.srv.bare, "rev-list", "--max-parents=0", "HEAD")
	fc, err := g.r.CommitObject(plumbing.NewHash(first))
	if err != nil {
		t.Fatal(err)
	}
	saved := maxBlobBytes
	maxBlobBytes = 10
	_, _, _, err = g.fileAt(fc, p)
	maxBlobBytes = saved
	if err == nil || !strings.Contains(err.Error(), "over the limit") {
		t.Fatalf("capped read: %v", err)
	}
	// a path that is not in the commit is absent without any request
	n := len(e.srv.uploads())
	if _, _, ok, err := g.fileAt(cm, "demo/secrets/default/NOPE.enc.json"); ok || err != nil || len(e.srv.uploads()) != n {
		t.Fatalf("absent path: ok=%v err=%v", ok, err)
	}
}

// A server that refuses blob wants: the read fails with an error, and a sync
// whose remote changed a file fails without touching the local file (never
// treated as deleted).
func TestPartialMissingBlobIsAnError(t *testing.T) {
	e := setupPartialOrg(t, true)
	e.joinAndGrant(t)
	// the server stops serving blobs by id
	e.srv.setFailBlobs(true)
	g, err := e.phone.open(e.phone.repoDir(e.phID))
	if err != nil {
		t.Fatal(err)
	}
	first := cliGit(t, e.srv.bare, "rev-list", "--max-parents=0", "HEAD")
	fc, err := g.r.CommitObject(plumbing.NewHash(first))
	if err != nil {
		t.Fatal(err)
	}
	var p string
	for _, f := range strings.Split(cliGit(t, e.srv.bare, "ls-tree", "-r", "--name-only", first), "\n") {
		if strings.Contains(f, "API_KEY") {
			p = f
		}
	}
	nb := len(e.srv.uploads())
	if _, _, ok, err := g.fileAt(fc, p); err == nil || ok {
		t.Fatalf("refused blob: ok=%v err=%v, want an error; requests %+v", ok, err, e.srv.uploads()[nb:])
	}
	// the laptop changes API_KEY and deletes nothing: the phone's sync
	// cannot get the new blob and must fail, keeping its file
	if err := e.lap.Put(e.lapID, "demo", "default", "API_KEY", "v4"); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Push(e.lapID, "API_KEY v4"); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(e.phone.repoDir(e.phID), filepath.FromSlash(p))
	before, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.phone.Sync(e.phID); err == nil || !strings.Contains(err.Error(), "fetch the missing file contents") {
		t.Fatalf("sync without the blob: %v", err)
	}
	after, err := os.ReadFile(full)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("local file changed or removed: %v", err)
	}
	if v := mustStr(t)(e.phone.Reveal(e.phID, "demo", "default", "API_KEY")); v != "v3" {
		t.Fatalf("API_KEY = %q, want the old v3", v)
	}
	// served again: the sync completes
	e.srv.setFailBlobs(false)
	if err := e.phone.Sync(e.phID); err != nil {
		t.Fatal(err)
	}
	if err := e.phone.Unlock(e.phID, "demo", "default", e.phoneI.id, e.phoneI.ck, e.phoneI.s, e.phoneI.blob); err != nil {
		t.Fatal(err)
	}
	if v := mustStr(t)(e.phone.Reveal(e.phID, "demo", "default", "API_KEY")); v != "v4" {
		t.Fatalf("API_KEY = %q, want v4", v)
	}
}

// Incremental sync: haves sent, blob:none, then exactly the changed blobs;
// push from the partial clone; the laptop reads what the phone pushed.
func TestPartialSyncAndPush(t *testing.T) {
	e := setupPartialOrg(t, true)
	e.joinAndGrant(t)
	if err := e.lap.Put(e.lapID, "demo", "default", "API_KEY", "v4"); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Put(e.lapID, "demo", "default", "OTHER", "o1"); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Push(e.lapID, "two changes"); err != nil {
		t.Fatal(err)
	}
	before := len(e.srv.uploads())
	var s struct {
		Pulled    int  `json:"pulled"`
		FullFetch bool `json:"full_fetch"`
	}
	decodeJSON(t, mustStr(t)(e.phone.SyncWithSummary(e.phID)), &s)
	if s.Pulled != 1 || s.FullFetch {
		t.Fatalf("summary %+v", s)
	}
	ups := e.srv.uploads()[before:]
	if len(ups) != 2 || ups[0].filter != "blob:none" || ups[0].haves == 0 || ups[1].wants != 2 || ups[1].filter != "" {
		t.Fatalf("sync requests: %+v (want a blob:none fetch with haves, then the 2 changed blobs)", ups)
	}
	if v := mustStr(t)(e.phone.Reveal(e.phID, "demo", "default", "OTHER")); v != "o1" {
		t.Fatalf("OTHER = %q", v)
	}
	// push from the partial clone
	if err := e.phone.Put(e.phID, "demo", "default", "FROM_PHONE", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := e.phone.Push(e.phID, "from the phone"); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Sync(e.lapID); err != nil {
		t.Fatal(err)
	}
	if v := mustStr(t)(e.lap.Reveal(e.lapID, "demo", "default", "FROM_PHONE")); v != "p1" {
		t.Fatalf("laptop FROM_PHONE = %q", v)
	}
	cliGit(t, e.srv.bare, "fsck", "--connectivity-only")
	// the phone still lacks the old versions (the push read none of them)
	got := cloneObjects(t, e.phone, e.phID, plumbing.BlobObject)
	missing := 0
	for h := range bareObjects(t, e.srv.bare, "blob") {
		if !got[h] {
			missing++
		}
	}
	if missing == 0 {
		t.Fatal("the phone has every blob: not a partial clone any more")
	}
	if got := cliGit(t, e.phone.repoDir(e.phID), "status", "--porcelain"); got != "" {
		t.Fatalf("worktree not clean after push: %q", got)
	}
}

// S0 on a partial clone: a rewritten remote is refused; Review rewrite and
// Accept (a hard reset that needs the new head's blobs) and Discard work.
func TestPartialRewriteRefusedAndAccepted(t *testing.T) {
	e := setupPartialOrg(t, true)
	e.joinAndGrant(t)
	rewriteRemote(t, e.url, amendLast)
	checkRefused(t, e.phone.Sync(e.phID))
	var st struct {
		Rewritten bool   `json:"rewritten"`
		Remote    string `json:"remote"`
	}
	decodeJSON(t, mustStr(t)(e.phone.RewriteStatus(e.phID)), &st)
	if !st.Rewritten {
		t.Fatal("RewriteStatus: not rewritten")
	}
	if err := e.phone.AcceptRewrite(e.phID, st.Remote); err != nil {
		t.Fatal(err)
	}
	if err := e.phone.Sync(e.phID); err != nil {
		t.Fatal(err)
	}
	// a local change discarded: hard reset to the remote head
	if err := e.phone.Unlock(e.phID, "demo", "default", e.phoneI.id, e.phoneI.ck, e.phoneI.s, e.phoneI.blob); err != nil {
		t.Fatal(err)
	}
	if err := e.phone.Put(e.phID, "demo", "default", "LOCAL", "x"); err != nil {
		t.Fatal(err)
	}
	if err := e.phone.DiscardLocal(e.phID); err != nil {
		t.Fatal(err)
	}
	if got := cliGit(t, e.phone.repoDir(e.phID), "status", "--porcelain"); got != "" {
		t.Fatalf("worktree not clean after discard: %q", got)
	}
}

// A server without the filter capability: a full fetch, never an error,
// reported by ListRepos (partial_clone false) and SyncWithSummary
// (full_fetch true).
func TestPartialFallbackFullFetch(t *testing.T) {
	e := setupPartialOrg(t, false)
	ups := e.srv.uploads()
	if len(ups) != 1 || ups[0].filter != "" {
		t.Fatalf("requests %+v, want one full fetch", ups)
	}
	if got, all := cloneObjects(t, e.phone, e.phID, plumbing.BlobObject), bareObjects(t, e.srv.bare, "blob"); len(got) != len(all) {
		t.Fatalf("full fetch: phone %d blobs, remote %d", len(got), len(all))
	}
	if repoPartial(t, e.phone, e.phID) {
		t.Fatal("ListRepos partial_clone = true")
	}
	e.joinAndGrant(t)
	if err := e.lap.Put(e.lapID, "demo", "default", "API_KEY", "v9"); err != nil {
		t.Fatal(err)
	}
	if err := e.lap.Push(e.lapID, "v9"); err != nil {
		t.Fatal(err)
	}
	var s struct {
		Pulled    int  `json:"pulled"`
		FullFetch bool `json:"full_fetch"`
	}
	raw := mustStr(t)(e.phone.SyncWithSummary(e.phID))
	decodeJSON(t, raw, &s)
	if s.Pulled != 1 || !s.FullFetch {
		t.Fatalf("summary %s", raw)
	}
	if v := mustStr(t)(e.phone.Reveal(e.phID, "demo", "default", "API_KEY")); v != "v9" {
		t.Fatalf("API_KEY = %q", v)
	}
	if m := SyncMessage(raw); !strings.HasPrefix(m, "Updated: 1 new change(s)") {
		t.Fatalf("SyncMessage %q", m)
	}
}

// A project vault on a partial clone: switching to another branch fetches
// that branch blob:none and the blobs of its head for the checkout.
func TestPartialSwitchBranch(t *testing.T) {
	_, lm := laptop(t)
	url := newRemote(t, "proj", func(d string) { seedVault(t, d, true, lm) })
	cliCommit(t, url, []string{"checkout", "-q", "-b", "dev"}, []string{"commit", "-q", "--allow-empty", "-m", "dev"},
		[]string{"push", "-q", "origin", "dev"}, []string{"checkout", "-q", "-"})
	srv := serveGit(t, newTLSHosts(t), "git.example.com", url, true)
	c := NewClient(t.TempDir(), "")
	id, err := c.AddRepo(srv.url)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SwitchBranch(id, "dev"); err != nil {
		t.Fatal(err)
	}
	if b := currentBranch(c.repoDir(id)); b != "dev" {
		t.Fatalf("branch %q", b)
	}
	if got := cliGit(t, c.repoDir(id), "status", "--porcelain"); got != "" {
		t.Fatalf("worktree not clean after the switch: %q", got)
	}
	for _, u := range srv.uploads() {
		if u.wants == 1 && u.filter == "" && u.haves > 0 {
			t.Fatalf("a full fetch happened: %+v", srv.uploads())
		}
	}
	if !repoPartial(t, c, id) {
		t.Fatal("not partial")
	}
	var bs struct{ Current string }
	if err := json.Unmarshal([]byte(mustStr(t)(c.ListBranches(id))), &bs); err != nil || bs.Current != "dev" {
		t.Fatalf("%+v %v", bs, err)
	}
}

func TestCappedReader(t *testing.T) {
	r := &cappedReader{r: bytes.NewReader(make([]byte, 100)), left: 100}
	if n, err := io.Copy(io.Discard, r); err != nil || n != 100 {
		t.Fatalf("at the cap: %d %v", n, err)
	}
	r = &cappedReader{r: bytes.NewReader(make([]byte, 101)), left: 100}
	if _, err := io.Copy(io.Discard, r); !errors.Is(err, errPackTooLarge) {
		t.Fatalf("over the cap: %v", err)
	}
}

// Opt-in checks against real git hosts (never in the default run: each host
// skips unless its URL is set). Read-only: a partial clone of the repo's
// default branch into a temp dir, the history walk, one old file version
// read on demand, and an up-to-date fetch. A host without the filter
// capability passes with a full fetch (logged).
//
//	PQVOLT_PARTIAL_GITHUB_URL     e.g. https://github.com/go-git/go-billy (public) or a private repo
//	PQVOLT_PARTIAL_GITHUB_TOKEN   optional GitHub token (contents: read)
//	PQVOLT_PARTIAL_GITLAB_URL     https://gitlab.com/<owner>/<project>
//	PQVOLT_PARTIAL_FORGEJO_URL    https://codeberg.org/<owner>/<repo> (or another Forgejo/Gitea)
//	PQVOLT_PARTIAL_BITBUCKET_URL  https://bitbucket.org/<workspace>/<repo>
//	PQVOLT_PARTIAL_<HOST>_TOKEN, PQVOLT_PARTIAL_<HOST>_USER  optional host token (and its user name)
func TestPartialCloneRealHosts(t *testing.T) {
	for _, host := range []string{"GITHUB", "GITLAB", "FORGEJO", "BITBUCKET"} {
		t.Run(strings.ToLower(host), func(t *testing.T) {
			url := os.Getenv("PQVOLT_PARTIAL_" + host + "_URL")
			if url == "" {
				t.Skipf("PQVOLT_PARTIAL_%s_URL not set: real-host partial clone check skipped", host)
			}
			token := os.Getenv("PQVOLT_PARTIAL_" + host + "_TOKEN")
			canon, err := checkRepoURL(url)
			if err != nil {
				t.Fatal(err)
			}
			c := NewClient(t.TempDir(), "")
			if host == "GITHUB" {
				c = NewClient(t.TempDir(), token)
			} else if token != "" {
				if err := c.SetHostToken(urlHost(canon), os.Getenv("PQVOLT_PARTIAL_"+host+"_USER"), token); err != nil {
					t.Fatal(err)
				}
			}
			secrets := []string{token}
			if err := os.MkdirAll(c.reposDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			dir := c.repoDir("realhost")
			if err := c.partialClone(canon, dir, ""); err != nil {
				t.Fatal(redact(err.Error(), secrets))
			}
			full := c.lastFullFetch(dir)
			if full {
				t.Logf("%s: no filter capability: full fetch (fallback)", host)
			}
			if isPartialClone(dir) == full {
				t.Fatalf("partial_clone %v with full fetch %v", isPartialClone(dir), full)
			}
			g, err := c.open(dir)
			if err != nil {
				t.Fatal(err)
			}
			head, err := g.r.Head()
			if err != nil {
				t.Fatal(err)
			}
			hc, err := g.r.CommitObject(head.Hash())
			if err != nil {
				t.Fatal(err)
			}
			commits := 0
			var older *object.Commit
			if err := object.NewCommitPreorderIter(hc, nil, nil).ForEach(func(cm *object.Commit) error {
				commits++
				if older == nil && cm.Hash != hc.Hash && cm.NumParents() <= 1 {
					older = cm
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			nb := 0
			it, _ := g.r.Storer.IterEncodedObjects(plumbing.BlobObject)
			_ = it.ForEach(func(plumbing.EncodedObject) error { nb++; return nil })
			hb, err := commitBlobs(g.r.Storer, hc)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: %d commits walked, %d blobs in the clone, %d in the head tree", host, commits, nb, len(hb))
			if !full && nb > len(hb) {
				t.Fatalf("partial clone holds %d blobs, the head tree only %d", nb, len(hb))
			}
			if older != nil {
				changed, _, err := changedPaths(older, hc)
				if err != nil {
					t.Fatal(err)
				}
				for p := range changed {
					if e, ok, err := entryAt(g.r.Storer, older, p); err != nil || !ok || !e.Mode.IsRegular() || hasObject(g.r.Storer, e.Hash) {
						continue
					}
					if _, _, ok, err := g.fileAt(older, p); err != nil || !ok {
						t.Fatalf("on-demand read of %s at %s: ok=%v %v", p, older.Hash, ok, redact(errString(err), secrets))
					}
					t.Logf("%s: read %s at %s on demand", host, p, older.Hash.String()[:7])
					break
				}
			}
			if err := c.fetch(g); err != nil {
				t.Fatal(redact(err.Error(), secrets))
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
