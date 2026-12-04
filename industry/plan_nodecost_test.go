package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T { return &v }

// costTree is the 2-level hand tree: one 1002 from 50 x 3001, 3 x 57442 and
// 2 x 1001; each 1001 from 100 x 3001. The facility is an NPC station in the
// cost system, so no structure or rig bonus moves a quantity or a fee.
func costTree(t *testing.T, snap Snapshots) *PlanResult {
	t.Helper()
	in := miniInput(Target{1002, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	d := costPack(t, 100, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 2.0})
	})
	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	return r
}

func costTreeSnap() Snapshots {
	return Snapshots{
		AdjustedPrices: map[int32]int64{3001: 10_000, 57442: 70_000, 1001: 2_000_000},
		Indices:        map[int64]map[int8]int64{costSystem: {1: 500}},
		Prices: map[int32]PriceEntry{
			// 249 at 1.00 ISK, then 1.01 ISK: the 250 units cost
			// 249 x 100 + 1 x 101 = 25,001.
			3001:  {Source: "depth", Ladder: []PriceStep{{Price: 100, Qty: 249, OrderID: 1}, {Price: 101, Qty: 10, OrderID: 2}}},
			57442: {Unit: 700},
			1001:  {Unit: 17_000},
			1002:  {Unit: 900_000},
		},
	}
}

// Hand golden of buildCost and buyCost (hundredths of ISK).
//
// Fees: an NPC station, so rate = index + npc tax + SCC = 0.05 + 0.0025 +
// 0.04 = 0.0925 of the EIV.
//
//	1001: 2 runs, EIV 2 x 100 x 10,000 = 2,000,000; fee 185,000.
//	1002: 1 run, EIV 50 x 10,000 + 3 x 70,000 + 2 x 2,000,000 = 4,710,000;
//	      fee 4,710,000 x 0.0925 = 435,675.
//
// buyCost is the node's net need priced on its ladder:
//
//	3001:  250 units (200 for 1001, 50 for 1002) = 25,001.
//	57442: 3 x 700 = 2,100.
//	1001:  2 x 17,000 = 34,000.
//	1002:  1 x 900,000 = 900,000.
//
// buildCost is the fees plus each input at the child's chosen cost times the
// share of the child's demand the node takes, rounded half up:
//
//	1001: 185,000 + HalfUp(25,001 x 200 / 250 = 20,000.8) 20,001 = 205,001.
//	1002: 435,675 + HalfUp(25,001 x 50 / 250 = 5,000.2) 5,000
//	      + 2,100 x 3 / 3 + 205,001 x 2 / 2 = 647,776.
//
// A leaf has no buildCost.
func TestNodeCostHand(t *testing.T) {
	r := costTree(t, costTreeSnap())
	require.Equal(t, int64(185_000), onlyFee(t, r, 1001).Total)
	require.Equal(t, int64(435_675), onlyFee(t, r, 1002).Total)

	want := map[int32][2]*int64{ // type -> buildCost, buyCost
		3001:  {nil, ptr(int64(25_001))},
		57442: {nil, ptr(int64(2_100))},
		1001:  {ptr(int64(205_001)), ptr(int64(34_000))},
		1002:  {ptr(int64(647_776)), ptr(int64(900_000))},
	}
	for typ, w := range want {
		n := nodeOf(t, r, typ)
		require.Equal(t, w[0], n.BuildCost, "buildCost of %d", typ)
		require.Equal(t, w[1], n.BuyCost, "buyCost of %d", typ)
	}
	require.False(t, r.Totals.Incomplete)
	// The node values do not change the plan's totals.
	require.Equal(t, int64(25_001+2_100), r.Totals.Cost.Buy)
	require.Equal(t, int64(185_000+435_675), r.Totals.Cost.Fees)
}

// buyCost prices the net need: stock of 1 of the 2 x 1001 leaves 1 to buy.
func TestNodeCostBuyNetsStock(t *testing.T) {
	snap := costTreeSnap()
	snap.Stock = map[int64]map[int32]int64{60003760: {1001: 1}}
	in := miniInput(Target{1002, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.StockPlaces = []int64{60003760}
	d := costPack(t, 100, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 2.0})
	})
	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	n := nodeOf(t, r, 1001)
	require.Equal(t, int64(1), n.Stock)
	require.Equal(t, ptr(int64(17_000)), n.BuyCost)
}

// A missing price or fee leaves the values that need it nil: without a price
// for 3001 its buyCost and every buildCost above it are nil; without the fee
// snapshots no built node has a buildCost.
func TestNodeCostNilWhenMissing(t *testing.T) {
	snap := costTreeSnap()
	delete(snap.Prices, 3001)
	r := costTree(t, snap)
	require.Nil(t, nodeOf(t, r, 3001).BuyCost)
	require.Nil(t, nodeOf(t, r, 1001).BuildCost)
	require.Nil(t, nodeOf(t, r, 1002).BuildCost)
	require.Equal(t, ptr(int64(34_000)), nodeOf(t, r, 1001).BuyCost)

	snap = costTreeSnap()
	snap.AdjustedPrices, snap.Indices = nil, nil
	r = costTree(t, snap)
	require.Nil(t, nodeOf(t, r, 1001).BuildCost)
	require.Nil(t, nodeOf(t, r, 1002).BuildCost)
	require.Equal(t, ptr(int64(25_001)), nodeOf(t, r, 3001).BuyCost)

	// No snapshots at all: no values.
	r = costTree(t, Snapshots{})
	for _, n := range r.Nodes {
		require.Nil(t, n.BuildCost)
		require.Nil(t, n.BuyCost)
	}
}

// A node without a ladder, or with a ladder short of its need, still gets its
// buyCost, but price_top_of_book and price_depth_short warn only for a node
// the plan buys (as in 1.0): here 57442 alone. 1001 (one order for its need of
// 2) and the target 1002 are built.
func TestNodeCostPriceWarnsOnlyBought(t *testing.T) {
	snap := costTreeSnap()
	snap.Prices[1001] = PriceEntry{Source: "depth", Ladder: []PriceStep{{Price: 17_000, Qty: 1, OrderID: 1}}}
	r := costTree(t, snap)
	require.Equal(t, ptr(int64(34_000)), nodeOf(t, r, 1001).BuyCost)
	require.Equal(t, ptr(int64(900_000)), nodeOf(t, r, 1002).BuyCost)
	warned := func(r *PlanResult, code string) map[int32]bool {
		out := map[int32]bool{}
		for _, w := range warnCodes(r, code) {
			out[w.TypeID] = true
		}
		return out
	}
	require.Equal(t, map[int32]bool{57442: true}, warned(r, "price_top_of_book"))
	require.Empty(t, warned(r, "price_depth_short"))

	// Bought, 1001 warns: cheapest buys it at 500.00 ISK a unit.
	r = cheapPlan(t, PriceEntry{Unit: 50_000})
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	require.Equal(t, map[int32]bool{57442: true, 1001: true}, warned(r, "price_top_of_book"))
}
