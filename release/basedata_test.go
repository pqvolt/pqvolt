package releasedata

import (
	"bytes"
	"sort"
	"testing"

	"golang.org/x/crypto/ssh"
)

// The committed baseline parses strictly, is in the canonical layout and
// lists the hosts the apps check.
func TestBaseline(t *testing.T) {
	d, err := Base()
	if err != nil {
		t.Fatal(err)
	}
	if d.Release != "" || d.Build.N != 0 {
		t.Fatal("baseline has a release/build")
	}
	if got := d.Marshal(); !bytes.Equal(got, baseJSON) {
		t.Fatalf("baseline is not canonical; want:\n%s", got)
	}
	for _, h := range []string{"github.com", "ssh.github.com:443", "gitlab.com", "altssh.gitlab.com:443"} {
		if len(d.SSHHostKeys[h]) != 3 {
			t.Errorf("%s: %d keys, want 3 (ed25519, ecdsa, rsa)", h, len(d.SSHHostKeys[h]))
		}
	}
	if len(d.IconPacks) != 0 {
		t.Errorf("icon packs: %d, want none for now", len(d.IconPacks))
	}
}

// The fingerprints GitHub and GitLab publish on their docs pages (checked
// 2026-12-12): https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints
// and https://docs.gitlab.com/user/gitlab_com/ ("SSH host keys
// fingerprints"). A baseline change must change these too.
var publishedFingerprints = map[string][]string{
	"github.com": {
		"SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU",
		"SHA256:p2QAMXNIC1TJYWeIOttrVc98/R1BUFWu3/LiyKgUfQM",
		"SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s",
	},
	"gitlab.com": {
		"SHA256:HbW3g8zUjNSksFbqTiUWPWg2Bq1x8xdGUrliXFzSnUw",
		"SHA256:ROQFvPThGrW4RuWLoL9tq9I9zJ42fK4XywyRtbOz/EQ",
		"SHA256:eUXGGm1YGsMAS7vkcx6JOJdOGHPem5gQp4taiCfCLB8",
	},
}

func TestBaselineFingerprints(t *testing.T) {
	d, err := Base()
	if err != nil {
		t.Fatal(err)
	}
	// altssh.gitlab.com:443: GitLab publishes no separate keys; user ruling
	// 2026-12-13 ("List with gitlab.com's keys"), ssh-keyscan -p 443 of it
	// on 2026-12-13 served exactly gitlab.com's three published keys.
	pub := map[string]string{"github.com": "github.com", "ssh.github.com:443": "github.com", "gitlab.com": "gitlab.com", "altssh.gitlab.com:443": "gitlab.com"}
	if len(d.SSHHostKeys) != len(pub) {
		t.Fatalf("hosts %d, want %d", len(d.SSHHostKeys), len(pub))
	}
	for h, keys := range d.SSHHostKeys {
		var got []string
		for _, line := range keys {
			k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, ssh.FingerprintSHA256(k))
		}
		sort.Strings(got)
		want := append([]string(nil), publishedFingerprints[pub[h]]...)
		sort.Strings(want)
		if len(want) == 0 || len(got) != len(want) {
			t.Fatalf("%s: fingerprints %v, want %v", h, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: fingerprints %v, want %v", h, got, want)
			}
		}
	}
}
