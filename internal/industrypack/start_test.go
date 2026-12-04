package industrypack

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

type fakeIndustrySink struct {
	began  bool
	data   chan *industry.Data
	failed chan error

	mu    sync.Mutex
	build string // the build of the pack "in use"; Set moves it to setBuild
	stale string
	// setBuild is the build label a published pack gets.
	setBuild string
}

func newFakeIndustrySink() *fakeIndustrySink {
	return &fakeIndustrySink{data: make(chan *industry.Data, 1), failed: make(chan error, 1)}
}
func (s *fakeIndustrySink) Begin() { s.began = true }
func (s *fakeIndustrySink) Set(d *industry.Data) {
	s.mu.Lock()
	s.build, s.stale = s.setBuild, ""
	s.mu.Unlock()
	s.data <- d
}
func (s *fakeIndustrySink) Fail(err error) { s.failed <- err }

var quietLog = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestStartIndustryDataBuildsInBackground(t *testing.T) {
	s := newFakeIndustrySink()
	release := make(chan struct{})
	want := &industry.Data{}
	startIndustryData("/sde.sqlite", quietLog, func(string) (*industry.Data, error) {
		<-release
		return want, nil
	}, s)
	require.True(t, s.began, "loading is announced before startIndustryData returns")
	select {
	case <-s.data:
		t.Fatal("published before the build finished")
	default:
	}
	close(release)
	select {
	case got := <-s.data:
		require.Same(t, want, got)
	case <-time.After(5 * time.Second):
		t.Fatal("no data")
	}
}

func TestStartIndustryDataReportsFailure(t *testing.T) {
	s := newFakeIndustrySink()
	boom := errors.New("boom")
	startIndustryData("/sde.sqlite", quietLog, func(string) (*industry.Data, error) { return nil, boom }, s)
	select {
	case err := <-s.failed:
		require.ErrorIs(t, err, boom)
	case <-time.After(5 * time.Second):
		t.Fatal("no failure")
	}
}

func TestStartIndustryDataSkipsWithoutSDEPath(t *testing.T) {
	s := newFakeIndustrySink()
	startIndustryData("", quietLog, func(string) (*industry.Data, error) { t.Fatal("built"); return nil, nil }, s)
	require.False(t, s.began)
}

func TestStartIndustryDataReportsPanicAsFailure(t *testing.T) {
	s := newFakeIndustrySink()
	startIndustryData("/sde.sqlite", quietLog, func(string) (*industry.Data, error) { panic("kaboom") }, s)
	select {
	case err := <-s.failed:
		require.ErrorContains(t, err, "kaboom")
	case <-time.After(5 * time.Second):
		t.Fatal("no failure")
	}
}

func (s *fakeIndustrySink) Build() string { s.mu.Lock(); defer s.mu.Unlock(); return s.build }
func (s *fakeIndustrySink) MarkStale(c string) {
	s.mu.Lock()
	s.stale = c
	s.mu.Unlock()
}
func (s *fakeIndustrySink) Stale() string { s.mu.Lock(); defer s.mu.Unlock(); return s.stale }

type labelBox struct {
	mu sync.Mutex
	v  string
}

func (l *labelBox) get(string) string { l.mu.Lock(); defer l.mu.Unlock(); return l.v }
func (l *labelBox) set(v string)      { l.mu.Lock(); l.v = v; l.mu.Unlock() }

func newTestFollower(sink *fakeIndustrySink, label *labelBox, load func(string) (*industry.Data, error), log *slog.Logger) *follower {
	f := newFollower("/sde.sqlite", log, load, sink)
	f.label = label.get
	return f
}

func waitDone(t *testing.T, f *follower) {
	t.Helper()
	f.mu.Lock()
	done := f.done
	f.mu.Unlock()
	require.NotNil(t, done)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("rebuild did not finish")
	}
}

// A new SDE build: the pack is marked stale, rebuilt in the background while the old one serves,
// swapped in, and the stale mark is gone.
func TestFollowerRebuildsWhenTheBuildChanges(t *testing.T) {
	sink := newFakeIndustrySink()
	sink.build, sink.setBuild = "100", "200"
	label := &labelBox{v: "100"}
	release := make(chan struct{})
	loads := 0
	f := newTestFollower(sink, label, func(string) (*industry.Data, error) {
		loads++
		<-release
		return &industry.Data{}, nil
	}, quietLog)

	f.check()
	require.Empty(t, sink.Stale(), "same build: not stale")
	require.Zero(t, loads)

	label.set("200")
	f.check()
	require.Equal(t, "200", sink.Stale(), "stale while the new build is being made")
	require.Equal(t, "100", sink.Build(), "the old pack keeps serving until the swap")
	select {
	case <-sink.data:
		t.Fatal("published before the build finished")
	default:
	}
	close(release)
	waitDone(t, f)
	require.Len(t, sink.data, 1)
	require.Equal(t, "200", sink.Build())
	require.Empty(t, sink.Stale())
	f.check()
	require.Empty(t, sink.Stale())
	require.Equal(t, 1, loads)
}

// Checks while a rebuild runs start no second one: one build at a time.
func TestFollowerIsSingleFlight(t *testing.T) {
	sink := newFakeIndustrySink()
	sink.build, sink.setBuild = "100", "200"
	label := &labelBox{v: "200"}
	release := make(chan struct{})
	var loads atomic.Int32
	f := newTestFollower(sink, label, func(string) (*industry.Data, error) {
		loads.Add(1)
		<-release
		return &industry.Data{}, nil
	}, quietLog)
	for range 10 {
		f.check()
	}
	close(release)
	waitDone(t, f)
	require.EqualValues(t, 1, loads.Load())
}

