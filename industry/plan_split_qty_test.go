package industry

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// reactChain makes the reaction product 1101 (200 a run) an input of Mini
// Product 1001: 3 units a run.
func reactChain(t *testing.T) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2001), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1101, "N": 3})
	})
}

func splitChainPlan(t *testing.T, qty int64, dec map[NodeKey]NodeDecision, snap Snapshots) *PlanResult {
	t.Helper()
	in := miniInput(Target{1002, qty})
	in.Decisions = dec
	r, err := Plan(chainPack(t), in, snap)
	require.NoError(t, err)
	return r
}

func splitReactPlan(t *testing.T, dec map[NodeKey]NodeDecision) *PlanResult {
	t.Helper()
	in := miniInput(Target{1001, 100})
	in.Decisions = dec
	r, err := Plan(reactChain(t), in, Snapshots{})
	require.NoError(t, err)
	return r
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

// A split of 0 is no split: the same plan, byte for byte, and no "bought".
func TestSplitZeroIsNone(t *testing.T) {
	none := splitChainPlan(t, 5, map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild}}, Snapshots{})
	zero := splitChainPlan(t, 5, map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild, BuyQuantity: 0}}, Snapshots{})
	require.Equal(t, asJSON(t, none), asJSON(t, zero))
	require.NotContains(t, asJSON(t, zero), `"bought"`)
	// The wire field is omitted at 0 and read when set.
	var in PlanInput
	require.NoError(t, json.Unmarshal([]byte(`{"decisions":{"1001:1":{"choice":"build","buyQuantity":4}}}`), &in))
	require.Equal(t, int64(4), in.Decisions[key1001].BuyQuantity)
	require.NotContains(t, asJSON(t, NodeDecision{Choice: ChoiceBuild}), "buyQuantity")
}

// A split at or above what is left buys the whole node: the buy list and the
// jobs of choice buy, the node a producer of 0 runs.
func TestSplitAtOrAboveLeftEqualsBuy(t *testing.T) {
	buy := splitChainPlan(t, 5, map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuy}}, Snapshots{})
	require.Equal(t, int64(10), buyOf(buy.BuyList, 1001))
	for _, b := range []int64{10, 11, 1_000_000} {
		r := splitChainPlan(t, 5, map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild, BuyQuantity: b}}, Snapshots{})
		require.Equal(t, asJSON(t, buy.BuyList), asJSON(t, r.BuyList), "split %d", b)
		require.Equal(t, asJSON(t, buy.Jobs), asJSON(t, r.Jobs), "split %d", b)
		n := nodeOf(t, r, 1001)
		require.Equal(t, int64(10), n.Bought, "split %d is clamped to what is left", b)
		require.Equal(t, int64(0), n.Runs)
		require.Equal(t, KindManufacturing, n.Kind)
	}
}

// A split below what is left builds ceil((left-b)/OutQty) runs; the children
// are demanded for those runs only, and the type buys b.
func TestSplitBelowLeftRuns(t *testing.T) {
	r := splitChainPlan(t, 5, map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild, BuyQuantity: 4}}, Snapshots{})
	n := nodeOf(t, r, 1001)
	require.Equal(t, int64(10), n.Demand)
	require.Equal(t, int64(4), n.Bought)
	require.Equal(t, int64(6), n.Runs)
	require.Equal(t, int64(0), n.Surplus)
	require.Equal(t, int64(4), buyOf(r.BuyList, 1001))
	// 6 runs x 173 for 1001, 5 x 50 for 1002 itself.
	require.Equal(t, int64(6*173+5*50), buyOf(r.BuyList, 3001))
	require.Contains(t, asJSON(t, n), `"bought":4`)
}

// The split comes off what the stock leaves, and merges with the node's
// other buys on one buy-list line.
func TestSplitCountsStockFirst(t *testing.T) {
	snap := Snapshots{Stock: map[int64]map[int32]int64{0: {1001: 3}}}
	in := miniInput(Target{1002, 5})
	in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild, BuyQuantity: 4}}
	in.StockPlaces = []int64{0}
	r, err := Plan(chainPack(t), in, snap)
	require.NoError(t, err)
	n := nodeOf(t, r, 1001)
	require.Equal(t, int64(3), n.Stock)
	require.Equal(t, int64(4), n.Bought)
	require.Equal(t, int64(3), n.Runs, "10 - 3 stock - 4 bought")
	require.Equal(t, int64(4), buyOf(r.BuyList, 1001))
}

