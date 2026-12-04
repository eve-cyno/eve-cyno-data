package industry

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// The two-pass cheapest decision (I7, ASK 8 and ruling 8), on the hand tree of
// TestNodeCostHand: one 1002 from 50 x 3001, 3 x 57442 and 2 x 1001; each
// 1001 from 100 x 3001. Pass 1 builds 1001; its buildCost is 205,001 for the
// 2 units (185,000 fees + 20,001 of 3001), 102,500.5 a unit. Its buyCost
// is the 2 units priced on 1001's ladder. The node buys only when buyCost <
// buildCost.
//
// The rule this replaced (cheapestBuys) compared one run at the top of book,
// materials only: 100 x 3001 at 1.00 ISK = 10,000 against 1001's best price.

// cheapPlan plans the hand tree under cheapest with 1001 priced as given.
func cheapPlan(t *testing.T, p1001 PriceEntry, mod ...func(*Snapshots, *PlanInput)) *PlanResult {
	t.Helper()
	snap := costTreeSnap()
	snap.Prices[1001] = p1001
	in := miniInput(Target{1002, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.DefaultPolicy = PolicyCheapest
	for _, m := range mod {
		m(&snap, &in)
	}
	d := costPack(t, 100, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 2.0})
	})
	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	return r
}

func requireClean(t *testing.T, r *PlanResult) {
	t.Helper()
	require.Empty(t, warnCodes(r, "price_missing"))
	require.Empty(t, warnCodes(r, "cheapest_unstable"))
	require.Empty(t, warnCodes(r, "cheapest_price_only"), "the code is retired")
	require.False(t, r.Totals.Incomplete)
}

// (a) Depth flips buy to build: the top of book (90.00 ISK) is below 1001's
// build cost a unit and below the old rule's 100.00, so the old rule bought.
// The second unit walks the ladder to 3,000.00 ISK: buyCost 9,000 + 300,000 =
// 309,000 > 205,001, so the node builds.
func TestCheapestDepthBuilds(t *testing.T) {
	r := cheapPlan(t, PriceEntry{Source: "depth", Ladder: []PriceStep{{Price: 9_000, Qty: 1, OrderID: 1}, {Price: 300_000, Qty: 10, OrderID: 2}}})
	require.Len(t, jobsOf(r, 1001), 1)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))
	n := nodeOf(t, r, 1001)
	require.Equal(t, KindManufacturing, n.Kind)
	require.Equal(t, ptr(int64(205_001)), n.BuildCost)
	require.Equal(t, ptr(int64(309_000)), n.BuyCost)
	// 1002 takes 1001 at its chosen (build) cost, as in TestNodeCostHand.
	require.Equal(t, ptr(int64(647_776)), nodeOf(t, r, 1002).BuildCost)
	requireClean(t, r)
}

// (b) The opposite flip: at 500.00 ISK a unit the old rule (100.00 of
// materials) built; with the fees in, buying 2 for 100,000 is below 205,001,
// so the node buys. Pass 2 makes 1001 a leaf: 3001's need drops to 50 (5,000)
// and 1002's buildCost is 435,675 + 5,000 + 2,100 + 100,000 = 542,775. The
// bought leaf keeps its pass-1 buildCost a unit times its pass-2 need:
// HalfUp(205,001 x 2 / 2) = 205,001.
func TestCheapestFeesBuy(t *testing.T) {
	r := cheapPlan(t, PriceEntry{Unit: 50_000})
	require.Empty(t, jobsOf(r, 1001))
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	n := nodeOf(t, r, 1001)
	require.Equal(t, KindLeaf, n.Kind)
	require.Equal(t, ptr(int64(100_000)), n.BuyCost)
	require.Equal(t, ptr(int64(205_001)), n.BuildCost)
	require.Equal(t, ptr(int64(5_000)), nodeOf(t, r, 3001).BuyCost)
	require.Equal(t, int64(435_675), onlyFee(t, r, 1002).Total)
	require.Equal(t, ptr(int64(542_775)), nodeOf(t, r, 1002).BuildCost)
	requireClean(t, r)
}

