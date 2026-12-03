package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// costSystem is the solar system id of the cost tests' facilities.
const costSystem = 30000142

// costPack is the mini pack with the cost data the fee pass reads: the
// Raitaru-like structure 6001 gets a manufacturing cost bonus of 0.97
// (attribute 2601), and the fee constants the mini pack lacks are added. When
// mats is not 0, 1001's recipe (blueprint 2001) becomes mats x 3001.
func costPack(t *testing.T, mats int) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		if mats != 0 {
			act := activityOf(blueprintOf(tree, 2001), 1)
			act["Mats"] = []any{map[string]any{"Type": 3001.0, "N": float64(mats)}}
		}
		// ME research (activity 4) for the research fee.
		bp := blueprintOf(tree, 2001)
		bp["Acts"] = append(bp["Acts"].([]any), map[string]any{
			"ID": 4.0, "Time": 4200.0, "Mats": []any{}, "Prods": []any{}, "ProbE4": 0.0})
		tree["ModSources"] = append(tree["ModSources"].([]any), map[string]any{
			"Type": 6001.0, "Activity": 1.0, "Kind": "cost", "StructAttr": 2601.0, "Filter": 0.0})
		tree["Attrs"] = append(tree["Attrs"].([]any), map[string]any{"Type": 6001.0, "Attr": 2601.0, "E4": 9700.0})
		for _, f := range []struct {
			key string
			e4  float64
			src string
		}{{"npc_tax", 25, "test"}, {"alpha_tax", 25, "test"}, {"structure_tax_cap", 1000, "test"},
			{"copy_base", 200, "UNVERIFIED test"}, {"invention_base", 200, "UNVERIFIED test"},
			{"research_base", 200, "UNVERIFIED test"}} {
			tree["Fees"] = append(tree["Fees"].([]any), map[string]any{
				"Key": f.key, "E4": f.e4, "Patch": "test", "Source": f.src})
		}
	})
}

// raitaru is the structure facility of the fee goldens.
func raitaru(taxE4 int64) Facility {
	return Facility{StructureTypeID: 6001, Security: "high", SystemID: costSystem, TaxE4: taxE4}
}

// feeSnap prices 3001 at an adjusted 10,000.00 ISK and sets the
// manufacturing index of the system to 5 % (500).
func feeSnap() Snapshots {
	return Snapshots{AdjustedPrices: map[int32]int64{3001: 1_000_000},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500}}}
}

func feePlan(t *testing.T, fac Facility, alpha bool) *PlanResult {
	t.Helper()
	in := miniInput(Target{1001, 1})
	in.Manufacturing = fac
	in.Alpha = alpha
	r, err := Plan(costPack(t, 100), in, feeSnap())
	require.NoError(t, err)
	return r
}

func onlyFee(t *testing.T, r *PlanResult, typ int32) PlanJobFee {
	t.Helper()
	js := jobsOf(r, typ)
	require.Len(t, js, 1)
	require.NotNil(t, js[0].Fee)
	return *js[0].Fee
}

// Hand golden: one run of 100 x 3001 at an adjusted 10,000.00 ISK (1e6
// hundredths) is an EIV of 1,000,000.00 ISK, 1e8 hundredths.
//
// Fee = EIV x (index x structure x rigs + tax + SCC)
//
//	= 1e8 x (0.05 x 0.97 x 1 + 0 + 0.04)
//	= 1e8 x 0.0485 + 1e8 x 0.04 = 4,850,000 + 4,000,000 = 8,850,000.
//
// The EIV counts the base 100 units, not the 99 the job takes (structure
// material 0.99): ME and structure bonuses do not apply.
func TestFeeOmega(t *testing.T) {
	r := feePlan(t, raitaru(0), false)
	f := onlyFee(t, r, 1001)
	require.Equal(t, PlanJobFee{EIV: 100_000_000, Index: 500, StructureCost: 9700, RigCost: 10000,
		Tax: 0, SCC: 400, Alpha: 0, Total: 8_850_000}, f)
	require.Equal(t, int64(99), qtyOf(jobsOf(r, 1001)[0].Inputs, 3001), "the job itself takes 99")
	require.NotNil(t, r.Totals.Cost)
	require.Equal(t, int64(8_850_000), r.Totals.Cost.Fees)
	require.Equal(t, int64(8_850_000), r.Totals.Cost.Total)
	require.False(t, r.Totals.Incomplete)
	require.Empty(t, warnCodes(r, "fee_rule_unverified"))
}

