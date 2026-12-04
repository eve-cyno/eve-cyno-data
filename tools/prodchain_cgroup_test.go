package tools

import (
	"bufio"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"eve-cyno.dev/go/data/internal/memlimit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ownCgroupDir is the cgroup v2 directory of this process, from /proc/self/cgroup ("0::/path").
func ownCgroupDir(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("/proc/self/cgroup")
	require.NoError(t, err)
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if rest, ok := strings.CutPrefix(line, "0::"); ok {
			return filepath.Join("/sys/fs/cgroup", rest)
		}
	}
	t.Fatal("no cgroup v2 entry in /proc/self/cgroup")
	return ""
}

// cgroupValue reads one value of the cgroup dir: a single-value file, or with key the line
// "key value" of a flat-keyed file.
func cgroupValue(t *testing.T, dir, file, key string) string {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, file))
	if err != nil {
		return "n/a"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if key == "" {
			return line
		}
		if v, ok := strings.CutPrefix(line, key+" "); ok {
			return v
		}
	}
	return "n/a"
}

// vmHWM is the process's peak resident set (VmHWM in /proc/self/status).
func vmHWM(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("/proc/self/status")
	require.NoError(t, err)
	for line := range strings.SplitSeq(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return "n/a"
}

// The prod memory question, measured: six of the worst requests the budget accepts (Bane, Rhea and
// Simurgh at their edge, policy buy, ME 0; two of each) sent at once to one process whose soft
// memory limit is set the way dataapi sets it (80% of the cgroup limit). The planner runs two and
// queues four. Run it in a 1 GiB scope, from a test binary built outside the scope:
//
//	go test -c -o /tmp/tools.test ./tools/
//	cd tools && systemd-run --user --scope -p MemoryMax=1G -p MemorySwapMax=0 \
//	    env EVE_PRODCHAIN_CGROUP_HARNESS=1 EVE_CORE_SDE_PATH=... /tmp/tools.test \
//	    -test.run TestProductionChainCgroupHarness -test.v
//
// It logs the cgroup's memory.peak, its oom_kill count, the process's VmHWM and the sampled heap
// peak. It is skipped unless EVE_PRODCHAIN_CGROUP_HARNESS is set: it needs its own capped scope.
func TestProductionChainCgroupHarness(t *testing.T) {
	if os.Getenv("EVE_PRODCHAIN_CGROUP_HARNESS") == "" {
		t.Skip("set EVE_PRODCHAIN_CGROUP_HARNESS=1 and run in a capped scope (see the comment)")
	}
	dir := ownCgroupDir(t)
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	limit := memlimit.Apply(func(string) string { return "" }, []string{filepath.Join(dir, "memory.max")}, debug.SetMemoryLimit, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	require.Positive(t, limit, "the harness needs a cgroup memory limit (memory.max in %s)", dir)

	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	var reqs []map[string]any
	for range 2 {
		for _, item := range []string{"Bane", "Rhea", "Simurgh"} {
			reqs = append(reqs, edgeArgs(item, edgeRuns(t, item, 0), 0))
		}
	}
	l := useChainLimiter(t, prodChainSlots, prodChainWait)
	var peakInFlight atomic.Int32
	l.held = func(n int32) {
		for p := peakInFlight.Load(); n > p && !peakInFlight.CompareAndSwap(p, n); p = peakInFlight.Load() {
		}
	}

	heap := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	var peakHeap uint64
	stop, sampled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sampled)
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			metrics.Read(heap)
			peakHeap = max(peakHeap, heap[0].Value.Uint64())
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()

	start := time.Now()
	type outcome struct {
		item string
		plan bool
		text string
	}
	out := make(chan outcome, len(reqs))
	var wg sync.WaitGroup
	for _, args := range reqs {
		wg.Go(func() {
			res, err := chainCall(t, deps, args)
			assert.NoError(t, err)
			_, plan := res.Data.(*ProductionChain)
			out <- outcome{item: args["item_name"].(string), plan: plan, text: res.Text}
		})
	}
	wg.Wait()
	close(out)
	elapsed := time.Since(start)
	close(stop)
	<-sampled

	var plans, busy int
	for o := range out {
		switch {
		case o.plan:
			plans++
		case o.text == prodChainBusyText:
			busy++
		default:
			t.Errorf("%s: neither a plan nor the busy answer: %s", o.item, o.text)
		}
	}
	t.Logf("gomemlimit %d MiB (cgroup memory.max %s)", limit>>20, cgroupValue(t, dir, "memory.max", ""))
	t.Logf("%d calls in %s: %d plans, %d busy, peak in flight %d", len(reqs), elapsed.Round(time.Millisecond), plans, busy, peakInFlight.Load())
	t.Logf("cgroup memory.peak %s bytes, oom_kill %s, oom %s, max %s; VmHWM %s; sampled heap peak %d MiB",
		cgroupValue(t, dir, "memory.peak", ""), cgroupValue(t, dir, "memory.events", "oom_kill"),
		cgroupValue(t, dir, "memory.events", "oom"), cgroupValue(t, dir, "memory.events", "max"), vmHWM(t), peakHeap>>20)
	assert.Equal(t, len(reqs), plans+busy, "every call returns exactly one result")
	assert.LessOrEqual(t, peakInFlight.Load(), int32(prodChainSlots))
	assert.Equal(t, "0", cgroupValue(t, dir, "memory.events", "oom_kill"), "nothing in the scope was killed")
}
