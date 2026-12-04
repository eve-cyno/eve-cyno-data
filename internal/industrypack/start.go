package industrypack

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/tools"
)

// industrySink is where the build reports; tools implements it (toolsIndustrySink).
type industrySink interface {
	Begin()
	Set(*industry.Data)
	Fail(error)
	// Build is the SDE build label of the pack in use, "" when there is none.
	Build() string
	// MarkStale tells the tool the SDE has moved on to build current ("" when the pack is current).
	MarkStale(current string)
}

type toolsIndustrySink struct{}

func (toolsIndustrySink) Begin()               { tools.BeginIndustryDataBuild() }
func (toolsIndustrySink) Set(d *industry.Data) { tools.SetIndustryData(d) }
func (toolsIndustrySink) Fail(err error)       { tools.FailIndustryData(err) }
func (toolsIndustrySink) Build() string        { return tools.IndustryDataBuild() }
func (toolsIndustrySink) MarkStale(cur string) { tools.MarkIndustryDataStale(cur) }

const (
	// checkInterval is how often the follower compares the SDE build label with the pack's. The SDE
	// reader itself checks the file at most every 5 minutes (sde.DefaultReloadInterval).
	checkInterval = time.Minute
	// retryAfter is how long a failed rebuild waits before the same build is tried again.
	retryAfter = 15 * time.Minute
)

var buildLabelRE = regexp.MustCompile(`^[0-9A-Za-z_.-]{1,64}$`)

// readBuildLabel reads the SDE build label from "<sdePath>.build" (at most 64 bytes, trimmed, only
// letters, digits, "_", "." and "-"); "" when the file is missing or not a label.
func readBuildLabel(sdePath string) string {
	f, err := os.Open(sdePath + ".build")
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 65))
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if !buildLabelRE.MatchString(id) {
		return ""
	}
	return id
}

// follower rebuilds the industry pack when the SDE moves to a new build. The pack is built once
// from the SDE at startup, but the SDE hot-reloads, so without it the tool would plan on the old
// recipes while names, skills and security resolve against the new SDE.
type follower struct {
	sdePath string
	log     *slog.Logger
	load    func(string) (*industry.Data, error)
	label   func(string) string
	sink    industrySink
	now     func() time.Time

	mu       sync.Mutex
	running  bool      // a rebuild is in flight: at most one build (about 45 MB peak) at a time
	failedAt time.Time // the last failed rebuild
	failedOn string    // the SDE build that rebuild was for
	done     chan struct{}

	// startupFailed is set when the startup build failed and no pack exists: check then rebuilds
	// instead of waiting for a pack that never comes. The startup failure does not set failedAt, so
	// the first retry runs at the next check tick; only a failed retry starts the retryAfter back-off.
	startupFailed atomic.Bool
}

// failWatch tells the follower when the startup build failed.
type failWatch struct {
	industrySink
	f *follower
}

func (w failWatch) Fail(err error) {
	w.f.startupFailed.Store(true)
	w.industrySink.Fail(err)
}

// check compares the SDE build label with the build of the pack in use. When they differ it marks
// the pack stale (the tool then warns in every answer) and starts a rebuild in the background,
// unless one is running or the same build failed recently. The old pack keeps serving until the new
// one is published; a failed rebuild leaves it in place and is logged without any path in the
// answer. With the embedded pack the same holds: it cannot follow a new SDE, so a differing label
// replaces it with a pack built from the SDE. Before the first pack exists (the startup build
// is still running) there is nothing to compare and check does nothing. When the startup build
// failed and no pack is embedded, check retries the build until one succeeds: the first retry runs
// at the next check tick, and each failed retry waits retryAfter before the next.
func (f *follower) check() {
	current := f.label(f.sdePath)
	have := f.sink.Build()
	if have == "" && f.startupFailed.Load() {
		if current == "" {
			current = "unlabelled" // a retry key only: there is no pack to mark stale
		}
	} else {
		if current == "" || have == "" {
			return
		}
		if current == have {
			f.sink.MarkStale("")
			return
		}
		f.sink.MarkStale(current)
	}
	f.mu.Lock()
	if f.running || (f.failedOn == current && f.now().Sub(f.failedAt) < retryAfter) {
		f.mu.Unlock()
		return
	}
	f.running = true
	f.done = make(chan struct{})
	done := f.done
	f.mu.Unlock()
	go f.rebuild(current, have, done)
}

