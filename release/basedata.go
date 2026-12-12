// Package releasedata embeds release/release-data.base.json: the reviewed
// baseline of the signed release-data.json (SSH host keys of github.com and
// gitlab.com, the curated icon packs). The apps (pkg/mobile) use it until
// they fetched a newer verified release-data.json; the release job fails
// when the live host keys differ from it, so a human reviews every change
// here in a pull request. Unsigned: it is trusted because it is built into
// the signed app.
package releasedata

import (
	_ "embed"
	"sync"

	"github.com/iluxav/nvolt/pkg/core/release"
)

//go:embed release-data.base.json
var baseJSON []byte

var (
	baseOnce sync.Once
	base     *release.ReleaseData
	baseErr  error
)

// BaseJSON is a copy of the embedded baseline's bytes.
func BaseJSON() []byte { return append([]byte(nil), baseJSON...) }

// Base is the embedded baseline, strictly parsed (release.ParseBaseData).
// The result is shared: callers must not change it.
func Base() (*release.ReleaseData, error) {
	baseOnce.Do(func() { base, baseErr = release.ParseBaseData(baseJSON) })
	return base, baseErr
}