// (c) A tie builds: 102,500 + 102,501 = 205,001 = buildCost.
func TestCheapestTieBuilds(t *testing.T) {
	r := cheapPlan(t, PriceEntry{Source: "depth", Ladder: []PriceStep{{Price: 102_500, Qty: 1, OrderID: 1}, {Price: 102_501, Qty: 1, OrderID: 2}}})
	require.Len(t, jobsOf(r, 1001), 1)
	n := nodeOf(t, r, 1001)
	require.Equal(t, ptr(int64(205_001)), n.BuildCost)
	require.Equal(t, ptr(int64(205_001)), n.BuyCost)
	requireClean(t, r)

	// One hundredth less and it buys.
	r = cheapPlan(t, PriceEntry{Source: "depth", Ladder: []PriceStep{{Price: 102_500, Qty: 2, OrderID: 1}}})
	require.Empty(t, jobsOf(r, 1001))
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	requireClean(t, r)
}

// Nothing to compare: without a price for 1001 it builds; without a build cost
// (no fee snapshots) it buys. Either way the blocking price_missing says the
// plan may not be the cheapest one.
func TestCheapestMissingValue(t *testing.T) {
	r := cheapPlan(t, PriceEntry{}, func(s *Snapshots, _ *PlanInput) { delete(s.Prices, 1001) })
	require.Len(t, jobsOf(r, 1001), 1)
	require.Nil(t, nodeOf(t, r, 1001).BuyCost)
	ws := warnCodes(r, "price_missing")
	require.Len(t, ws, 1)
	require.Equal(t, int32(1001), ws[0].TypeID)
	require.Contains(t, ws[0].Detail, "built")
	require.True(t, r.Totals.Incomplete)

	// 170.00 ISK: the old rule built (17,000 > 10,000 of materials).
	r = cheapPlan(t, PriceEntry{Unit: 17_000}, func(s *Snapshots, _ *PlanInput) {
		s.AdjustedPrices, s.Indices = nil, nil
	})
	require.Empty(t, jobsOf(r, 1001))
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	n := nodeOf(t, r, 1001)
	require.Nil(t, n.BuildCost)
	require.Equal(t, ptr(int64(34_000)), n.BuyCost)
	ws = warnCodes(r, "price_missing")
	require.Len(t, ws, 1)
	require.Equal(t, int32(1001), ws[0].TypeID)
	require.Contains(t, ws[0].Detail, "bought")
	require.Equal(t, SeverityBlocking, ws[0].Severity)
	require.True(t, r.Totals.Incomplete)

	// A decision settles the node: no comparison, no warning.
	r = cheapPlan(t, PriceEntry{}, func(s *Snapshots, in *PlanInput) {
		delete(s.Prices, 1001)
		in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild}}
	})
	require.Empty(t, warnCodes(r, "price_missing"))
}

// blockedInputPlan plans the hand tree with each 1001 taking 20,000,000 x
// 1101 (a reaction of 200 a run). A split of one run a job gives 1101 200,000
// jobs, past maxJobsPerNode: 1101 is blocked with job_limit in both passes.
func blockedInputPlan(t *testing.T, policy Policy) *PlanResult {
	t.Helper()
	snap := costTreeSnap()
	snap.AdjustedPrices[1101] = 100
	in := miniInput(Target{1002, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.Reactions = Facility{Security: "low", SystemID: costSystem}
	in.DefaultPolicy = policy
	in.Splits = map[NodeKey]SplitPolicy{{1101, 11}: {MaxRuns: 1}}
	d := costPack(t, 100, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 2.0})
		a1 := activityOf(blueprintOf(tree, 2001), 1)
		a1["Mats"] = append(a1["Mats"].([]any), map[string]any{"Type": 1101.0, "N": 20_000_000.0})
	})
	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	return r
}

