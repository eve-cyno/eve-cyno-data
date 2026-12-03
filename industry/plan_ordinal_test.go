package industry

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func jobIDs(js []PlanJob) []string {
	out := make([]string, 0, len(js))
	for _, j := range js {
		out = append(out, j.ID)
	}
	return out
}

// C10: a job that WIP covers keeps its ordinal and is reported as covered;
// the new jobs of its (type, activity) continue after the highest WIP
// ordinal. 1001 x1 at ME 9 needs 158 of 3001 (buildable, see buildable3001):
// the WIP 3001:1:1 and 3001:1:3 made 10 each, so one new job of 138 runs is
// 3001:1:4. The entry 3001:11:5 is another activity: it neither nets the node
// nor moves its ordinals, and it is not covered.
func TestWIPOrdinalsContinueAfterHighest(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	r := planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{
		"3001:1:1":  {Done: 10},
		"3001:1:3":  {Done: 10, Place: placeB},
		"3001:11:5": {Done: 7},
	}})
	require.Equal(t, []string{"3001:1:4"}, jobIDs(jobsOf(r, 3001)))
	require.Equal(t, int64(138), nodeOf(t, r, 3001).Runs)
	require.Equal(t, []string{"1001:1:1"}, jobIDs(jobsOf(r, 1001)))
	require.Equal(t, []PlanCoveredJob{
		{ID: "3001:1:1", TypeID: 3001, Activity: 1, Units: 10},
		{ID: "3001:1:3", TypeID: 3001, Activity: 1, Units: 10, Place: placeB},
	}, r.CoveredJobs)
	// Covered jobs are not jobs: no fee, no runs, not in the totals.
	require.Equal(t, len(r.Jobs), r.Totals.Jobs)
	require.Equal(t, int64(1+138), r.Totals.ManufacturingRuns)

	// The ordinals compare as numbers: 2 and 10 give 11, and the covered
	// jobs are sorted 2 before 10.
	r = planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{
		"3001:1:2":  {Done: 10},
		"3001:1:10": {Done: 5},
	}})
	require.Equal(t, []string{"3001:1:11"}, jobIDs(jobsOf(r, 3001)))
	require.Equal(t, []string{"3001:1:2", "3001:1:10"}, jobIDs(coveredAsJobs(r.CoveredJobs)))

	// No WIP: ordinals start at 1 and the list is absent from the wire.
	r = planBuildable3001(t, in, Snapshots{})
	require.Equal(t, []string{"3001:1:1"}, jobIDs(jobsOf(r, 3001)))
	require.Empty(t, r.CoveredJobs)
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "coveredJobs")
}

// Invention and copy jobs continue after the highest WIP ordinal of their own
// key too: the plan of miniCopyPlan(3, 5) has 2001:5:1..2 and 2003:8:1..2;
// with WIP 2001:5:4 and 2003:8:2 (no units yet) they become 2001:5:5..6 and
// 2003:8:3..4, and each invention job still waits for its own copy.
func TestWIPOrdinalsInventionAndCopy(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		blueprintOf(tree, 2001)["MaxRuns"] = float64(5)
	})
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{WIP: map[string]WIPEntry{"2001:5:4": {}, "2003:8:2": {}}})
	require.NoError(t, err)
	require.Equal(t, []string{"2001:5:5", "2001:5:6"}, jobIDs(jobsOf(r, 2001)))
	ij := jobsOf(r, 2003)
	require.Equal(t, []string{"2003:8:3", "2003:8:4"}, jobIDs(ij))
	for i, j := range ij {
		require.Equal(t, []Need{{Node: "2001:5", Through: i}}, j.Needs)
	}
}

func coveredAsJobs(cs []PlanCoveredJob) []PlanJob {
	out := make([]PlanJob, 0, len(cs))
	for _, c := range cs {
		out = append(out, PlanJob{ID: c.ID})
	}
	return out
}

