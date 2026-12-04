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

// edgeRuns finds, by the estimate alone, the largest runs the budget accepts for item with policy buy.
func edgeRuns(t *testing.T, item string) int {
	t.Helper()
	d := packForRequestTest(t)
	s := testSDE(t)
	fits := func(runs int) bool {
		req, _, err := parseProductionRequest(map[string]any{"item_name": item, "runs": runs, "policy": "buy"})
		require.NoError(t, err)
		res, err := resolveProductionRequest(t.Context(), s, d, req)
		require.NoError(t, err)
		require.NoError(t, resolveProductionItem(s, d, &res))
		in, g, err := buildPlanInputGraph(d, res)
		require.NoError(t, err)
		e := estimateProductionJobs(d, in, g)
		return e.Jobs <= maxProductionJobs && e.Cost <= maxProductionCost
	}
	lo, hi := 1, maxProductionRuns
	for lo < hi {
		if m := (lo + hi + 1) / 2; fits(m) {
			lo = m
		} else {
			hi = m - 1
		}
	}
	return lo
}

// prodShare is the memory one request may use: 25% of the dataapi container's mem_limit of 1g
// (eve-cyno-infra deploy/docker-compose.yml). The budget is chosen so that the largest accepted
// request peaks below it (Sys includes the SDE and the test binary, so the bound is conservative).
const prodShare = 256 << 20

// The largest request the budget accepts, and the smallest it refuses, for the capital hulls whose
// buy plans cost the most. Measured at the edge (cost 1.5M, policy buy): Avatar x447 94 MB heap,
// 531 MB allocated, 216 MB Sys, 0.29 s; Keepstar x193 127 MB, 611 MB, 204 MB, 0.53 s; Nyx x1522
// 144 MB, 525 MB, 176 MB, 0.42 s. The refused request (one run more) refuses before the planner runs.
func TestProductionChainBudgetEdge(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, item := range []string{"Avatar", "Keepstar"} {
		edge := edgeRuns(t, item)
		require.Greater(t, edge, 1, item)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		res, err := chainCall(t, deps, map[string]any{"item_name": item, "runs": edge, "policy": "buy"})
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		_, ok := res.Data.(*ProductionChain)
		require.True(t, ok, "%s x%d must be accepted: %s", item, edge, res.Text)
		assert.Less(t, after.HeapAlloc, uint64(prodShare), "%s x%d heap", item, edge)
		assert.Less(t, after.Sys, uint64(prodShare), "%s x%d sys", item, edge)
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<30), "%s x%d total alloc", item, edge)

		runtime.GC()
		runtime.ReadMemStats(&before)
		res, err = chainCall(t, deps, map[string]any{"item_name": item, "runs": edge + 1, "policy": "buy"})
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		assert.Nil(t, res.Data, "%s x%d must be refused", item, edge+1)
		assert.Contains(t, res.Text, "estimated cost", "%s x%d", item, edge+1)
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(100<<20), "%s x%d refusal is cheap", item, edge+1)
	}
}

// The case the review killed a 1 GB scope with: Avatar policy buy at 5000 runs is refused before the
// planner runs.
func TestProductionChainBudgetRefusesAvatarBuy5000(t *testing.T) {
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
