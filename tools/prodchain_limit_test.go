package tools

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useChainLimiter swaps the get_production_chain limiter for one with n slots and the given wait,
// and puts the default one back when the test ends. The tools tests do not run in parallel, so the
// swap happens while no call is in flight.
func useChainLimiter(t *testing.T, n int, wait time.Duration) *chainLimiter {
	t.Helper()
	old := prodChainLimit
	l := newChainLimiter(n, wait)
	prodChainLimit = l
	t.Cleanup(func() { prodChainLimit = old })
	return l
}

// requireIdle checks that every slot of l was given back.
func requireIdle(t *testing.T, l *chainLimiter) {
	t.Helper()
	assert.Equal(t, int32(0), l.inFlight.Load(), "in-flight count")
	assert.Empty(t, l.slots, "slots still held")
}

// The planner runs two requests at once and waits up to ten seconds for a slot.
func TestProductionChainLimitDefaults(t *testing.T) {
	assert.Equal(t, 2, cap(prodChainLimit.slots))
	assert.Equal(t, 10*time.Second, prodChainLimit.wait)
}

// Six accepted-edge requests (Avatar, policy buy, ME 0: about 130 MB of heap each) sent at once: at
// most two plan at a time, every call returns exactly one result (a plan, or the busy answer if its
// wait ran out) and every slot is given back. The first two holders wait for each other, so the test
// sees two at once.
func TestProductionChainLimitConcurrentEdge(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	args := edgeArgs("Avatar", edgeRuns(t, "Avatar", 0), 0)
	l := useChainLimiter(t, 2, prodChainWait)
	var peak atomic.Int32
	bothIn := make(chan struct{})
	var entered atomic.Int32
	l.held = func(n int32) {
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		switch entered.Add(1) {
		case 1:
			select {
			case <-bothIn:
			case <-time.After(time.Minute):
			}
		case 2:
			close(bothIn)
		}
	}

	const calls = 6
	results := make(chan Result, calls*2)
	var wg sync.WaitGroup
	for range calls {
		wg.Go(func() {
			res, err := chainCall(t, deps, args)
			assert.NoError(t, err)
			results <- res
		})
	}
	wg.Wait()
	close(results)

	var plans, busy int
	for res := range results {
		if _, ok := res.Data.(*ProductionChain); ok {
			plans++
			continue
		}
		assert.Equal(t, prodChainBusyText, res.Text)
		busy++
	}
	assert.Equal(t, calls, plans+busy, "every call returns exactly one result")
	assert.GreaterOrEqual(t, plans, 2, "the first two calls plan")
	assert.Equal(t, int32(2), peak.Load(), "at most two plans at once")
	t.Logf("%d plans, %d busy answers", plans, busy)
	requireIdle(t, l)
}

// holdSlots fills every slot of l with a call that blocks in the hook until released, and
// returns once all of them hold a slot. release lets them go and waits until they have returned.
func holdSlots(t *testing.T, l *chainLimiter, deps *Deps, args map[string]any) (release func()) {
	t.Helper()
	gate, done := make(chan struct{}), make(chan struct{})
	in := make(chan struct{}, cap(l.slots))
	var once sync.Once
	var entered atomic.Int32
	l.held = func(int32) {
		// A limiter that never blocks would let a later call in here too: fail at once rather than
		// hang it on the gate.
		if entered.Add(1) > int32(cap(l.slots)) {
			t.Errorf("more calls than slots entered the planner")
			return
		}
		select {
		case in <- struct{}{}:
		case <-time.After(time.Minute):
			t.Errorf("a holder could not report its slot")
			return
		}
		<-gate
	}
	var wg sync.WaitGroup
	for range cap(l.slots) {
		wg.Go(func() {
			res, err := chainCall(t, deps, args)
			assert.NoError(t, err)
			_, ok := res.Data.(*ProductionChain)
			assert.True(t, ok, "a holder plans: %s", res.Text)
		})
	}
	go func() { wg.Wait(); close(done) }()
	for range cap(l.slots) {
		select {
		case <-in:
		case <-time.After(time.Minute):
			t.Fatal("the holders did not take their slots")
		}
	}
	release = func() {
		once.Do(func() { close(gate) })
		<-done
	}
	t.Cleanup(release)
	return release
}