// The user switches 3001 from build to buy while its job 3001:1:1 still runs:
// the WIP nets the bought leaf (128 to buy, not 158) and the job stays in
// coveredJobs under its own key, marked as covering a bought leaf, so the
// tracker still finds its fact after the re-plan.
func TestWIPCoversBoughtLeaf(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	snap := Snapshots{WIP: map[string]WIPEntry{"3001:1:1": {Done: 30}}}
	r := planBuildable3001(t, in, snap)
	require.Equal(t, KindManufacturing, nodeOf(t, r, 3001).Kind)
	require.Equal(t, []string{"3001:1:2"}, jobIDs(jobsOf(r, 3001)))
	require.Equal(t, []PlanCoveredJob{{ID: "3001:1:1", TypeID: 3001, Activity: 1, Units: 30}}, r.CoveredJobs)

	in.DefaultPolicy = PolicyBuy
	r = planBuildable3001(t, in, snap)
	require.Equal(t, KindLeaf, nodeOf(t, r, 3001).Kind)
	require.Equal(t, int64(128), buyOf(r.BuyList, 3001))
	require.Equal(t, []PlanCoveredJob{{ID: "3001:1:1", TypeID: 3001, Activity: 1, Units: 30, BoughtLeaf: true}},
		r.CoveredJobs)
	raw, err := json.Marshal(r.CoveredJobs)
	require.NoError(t, err)
	require.JSONEq(t, `[{"id":"3001:1:1","typeId":3001,"activity":1,"units":30,"boughtLeaf":true}]`, string(raw))
}

// WIPEntry.readyAt is a floor on the start of the jobs that take its units.
// The job 3001:1:1 makes all 158 of 3001 and ends at 3600: the job 1001:1:1
// starts at 3600 and sets the makespan. With the units there now it starts
// at 0. When stock meets the need first, the WIP is not taken and its readyAt
// does not delay the job.
func TestWIPReadyAtDelaysConsumer(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	r := planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{"3001:1:1": {Done: 158, ReadyAt: 3600}}})
	require.Empty(t, jobsOf(r, 3001))
	js := jobsOf(r, 1001)
	require.Len(t, js, 1)
	require.Positive(t, js[0].Seconds)
	require.Equal(t, int64(3600), js[0].Start)
	require.Equal(t, 3600+js[0].Seconds, js[0].End)
	require.Equal(t, js[0].End, r.Makespan)
	require.Equal(t, []string{"1001:1:1"}, r.CriticalPath)
	require.Equal(t, []PlanCoveredJob{{ID: "3001:1:1", TypeID: 3001, Activity: 1, Units: 158, ReadyAt: 3600}},
		r.CoveredJobs)

	r = planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{"3001:1:1": {Done: 158}}})
	require.Zero(t, jobsOf(r, 1001)[0].Start)

	in.StockPlaces = []int64{placeA}
	r = planBuildable3001(t, in, Snapshots{Stock: stockAt(placeA, 3001, 158),
		WIP: map[string]WIPEntry{"3001:1:1": {Done: 158, ReadyAt: 3600}}})
	require.Zero(t, jobsOf(r, 1001)[0].Start)
}

// readyAt is seconds from the plan's start: below 0 or past maxReadyAt is a
// bad input, and so is a WIP ordinal outside 1..maxWIPOrdinal (new ordinals
// continue after it). The errors never echo the caller's key.
func TestWIPReadyAtAndOrdinalValidation(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	for name, w := range map[string]map[string]WIPEntry{
		"negative readyAt":   {"1001:1:1": {Done: 1, ReadyAt: -1}},
		"readyAt past bound": {"1001:1:1": {Done: 1, ReadyAt: maxReadyAt + 1}},
		"ordinal zero":       {"1001:1:0": {Done: 1}},
		"negative ordinal":   {"1001:1:-3": {Done: 1}},
		"ordinal past bound": {"1001:1:1000000000001": {Done: 1}},
	} {
		_, err := Plan(d, miniInput(Target{1001, 1}), Snapshots{WIP: w})
		require.True(t, errors.Is(err, ErrBadInput), name)
		for k := range w {
			require.NotContains(t, err.Error(), k, name)
		}
	}
	for _, w := range []map[string]WIPEntry{
		{"1001:1:1": {Done: 1, ReadyAt: maxReadyAt}},
		{"1001:1:1000000000000": {Done: 1}},
	} {
		_, err := Plan(d, miniInput(Target{1001, 1}), Snapshots{WIP: w})
		require.NoError(t, err)
	}
}
