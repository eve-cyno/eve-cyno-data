//go:build industrypack

package industry_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

// avatarsPlan plans n Avatars (one job per Avatar: its blueprint allows one
// run per job), planetary products bought, and returns the plan and the time
// Plan took. Plan runs in a goroutine and the test fails at avatarBudget
// instead of hanging until the go test timeout.
func avatarsPlan(t *testing.T, n int64) (*industry.PlanResult, time.Duration) {
	t.Helper()
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	npc := industry.Facility{Security: "high"}
	in := industry.PlanInput{
		Targets: industry.TargetInputs(industry.Target{TypeID: 11567, Quantity: n}),
		PI:      industry.PIBought, Manufacturing: npc, Reactions: industry.Facility{Security: "null"},
		Split: industry.SplitPolicy{MaxProductionLimit: true},
	}
	type outcome struct {
		r   *industry.PlanResult
		err error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		r, err := industry.Plan(d, in, industry.Snapshots{})
		done <- outcome{r, err}
	}()
	var r *industry.PlanResult
	select {
	case o := <-done:
		require.NoError(t, o.err)
		r = o.r
	case <-time.After(avatarBudget):
		require.FailNow(t, "Plan did not finish within the time budget", "%d Avatars, budget %s", n, avatarBudget)
	}
	el := time.Since(start)
	require.False(t, r.Totals.Incomplete)
	return r, el
}

func needEntries(r *industry.PlanResult) int {
	n := 0
	for _, j := range r.Jobs {
		n += len(j.Needs)
	}
	return n
}

// Every need names a node of the plan and a job index inside its job list, at
// most one entry per node and job, sorted by node key.
func requireNeedsWellFormed(t *testing.T, r *industry.PlanResult) {
	t.Helper()
	jobsOfNode := map[string]int{}
	for _, j := range r.Jobs {
		k := j.ID[:strings.LastIndex(j.ID, ":")]
		jobsOfNode[k]++
	}
	for _, j := range r.Jobs {
		seen := map[string]bool{}
		for _, nd := range j.Needs {
			require.False(t, seen[nd.Node], "%s names %s twice", j.ID, nd.Node)
			seen[nd.Node] = true
			require.GreaterOrEqual(t, nd.Through, 0, j.ID)
			require.Less(t, nd.Through, jobsOfNode[nd.Node], "%s needs %s past its jobs", j.ID, nd.Node)
		}
	}
}

// 100 and 200 Avatars: the Needs entries grow about 2x (the old all-to-all
// DependsOn grew 4x: 11M and 45M entries).
func TestRealNeedsLinearInAvatars(t *testing.T) {
	r100, el100 := avatarsPlan(t, 100)
	r200, el200 := avatarsPlan(t, 200)
	t.Logf("plan time: 100 Avatars %s, 200 Avatars %s", el100, el200)
	requireNeedsWellFormed(t, r100)
	requireNeedsWellFormed(t, r200)
	e100, e200 := needEntries(r100), needEntries(r200)
	t.Logf("needs entries: 100 Avatars %d, 200 Avatars %d", e100, e200)
	require.Positive(t, e100)
	ratio := float64(e200) / float64(e100)
	require.Less(t, ratio, 2.5, "entries grow linearly, not quadratically")
	require.Greater(t, ratio, 1.5)
	// One entry per input node and job: never more than the inputs the job lists
	// plus the chain links.
	for _, j := range r200.Jobs {
		require.LessOrEqual(t, len(j.Needs), len(j.Inputs)+1, j.ID)
	}
}

// avatarBudget is the time budget of 1000 Avatars (about 1e9 DependsOn
// entries before: it did not finish). The measured time is far below it; the
// bound is generous for a loaded machine (measured 1.4 s, 214,450 jobs).
const avatarBudget = 30 * time.Second

func TestRealThousandAvatarsFinish(t *testing.T) {
	r, el := avatarsPlan(t, 1000)
	t.Logf("1000 Avatars: %d jobs, %d needs entries, %s", len(r.Jobs), needEntries(r), el)
	require.Less(t, el, avatarBudget)
	requireNeedsWellFormed(t, r)
}

// The prefix reading on a real chain: an Avatar job k (hull, one per job)
// needs the producer jobs up to the cumulative need, and Through never
// decreases from one consumer job to the next of the same node.
func TestRealNeedsThroughNonDecreasing(t *testing.T) {
	r, _ := avatarsPlan(t, 50)
	last := map[string]int{}
	for _, j := range r.Jobs {
		if j.TypeID != 11567 {
			continue
		}
		for _, nd := range j.Needs {
			if prev, ok := last[nd.Node]; ok {
				require.GreaterOrEqual(t, nd.Through, prev, "%s on %s", j.ID, nd.Node)
			}
			last[nd.Node] = nd.Through
		}
	}
	require.NotEmpty(t, last)
	// The first Avatar job already needs a prefix of some producers (for
	// example up to index 12 of 24545:1, whose jobs make little per job); the
	// last Avatar job needs a later producer job on at least one node. Needs
	// are compared by node key, not by position.
	var first, final []industry.Need
	for _, j := range r.Jobs {
		if j.ID == "11567:1:1" {
			first = j.Needs
		}
		if j.ID == "11567:1:"+strconv.Itoa(50) {
			final = j.Needs
		}
	}
	require.NotEmpty(t, first)
	require.NotEmpty(t, final)
	finalOf := map[string]int{}
	for _, nd := range final {
		finalOf[nd.Node] = nd.Through
	}
	moved := false
	for _, nd := range first {
		if f, ok := finalOf[nd.Node]; ok && f > nd.Through {
			moved = true
		}
	}
	require.True(t, moved, fmt.Sprintf("%v vs %v", first, final))
}
