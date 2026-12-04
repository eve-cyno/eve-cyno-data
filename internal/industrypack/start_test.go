package industrypack

import (
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

type fakeIndustrySink struct {
	began  bool
	data   chan *industry.Data
	failed chan error
}

func newFakeIndustrySink() *fakeIndustrySink {
	return &fakeIndustrySink{data: make(chan *industry.Data, 1), failed: make(chan error, 1)}
}
func (s *fakeIndustrySink) Begin()               { s.began = true }
func (s *fakeIndustrySink) Set(d *industry.Data) { s.data <- d }
func (s *fakeIndustrySink) Fail(err error)       { s.failed <- err }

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
