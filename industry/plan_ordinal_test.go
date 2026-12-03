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

// A schematic job continues after the highest WIP ordinal of its key too: a
// WIP entry 1201:0:1 with nothing made yet moves the new job to 1201:0:2.
func TestWIPOrdinalsSchematic(t *testing.T) {
	r, err := Plan(piPack(t, 4, 3), piInput(PIPlanned, 7),
		Snapshots{WIP: map[string]WIPEntry{"1201:0:1": {}}})
	require.NoError(t, err)
	require.Equal(t, []string{"1201:0:2"}, jobIDs(jobsOf(r, 1201)))
	require.Empty(t, r.CoveredJobs)
}

// A research job continues after the highest WIP ordinal of its key: the WIP
// entry 2001:3:1 moves the new TE research job to 2001:3:2. Research WIP nets
// no node, so it is not listed in coveredJobs.
func TestWIPOrdinalsResearch(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 3, FromLevel: 0, ToLevel: 1}}
	r, err := Plan(d, in, Snapshots{WIP: map[string]WIPEntry{"2001:3:1": {}}})
	require.NoError(t, err)
	researchJob(t, r, "2001:3:2")
	for _, j := range r.Jobs {
		require.NotEqual(t, "2001:3:1", j.ID)
	}
	require.Empty(t, r.CoveredJobs)
}

// WIP that meets a target directly, with no consumer job, still sets the
// makespan: the plan is done when its units are there. A build target, a keep
// target and a bought target of 3001 x10 met by 3001:1:1 (10 made, there at
// 3600) give no job and a makespan of 3600.
func TestWIPReadyAtSetsMakespanWithoutJobs(t *testing.T) {
	snap := Snapshots{WIP: map[string]WIPEntry{"3001:1:1": {Done: 10, ReadyAt: 3600}}}
	for name, edit := range map[string]func(*PlanInput){
		"build": func(*PlanInput) {},
		"keep":  func(in *PlanInput) { in.Targets = []TargetInput{{TypeID: 3001, Quantity: 10, Goal: GoalKeep}} },
		"bought": func(in *PlanInput) {
			in.Decisions = map[NodeKey]NodeDecision{{3001, 1}: {Choice: ChoiceBuy}}
		},
	} {
		in := miniInput(Target{3001, 10})
		edit(&in)
		r := planBuildable3001(t, in, snap)
		require.Empty(t, r.Jobs, name)
		require.Equal(t, int64(3600), r.Makespan, name)
		require.Empty(t, r.CriticalPath, name)
		require.Equal(t, []PlanCoveredJob{{ID: "3001:1:1", TypeID: 3001, Activity: 1, Units: 10, ReadyAt: 3600,
			BoughtLeaf: name == "bought"}}, r.CoveredJobs, name)
	}
	// The latest readyAt of the entries taken counts, not the last entry's.
	r := planBuildable3001(t, miniInput(Target{3001, 10}), Snapshots{WIP: map[string]WIPEntry{
		"3001:1:1": {Done: 5, ReadyAt: 3600},
		"3001:1:2": {Done: 5},
	}})
	require.Equal(t, int64(3600), r.Makespan)
	// The units are there now: makespan 0.
	r = planBuildable3001(t, miniInput(Target{3001, 10}), Snapshots{WIP: map[string]WIPEntry{"3001:1:1": {Done: 10}}})
	require.Zero(t, r.Makespan)
	// The WIP is not used (stock meets the keep target first): no floor.
	in := miniInput()
	in.Targets = []TargetInput{{TypeID: 3001, Quantity: 10, Goal: GoalKeep}}
	in.StockPlaces = []int64{placeA}
	r = planBuildable3001(t, in, Snapshots{Stock: stockAt(placeA, 3001, 10), WIP: snap.WIP})
	require.Zero(t, r.Makespan)
	require.Empty(t, r.CoveredJobs)
}

// coveredJobs lists only the WIP jobs the plan takes units from, with the
// units it takes (not what they made). 1001 x1 at ME 9 needs 158 of 3001:
// 3001:1:2 gives 100 and 3001:1:3 the other 58; 3001:1:1 made nothing and
// 3001:1:4 is surplus, so neither is listed.
func TestCoveredJobsListUnitsUsed(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	r := planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{
		"3001:1:1": {},
		"3001:1:2": {Done: 100},
		"3001:1:3": {Done: 100},
		"3001:1:4": {Done: 50, ReadyAt: 7200},
	}})
	require.Empty(t, jobsOf(r, 3001))
	require.Equal(t, []PlanCoveredJob{
		{ID: "3001:1:2", TypeID: 3001, Activity: 1, Units: 100},
		{ID: "3001:1:3", TypeID: 3001, Activity: 1, Units: 58},
	}, r.CoveredJobs)
	// The surplus entry's readyAt delays nothing.
	require.Zero(t, jobsOf(r, 1001)[0].Start)
	require.Equal(t, jobsOf(r, 1001)[0].End, r.Makespan)

	// Entries that net nothing still move the ordinals: with a Done-0 entry
	// 3001:1:5 the new job of the 58 still missing is 3001:1:6.
	r = planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{
		"3001:1:2": {Done: 100},
		"3001:1:5": {},
	}})
	require.Equal(t, []string{"3001:1:6"}, jobIDs(jobsOf(r, 3001)))
	require.Equal(t, []PlanCoveredJob{{ID: "3001:1:2", TypeID: 3001, Activity: 1, Units: 100}}, r.CoveredJobs)
}

// Delivered units are in stock already: they carry no readyAt floor and are
// taken first. All 158 delivered: the consumer 1001:1:1 starts at 0. With 100
// of 158 delivered and 58 of free stock, the consumer takes the 58 and 100
// delivered units and starts at 0; with 57 of free stock it takes 101 of the
// WIP, one not delivered, and starts at 3600.
func TestWIPDeliveredUnitsHaveNoFloor(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	r := planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{
		"3001:1:1": {Done: 158, Delivered: 158, ReadyAt: 3600}}})
	require.Empty(t, jobsOf(r, 3001))
	require.Zero(t, jobsOf(r, 1001)[0].Start)
	require.Equal(t, jobsOf(r, 1001)[0].End, r.Makespan)

	in.StockPlaces = []int64{placeA}
	wip := map[string]WIPEntry{"3001:1:1": {Done: 158, Delivered: 100, ReadyAt: 3600}}
	// Free stock is the stock less the delivered units: 158 - 100 = 58.
	r = planBuildable3001(t, in, Snapshots{Stock: stockAt(placeA, 3001, 158), WIP: wip})
	require.Equal(t, int64(58), nodeOf(t, r, 3001).Stock)
	require.Equal(t, int64(100), nodeOf(t, r, 3001).WIP)
	require.Zero(t, jobsOf(r, 1001)[0].Start)
	require.Equal(t, []PlanCoveredJob{{ID: "3001:1:1", TypeID: 3001, Activity: 1, Units: 100, ReadyAt: 3600}},
		r.CoveredJobs)

	r = planBuildable3001(t, in, Snapshots{Stock: stockAt(placeA, 3001, 157), WIP: wip})
	require.Equal(t, int64(101), nodeOf(t, r, 3001).WIP)
	require.Equal(t, int64(3600), jobsOf(r, 1001)[0].Start)
}
