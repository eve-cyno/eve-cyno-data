// Package golden pins the SDE build and the pack hash that the real-pack
// goldens were written for. A test that pins a value to the build calls
// SkipIfBuildMoved first, so a new SDE build skips it visibly.
package golden

import (
	"testing"

	"eve-cyno.dev/go/data/sde"
)

// PinnedSDEBuild is the SDE build every real-pack golden was written for: the build in
// sde/pinned_build.txt, so a moved pin fails the golden tests until the goldens are regenerated.
var PinnedSDEBuild = sde.PinnedBuild()

// PinnedPackSHA is the sha256 of the uncompressed JSON of the format 3 pack
// built from PinnedSDEBuild (Data.SHA256), with the manufacturing TimeSkills.
const PinnedPackSHA = "5073f2a9a3dbd4e323d9add48b4b0b928819c0393813556613b987e474d9f159"

// Pinned reports whether got is the pinned SDE build. A test that mixes
// build-independent invariants with pinned values runs the invariants always
// and guards only the pinned assertions with it.
func Pinned(got string) bool { return got == PinnedSDEBuild }

// SkipIfBuildMoved skips the test with a visible line when got (the SDE build
// of the pack under test) is not the pinned build.
func SkipIfBuildMoved(t testing.TB, got string) {
	t.Helper()
	if !Pinned(got) {
		t.Skipf("golden: SDE build %s != pinned %s; regenerate the goldens, move sde/pinned_build.txt and update PinnedPackSHA in industry/golden/golden.go", got, PinnedSDEBuild)
	}
}