// A reaction splits like a manufacturing node.
func TestSplitReaction(t *testing.T) {
	base := splitReactPlan(t, nil)
	require.Equal(t, int64(2), nodeOf(t, base, 1101).Runs)
	r := splitReactPlan(t, map[NodeKey]NodeDecision{{1101, 11}: {Choice: ChoiceBuild, BuyQuantity: 100}})
	n := nodeOf(t, r, 1101)
	require.Equal(t, int64(300), n.Demand)
	require.Equal(t, int64(100), n.Bought)
	require.Equal(t, int64(1), n.Runs)
	require.Equal(t, int64(100), buyOf(r.BuyList, 1101))
	require.Equal(t, int64(100), buyOf(r.BuyList, 3002), "one run, not two")
	require.Equal(t, int64(0), n.Surplus, "200 made for the 200 left")
}

// splitPrice plans the cheapest hand tree (1002 takes 2 x 1001) with 1001 at a
// flat unit price and a split of b units on 1001.
func splitPrice(t *testing.T, unit int64, b int64, mod ...func(*Snapshots, *PlanInput)) *PlanResult {
	t.Helper()
	return cheapPlan(t, PriceEntry{Unit: unit}, append([]func(*Snapshots, *PlanInput){func(_ *Snapshots, in *PlanInput) {
		if b > 0 {
			in.Decisions = map[NodeKey]NodeDecision{key1001: {BuyQuantity: b}}
		}
	}}, mod...)...)
}

// A split node's BuildCost is the priced b units plus the build of the rest,
// so it compares with BuyCost over the full left. At 80,000 a unit buying both
// (160,000) beats 80,000 + one built unit (about 182,500): cheapest buys the
// node whole. At 110,000 the split (about 212,500) beats buying both (220,000)
// and the node keeps its split.
func TestSplitUnderCheapestPicksTheCheaperPlan(t *testing.T) {
	cheap := splitPrice(t, 80_000, 1)
	require.Empty(t, jobsOf(cheap, 1001), "buying both is cheaper than the split")
	require.Equal(t, int64(2), buyOf(cheap.BuyList, 1001))
	require.Equal(t, int64(0), nodeOf(t, cheap, 1001).Bought)
	whole := splitPrice(t, 80_000, 0)
	require.Equal(t, asJSON(t, whole.BuyList), asJSON(t, cheap.BuyList), "the same plan as buying without a split")
	require.Equal(t, asJSON(t, whole.Jobs), asJSON(t, cheap.Jobs))
	// The bought leaf reports the build cost of the alternative cheapest
	// compared: 80,000 for the bought unit plus one built unit.
	require.Equal(t, ptr(int64(182_500)), nodeOf(t, cheap, 1001).BuildCost)
	require.Equal(t, ptr(int64(160_000)), nodeOf(t, cheap, 1001).BuyCost)

	dear := splitPrice(t, 110_000, 1)
	n := nodeOf(t, dear, 1001)
	require.Equal(t, int64(1), n.Bought)
	require.Equal(t, int64(1), n.Runs)
	require.Equal(t, int64(1), buyOf(dear.BuyList, 1001))
	require.Len(t, jobsOf(dear, 1001), 1)
	require.NotNil(t, n.BuildCost)
	require.NotNil(t, n.BuyCost)
	require.Equal(t, int64(220_000), *n.BuyCost)
	require.Less(t, *n.BuildCost, *n.BuyCost)
	require.Greater(t, *n.BuildCost, int64(110_000), "the b units are in BuildCost")
}

// Under the buy policy the node is bought whole, so the split changes no
// reported cost: not the node's, not the parent's, not the totals.
func TestSplitPolicyBuyCostsUnchanged(t *testing.T) {
	buy := func(_ *Snapshots, in *PlanInput) { in.DefaultPolicy = PolicyBuy }
	with := splitPrice(t, 80_000, 1, buy)
	without := splitPrice(t, 80_000, 0, buy)
	require.Equal(t, asJSON(t, without), asJSON(t, with))
	require.Equal(t, int64(2), buyOf(with.BuyList, 1001))
	require.Empty(t, warnCodes(with, "cheapest_unstable"))
}

