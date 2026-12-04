package tools

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"

	"eve-cyno.dev/go/data/industry"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An Avatar at runs 100 plans 14,778 jobs (43 MB, 2.4 MB of JSON) and at runs 10,000 it killed a
// 2 GB process: the job budget refuses both before industry.Plan runs, with a small allocation. The
// refusal names the limit the request is over: at runs 100 the job count only, at 10,000 both.
func TestProductionChainJobBudgetRefusesBeforePlan(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, c := range []struct {
		runs     int
		overCost bool
	}{{100, false}, {10_000, true}} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		res, err := chainCall(t, deps, map[string]any{"item_name": "Avatar", "runs": c.runs})
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		assert.Nil(t, res.Data, "runs %d: a refusal has no typed data", c.runs)
		assert.Contains(t, res.Text, "too many jobs for this request; lower runs", "runs %d", c.runs)
		assert.Regexp(t, `estimated \d+ jobs, job limit 5000`, res.Text, "runs %d", c.runs)
		if c.overCost {
			assert.Regexp(t, `estimated cost \d+, cost limit 1200000`, res.Text, "runs %d", c.runs)
		} else {
			assert.NotContains(t, res.Text, "cost", "runs %d names only the job limit", c.runs)
		}
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(100<<20), "runs %d allocated too much", c.runs)
	}
}

