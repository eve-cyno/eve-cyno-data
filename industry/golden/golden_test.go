package golden

import (
	"testing"
)

type fakeTB struct {
	testing.TB
	skipped string
}

func (f *fakeTB) Helper() {}
func (f *fakeTB) Skipf(format string, args ...any) {
	f.skipped = format
	panic(f) // Skipf stops the test; the fake does the same
}

func run(got string) (f *fakeTB) {
	f = &fakeTB{}
	defer func() { recover() }()
	SkipIfBuildMoved(f, got)
	return f
}

func TestSkipIfBuildMovedSkips(t *testing.T) {
	require := func(c bool, m string) {
		if !c {
			t.Fatal(m)
		}
	}
	require(run("other_build").skipped != "", "a moved build must call Skipf")
	require(run(PinnedSDEBuild).skipped == "", "the pinned build must not skip")
}

func TestPinned(t *testing.T) {
	if !Pinned(PinnedSDEBuild) || Pinned("other_build") || Pinned("") {
		t.Fatal("Pinned must be true only for the pinned build")
	}
}