// A pin or an assist buys the node whole and ignores the split, silently.
func TestSplitIgnoredWhenTheNodeIsBought(t *testing.T) {
	pin := func(b int64) func(*Snapshots, *PlanInput) {
		return func(_ *Snapshots, in *PlanInput) {
			in.DefaultPolicy = PolicyBuy
			in.Decisions = map[NodeKey]NodeDecision{key1001: {Pinned: true, DecidedBy: "assist", BuyQuantity: b}}
		}
	}
	r := splitPrice(t, 80_000, 0, pin(1))
	want := splitPrice(t, 80_000, 0, pin(0))
	require.Equal(t, asJSON(t, want), asJSON(t, r))
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	require.Empty(t, warnCodes(r, "input_not_used"))
}

// A parent's BuildCost counts the b units: 1002 takes 1001 at its chosen
// cost, and the split node's BuildCost carries the bought units.
func TestSplitParentBuildCostCountsTheBoughtUnits(t *testing.T) {
	whole := splitPrice(t, 110_000, 0)
	split := splitPrice(t, 110_000, 1)
	n0, n1 := nodeOf(t, whole, 1001), nodeOf(t, split, 1001)
	p0, p1 := nodeOf(t, whole, 1002), nodeOf(t, split, 1002)
	require.NotNil(t, p0.BuildCost)
	require.NotNil(t, p1.BuildCost)
	require.Equal(t, ptr(int64(205_001)), n0.BuildCost)
	require.Equal(t, ptr(int64(212_500)), n1.BuildCost, "110,000 for the bought unit + 102,500 for the built one")
	require.Equal(t, int64(7_499), *n1.BuildCost-*n0.BuildCost)
	require.Equal(t, *n1.BuildCost-*n0.BuildCost, *p1.BuildCost-*p0.BuildCost, "the parent takes the b units through its child")
}

// A blocked split node keeps no buy: the rollback restores nothing of the
// buy list, so the node buys only after its production succeeded.
func TestSplitBlockedNodeBuysNothing(t *testing.T) {
	in := miniInput(Target{1001, 1_000_000_000_000})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	in.Decisions = map[NodeKey]NodeDecision{key1001: {BuyQuantity: 5}}
	r, err := Plan(chainPack(t), in, Snapshots{})
	require.NoError(t, err)
	require.NotEmpty(t, warnCodes(r, "job_limit"))
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))
	require.Empty(t, r.BuyList)
	for _, n := range r.Nodes {
		require.Equal(t, int64(0), n.Bought)
	}
}

func TestSplitRefusals(t *testing.T) {
	cases := []struct {
		name string
		key  NodeKey
		dec  NodeDecision
	}{
		{"buy choice", key1001, NodeDecision{Choice: ChoiceBuy, BuyQuantity: 2}},
		{"stock choice", key1001, NodeDecision{Choice: ChoiceStock, BuyQuantity: 2}},
		{"negative", key1001, NodeDecision{Choice: ChoiceBuild, BuyQuantity: -1}},
		{"over maxQuantity", key1001, NodeDecision{Choice: ChoiceBuild, BuyQuantity: maxQuantity + 1}},
		{"raw material", NodeKey{3001, 1}, NodeDecision{Choice: ChoiceBuild, BuyQuantity: 2}},
		{"planetary key", NodeKey{1201, 0}, NodeDecision{Choice: ChoiceBuild, BuyQuantity: 2}},
		{"wrong activity", NodeKey{1001, 11}, NodeDecision{Choice: ChoiceBuild, BuyQuantity: 2}},
		{"unknown type", NodeKey{999999, 1}, NodeDecision{BuyQuantity: 2}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := miniInput(Target{1002, 5})
			in.Decisions = map[NodeKey]NodeDecision{c.key: c.dec}
			_, err := Plan(chainPack(t), in, Snapshots{})
			require.Error(t, err)
			require.True(t, errors.Is(err, ErrBadInput), "%v", err)
		})
	}
	// The largest value is accepted.
	in := miniInput(Target{1002, 5})
	in.Decisions = map[NodeKey]NodeDecision{key1001: {BuyQuantity: maxQuantity}}
	_, err := Plan(chainPack(t), in, Snapshots{})
	require.NoError(t, err)
}