// A failed rebuild keeps the old pack, logs the error (the path stays in the log), marks the pack
// stale, and is not retried at once; after the retry delay it is.
func TestFollowerFailureKeepsTheOldPack(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	sink := newFakeIndustrySink()
	sink.build, sink.setBuild = "100", "200"
	label := &labelBox{v: "200"}
	var loads atomic.Int32
	fail := true
	f := newTestFollower(sink, label, func(string) (*industry.Data, error) {
		loads.Add(1)
		if fail {
			return nil, errors.New("open /srv/secret/sde.sqlite: boom")
		}
		return &industry.Data{}, nil
	}, log)
	clock := time.Now()
	f.now = func() time.Time { return clock }

	f.check()
	waitDone(t, f)
	require.Empty(t, sink.failed, "the pack is not failed: the old one serves")
	require.Equal(t, "100", sink.Build())
	require.Equal(t, "200", sink.Stale())
	require.Contains(t, logs.String(), "boom")

	f.check() // too soon
	require.EqualValues(t, 1, loads.Load())

	clock = clock.Add(retryAfter + time.Second)
	fail = false
	f.check()
	waitDone(t, f)
	require.EqualValues(t, 2, loads.Load())
	require.Equal(t, "200", sink.Build())
	require.Empty(t, sink.Stale())
}

func TestFollowerSurvivesAPanicAndWaitsForAPack(t *testing.T) {
	sink := newFakeIndustrySink()
	sink.build = "100"
	label := &labelBox{v: "200"}
	f := newTestFollower(sink, label, func(string) (*industry.Data, error) { panic("kaboom") }, quietLog)
	f.check()
	waitDone(t, f)
	require.Equal(t, "100", sink.Build())
	require.Equal(t, "200", sink.Stale())

	// No pack yet (the startup build is running) or no readable label: nothing to compare.
	none := newFakeIndustrySink()
	g := newTestFollower(none, label, func(string) (*industry.Data, error) { t.Fatal("built"); return nil, nil }, quietLog)
	g.check()
	require.Empty(t, none.Stale())
	label.set("")
	sink.stale = ""
	h := newTestFollower(sink, label, func(string) (*industry.Data, error) { t.Fatal("built"); return nil, nil }, quietLog)
	h.check()
	require.Empty(t, sink.Stale())
}

// The startup build failed and no pack is embedded: the follower retries at the next check instead
// of waiting for a pack that never comes. A failed retry starts the back-off (no retry before it
// ends), and the retry after it publishes the pack.
func TestFollowerRetriesAFailedStartupBuild(t *testing.T) {
	sink := newFakeIndustrySink()
	label := &labelBox{v: "200"}
	var loads atomic.Int32
	fail := true
	load := func(string) (*industry.Data, error) {
		loads.Add(1)
		if fail {
			return nil, errors.New("boom")
		}
		return &industry.Data{}, nil
	}
	f := startFollowing("/sde.sqlite", quietLog, load, sink, false)
	f.label = label.get
	clock := time.Now()
	f.now = func() time.Time { return clock }
	select {
	case <-sink.failed:
	case <-time.After(5 * time.Second):
		t.Fatal("startup build did not fail")
	}
	require.EqualValues(t, 1, loads.Load())

	f.check() // first retry: the startup failure is not on the follower's back-off clock
	waitDone(t, f)
	require.EqualValues(t, 2, loads.Load())
	f.check() // too soon after the failed retry
	require.EqualValues(t, 2, loads.Load())

	clock = clock.Add(retryAfter + time.Second)
	fail = false
	f.check()
	waitDone(t, f)
	require.EqualValues(t, 3, loads.Load())
	select {
	case <-sink.data:
	default:
		t.Fatal("the retry did not publish a pack")
	}
}

// With the embedded pack the startup build is skipped (the pack is already there). A changed SDE
// build still rebuilds from the SDE: an embedded pack cannot follow a new SDE, and the tool uses the
// SDE-built pack once it is published.
func TestEmbeddedPackSkipsTheStartupBuildButFollowsTheSDE(t *testing.T) {
	sink := newFakeIndustrySink()
	sink.build, sink.setBuild = "100", "200" // the embedded pack's build
	var loads atomic.Int32
	f := startFollowing("/sde.sqlite", quietLog, func(string) (*industry.Data, error) {
		loads.Add(1)
		return &industry.Data{}, nil
	}, sink, true)
	require.NotNil(t, f)
	require.False(t, sink.began, "no loading state: the embedded pack serves")
	require.Zero(t, loads.Load(), "no startup build")
	label := &labelBox{v: "200"}
	f.label = label.get
	f.check()
	waitDone(t, f)
	require.EqualValues(t, 1, loads.Load())
	require.Equal(t, "200", sink.Build())

	// Without the embedded pack the startup build runs and announces loading.
	plain := newFakeIndustrySink()
	require.NotNil(t, startFollowing("/sde.sqlite", quietLog, func(string) (*industry.Data, error) { return &industry.Data{}, nil }, plain, false))
	require.True(t, plain.began)
	<-plain.data
	require.Nil(t, startFollowing("", quietLog, nil, plain, false))
}

func TestReadBuildLabel(t *testing.T) {
	dir := t.TempDir()
	sdePath := filepath.Join(dir, "sde.sqlite")
	require.Empty(t, readBuildLabel(sdePath))
	require.NoError(t, os.WriteFile(sdePath+".build", []byte(" 3682781_20261110\n"), 0o600))
	require.Equal(t, "3682781_20261110", readBuildLabel(sdePath))
	require.NoError(t, os.WriteFile(sdePath+".build", []byte("../etc/passwd"), 0o600))
	require.Empty(t, readBuildLabel(sdePath))
}