// Alpha adds 0.25 %: 8,850,000 + 1e8 x 0.0025 = 8,850,000 + 250,000 =
// 9,100,000.
func TestFeeAlpha(t *testing.T) {
	f := onlyFee(t, feePlan(t, raitaru(0), true), 1001)
	require.Equal(t, int64(25), f.Alpha)
	require.Equal(t, int64(9_100_000), f.Total)
}

// A structure's tax is capped at 10 %: 15 % counts as 10 %, so the fee is
// 8,850,000 + 1e8 x 0.10 = 18,850,000 and the plan warns tax_capped. 9 % is
// under the cap: 8,850,000 + 9,000,000 = 17,850,000. An NPC station (no
// structure) pays the NPC tax 0.25 % whatever TaxE4 says, at structure and
// rig factor 1: 1e8 x (0.05 + 0.0025 + 0.04) = 9,250,000.
func TestFeeStructureTaxCap(t *testing.T) {
	r := feePlan(t, raitaru(1500), false)
	f := onlyFee(t, r, 1001)
	require.Equal(t, int64(1000), f.Tax)
	require.Equal(t, int64(18_850_000), f.Total)
	require.Len(t, warnCodes(r, "tax_capped"), 1)
	require.False(t, r.Totals.Incomplete)

	r = feePlan(t, raitaru(900), false)
	require.Equal(t, int64(17_850_000), onlyFee(t, r, 1001).Total)
	require.Empty(t, warnCodes(r, "tax_capped"))

	r = feePlan(t, Facility{Security: "high", SystemID: costSystem, TaxE4: 1500}, false)
	f = onlyFee(t, r, 1001)
	require.Equal(t, PlanJobFee{EIV: 100_000_000, Index: 500, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 400, Total: 9_250_000}, f)
}

// UNVERIFIED (copy_base, invention_base): invention and copy jobs pay on 2 %
// of the manufacturing EIV of the Tech I blueprint they run on.
//
// Blueprint 2001 makes 1001 from 173 x 3001; at an adjusted 10.01 ISK (1001
// hundredths) one run's EIV is 173 x 1001 = 173,173. The invention job has 8
// runs: 8 x 173,173 = 1,385,384, x 0.02 = 27,707.68, HalfUp 27,708. The copy
// job has 8 runs too, the same base.
//
// NPC station, high sec: tax 0.25 %, SCC 4 %.
// Invention, index 10 %: 27,708 x (0.10 + 0.0025 + 0.04) = 27,708 x 0.1425 =
// 3,948.39, HalfUp 3,948.
// Copy, index 5 %: 27,708 x (0.05 + 0.0025 + 0.04) = 27,708 x 0.0925 =
// 2,562.99, HalfUp 2,563.
func TestInventionFeeBase(t *testing.T) {
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	snap := Snapshots{AdjustedPrices: map[int32]int64{3001: 1001, 3006: 50},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500, 5: 500, 8: 1000}}}
	r, err := Plan(costPack(t, 0), in, snap)
	require.NoError(t, err)
	inv := jobsOf(r, 2003)
	require.Len(t, inv, 1)
	require.Equal(t, int8(8), inv[0].Activity)
	require.Equal(t, int64(8), inv[0].Runs)
	require.Equal(t, PlanJobFee{EIV: 27_708, Index: 1000, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 400, Total: 3948}, *inv[0].Fee)
	cp := jobsOf(r, 2001)
	require.Len(t, cp, 1)
	require.Equal(t, int8(5), cp[0].Activity)
	require.Equal(t, int64(8), cp[0].Runs)
	require.Equal(t, PlanJobFee{EIV: 27_708, Index: 500, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 400, Total: 2563}, *cp[0].Fee)
	var details []string
	for _, w := range warnCodes(r, "fee_rule_unverified") {
		details = append(details, w.Detail)
	}
	require.Len(t, details, 2)
	require.Contains(t, details[0]+details[1], "copy_base")
	require.Contains(t, details[0]+details[1], "invention_base")
	require.False(t, r.Totals.Incomplete)
}

