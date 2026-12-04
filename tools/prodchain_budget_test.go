package tools

import (
	"runtime"
	"testing"

	"eve-cyno.dev/go/data/industry"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An Avatar at runs 100 plans 14,778 jobs (43 MB, 2.4 MB of JSON) and at runs 10,000 it killed a
// 2 GB process: the job budget refuses both before industry.Plan runs, with a small allocation.
func TestProductionChainJobBudgetRefusesBeforePlan(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, runs := range []int{100, 10_000} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		res, err := chainCall(t, deps, map[string]any{"item_name": "Avatar", "runs": runs})
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		assert.Nil(t, res.Data, "runs %d: a refusal has no typed data", runs)
		assert.Contains(t, res.Text, "too many jobs for this request; lower runs", "runs %d", runs)
		assert.Contains(t, res.Text, "estimated cost", "runs %d", runs)
		assert.Contains(t, res.Text, "limit", "runs %d", runs)
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(100<<20), "runs %d allocated too much", runs)
	}
}

// A normal request, and the Revelation times ten the layer-6 cases use, stay under the budget.
func TestProductionChainJobBudgetAllowsNormalRequests(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, args := range []map[string]any{
		{"item_name": "Rifter"},
		{"item_name": "Revelation", "runs": 10},
		{"item_name": "Avatar"},
	} {
		res, err := chainCall(t, deps, args)
		require.NoError(t, err)
		chain, ok := res.Data.(*ProductionChain)
		require.True(t, ok, "%v: %s", args, res.Text)
		assert.LessOrEqual(t, len(chain.Jobs), maxProductionJobs)
	}
}

// The estimate is an upper bound of the plan's job count (ME 0 materials, no stock) and its cost
// is an upper bound of the plan's own cost; with invention the invention and copy jobs count too.
func TestEstimateProductionJobsIsUpperBound(t *testing.T) {
	d := packForRequestTest(t)
	s := testSDE(t)
	for _, c := range []struct {
		item      string
		runs      int
		invention bool
	}{
		{"Rifter", 1, false}, {"Revelation", 10, false}, {"Avatar", 1, false}, {"Avatar", 5, false},
		{"Ishtar", 2000, true}, {"Paladin", 700, true},
	} {
		args := map[string]any{"item_name": c.item, "runs": c.runs}
		if c.invention {
			args["invention"] = true
		}
		req, _, err := parseProductionRequest(args)
		require.NoError(t, err)
		res, err := resolveProductionRequest(t.Context(), s, d, req)
		require.NoError(t, err)
		require.NoError(t, resolveProductionItem(s, d, &res))
		in, graph, err := buildPlanInputGraph(d, res)
		require.NoError(t, err)
		est := estimateProductionJobs(d, in, graph)
		plan, err := industry.Plan(d, in, industry.Snapshots{})
		require.NoError(t, err)
		out := int64(len(plan.Jobs))
		t.Logf("%s x%d inv=%v: estimate %d jobs (cost %d), plan %d jobs", c.item, c.runs, c.invention, est.Jobs, est.Cost, out)
		assert.GreaterOrEqual(t, est.Jobs, out, "%s x%d", c.item, c.runs)
		assert.LessOrEqual(t, est.Jobs, out*3+20, "%s x%d is not far above", c.item, c.runs)
		_, planC := planCost(plan)
		assert.GreaterOrEqual(t, est.Cost, planC, "%s x%d cost", c.item, c.runs)
	}
}

// The worst requests the budget still accepts stay within the memory the 2 GB service cap allows.
// Measured at the edge (cost 2.0M): Avatar buy x597 133 MB heap, 699 MB allocated, 0.55 s; Keepstar
// buy x257 181 MB heap, 812 MB, 0.67 s. The bounds carry margin.
func TestProductionChainBudgetAcceptEdge(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, c := range []struct {
		item string
		runs int
	}{{"Avatar", 590}, {"Keepstar", 250}} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		res, err := chainCall(t, deps, map[string]any{"item_name": c.item, "runs": c.runs, "policy": "buy"})
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		_, ok := res.Data.(*ProductionChain)
		require.True(t, ok, "%s x%d must be accepted: %s", c.item, c.runs, res.Text)
		assert.Less(t, after.HeapAlloc, before.HeapAlloc+300<<20, "%s x%d heap", c.item, c.runs)
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1200<<20), "%s x%d total alloc", c.item, c.runs)
	}
}

// Just past the edge is refused before the planner runs, so the refusal is cheap.
func TestProductionChainBudgetRefusesPastEdge(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	res, err := chainCall(t, deps, map[string]any{"item_name": "Avatar", "runs": 5000, "policy": "buy"})
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Nil(t, res.Data)
	assert.Contains(t, res.Text, "estimated cost")
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(100<<20))
}