// A price with a market ladder and a hub rest: the rest prices what the
// ladder lacks, and an info warning names the quantity.
func TestRestPricesTheShortfall(t *testing.T) {
	d := costPack(t, 100)
	hub := &PriceEntry{Unit: 120, Ladder: []PriceStep{{Price: 120, Qty: 1000, OrderID: 1}, {Price: 130, Qty: 5000, OrderID: 2}}}
	snap := Snapshots{Prices: map[int32]PriceEntry{
		3001: {Unit: 100, Ladder: []PriceStep{{Price: 100, Qty: 7500, OrderID: 9}}, Rest: hub}}}
	r, err := Plan(d, miniInput(Target{1001, 100}), snap)
	require.NoError(t, err)
	require.Equal(t, int64(10000), buyOf(r.BuyList, 3001))
	var cost int64
	for _, b := range r.BuyList {
		if b.TypeID == 3001 {
			require.NotNil(t, b.Cost)
			cost = *b.Cost
		}
	}
	require.Equal(t, int64(7500*100+1000*120+1500*130), cost)
	w := warnCodes(r, "price_rest_used")
	require.Len(t, w, 1)
	require.Equal(t, int32(3001), w[0].TypeID)
	require.Equal(t, SeverityInfo, w[0].Severity)
	require.Contains(t, w[0].Detail, "2500")
	require.Empty(t, warnCodes(r, "price_depth_short"))
}

// A ladder that covers the quantity never reads the rest; the plan is the
// plan of the entry without one.
func TestRestUnusedWhenTheLadderCovers(t *testing.T) {
	d := costPack(t, 100)
	ladder := []PriceStep{{Price: 100, Qty: 20000, OrderID: 9}}
	with := Snapshots{Prices: map[int32]PriceEntry{3001: {Unit: 100, Ladder: ladder,
		Rest: &PriceEntry{Unit: 500, Ladder: []PriceStep{{Price: 500, Qty: 1}}}}}}
	without := Snapshots{Prices: map[int32]PriceEntry{3001: {Unit: 100, Ladder: ladder}}}
	a, err := Plan(d, miniInput(Target{1001, 100}), with)
	require.NoError(t, err)
	b, err := Plan(d, miniInput(Target{1001, 100}), without)
	require.NoError(t, err)
	require.Equal(t, asJSON(t, b), asJSON(t, a))
	require.Empty(t, warnCodes(a, "price_rest_used"))
}

// A rest that is itself short prices its own remainder at its dearest order
// and warns price_depth_short too.
func TestRestShortToo(t *testing.T) {
	d := costPack(t, 100)
	snap := Snapshots{Prices: map[int32]PriceEntry{3001: {Unit: 100,
		Ladder: []PriceStep{{Price: 100, Qty: 9000, OrderID: 9}},
		Rest:   &PriceEntry{Unit: 120, Ladder: []PriceStep{{Price: 120, Qty: 400, OrderID: 1}, {Price: 125, Qty: 100, OrderID: 2}}}}}}
	r, err := Plan(d, miniInput(Target{1001, 100}), snap)
	require.NoError(t, err)
	var cost int64
	for _, b := range r.BuyList {
		if b.TypeID == 3001 {
			cost = *b.Cost
		}
	}
	// 9000 at 100; the 1000 left: 400 at 120, 100 at 125, 500 at 125.
	require.Equal(t, int64(9000*100+400*120+600*125), cost)
	require.Len(t, warnCodes(r, "price_rest_used"), 1)
	require.Len(t, warnCodes(r, "price_depth_short"), 1)
}