// A call that finds both slots taken past its wait answers that the planner is busy: a text answer
// with no typed data and no error, as a rejected argument answers. The slots stay usable: once the
// holders finish, the next call plans.
func TestProductionChainLimitBusyAnswer(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	rifter := map[string]any{"item_name": "Rifter"}
	l := useChainLimiter(t, 2, 50*time.Millisecond)
	release := holdSlots(t, l, deps, rifter)

	start := time.Now()
	res, err := chainCall(t, deps, rifter)
	require.NoError(t, err)
	assert.Equal(t, prodChainBusyText, res.Text)
	assert.Nil(t, res.Data)
	assert.Less(t, time.Since(start), 10*time.Second, "the busy answer comes after the wait, not the holders")
	assert.Equal(t, int32(2), l.inFlight.Load(), "a busy answer takes no slot")

	release()
	l.held = nil
	requireIdle(t, l)
	res, err = chainCall(t, deps, rifter)
	require.NoError(t, err)
	_, ok := res.Data.(*ProductionChain)
	assert.True(t, ok, "after the busy answer the next call plans: %s", res.Text)
	requireIdle(t, l)
}

// A waiting call whose context ends returns the context's error and takes no slot.
func TestProductionChainLimitHonorsContext(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	rifter := map[string]any{"item_name": "Rifter"}
	l := useChainLimiter(t, 1, time.Minute)
	release := holdSlots(t, l, deps, rifter)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := ExecuteToolResult(ctx, deps, "get_production_chain", rifter)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Empty(t, res.Text)
	assert.Less(t, time.Since(start), 10*time.Second)

	release()
	l.held = nil
	requireIdle(t, l)
}

// A panic while a slot is held gives the slot back.
func TestProductionChainLimitReleasesOnPanic(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	rifter := map[string]any{"item_name": "Rifter"}
	l := useChainLimiter(t, 1, 50*time.Millisecond)
	l.held = func(int32) { panic("planner panic") }

	func() {
		defer func() { assert.Equal(t, "planner panic", recover()) }()
		_, _ = chainCall(t, deps, rifter)
	}()
	requireIdle(t, l)

	l.held = nil
	res, err := chainCall(t, deps, rifter)
	require.NoError(t, err)
	_, ok := res.Data.(*ProductionChain)
	assert.True(t, ok, "the slot is free again: %s", res.Text)
	requireIdle(t, l)
}

// A waiting call whose context has already ended returns the context's error even when a slot is
// free, and takes no slot.
func TestChainLimiterAcquireHonorsEndedContextWithAFreeSlot(t *testing.T) {
	l := newChainLimiter(1, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ok, err := l.acquire(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, ok)
	requireIdle(t, l)
}

// Through the dispatch: a call whose context has ended never reaches the planner, slot free or not.
func TestProductionChainLimitEndedContextDoesNotPlan(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	l := useChainLimiter(t, 1, time.Minute)
	var planned atomic.Bool
	l.held = func(int32) { planned.Store(true) }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := ExecuteToolResult(ctx, deps, "get_production_chain", map[string]any{"item_name": "Rifter"})
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, res.Data)
	assert.False(t, planned.Load(), "a cancelled call took a planner slot")
	requireIdle(t, l)
}

// slowESIClient is a tools Client on a fake ESI that answers /markets/prices and /industry/systems
// only after gate closes; arrived counts the requests that reached it.
func slowESIClient(t *testing.T, gate <-chan struct{}, arrived *atomic.Int32) *Client {
	t.Helper()
	serve := industryHandler(industryPricesBody, industrySystemsBody, http.StatusOK)
	c, _ := newFakeESIClient(t, func(w http.ResponseWriter, r *http.Request, rec esiRec) {
		arrived.Add(1)
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		serve(w, r, rec)
	})
	return c
}