func (f *follower) rebuild(current, have string, done chan struct{}) {
	ok := false
	defer func() {
		if r := recover(); r != nil {
			f.log.Error("industry data rebuild panicked", "panic", r, "sde_build", current)
		} else if !ok {
			f.log.Error("industry data rebuild failed; the data of the old build keeps serving", "sde_build", current, "pack_build", have)
		}
		f.mu.Lock()
		f.running = false
		if !ok {
			f.failedAt, f.failedOn = f.now(), current
		}
		f.mu.Unlock()
		close(done)
	}()
	start := time.Now()
	d, err := f.load(f.sdePath)
	if err != nil {
		f.log.Error("industry data rebuild error", "error", err, "sde_build", current)
		return
	}
	f.sink.Set(d)
	ok = true
	f.log.Info("industry data rebuilt", "sde_build", d.SDEBuild(), "was", have, "took", time.Since(start).Round(time.Millisecond))
}

func newFollower(sdePath string, log *slog.Logger, load func(string) (*industry.Data, error), sink industrySink) *follower {
	return &follower{sdePath: sdePath, log: log, load: load, label: readBuildLabel, sink: sink, now: time.Now}
}

// StartFromSDE starts the background build of the industry pack from the SDE for the tools
// (get_production_chain) and a follower that rebuilds it when the SDE build changes. Both servers
// that serve the tool call it: cmd/dataapi and cmd/mcp. A build with the embedded pack skips the
// startup build (the pack is already there) and keeps only the follower.
func StartFromSDE(sdePath string, log *slog.Logger) {
	f := startFollowing(sdePath, log, Load, toolsIndustrySink{}, len(embedded.Pack) > 0)
	if f == nil {
		return
	}
	go func() {
		t := time.NewTicker(checkInterval)
		defer t.Stop()
		for range t.C {
			f.check()
		}
	}()
}

// startFollowing starts the startup build (unless the embedded pack is there) and returns the
// follower that rebuilds the pack when the SDE build changes; nil without an SDE path. With the
// embedded pack the first pack in use is the embedded one, so the follower alone decides whether
// the SDE has moved past it.
func startFollowing(sdePath string, log *slog.Logger, load func(string) (*industry.Data, error), sink industrySink, hasEmbedded bool) *follower {
	if sdePath == "" {
		return nil
	}
	f := newFollower(sdePath, log, load, sink)
	if !hasEmbedded {
		startIndustryData(sdePath, log, load, failWatch{sink, f})
	}
	return f
}

// startIndustryData builds the industry pack from the SDE volume in a background
// goroutine (about 4 s, 45 MB RSS on SDE 3682781_20261110). Until it is done the tool
// answers "industry data is loading". Without an SDE path there is nothing to build.
func startIndustryData(sdePath string, log *slog.Logger, load func(string) (*industry.Data, error), sink industrySink) {
	if sdePath == "" {
		return
	}
	sink.Begin()
	go func() {
		// A panic in the build must still end "loading": report it as a failure.
		defer func() {
			if r := recover(); r != nil {
				log.Error("industry data build panicked", "panic", r, "sde", sdePath)
				sink.Fail(fmt.Errorf("industry data build panicked: %v", r))
			}
		}()
		start := time.Now()
		d, err := load(sdePath)
		if err != nil {
			log.Error("industry data build failed", "error", err, "sde", sdePath)
			sink.Fail(err)
			return
		}
		sink.Set(d)
		log.Info("industry data ready", "sde_build", d.SDEBuild(), "took", time.Since(start).Round(time.Millisecond))
	}()
}
