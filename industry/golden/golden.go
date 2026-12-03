// Package golden pins the SDE build and the pack hash that the real-pack
// goldens were written for. A test that pins a value to the build calls
// SkipIfBuildMoved first, so a new SDE build skips it visibly.
package golden

import "testing"

// PinnedSDEBuild is the SDE build every real-pack golden was written for.
const PinnedSDEBuild = "3682781_20261110"

// PinnedPackSHA is the sha256 of the uncompressed JSON of the format 2 pack
// built from PinnedSDEBuild (Data.SHA256), with the manufacturing TimeSkills.
const PinnedPackSHA = "c7418ee61b901c728125aff362321795ef23f8a39c1427cef273ab4d09740f18"

// Pinned reports whether got is the pinned SDE build. A test that mixes
// build-independent invariants with pinned values runs the invariants always
// and guards only the pinned assertions with it.
func Pinned(got string) bool { return got == PinnedSDEBuild }

// SkipIfBuildMoved skips the test with a visible line when got (the SDE build
// of the pack under test) is not the pinned build.
func SkipIfBuildMoved(t testing.TB, got string) {
	t.Helper()
	if !Pinned(got) {
		t.Skipf("golden: SDE build %s != pinned %s; regenerate the goldens and update PinnedSDEBuild and PinnedPackSHA in industry/golden/golden.go", got, PinnedSDEBuild)
	}
}