// A buildCost that is nil because an input is blocked is not a missing price:
// cheapest builds 1001 (priced at 340.00 ISK), so the plan reports 1101's
// job_limit as the build policy does, with no price_missing for 1001, none for
// the blocked 1101 (it has nothing to compare) and no input_not_used for the
// split of a 1101 a bought 1001 would cut out.
func TestCheapestKeepsBlockCause(t *testing.T) {
	r := blockedInputPlan(t, PolicyCheapest)
	requireBlocked(t, r, "job_limit", 1101)
	require.Len(t, jobsOf(r, 1001), 1)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))
	require.Empty(t, warnCodes(r, "price_missing"))
	require.Empty(t, warnCodes(r, "input_not_used"))

	b := blockedInputPlan(t, PolicyBuild)
	ra, err := json.Marshal(r)
	require.NoError(t, err)
	rb, err := json.Marshal(b)
	require.NoError(t, err)
	require.JSONEq(t, string(rb), string(ra), "cheapest equals build when the only build cost is blocked")
}

// A node with nothing to buy or build (stock meets its demand) needs no price:
// cheapest compares nothing and warns nothing.
func TestCheapestZeroNeedNoPriceMissing(t *testing.T) {
	r := cheapPlan(t, PriceEntry{}, func(s *Snapshots, in *PlanInput) {
		delete(s.Prices, 1001)
		s.Stock = map[int64]map[int32]int64{60003760: {1001: 2}}
		in.StockPlaces = []int64{60003760}
	})
	n := nodeOf(t, r, 1001)
	require.Equal(t, int64(2), n.Stock)
	require.Empty(t, jobsOf(r, 1001))
	require.Empty(t, warnCodes(r, "price_missing"))
}

// sharedPlan adds a second consumer of 1001: the reaction 1101 takes 10 x
// 1001 a run and 1002 takes one 1101. A decision buys 1101, so pass 1 (which
// builds it) sees a need of 12 x 1001 and pass 2 one of 2.
func sharedPlan(t *testing.T, p1001 PriceEntry, d1101 Choice) *PlanResult {
	t.Helper()
	snap := costTreeSnap()
	snap.Prices[1001] = p1001
	snap.Prices[1101] = PriceEntry{Unit: 100}
	snap.AdjustedPrices[1101] = 100
	in := miniInput(Target{1002, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.DefaultPolicy = PolicyCheapest
	in.Decisions = map[NodeKey]NodeDecision{{1101, 11}: {Choice: d1101}}
	d := costPack(t, 100, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any),
			map[string]any{"Type": 1001.0, "N": 2.0}, map[string]any{"Type": 1101.0, "N": 1.0})
		ra := activityOf(blueprintOf(tree, 2101), 11)
		ra["Mats"] = append(ra["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 10.0})
	})
	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	return r
}

// cheapest_unstable: at a need of 12 the ladder (2 at 500.00 ISK, then
// 10,000.00) makes buying dear, so pass 1 builds 1001. Pass 2 needs only 2,
// which would buy (100,000 against a build of 2 runs); the plan keeps the
// pass-1 choice (no third pass) and warns.
func TestCheapestUnstableWarns(t *testing.T) {
	ladder := PriceEntry{Source: "depth", Ladder: []PriceStep{{Price: 50_000, Qty: 2, OrderID: 1}, {Price: 1_000_000, Qty: 100, OrderID: 2}}}
	r := sharedPlan(t, ladder, ChoiceBuy)
	require.Len(t, jobsOf(r, 1001), 1, "pass 2 keeps the pass-1 choice")
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))
	n := nodeOf(t, r, 1001)
	require.Equal(t, int64(2), n.Demand)
	require.Equal(t, ptr(int64(100_000)), n.BuyCost)
	require.Greater(t, *n.BuildCost, *n.BuyCost)
	ws := warnCodes(r, "cheapest_unstable")
	require.Len(t, ws, 1)
	require.Equal(t, int32(1001), ws[0].TypeID)
	require.Equal(t, SeverityWarn, ws[0].Severity)
	require.Contains(t, ws[0].Detail, "buy")
	require.Empty(t, warnCodes(r, "price_missing"))
	require.False(t, r.Totals.Incomplete, "the warning is not blocking")
}