// UNVERIFIED (research_base, research_scc): a research job pays on 2 % of one
// manufacturing run's EIV and the research SCC of 2 %. 173,173 x 0.02 =
// 3,463.46, HalfUp 3,463; index 5 %: 3,463 x (0.05 + 0.0025 + 0.02) =
// 3,463 x 0.0725 = 251.0675, HalfUp 251.
func TestFeeResearchUnverified(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 4, FromLevel: 0, ToLevel: 1}}
	snap := Snapshots{AdjustedPrices: map[int32]int64{3001: 1001},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500, 4: 500}}}
	r, err := Plan(costPack(t, 0), in, snap)
	require.NoError(t, err)
	var res []PlanJob
	for _, j := range jobsOf(r, 2001) {
		if j.Activity == 4 {
			res = append(res, j)
		}
	}
	require.Len(t, res, 1)
	require.Equal(t, PlanJobFee{EIV: 3463, Index: 500, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 200, Total: 251}, *res[0].Fee)
	require.Len(t, warnCodes(r, "fee_rule_unverified"), 2, "research_base and research_scc")
}

// A missing index or adjusted price leaves the job without a fee: blocking,
// and the totals are incomplete.
func TestFeeIndexOrPriceMissing(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Manufacturing = raitaru(0)
	snap := feeSnap()
	snap.Indices = map[int64]map[int8]int64{costSystem: {8: 1}}
	r, err := Plan(costPack(t, 100), in, snap)
	require.NoError(t, err)
	require.Nil(t, jobsOf(r, 1001)[0].Fee)
	require.Len(t, warnCodes(r, "index_missing"), 1)
	require.True(t, r.Totals.Incomplete)

	snap = feeSnap()
	snap.AdjustedPrices = map[int32]int64{3002: 1}
	r, err = Plan(costPack(t, 100), in, snap)
	require.NoError(t, err)
	require.Nil(t, jobsOf(r, 1001)[0].Fee)
	require.Len(t, warnCodes(r, "price_missing"), 1)
	require.True(t, r.Totals.Incomplete)
}

func ladderPlan(t *testing.T, mats int, e PriceEntry) *PlanResult {
	t.Helper()
	r, err := Plan(costPack(t, mats), miniInput(Target{1001, 1}), Snapshots{Prices: map[int32]PriceEntry{3001: e}})
	require.NoError(t, err)
	return r
}

func buyItem(t *testing.T, r *PlanResult, typ int32) BuyItem {
	t.Helper()
	for _, b := range r.BuyList {
		if b.TypeID == typ {
			return b
		}
	}
	t.Fatalf("no buy line for %d", typ)
	return BuyItem{}
}

// The sell ladder arrives unsorted; the engine walks it cheapest first. 150
// units: 100 x 100.00 ISK + 50 x 101.00 ISK = 1,000,000 + 505,000 =
// 1,505,000 hundredths.
func TestLadderWalk(t *testing.T) {
	e := PriceEntry{Unit: 10000, Source: "depth",
		Ladder: []PriceStep{{Price: 10100, Qty: 100, OrderID: 2}, {Price: 10000, Qty: 100, OrderID: 1}}}
	r := ladderPlan(t, 150, e)
	b := buyItem(t, r, 3001)
	require.Equal(t, int64(150), b.Quantity)
	require.NotNil(t, b.Cost)
	require.Equal(t, int64(1_505_000), *b.Cost)
	require.Equal(t, PlanCost{Buy: 1_505_000, Fees: 0, Total: 1_505_000,
		PerUnit: []PlanUnitCost{{TypeID: 1001, Quantity: 1, Cost: 1_505_000}}}, *r.Totals.Cost)
	for _, w := range r.Warnings {
		require.Equal(t, "rule_unverified", w.Code, "only the standing rule notes: %+v", w)
	}
	require.False(t, r.Totals.Incomplete)
	require.Nil(t, jobsOf(r, 1001)[0].Fee, "no adjusted prices or indices: no fee pass")
}