func TestRestRefusals(t *testing.T) {
	ladder := []PriceStep{{Price: 100, Qty: 10}}
	hub := &PriceEntry{Unit: 120, Ladder: []PriceStep{{Price: 120, Qty: 10}}}
	cases := map[string]PriceEntry{
		"nested rest":         {Unit: 100, Ladder: ladder, Rest: &PriceEntry{Unit: 120, Ladder: ladder, Rest: hub}},
		"rest without ladder": {Unit: 100, Rest: hub},
		"rest prices nothing": {Unit: 100, Ladder: ladder, Rest: &PriceEntry{}},
		"bad rest unit":       {Unit: 100, Ladder: ladder, Rest: &PriceEntry{Unit: -1}},
		"bad rest source":     {Unit: 100, Ladder: ladder, Rest: &PriceEntry{Unit: 1, Source: "moon"}},
		"bad rest step":       {Unit: 100, Ladder: ladder, Rest: &PriceEntry{Unit: 1, Ladder: []PriceStep{{Price: 0, Qty: 1}}}},
	}
	for name, e := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Plan(costPack(t, 100), miniInput(Target{1001, 1}), Snapshots{Prices: map[int32]PriceEntry{3001: e}})
			require.Error(t, err)
			require.True(t, errors.Is(err, ErrBadInput), "%v", err)
		})
	}
	var e PriceEntry
	require.NoError(t, json.Unmarshal([]byte(`{"unit":1,"ladder":[{"price":1,"qty":1}],"rest":{"unit":2}}`), &e))
	require.Equal(t, int64(2), e.Rest.Unit)
	require.NotContains(t, asJSON(t, PriceEntry{Unit: 1}), "rest")
}

// A rest with no ladder is priced at one unit price: it warns, like an outer
// entry with no ladder does.
func TestRestWithoutLadderWarnsTopOfBook(t *testing.T) {
	snap := Snapshots{Prices: map[int32]PriceEntry{
		3001: {Unit: 100, Ladder: []PriceStep{{Price: 100, Qty: 7500, OrderID: 9}}, Rest: &PriceEntry{Unit: 120}}}}
	r, err := Plan(costPack(t, 100), miniInput(Target{1001, 100}), snap)
	require.NoError(t, err)
	require.NotEmpty(t, warnCodes(r, "price_rest_used"))
	require.NotEmpty(t, warnCodes(r, "price_top_of_book"))
}

// Track copies a price entry; a rest must not be shared with the caller's.
func TestRestIsCopiedDeep(t *testing.T) {
	in := map[int32]PriceEntry{3001: {Unit: 1, Ladder: []PriceStep{{Price: 1, Qty: 1}},
		Rest: &PriceEntry{Unit: 2, Ladder: []PriceStep{{Price: 2, Qty: 2}}}}}
	out := copyPrices(in)
	out[3001].Rest.Ladder[0].Qty = 99
	out[3001].Rest.Unit = 77
	require.Equal(t, int64(2), in[3001].Rest.Ladder[0].Qty)
	require.Equal(t, int64(2), in[3001].Rest.Unit)
}

// goldenPlan compares the JSON of a plan with testdata/goldens/shapes/<name>;
// -update rewrites it.
func goldenPlan(t *testing.T, name string, r *PlanResult) {
	t.Helper()
	got, err := json.MarshalIndent(r, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')
	path := filepath.Join("testdata/goldens/shapes", name)
	// The -update flag belongs to the external shapes test.
	if f := flag.Lookup("update"); f != nil && f.Value.String() == "true" {
		require.NoError(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing %s: run with -update", path)
	require.Equal(t, string(want), string(got), "%s changed", name)
}

// The reaction split of TestSplitReaction as a frozen plan: 100 of the 300
// reaction units bought, one run built.
func TestSplitReactionGolden(t *testing.T) {
	r := splitReactPlan(t, map[NodeKey]NodeDecision{{1101, 11}: {Choice: ChoiceBuild, BuyQuantity: 100}})
	goldenPlan(t, "split_reaction.json", r)
}

// The rest case of TestRestPricesTheShortfall as a frozen plan.
func TestRestGolden(t *testing.T) {
	d := costPack(t, 100)
	hub := &PriceEntry{Unit: 120, Ladder: []PriceStep{{Price: 120, Qty: 1000, OrderID: 1}, {Price: 130, Qty: 5000, OrderID: 2}}}
	snap := Snapshots{Prices: map[int32]PriceEntry{
		3001: {Unit: 100, Ladder: []PriceStep{{Price: 100, Qty: 7500, OrderID: 9}}, Rest: hub}}}
	r, err := Plan(d, miniInput(Target{1001, 100}), snap)
	require.NoError(t, err)
	goldenPlan(t, "rest.json", r)
}
