package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func runsOf(js []PlanJob) []int64 {
	var out []int64
	for _, j := range js {
		out = append(out, j.Runs)
	}
	return out
}

// "jobs N" cuts the runs into at most N jobs of ceil(runs/N), larger first.
// 1001 x 10 on the mini pack, hand derived:
//
//	N=1 -> 10; N=3 -> cap 4 -> 4, 4, 2; N=4 -> cap 3 -> 3, 3, 3, 1;
//	N=20 -> cap 1 -> ten jobs (never more runs than there are).
//
// A per-node policy replaces the plan-wide one for that node: the plan-wide
// maxProductionLimit would cut 81 runs at 40, the node's "jobs 2" cuts 41, 40.
func TestSplitJobsN(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	run := func(runs int64, g SplitPolicy, per map[NodeKey]SplitPolicy) []int64 {
		in := miniInput(Target{1001, runs})
		in.Split, in.Splits = g, per
		r, err := Plan(d, in, Snapshots{})
		require.NoError(t, err)
		return runsOf(jobsOf(r, 1001))
	}
	require.Equal(t, []int64{10}, run(10, SplitPolicy{Jobs: 1}, nil))
	require.Equal(t, []int64{4, 4, 2}, run(10, SplitPolicy{Jobs: 3}, nil))
	require.Equal(t, []int64{3, 3, 3, 1}, run(10, SplitPolicy{Jobs: 4}, nil))
	require.Equal(t, []int64{1, 1, 1, 1, 1, 1, 1, 1, 1, 1}, run(10, SplitPolicy{Jobs: 20}, nil))
	require.Equal(t, []int64{10}, run(10, SplitPolicy{}, nil), "no split: one job")
	require.Equal(t, []int64{3, 3, 3, 1}, run(10, SplitPolicy{MaxRuns: 3}, nil))
	// per node
	require.Equal(t, []int64{40, 40, 1}, run(81, SplitPolicy{MaxProductionLimit: true}, nil))
	require.Equal(t, []int64{41, 40}, run(81, SplitPolicy{MaxProductionLimit: true},
		map[NodeKey]SplitPolicy{{1001, 1}: {Jobs: 2}}))
	// another node's policy does not touch this one
	require.Equal(t, []int64{40, 40, 1}, run(81, SplitPolicy{MaxProductionLimit: true},
		map[NodeKey]SplitPolicy{{1002, 1}: {Jobs: 2}}))
}

// The caps apply in order (copy runs, split, thirty days, maxProductionLimit)
// and each only tightens, so the smallest binds. 1000 runs of a blueprint with
// a limit of 100 and 10,800 s a run (thirty-day cap floor(2,592,000/10,800)+1
// = 241); jobs 4 is ceil(1000/4) = 250.
func TestSplitOrder(t *testing.T) {
	neutral := Terms{Time: TimeModifier{SkillsE4: []int64{10000}, StructureE4: 10000, SecurityE4: 10000}}
	gn := GraphNode{TypeID: 1001, Activity: 1, Kind: KindManufacturing, Producer: &Producer{MaxRuns: 100, Time: 10_800}}
	for _, c := range []struct {
		name    string
		copyCap int64
		pol     SplitPolicy
		want    int64
	}{
		{"nothing", 0, SplitPolicy{}, 1000},
		{"copy alone", 7, SplitPolicy{}, 7},
		{"copy beats split", 7, SplitPolicy{MaxRuns: 50}, 7},
		{"split beats copy", 500, SplitPolicy{MaxRuns: 50}, 50},
		{"maxRuns alone", 0, SplitPolicy{MaxRuns: 50}, 50},
		{"jobs alone", 0, SplitPolicy{Jobs: 4}, 250},
		{"jobs and maxRuns, jobs binds", 0, SplitPolicy{Jobs: 4, MaxRuns: 300}, 250},
		{"jobs and maxRuns, maxRuns binds", 0, SplitPolicy{Jobs: 4, MaxRuns: 200}, 200},
		{"thirty days beats jobs", 0, SplitPolicy{Jobs: 4, ThirtyDays: true}, 241},
		{"split beats thirty days", 0, SplitPolicy{MaxRuns: 200, ThirtyDays: true}, 200},
		{"maxProductionLimit beats jobs", 0, SplitPolicy{Jobs: 4, MaxProductionLimit: true}, 100},
		{"copy beats thirty days", 30, SplitPolicy{ThirtyDays: true}, 30},
		{"all four, maxProductionLimit binds", 500, SplitPolicy{MaxRuns: 300, Jobs: 2, ThirtyDays: true, MaxProductionLimit: true}, 100},
		{"all four, thirty days binds", 500, SplitPolicy{MaxRuns: 300, Jobs: 2, ThirtyDays: true}, 241},
	} {
		p := &planner{rules: map[string]string{}, warns: warnSet{}}
		p.in.Split = c.pol
		got, be := p.runCap(gn, 1000, neutral, c.copyCap)
		require.Nil(t, be, c.name)
		require.Equal(t, c.want, got, c.name)
	}
}