// The cost per unit rounds half up: 3 units of the target need 3 units of
// 3001 (one per run). Ladder 2 x 1.00 ISK + 1 x 1.02 ISK = 200 + 102 = 302
// hundredths; 302 / 3 = 100.67, HalfUp 101 (floor would give 100).
func TestPricePerUnitRoundsHalfUp(t *testing.T) {
	e := PriceEntry{Source: "depth", Ladder: []PriceStep{{Price: 100, Qty: 2}, {Price: 102, Qty: 1}}}
	r, err := Plan(costPack(t, 1), miniInput(Target{1001, 3}), Snapshots{Prices: map[int32]PriceEntry{3001: e}})
	require.NoError(t, err)
	require.Equal(t, int64(3), buyItem(t, r, 3001).Quantity)
	require.Equal(t, PlanCost{Buy: 302, Total: 302,
		PerUnit: []PlanUnitCost{{TypeID: 1001, Quantity: 3, Cost: 101}}}, *r.Totals.Cost)
}

// 250 units from a ladder of 200: 1,000,000 + 1,010,000 for the ladder, and
// the 50 past it at the last price, 50 x 101.00 = 505,000: 2,515,000, with
// price_depth_short (not blocking).
func TestLadderShort(t *testing.T) {
	e := PriceEntry{Source: "depth",
		Ladder: []PriceStep{{Price: 10100, Qty: 100, OrderID: 2}, {Price: 10000, Qty: 100, OrderID: 1}}}
	r := ladderPlan(t, 250, e)
	require.Equal(t, int64(2_515_000), *buyItem(t, r, 3001).Cost)
	ws := warnCodes(r, "price_depth_short")
	require.Len(t, ws, 1)
	require.Equal(t, SeverityWarn, ws[0].Severity)
	require.False(t, r.Totals.Incomplete)
}

// No ladder: the unit price, with price_top_of_book. 150 x 100.00 =
// 1,500,000.
func TestPriceTopOfBook(t *testing.T) {
	r := ladderPlan(t, 150, PriceEntry{Unit: 10000, Source: "top"})
	require.Equal(t, int64(1_500_000), *buyItem(t, r, 3001).Cost)
	require.Len(t, warnCodes(r, "price_top_of_book"), 1)
	require.False(t, r.Totals.Incomplete)
}

// 1002 takes 50 x 3001 and 3 x 57442; only 57442 is priced (7.00 ISK):
// 3 x 700 = 2,100. 3001 has no price: price_missing (blocking), no cost on
// its line, left out of the totals, and the totals are incomplete.
func TestPriceMissingIncomplete(t *testing.T) {
	r, err := Plan(loadTestPack(t, "mini.json"), miniInput(Target{1002, 1}),
		Snapshots{Prices: map[int32]PriceEntry{57442: {Unit: 700}}})
	require.NoError(t, err)
	require.Nil(t, buyItem(t, r, 3001).Cost)
	require.Equal(t, int64(2100), *buyItem(t, r, 57442).Cost)
	ws := warnCodes(r, "price_missing")
	require.Len(t, ws, 1)
	require.Equal(t, int32(3001), ws[0].TypeID)
	require.Equal(t, SeverityBlocking, ws[0].Severity)
	require.True(t, r.Totals.Incomplete)
	require.Equal(t, int64(2100), r.Totals.Cost.Buy)
	require.Equal(t, int64(2100), r.Totals.Cost.Total)

	// A unit price of 0 with no ladder is no price either.
	r, err = Plan(loadTestPack(t, "mini.json"), miniInput(Target{1002, 1}),
		Snapshots{Prices: map[int32]PriceEntry{57442: {Unit: 700}, 3001: {Unit: 0}}})
	require.NoError(t, err)
	require.Nil(t, buyItem(t, r, 3001).Cost)
	require.True(t, r.Totals.Incomplete)
}