// The guard on the plan names the limit the plan is over, as the estimate's refusal does.
func TestCheckPlanJobsNamesTheLimit(t *testing.T) {
	jobs := func(n, inputs int) *industry.PlanResult {
		p := &industry.PlanResult{Jobs: make([]industry.PlanJob, n)}
		for i := range p.Jobs {
			p.Jobs[i].Inputs = make([]industry.PlanQty, inputs)
		}
		return p
	}
	require.NoError(t, checkPlanJobs(jobs(maxProductionJobs, 0)))

	err := checkPlanJobs(jobs(maxProductionJobs+1, 0))
	require.Error(t, err)
	assert.Equal(t, "too many jobs for this request; lower runs (planned 5001 jobs, job limit 5000).", err.Error())

	err = checkPlanJobs(jobs(1000, maxProductionCost/1000))
	require.Error(t, err)
	assert.Equal(t, "too many jobs for this request; lower runs (planned cost 1208000, cost limit 1200000).", err.Error())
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
// The Excavator with an Accelerant Decryptor makes invented copies of 11 runs from a blueprint whose
// maxProductionLimit is 10, so each copy takes two jobs (10 + 1), as the engine cuts it. A Tech III
// hull is reverse-engineered from a relic, which has no copy activity: each invention job lists the
// relic and the decryptor beside its datacores.
func TestEstimateProductionJobsIsUpperBound(t *testing.T) {
	d := packForRequestTest(t)
	s := testSDE(t)
	built := map[string]any{"invention": true, "decryptor": "Accelerant Decryptor", "reactions": "build",
		"reaction_facility": map[string]any{"structure": "Tatara"}, "pi": "build"}
	builtME0 := map[string]any{"me_level": 0}
	for k, v := range built {
		builtME0[k] = v
	}
	for _, c := range []struct {
		item      string
		runs      int
		invention bool
		extra     map[string]any
	}{
		{"Rifter", 1, false, nil}, {"Revelation", 10, false, nil}, {"Avatar", 1, false, nil}, {"Avatar", 5, false, nil},
		{"Ishtar", 2000, true, nil}, {"Paladin", 700, true, nil},
		{"'Excavator' Ice Harvesting Drone", 3096, true, built},
		{"Confessor", 1204, true, builtME0}, {"Legion", 1125, true, builtME0},
	} {
		args := map[string]any{"item_name": c.item, "runs": c.runs}
		if c.invention {
			args["invention"] = true
		}
		for k, v := range c.extra {
			args[k] = v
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

// edgeArgs is the policy-buy request for item at runs; me < 0 keeps the default ME.
func edgeArgs(item string, runs, me int) map[string]any {
	a := map[string]any{"item_name": item, "runs": runs, "policy": "buy"}
	if me >= 0 {
		a["me_level"] = me
	}
	return a
}

// edgeRuns finds, by the estimate alone, the largest runs the budget accepts for item with policy buy.
func edgeRuns(t *testing.T, item string, me int) int {
	t.Helper()
	d := packForRequestTest(t)
	s := testSDE(t)
	fits := func(runs int) bool {
		req, _, err := parseProductionRequest(edgeArgs(item, runs, me))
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
// (eve-cyno-infra deploy/docker-compose.yml). The budget keeps the largest accepted request at most
// at three quarters of it (edgeBound), so a request keeps 25% headroom under its share.
const (
	prodShare = 256 << 20
	edgeBound = prodShare * 3 / 4
)

// callPeak is what one call used: the sampled peak of live heap objects (absolute, so it includes
// what the process already held), the sampled peak rise of the memory the runtime holds from the OS
// (Sys minus the pages it returned; Sys alone never shrinks, so after the first big call in a
// process its delta reads zero), and the bytes allocated.
type callPeak struct{ heap, held, alloc uint64 }

// measureCall runs one get_production_chain call while a goroutine samples runtime/metrics every
// millisecond. It starts from a returned heap (debug.FreeOSMemory) so the cases do not see each other.
func measureCall(t *testing.T, deps *Deps, args map[string]any) (Result, callPeak) {
	t.Helper()
	debug.FreeOSMemory()
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
	}
	read := func() (heap, held uint64) {
		metrics.Read(samples)
		return samples[0].Value.Uint64(), samples[1].Value.Uint64() - samples[2].Value.Uint64()
	}
	_, baseHeld := read()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	var peakHeap, peakHeld uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			h, d := read()
			peakHeap, peakHeld = max(peakHeap, h), max(peakHeld, d)
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
	res, err := chainCall(t, deps, args)
	close(stop)
	<-done
	h, d := read()
	peakHeap, peakHeld = max(peakHeap, h), max(peakHeld, d)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	rise := uint64(0)
	if peakHeld > baseHeld {
		rise = peakHeld - baseHeld
	}
	return res, callPeak{heap: peakHeap, held: rise, alloc: after.TotalAlloc - before.TotalAlloc}
}

// The largest request the budget accepts, and the smallest it refuses, for the capital hulls whose
// buy plans cost the most, at ME 0 and at the default ME 10. Measured at the edge (cost 1.2M, policy
// buy, ME 0, max over 8 runs, 3 of them in a 256 MB cgroup; heap peak / held rise / allocated / time):
// Avatar x358 134 / 165 / 502 MB / 0.35 s, Keepstar x154 132 / 136 / 514 MB / 0.46 s, Bane x3175
// 168 / 182 / 462 MB / 0.36 s, Rhea x3472 177 / 178 / 477 MB / 0.38 s, Simurgh x4012 169 / 182 /
// 472 MB / 0.36 s; the default-ME rows are lower. At cost 1.5M a Rhea at ME 0 peaked at 216 MB heap,
// over edgeBound. The refused request (one run more) refuses before the planner runs.
func TestProductionChainBudgetEdge(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, item := range []string{"Avatar", "Keepstar", "Bane", "Rhea", "Simurgh"} {
		for _, me := range []int{0, -1} {
			edge := edgeRuns(t, item, me)
			require.Greater(t, edge, 1, item)
			res, p := measureCall(t, deps, edgeArgs(item, edge, me))
			_, ok := res.Data.(*ProductionChain)
			require.True(t, ok, "%s x%d me %d must be accepted: %s", item, edge, me, res.Text)
			t.Logf("%s x%d me %d: heap peak %d MB, held rise %d MB, allocated %d MB", item, edge, me, p.heap>>20, p.held>>20, p.alloc>>20)
			assert.Less(t, p.heap, uint64(edgeBound), "%s x%d me %d heap peak", item, edge, me)
			assert.Less(t, p.held, uint64(edgeBound), "%s x%d me %d held rise", item, edge, me)
			assert.Less(t, p.alloc, uint64(1<<30), "%s x%d me %d total alloc", item, edge, me)

			res, p = measureCall(t, deps, edgeArgs(item, edge+1, me))
			assert.Nil(t, res.Data, "%s x%d me %d must be refused", item, edge+1, me)
			assert.Contains(t, res.Text, "estimated cost", "%s x%d me %d", item, edge+1, me)
			assert.Less(t, p.alloc, uint64(100<<20), "%s x%d me %d refusal is cheap", item, edge+1, me)
		}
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
