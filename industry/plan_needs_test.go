package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// takes feeds each consumer job in turn and returns the Through of each.
func takes(f *feed, needs ...int64) []int {
	out := make([]int, 0, len(needs))
	for _, n := range needs {
		out = append(out, f.take(n))
	}
	return out
}

// repeat is n copies of v.
func repeat(v int64, n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

// A consumer needs 7 units per job, the producer yields 3 per job (7 jobs,
// cumulative 3 6 9 12 15 18 21), three consumer jobs, stock 4.
// Cumulative need: 7, 14, 21. Less stock: 3, 10, 17.
// Smallest producer job index whose cumulative output covers it:
// 3 -> job 0 (3), 10 -> job 3 (12), 17 -> job 5 (18).
func TestFeedPrefixWithStock(t *testing.T) {
	f := newFeed(repeat(3, 7), 4)
	require.Equal(t, []int{0, 3, 5}, takes(f, 7, 7, 7))
}

// The same without stock: 7 -> job 2 (9), 14 -> job 4 (15), 21 -> job 6 (21).
func TestFeedPrefixNoStock(t *testing.T) {
	f := newFeed(repeat(3, 7), 0)
	require.Equal(t, []int{2, 4, 6}, takes(f, 7, 7, 7))
}

// Exact cover is enough: a need of 6 against jobs of 3 ends at job 1, not 2.
func TestFeedExactCover(t *testing.T) {
	f := newFeed(repeat(3, 4), 0)
	require.Equal(t, []int{1, 3}, takes(f, 6, 6))
}

// A job that stock covers has no entry: stock 10 covers the first job (7) and
// the second job (cumulative 14) needs 4 more, which is producer job 1.
func TestFeedStockCoversWholeJob(t *testing.T) {
	f := newFeed(repeat(3, 7), 10)
	require.Equal(t, []int{-1, 1, 3}, takes(f, 7, 7, 7))
	// Stock exactly equal to the cumulative need still covers it.
	g := newFeed(repeat(3, 7), 7)
	require.Equal(t, []int{-1, 2}, takes(g, 7, 7))
}

// No producer job, or a zero need, gives no entry; output that falls short
// gives the last job; a cumulative need past int64 does not wrap.
func TestFeedEdges(t *testing.T) {
	require.Equal(t, []int{-1}, takes(newFeed(nil, 0), 5))
	require.Equal(t, []int{-1}, takes(newFeed(repeat(3, 2), 0), 0))
	require.Equal(t, []int{1, 1}, takes(newFeed(repeat(3, 2), 0), 5, 50))
	const big = int64(1) << 62
	f := newFeed([]int64{1, 1}, 0)
	require.Equal(t, []int{1, 1, 1}, takes(f, big, big, big))
}

// A feed shared by consumers of different nodes keeps one running total.
func TestFeedSharedByConsumers(t *testing.T) {
	f := newFeed(repeat(2, 5), 0)
	// consumer A needs 3 then B needs 4: cumulative 3 and 7.
	require.Equal(t, []int{1, 3}, takes(f, 3, 4))
}

// throughOf maps a job id to its Through on node, or -1 when it has no entry.
func throughOf(r *PlanResult, id, node string) int {
	for _, j := range r.Jobs {
		if j.ID != id {
			continue
		}
		for _, nd := range j.Needs {
			if nd.Node == node {
				return nd.Through
			}
		}
	}
	return -1
}

// One producer split into several jobs feeds two consumer nodes through
// linkJobs. Mini pack patched so 1001 and 1002 each take 100 of reaction
// product 1101 per run (1002's other input is dropped), the reaction
// blueprint makes 200 per run with 5 runs per job (1000 units per job),
// 1001 splits at 40 runs and 1002 at 30.
//
//	1001 x 80 -> 2 jobs of 40 runs, 4000 units each
//	1002 x 60 -> 2 jobs of 30 runs, 3000 units each
//	demand 14000 units = 70 reaction runs = 14 jobs, cumulative 1000 x (i+1)
//
// Consumers are served in job order, 1001 first. Cumulative need 4000, 8000,
// 11000, 14000 gives producer job index 3, 7, 10, 13. One feed per consumer
// node would restart 1002 at 3000 and 6000 (2 and 5); taking 1 unit instead
// of the job's runs would give 0 for every job.
func TestPlanSharedFeedTwoConsumerNodes(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		activityOf(blueprintOf(tree, 2001), 1)["Mats"] = []any{map[string]any{"Type": 1101.0, "N": 100.0}}
		bp2 := blueprintOf(tree, 2002)
		bp2["MaxRuns"] = 30.0
		activityOf(bp2, 1)["Mats"] = []any{map[string]any{"Type": 1101.0, "N": 100.0}}
		blueprintOf(tree, 2101)["MaxRuns"] = 5.0
	})
	in := miniInput(Target{1001, 80}, Target{1002, 60})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1101), 14)
	require.Len(t, jobsOf(r, 1001), 2)
	require.Len(t, jobsOf(r, 1002), 2)
	require.Equal(t, 3, throughOf(r, "1001:1:1", "1101:11"))
	require.Equal(t, 7, throughOf(r, "1001:1:2", "1101:11"))
	require.Equal(t, 10, throughOf(r, "1002:1:1", "1101:11"))
	require.Equal(t, 13, throughOf(r, "1002:1:2", "1101:11"))
}

// A job's Needs are ordered numerically by type id, then activity, not by
// string order. Mini pack patched so 1002 also needs a built type 999: its
// Needs are 999:1 then 1101:11 ("1101:11" sorts before "999:1" as a string).
func TestPlanNeedsOrderedNumerically(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		tree["Types"] = append(tree["Types"].([]any),
			map[string]any{"ID": 999.0, "Group": 201.0, "Category": 4.0, "Name": "Mini Short Id"})
		tree["Blueprints"] = append(tree["Blueprints"].([]any), map[string]any{
			"ID": 2201.0, "MaxRuns": 100.0,
			"Acts": []any{map[string]any{"ID": 1.0, "Time": 600.0, "ProbE4": 0.0,
				"Mats":  []any{map[string]any{"Type": 3001.0, "N": 1.0}},
				"Prods": []any{map[string]any{"Type": 999.0, "N": 1.0}}}}})
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any),
			map[string]any{"Type": 999.0, "N": 1.0}, map[string]any{"Type": 1101.0, "N": 1.0})
	})
	r, err := Plan(d, miniInput(Target{1002, 5}), Snapshots{})
	require.NoError(t, err)
	jobs := jobsOf(r, 1002)
	require.Len(t, jobs, 1)
	var nodes []string
	for _, nd := range jobs[0].Needs {
		nodes = append(nodes, nd.Node)
	}
	require.Equal(t, []string{"999:1", "1101:11"}, nodes)
}
