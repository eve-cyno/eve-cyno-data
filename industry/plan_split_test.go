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

func miniCopySplit(t *testing.T, runs int64, sp SplitPolicy) *PlanResult {
	return miniCopySplitDec(t, runs, 3, sp) // copies of 1 + 3 = 4 runs
}

// miniCopySplitDec plans 1003 x runs with invented copies of 1 + decRuns runs.
func miniCopySplitDec(t *testing.T, runs int64, decRuns float64, sp SplitPolicy) *PlanResult {
	d := patchedPack(t, func(tree map[string]any) {
		for _, x := range tree["Decryptors"].([]any) {
			x.(map[string]any)["Runs"] = decRuns
		}
	})
	in := miniInput(Target{1003, runs})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5, DecryptorTypeID: 7001}
	in.Splits = map[NodeKey]SplitPolicy{{1003, 1}: sp}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	return r
}

// Jobs divides the node's runs, not each segment's: 30 runs on owned copies of
// 10 and 25 runs (segments of 10 and 20) under jobs 3 give cap 10, so 10, 10,
// 10; per segment the second would be cut 7, 7, 6.
func TestSplitJobsDividesNodeRuns(t *testing.T) {
	in := miniInput(Target{1001, 30})
	in.StockPlaces = []int64{placeA}
	in.Split = SplitPolicy{Jobs: 3}
	bpc := BlueprintSnap{Type: 2001, ME: 10, TE: 20, Runs: 10, IsCopy: true, Place: placeA}
	bpc2 := bpc
	bpc2.Runs = 25
	r := planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpc, bpc2}})
	require.Equal(t, []int64{10, 10, 10}, runsOf(jobsOf(r, 1001)))
}

// A split cap that does not divide the copy's runs must not make a job span two
// copies: 1003 x 12 on copies of 4 runs under maxRuns 3 cuts each copy into
// 3 + 1, so three copies serve six jobs, and the invention plans three copies.
func TestSplitCapNeverSpansCopies(t *testing.T) {
	r := miniCopySplit(t, 12, SplitPolicy{MaxRuns: 3})
	require.Equal(t, []int64{3, 1, 3, 1, 3, 1}, runsOf(jobsOf(r, 1003)))
	var copies int64
	for _, n := range r.Nodes {
		if n.Invention != nil {
			copies = n.Invention.Copies
		}
	}
	require.Equal(t, int64(3), copies)
	// Each copy of 4 runs serves the consecutive jobs of one chunk; no job is
	// larger than a copy and each chunk of jobs sums to at most one copy.
	var chunk, chunks int64
	for _, j := range jobsOf(r, 1003) {
		require.LessOrEqual(t, j.Runs, int64(4))
		if chunk+j.Runs > 4 {
			chunk, chunks = 0, chunks+1
		}
		chunk += j.Runs
	}
	require.Equal(t, copies, chunks+1)
	// A cap that divides the copy keeps one job per copy half.
	r = miniCopySplit(t, 12, SplitPolicy{MaxRuns: 2})
	require.Equal(t, []int64{2, 2, 2, 2, 2, 2}, runsOf(jobsOf(r, 1003)))
}

// A Splits key that no manufacturing or reaction node reads is reported
// (input_not_used, not blocking): the invention node and a node not in the
// plan ignore it.
func TestSplitsUnusedKeyWarns(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 5})
	in.Splits = map[NodeKey]SplitPolicy{{1001, 1}: {Jobs: 2}, {99999, 1}: {Jobs: 2}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	ws := warnCodes(r, "input_not_used")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "99999")
	require.False(t, r.Totals.Incomplete)

	// The invention node (the T2 blueprint 2003, activity 8) ignores a key too.
	ic := miniInput(Target{1003, 4})
	ic.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5, DecryptorTypeID: 7001}
	ic.Splits = map[NodeKey]SplitPolicy{{1003, 1}: {Jobs: 2}, {2003, 8}: {Jobs: 2}}
	rc, err := Plan(d, ic, Snapshots{})
	require.NoError(t, err)
	ws = warnCodes(rc, "input_not_used")
	require.Len(t, ws, 1, "%+v", rc.Warnings)
	require.Contains(t, ws[0].Detail, "2003:8")
	require.False(t, rc.Totals.Incomplete)
}

// Copy boundaries add jobs beyond N: 12 runs on invented copies of 5 runs
// under jobs 3 give cap ceil(12/3) = 4, and the chunks 5, 5, 2 cut into
// 4+1, 4+1, 2: five jobs, not three.
func TestSplitJobsCopyBoundaryAddsJobs(t *testing.T) {
	r := miniCopySplitDec(t, 12, 4, SplitPolicy{Jobs: 3})
	require.Equal(t, []int64{4, 1, 4, 1, 2}, runsOf(jobsOf(r, 1003)))
}

// segJobs counts the jobs of cutRuns without cutting, and the runs add back up.
func TestSegJobsMatchesCutRuns(t *testing.T) {
	for runs := int64(0); runs <= 80; runs++ {
		for copyRuns := int64(0); copyRuns <= 13; copyRuns++ {
			for cap := int64(1); cap <= 14; cap++ {
				sg := runSeg{runs: runs, copyRuns: copyRuns, invented: copyRuns > 0}
				cut := cutRuns(sg, cap)
				var sum int64
				for _, c := range cut {
					require.LessOrEqual(t, c, cap)
					require.Positive(t, c)
					sum += c
				}
				require.Equal(t, runs, sum, "runs %d copy %d cap %d", runs, copyRuns, cap)
				require.Equal(t, int64(len(cut)), segJobs(sg, cap), "runs %d copy %d cap %d", runs, copyRuns, cap)
			}
		}
	}
}

// The job_limit count follows the chunked jobs, not ceil(runs/cap): 240,000
// runs on copies of 4 under maxRuns 3 are 80,000 jobs by ceil(runs/cap) but
// 120,000 cut per copy (3 + 1 each), past the limit of 100,000.
func TestSplitJobLimitCountsChunks(t *testing.T) {
	r := miniCopySplit(t, 240_000, SplitPolicy{MaxRuns: 3})
	requireBlocked(t, r, "job_limit", 1003)
	// Whole copies at cap 4 are 60,000 jobs: inside the limit.
	r = miniCopySplit(t, 240_000, SplitPolicy{MaxRuns: 4})
	require.Len(t, jobsOf(r, 1003), 60_000)
	require.Empty(t, blockingCodes(r, "job_limit"))
}

// "jobs N" sets a run cap of ceil(node runs/N); with one blueprint segment that
// is at most N jobs, larger first, but copy boundaries (owned or invented) can
// add jobs beyond N (see TestSplitJobsCopyBoundaryAddsJobs).
// 1001 x 10 on the mini pack, hand derived:
//
//	N=1 -> 10; N=3 -> cap 4 -> 4, 4, 2; N=4 -> cap 3 -> 3, 3, 3, 1;
//	N=20 -> cap 1 -> ten jobs (never more runs than there are).
//
// Jobs divides the runs of the whole node, not of each segment.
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
		got, be := p.runCap(gn, 1000, 0, neutral, c.copyCap)
		require.Nil(t, be, c.name)
		require.Equal(t, c.want, got, c.name)
	}
}