// A leaf bought in pass 1 at a need of 12 reports its pass-1 buildCost a
// unit times its pass-2 need, rounded half up once: HalfUp(B1 x 2 / 12),
// where B1 is 1001's buildCost at a need of 12 (1101 built).
func TestCheapestBoughtLeafBuildCostScales(t *testing.T) {
	dear := PriceEntry{Unit: 100_000_000}
	built := sharedPlan(t, dear, ChoiceBuild)
	n := nodeOf(t, built, 1001)
	require.Equal(t, int64(12), n.Demand)
	require.Equal(t, KindManufacturing, n.Kind)
	b1 := *n.BuildCost

	r := sharedPlan(t, PriceEntry{Unit: 1_000}, ChoiceBuy)
	n = nodeOf(t, r, 1001)
	require.Equal(t, KindLeaf, n.Kind)
	require.Equal(t, int64(2), n.Demand)
	require.Equal(t, ptr(int64(2_000)), n.BuyCost)
	want := (b1*2*2 + 12) / 24
	require.Equal(t, ptr(want), n.BuildCost)
	require.Empty(t, warnCodes(r, "cheapest_unstable"))
}

// (d) Two runs give the same bytes.
func TestCheapestDeterministic(t *testing.T) {
	ladder := PriceEntry{Source: "depth", Ladder: []PriceStep{{Price: 50_000, Qty: 2, OrderID: 1}, {Price: 1_000_000, Qty: 100, OrderID: 2}}}
	for _, f := range []func() *PlanResult{
		func() *PlanResult { return sharedPlan(t, ladder, ChoiceBuy) },
		func() *PlanResult { return sharedPlan(t, PriceEntry{Unit: 1_000}, ChoiceBuy) },
		func() *PlanResult { return cheapPlan(t, PriceEntry{Unit: 50_000}) },
	} {
		a, err := json.Marshal(f())
		require.NoError(t, err)
		b, err := json.Marshal(f())
		require.NoError(t, err)
		require.Equal(t, string(a), string(b))
	}
}

// Under the buy policy pass 1 still builds the bought nodes, so a bought
// intermediate shows what building it would cost.
func TestBuyPolicyReportsBuildCost(t *testing.T) {
	r := cheapPlan(t, PriceEntry{Unit: 17_000}, func(_ *Snapshots, in *PlanInput) { in.DefaultPolicy = PolicyBuy })
	n := nodeOf(t, r, 1001)
	require.Equal(t, KindLeaf, n.Kind)
	require.Equal(t, ptr(int64(205_001)), n.BuildCost)
	require.Equal(t, ptr(int64(34_000)), n.BuyCost)
	requireClean(t, r)
}