// Cheapest compares one run: 1001 is built from 173 x 3001 at 1.00 ISK (100
// hundredths), 173 x 100 = 17,300 per unit of 1001. Buying at 172.99 ISK is
// cheaper (17,299 < 17,300): 1002 buys its 2 x 1001. At 173.00 the two tie
// and the node is built. At ME 10 the build is 173 x 0.9 x 100 = 15,570,
// cheaper than 17,299: built. With no price for 1001 the node is built with a
// blocking price_missing.
func TestCheapestDecision(t *testing.T) {
	plan := func(me int64, prices map[int32]PriceEntry) *PlanResult {
		in := miniInput(Target{1002, 1})
		in.DefaultPolicy = PolicyCheapest
		in.ME = me
		prices[57442] = PriceEntry{Unit: 700}
		r, err := Plan(chainPack(t), in, Snapshots{Prices: prices})
		require.NoError(t, err)
		return r
	}
	r := plan(0, map[int32]PriceEntry{3001: {Unit: 100}, 1001: {Unit: 17299}})
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	require.Empty(t, jobsOf(r, 1001))
	require.Empty(t, warnCodes(r, "price_missing"))
	require.False(t, r.Totals.Incomplete)

	r = plan(0, map[int32]PriceEntry{3001: {Unit: 100}, 1001: {Unit: 17300}})
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))
	require.Len(t, jobsOf(r, 1001), 1)
	require.False(t, r.Totals.Incomplete)

	r = plan(10, map[int32]PriceEntry{3001: {Unit: 100}, 1001: {Unit: 17299}})
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))

	// The ladder's cheapest step stands in for a missing unit price.
	r = plan(0, map[int32]PriceEntry{3001: {Unit: 100},
		1001: {Ladder: []PriceStep{{Price: 20000, Qty: 1}, {Price: 17299, Qty: 1}}}})
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))

	r = plan(0, map[int32]PriceEntry{3001: {Unit: 100}})
	require.Len(t, jobsOf(r, 1001), 1)
	ws := warnCodes(r, "price_missing")
	require.Len(t, ws, 1)
	require.Equal(t, int32(1001), ws[0].TypeID)
	require.True(t, r.Totals.Incomplete)
}

// A ladder step out of range or an unknown source is malformed input.
func TestPriceSnapshotValidation(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	for name, snap := range map[string]Snapshots{
		"negative unit":  {Prices: map[int32]PriceEntry{3001: {Unit: -1}}},
		"zero step qty":  {Prices: map[int32]PriceEntry{3001: {Ladder: []PriceStep{{Price: 1, Qty: 0}}}}},
		"zero step":      {Prices: map[int32]PriceEntry{3001: {Ladder: []PriceStep{{Price: 0, Qty: 1}}}}},
		"bad source":     {Prices: map[int32]PriceEntry{3001: {Unit: 1, Source: "guess"}}},
		"negative adj":   {AdjustedPrices: map[int32]int64{3001: -1}},
		"index past one": {Indices: map[int64]map[int8]int64{1: {1: 10001}}},
	} {
		_, err := Plan(d, miniInput(Target{1001, 1}), snap)
		require.ErrorIs(t, err, ErrBadInput, name)
	}
	in := miniInput(Target{1001, 1})
	in.Manufacturing.TaxE4 = 10001
	_, err := Plan(d, in, Snapshots{})
	require.ErrorIs(t, err, ErrBadInput)
}
