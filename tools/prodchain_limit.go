package tools

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// The largest request the job budget accepts holds up to about 180 MB while it plans
// (prodchain_budget_test.go), and the public service runs in a 1 GB container: four of them at once
// ran it out of memory. So at most prodChainSlots requests plan at once; a call that finds no free
// slot waits up to prodChainWait and then answers prodChainBusyText. A waiting call keeps its
// slot of the route's in-flight pool (DATAAPI_MAX_INFLIGHT) for up to that wait.
const (
	prodChainSlots    = 2
	prodChainWait     = 10 * time.Second
	prodChainBusyText = "The production planner is busy, try again shortly."
)

// prodChainLimit is the limiter every get_production_chain call goes through. Tests swap it.
var prodChainLimit = newChainLimiter(prodChainSlots, prodChainWait)

// chainLimiter is a counting semaphore with a bounded wait.
type chainLimiter struct {
	slots    chan struct{}
	wait     time.Duration
	inFlight atomic.Int32
	// held, when set (tests only), runs with the slot held, before the plan, with the number of
	// calls in flight.
	held func(inFlight int32)
}

func newChainLimiter(n int, wait time.Duration) *chainLimiter {
	return &chainLimiter{slots: make(chan struct{}, n), wait: wait}
}

// acquire takes a slot. It waits up to l.wait and reports false when that ran out; when ctx has
// ended, or ends first, it returns ctx's error and takes no slot. A taken slot is given back with release.
func (l *chainLimiter) acquire(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	select {
	case l.slots <- struct{}{}:
	default:
		timer := time.NewTimer(l.wait)
		defer timer.Stop()
		select {
		case l.slots <- struct{}{}:
		case <-timer.C:
			return false, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	l.inFlight.Add(1)
	return true, nil
}

// release gives back a slot acquire took. The count drops before the slot is freed, so inFlight
// never exceeds the slots taken.
func (l *chainLimiter) release() {
	l.inFlight.Add(-1)
	<-l.slots
}

// withPlannerSlot runs plan holding one of prodChainLimit's slots and gives the slot back when plan
// returns or panics. With no slot free within the wait it answers prodChainBusyText and logs one
// prodchain_busy line (no arguments, so busy answers can be counted from the logs); when ctx ends
// first it returns ctx's error.
func withPlannerSlot(ctx context.Context, plan func() (string, *ProductionChain, error)) (string, *ProductionChain, error) {
	l := prodChainLimit
	ok, err := l.acquire(ctx)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		slog.Warn("prodchain_busy")
		return prodChainBusyText, nil, nil
	}
	defer l.release()
	if l.held != nil {
		l.held(l.inFlight.Load())
	}
	return plan()
}