// The slot covers only the plan and its render: two calls stuck on a slow ESI hold no slot, so a
// call that needs no ESI plans at once, with a wait far shorter than the ESI stall. Once ESI answers,
// both ESI-bound calls plan too.
func TestProductionChainLimitESIReadsHoldNoSlot(t *testing.T) {
	useIndustryPack(t)
	s := testSDE(t)
	l := useChainLimiter(t, 2, 50*time.Millisecond)
	gate := make(chan struct{})
	var arrived atomic.Int32
	// One Client each, so the two calls do not share one price fetch.
	clients := []*Client{slowESIClient(t, gate, &arrived), slowESIClient(t, gate, &arrived)}
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open)

	esiArgs := map[string]any{"item_name": "Rifter", "system": "Jita", "include_cost": true}
	results := make(chan Result, len(clients))
	var wg sync.WaitGroup
	for _, c := range clients {
		wg.Go(func() {
			res, err := chainCall(t, &Deps{SDE: s, Client: c}, esiArgs)
			assert.NoError(t, err)
			results <- res
		})
	}
	deadline := time.Now().Add(time.Minute)
	for arrived.Load() < int32(len(clients)) {
		require.True(t, time.Now().Before(deadline), "the ESI-bound calls did not reach ESI")
		time.Sleep(time.Millisecond)
	}

	res, err := chainCall(t, &Deps{SDE: s}, map[string]any{"item_name": "Rifter"})
	require.NoError(t, err)
	_, ok := res.Data.(*ProductionChain)
	assert.True(t, ok, "a call that needs no ESI plans while two wait on ESI: %s", res.Text)

	open()
	wg.Wait()
	close(results)
	for res := range results {
		chain, ok := res.Data.(*ProductionChain)
		if assert.True(t, ok, "an ESI-bound call plans once ESI answers: %s", res.Text) {
			assert.NotNil(t, chain.Cost, "include_cost prices the plan")
		}
	}
	requireIdle(t, l)
}

// A rejected argument answers its own rejection, not busy, while every slot is held: the request is
// checked before it waits for a slot.
func TestProductionChainLimitBadArgumentWhileFull(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	l := useChainLimiter(t, 2, 50*time.Millisecond)
	release := holdSlots(t, l, deps, map[string]any{"item_name": "Rifter"})

	for _, args := range []map[string]any{
		{"item_name": "Rifter", "runs": 0},
		{"item_name": "Rifter", "system": "Zzzzqq"},
		{"item_name": "Zzzzqq"},
	} {
		res, err := chainCall(t, deps, args)
		require.NoError(t, err, "%v", args)
		assert.NotEmpty(t, res.Text, "%v", args)
		assert.NotEqual(t, prodChainBusyText, res.Text, "%v", args)
		assert.Nil(t, res.Data, "%v", args)
	}
	assert.Equal(t, int32(2), l.inFlight.Load(), "a rejected argument takes no slot")
	release()
	l.held = nil
	requireIdle(t, l)
}

// Every busy answer writes one prodchain_busy log line, which carries none of the caller's arguments.
func TestProductionChainLimitBusyIsLogged(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	var logs lockedBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	l := useChainLimiter(t, 1, 20*time.Millisecond)
	release := holdSlots(t, l, deps, map[string]any{"item_name": "Rifter"})

	for range 2 {
		res, err := chainCall(t, deps, map[string]any{"item_name": "Rifter", "runs": 3})
		require.NoError(t, err)
		require.Equal(t, prodChainBusyText, res.Text)
	}
	out := logs.String()
	assert.Equal(t, 2, strings.Count(out, "msg=prodchain_busy"), out)
	assert.NotContains(t, out, "Rifter")
	assert.NotContains(t, out, "runs")
	release()
	l.held = nil
	requireIdle(t, l)
}