// Pass 1 prices a consumer with each input at the cost that input chose. Each
// 1001 here also takes one 1101 (a reaction of 100 x 3002 + 5 x 3003 at
// 10,000.00 ISK each, so building 1101 costs over a billion hundredths);
// 1101 buys at 1.00 ISK. Bought, it adds 200 to 1001's buildCost, which stays
// near 205,000 and below buying 1001 (300,000): 1001 is built. Were 1101 taken
// at its buildCost, 1001 would buy. 1101 is bought by a decision, then by the
// cheapest rule itself.
func TestCheapestConsumerTakesChosenCost(t *testing.T) {
	for _, dec := range []Choice{ChoiceBuy, ""} {
		snap := costTreeSnap()
		snap.Prices[1001] = PriceEntry{Unit: 150_000}
		snap.Prices[1101] = PriceEntry{Unit: 100}
		snap.Prices[3002] = PriceEntry{Unit: 1_000_000}
		snap.Prices[3003] = PriceEntry{Unit: 1_000_000}
		for _, ty := range []int32{1101, 3002, 3003} {
			snap.AdjustedPrices[ty] = 100
		}
		snap.Indices[costSystem][11] = 500
		in := miniInput(Target{1002, 1})
		in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
		in.Reactions = Facility{Security: "low", SystemID: costSystem}
		in.DefaultPolicy = PolicyCheapest
		if dec != "" {
			in.Decisions = map[NodeKey]NodeDecision{{1101, 11}: {Choice: dec}}
		}
		d := costPack(t, 100, func(tree map[string]any) {
			act := activityOf(blueprintOf(tree, 2002), 1)
			act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 2.0})
			a1 := activityOf(blueprintOf(tree, 2001), 1)
			a1["Mats"] = append(a1["Mats"].([]any), map[string]any{"Type": 1101.0, "N": 1.0})
		})
		r, err := Plan(d, in, snap)
		require.NoError(t, err)
		require.Equal(t, int64(2), buyOf(r.BuyList, 1101), "decision %q", dec)
		require.Len(t, jobsOf(r, 1001), 1, "decision %q", dec)
		require.Equal(t, int64(-1), buyOf(r.BuyList, 1001), "decision %q", dec)
		n := nodeOf(t, r, 1001)
		require.Less(t, *n.BuildCost, *n.BuyCost, "decision %q", dec)
	}
}

// cheapest_unstable compares a bought leaf exactly: buy2 x left1 < B1 x left2,
// not against its rounded pass-2 buildCost. Pass 1 bought 4 units at 5 each
// (20) against a buildCost of 21; pass 2 needs 1 at 5. The rounded buildCost
// HalfUp(21 / 4) = 5 would read as a tie (build) and warn; exactly 5 x 4 = 20
// < 21 x 1, so buying stays cheaper and nothing warns. At 19 it would flip.
func TestCheapestUnstableExact(t *testing.T) {
	for _, tc := range []struct {
		b1   int64
		warn bool
	}{{21, false}, {19, true}} {
		k := key1001
		p := &planner{
			g:       &Graph{Nodes: []GraphNode{{Kind: KindLeaf, TypeID: 1001, Rebuild: &k}}},
			res:     &PlanResult{Nodes: []PlanNode{{Kind: KindLeaf, TypeID: 1001, BuyCost: ptr(int64(5)), BuildCost: ptr(int64(5))}}},
			warns:   warnSet{},
			left:    []int64{1},
			blocked: []bool{false},
			dc: &decider{pass: 2, fixed: map[NodeKey]pick{k: {buy: true}},
				prior: map[NodeKey]priorCost{k: {build: ptr(tc.b1), left: 4}}},
		}
		p.unstable()
		got := 0
		for _, w := range p.warns.sorted() {
			if w.Code == "cheapest_unstable" {
				got++
			}
		}
		require.Equal(t, tc.warn, got == 1, "B1 %d", tc.b1)
	}
}

// Pass 1 needs only the jobs and the node costs: it plans no research, links
// no jobs and runs no schedule. The full plan does all three.
func TestCheapestPassOneIsLight(t *testing.T) {
	snap := costTreeSnap()
	in := miniInput(Target{1002, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.DefaultPolicy = PolicyCheapest
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 4, FromLevel: 0, ToLevel: 1}}
	d := costPack(t, 100, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 2.0})
	})
	targets, err := mergeTargets(in.Targets)
	require.NoError(t, err)
	dcd := newDecider(in, targets)
	dcd.pass = 1
	p, err := runPass(d, in, snap, targets, nil, dcd)
	require.NoError(t, err)
	require.Equal(t, ptr(int64(205_001)), nodeOf(t, p.res, 1001).BuildCost)
	require.Nil(t, p.ready, "no job links")
	require.Nil(t, p.res.CriticalPath, "no schedule")
	require.Len(t, p.res.Nodes, len(p.g.Nodes), "no research node")

	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	require.NotNil(t, r.CriticalPath)
	require.Len(t, jobsOf(r, 2001), 1, "the research job")
}
