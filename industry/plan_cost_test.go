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
// mats is not 0, 1001's recipe (blueprint 2001) becomes mats x 3001. Each
// extra patch runs after these.
func costPack(t *testing.T, mats int, extra ...func(tree map[string]any)) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		defer func() {
			for _, f := range extra {
				f(tree)
			}
		}()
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

// UNVERIFIED (copy_base, invention_base): an invention job pays on 2 % of the
// manufacturing EIV of the blueprint it invents (the Tech II product's), a
// copy job on 2 % of the manufacturing EIV of the blueprint it copies.
//
// The invention job runs on blueprint 2001 and invents 2003, which makes 1003
// from 4 x 3006. At an adjusted 123.45 ISK (12,345 hundredths) one run of
// 2003 is 4 x 12,345 = 49,380. The invention job has 8 runs: 8 x 49,380 =
// 395,040, x 0.02 = 7,900.8, HalfUp 7,901. (On 2001's recipe it would be
// 27,708, below.)
//
// Blueprint 2001 makes 1001 from 173 x 3001; at an adjusted 10.01 ISK (1001
// hundredths) one run is 173 x 1001 = 173,173. The copy job has 8 runs:
// 8 x 173,173 = 1,385,384, x 0.02 = 27,707.68, HalfUp 27,708.
//
// NPC station, high sec: tax 0.25 %, SCC 4 %.
// Invention, index 10 %: 7,901 x (0.10 + 0.0025 + 0.04) = 7,901 x 0.1425 =
// 1,125.8925, HalfUp 1,126.
// Copy, index 5 %: 27,708 x (0.05 + 0.0025 + 0.04) = 27,708 x 0.0925 =
// 2,562.99, HalfUp 2,563.
func TestInventionFeeBase(t *testing.T) {
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	snap := Snapshots{AdjustedPrices: map[int32]int64{3001: 1001, 3006: 12_345},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500, 5: 500, 8: 1000}}}
	r, err := Plan(costPack(t, 0), in, snap)
	require.NoError(t, err)
	inv := jobsOf(r, 2003)
	require.Len(t, inv, 1)
	require.Equal(t, int8(8), inv[0].Activity)
	require.Equal(t, int32(2001), inv[0].BlueprintTypeID)
	require.Equal(t, int64(8), inv[0].Runs)
	require.Equal(t, PlanJobFee{EIV: 7901, Index: 1000, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 400, Total: 1126}, *inv[0].Fee)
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

// The invention EIV counts every input of the Tech II product's recipe, not
// only the first. With 10 x 3001 added to 2003's recipe, one run is
// 4 x 12,345 + 10 x 1,001 = 49,380 + 10,010 = 59,390. 8 runs: 475,120,
// x 0.02 = 9,502.4, HalfUp 9,502. Index 10 %: 9,502 x 0.1425 = 1,354.035,
// HalfUp 1,354. (On the first input alone it would stay 7,901.)
func TestInventionFeeMultiInput(t *testing.T) {
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	snap := Snapshots{AdjustedPrices: map[int32]int64{3001: 1001, 3006: 12_345},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500, 5: 500, 8: 1000}}}
	r, err := Plan(costPack(t, 0, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2003), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 3001.0, "N": 10.0})
	}), in, snap)
	require.NoError(t, err)
	inv := jobsOf(r, 2003)
	require.Len(t, inv, 1)
	require.Equal(t, int8(8), inv[0].Activity)
	require.Equal(t, int64(8), inv[0].Runs)
	require.Equal(t, PlanJobFee{EIV: 9502, Index: 1000, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 400, Total: 1354}, *inv[0].Fee)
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
	// Market prices are present; only the adjusted price is missing, so the
	// code is adjusted_price_missing and not price_missing (I-ASK4).
	require.Len(t, warnCodes(r, "adjusted_price_missing"), 1)
	require.Empty(t, warnCodes(r, "price_missing"))
	require.True(t, r.Totals.Incomplete)
	require.Len(t, jobsOf(r, 1001), 1, "the job stays in place")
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
	require.Nil(t, r.Totals.Cost.PerUnit, "an incomplete plan has no cost per unit")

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
//
// Every node cheapest decides by price, bought or built, gets the non-blocking
// cheapest_price_only; the node it builds for lack of a price does not. A
// target is never bought: 1002 at 1.00 ISK is far below one run's build
// (50 x 100 + 3 x 700 + 2 x 17,299 = 41,698), yet it is built, with no
// cheapest_price_only of its own.
func TestCheapestDecision(t *testing.T) {
	priceOnly := func(r *PlanResult) {
		t.Helper()
		ws := warnCodes(r, "cheapest_price_only")
		require.Len(t, ws, 1)
		require.Equal(t, int32(1001), ws[0].TypeID)
		require.Equal(t, SeverityWarn, ws[0].Severity)
		require.Contains(t, ws[0].Detail, "fees")
	}
	plan := func(me int64, prices map[int32]PriceEntry) *PlanResult {
		in := miniInput(Target{1002, 1})
		in.DefaultPolicy = PolicyCheapest
		in.ME = me
		prices[57442] = PriceEntry{Unit: 700}
		r, err := Plan(chainPack(t), in, Snapshots{Prices: prices})
		require.NoError(t, err)
		return r
	}
	r := plan(0, map[int32]PriceEntry{3001: {Unit: 100}, 1001: {Unit: 17299}, 1002: {Unit: 100}})
	require.Len(t, jobsOf(r, 1002), 1, "the target is built")
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1002), "the target is never bought")
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	require.Empty(t, jobsOf(r, 1001))
	require.Empty(t, warnCodes(r, "price_missing"))
	require.False(t, r.Totals.Incomplete)
	priceOnly(r)

	r = plan(0, map[int32]PriceEntry{3001: {Unit: 100}, 1001: {Unit: 17300}})
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))
	require.Len(t, jobsOf(r, 1001), 1)
	require.False(t, r.Totals.Incomplete)
	priceOnly(r)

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
	require.Empty(t, warnCodes(r, "cheapest_price_only"))

	// Without the cheapest policy there is no price comparison to note.
	in := miniInput(Target{1002, 1})
	r, err := Plan(chainPack(t), in, Snapshots{Prices: map[int32]PriceEntry{3001: {Unit: 100}, 1001: {Unit: 1}}})
	require.NoError(t, err)
	require.Empty(t, warnCodes(r, "cheapest_price_only"))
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

// Alpha alone does not start the fee pass: with no snapshots the plan has no
// cost and is complete.
func TestFeeAlphaOnlyNoSnapshots(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Manufacturing = raitaru(0)
	in.Alpha = true
	r, err := Plan(costPack(t, 100), in, Snapshots{})
	require.NoError(t, err)
	require.Nil(t, r.Totals.Cost)
	require.False(t, r.Totals.Incomplete)
	require.Nil(t, jobsOf(r, 1001)[0].Fee)
	require.Empty(t, warnCodes(r, "index_missing"))
	require.Empty(t, warnCodes(r, "fee_incomplete"))
}

// A planetary job has no fee: the fee pass skips it and warns nothing.
func TestFeePlanetaryNone(t *testing.T) {
	r, err := Plan(costPack(t, 100), miniInput(Target{1201, 5}), feeSnap())
	require.NoError(t, err)
	js := jobsOf(r, 1201)
	require.Len(t, js, 1)
	require.Equal(t, int8(0), js[0].Activity)
	require.Nil(t, js[0].Fee)
	require.Empty(t, warnCodes(r, "fee_incomplete"))
	require.Empty(t, warnCodes(r, "index_missing"))
	require.False(t, r.Totals.Incomplete)
	require.NotNil(t, r.Totals.Cost, "the fee pass ran")
	require.Equal(t, int64(0), r.Totals.Cost.Fees)
}

// A reaction pays at the reaction facility's system, which has the index; the
// manufacturing system has none for reactions. 200 x 1101 is one run of 100 x
// 3002 at 1.00 ISK and 5 x 3003 at 10.00 ISK: EIV 10,000 + 5,000 = 15,000.
// NPC, high sec, index 5 %: 15,000 x (0.05 + 0.0025 + 0.04) = 15,000 x 0.0925
// = 1,387.5, HalfUp 1,388.
func TestFeeReactionFacility(t *testing.T) {
	const reactSystem = 30000144
	in := miniInput(Target{1101, 200})
	in.Manufacturing = raitaru(0)
	in.Reactions = Facility{Security: "null", SystemID: reactSystem}
	snap := Snapshots{AdjustedPrices: map[int32]int64{3002: 100, 3003: 1000},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500}, reactSystem: {11: 500}}}
	r, err := Plan(costPack(t, 0), in, snap)
	require.NoError(t, err)
	js := jobsOf(r, 1101)
	require.Len(t, js, 1)
	require.Equal(t, int8(11), js[0].Activity)
	require.NotNil(t, js[0].Fee)
	require.Equal(t, PlanJobFee{EIV: 15_000, Index: 500, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 400, Total: 1388}, *js[0].Fee)
	require.Empty(t, warnCodes(r, "index_missing"))
	require.False(t, r.Totals.Incomplete)
}

// costRigPatch gives rig 5001 a manufacturing cost bonus of -2.0 % (attribute
// 2595) and adds rig 5002 (like rigPlanPack's) with a cost bonus of -1.0 %
// (attribute 2596), both x2.1 in null sec (attribute 2357). 5001 also has a
// reaction (activity 11) cost bonus of -5.0 % (attribute 2597), which a
// manufacturing job must not count.
func costRigPatch(tree map[string]any) {
	tree["Types"] = append(tree["Types"].([]any), map[string]any{"ID": 5002.0, "Group": 400.0, "Category": 66.0, "Name": "Mini Rig B"})
	tree["ModSources"] = append(tree["ModSources"].([]any),
		map[string]any{"Type": 5001.0, "Activity": 1.0, "Kind": "cost", "Filter": 0.0, "BonusAttr": 2595.0},
		map[string]any{"Type": 5001.0, "Activity": 11.0, "Kind": "cost", "Filter": 0.0, "BonusAttr": 2597.0},
		map[string]any{"Type": 5002.0, "Activity": 1.0, "Kind": "cost", "Filter": 0.0, "BonusAttr": 2596.0})
	tree["Attrs"] = append(tree["Attrs"].([]any),
		map[string]any{"Type": 5001.0, "Attr": 2595.0, "E4": -20000.0},
		map[string]any{"Type": 5001.0, "Attr": 2597.0, "E4": -50000.0},
		map[string]any{"Type": 5002.0, "Attr": 2596.0, "E4": -10000.0},
		map[string]any{"Type": 5002.0, "Attr": 2357.0, "E4": 21000.0})
	tree["RigAttrs"] = append(tree["RigAttrs"].([]any),
		map[string]any{"Type": 5002.0, "Size": 2.0, "HighE4": 0.0, "LowE4": 0.0, "NullE4": 21000.0})
}

// Cost rigs in null sec (x2.1): 5001 is -2.0 % x 2.1 = -4.2 %, RigCost 0.958;
// 5002 is -1.0 % x 2.1 = -2.1 %. 5001's reaction bonus (-5.0 % x 2.1) does
// not count for manufacturing. On TestFeeOmega's job (EIV 1e8, index 5 %,
// structure 0.97, tax 0, SCC 4 %):
//
//	5001:              1e8 x (0.05 x 0.97 x 0.958 + 0.04) = 4,646,300 + 4,000,000 = 8,646,300
//	5001 + 5002, sum:  RigCost 1 - 0.042 - 0.021 = 0.937;
//	                   1e8 x (0.0485 x 0.937 + 0.04) = 4,544,450 + 4,000,000 = 8,544,450
//	5001 + 5002, strongest: 5001 alone, 8,646,300.
//	5001 + 5002, multiply (the default): RigCost 0.958 x 0.979 = 0.937882;
//	                   1e8 x (0.0485 x 0.937882 + 0.04) = 4,548,727.7 + 4,000,000,
//	                   half up 8,548,728; the RigCost summary truncates the reduction
//	                   (621.18) toward zero, as the 1.0 summary did: 9379.
func TestFeeCostRigs(t *testing.T) {
	plan := func(overlap RigOverlap, rigs ...int32) PlanJobFee {
		in := miniInput(Target{1001, 1})
		in.Manufacturing = Facility{StructureTypeID: 6001, Security: "null", SystemID: costSystem, RigTypeIDs: rigs}
		in.RigOverlap = overlap
		r, err := Plan(costPack(t, 100, costRigPatch), in, feeSnap())
		require.NoError(t, err)
		require.False(t, r.Totals.Incomplete)
		return onlyFee(t, r, 1001)
	}
	f := plan(RigOverlapSum, 5001)
	require.Equal(t, PlanJobFee{EIV: 100_000_000, Index: 500, StructureCost: 9700, RigCost: 9580,
		SCC: 400, Total: 8_646_300}, f)
	f = plan(RigOverlapSum, 5001, 5002)
	require.Equal(t, int64(9370), f.RigCost)
	require.Equal(t, int64(8_544_450), f.Total)
	f = plan(RigOverlapStrongest, 5001, 5002)
	require.Equal(t, int64(9580), f.RigCost)
	require.Equal(t, int64(8_646_300), f.Total)
	for _, mode := range []RigOverlap{"", RigOverlapMultiply} {
		f = plan(mode, 5001, 5002)
		require.Equal(t, int64(9379), f.RigCost, "%q", mode)
		require.Equal(t, int64(8_548_728), f.Total, "%q", mode)
	}
}

// A cost rig of -50 % in null sec (x2.1) gives the factor 1 - 1.05 < 0 in
// every mode: the job keeps its place but has no fee, and the blocking
// rig_factor_nonpositive warning names the job and the rig.
func TestFeeCostRigNonPositive(t *testing.T) {
	patch := func(tree map[string]any) {
		costRigPatch(tree)
		for _, a := range tree["Attrs"].([]any) {
			m := a.(map[string]any)
			if m["Type"] == 5001.0 && m["Attr"] == 2595.0 {
				m["E4"] = -500000.0
			}
		}
	}
	for _, mode := range []RigOverlap{"", RigOverlapMultiply, RigOverlapSum, RigOverlapStrongest} {
		in := miniInput(Target{1001, 1})
		in.Manufacturing = Facility{StructureTypeID: 6001, Security: "null", SystemID: costSystem, RigTypeIDs: []int32{5001}}
		in.RigOverlap = mode
		r, err := Plan(costPack(t, 100, patch), in, feeSnap())
		require.NoError(t, err)
		require.True(t, r.Totals.Incomplete, "%q", mode)
		jobs := jobsOf(r, 1001)
		require.Len(t, jobs, 1, "%q", mode)
		require.Nil(t, jobs[0].Fee, "%q", mode)
		ws := warnCodes(r, "rig_factor_nonpositive")
		require.Len(t, ws, 1, "%q", mode)
		require.Equal(t, SeverityBlocking, ws[0].Severity, "%q", mode)
		require.Contains(t, ws[0].Detail, "5001", "%q", mode)
		require.Equal(t, jobs[0].ID, ws[0].JobID, "%q", mode)
	}
	// Only the cost rigs that fed the fee are named: rig 5003 has no cost
	// bonus, and 5002 has none either (its cost source is removed).
	in := miniInput(Target{1001, 1})
	in.Manufacturing = Facility{StructureTypeID: 6001, Security: "null", SystemID: costSystem, RigTypeIDs: []int32{5001, 5002, 5003}}
	r, err := Plan(costPack(t, 100, patch, func(tree map[string]any) {
		tree["Types"] = append(tree["Types"].([]any), map[string]any{"ID": 5003.0, "Group": 400.0, "Category": 66.0, "Name": "Mini Rig C"})
		tree["Attrs"] = append(tree["Attrs"].([]any), map[string]any{"Type": 5003.0, "Attr": 2357.0, "E4": 21000.0})
		tree["RigAttrs"] = append(tree["RigAttrs"].([]any),
			map[string]any{"Type": 5003.0, "Size": 2.0, "HighE4": 0.0, "LowE4": 0.0, "NullE4": 21000.0})
		var keep []any
		for _, m := range tree["ModSources"].([]any) {
			if mm := m.(map[string]any); mm["Type"] != 5002.0 || mm["Kind"] != "cost" {
				keep = append(keep, m)
			}
		}
		tree["ModSources"] = keep
	}), in, feeSnap())
	require.NoError(t, err)
	ws := warnCodes(r, "rig_factor_nonpositive")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "(5001)")
}

// Under strongest with several cost rigs, the warning names only the rig
// that fed the fee: 5002 at -50 % x 2.1 outweighs 5001 at -2.0 % x 2.1, and
// its factor 1 - 1.05 is below zero.
func TestFeeCostRigStrongestNamesFedRig(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Manufacturing = Facility{StructureTypeID: 6001, Security: "null", SystemID: costSystem, RigTypeIDs: []int32{5001, 5002}}
	in.RigOverlap = RigOverlapStrongest
	r, err := Plan(costPack(t, 100, costRigPatch, func(tree map[string]any) {
		for _, a := range tree["Attrs"].([]any) {
			if m := a.(map[string]any); m["Type"] == 5002.0 && m["Attr"] == 2596.0 {
				m["E4"] = -500000.0
			}
		}
	}), in, feeSnap())
	require.NoError(t, err)
	ws := warnCodes(r, "rig_factor_nonpositive")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "(5002)")
	require.Nil(t, jobsOf(r, 1001)[0].Fee)
}

// A cost rig whose bonus x sec overflows int64 blocks the fee like a factor
// at or below zero (as the material and time rigs do), instead of adding
// nothing. Under strongest it is the rig named.
func TestFeeCostRigOverflowBlocks(t *testing.T) {
	for _, mode := range []RigOverlap{"", RigOverlapMultiply, RigOverlapSum, RigOverlapStrongest} {
		in := miniInput(Target{1001, 1})
		in.Manufacturing = Facility{StructureTypeID: 6001, Security: "null", SystemID: costSystem, RigTypeIDs: []int32{5001, 5002}}
		in.RigOverlap = mode
		r, err := Plan(costPack(t, 100, costRigPatch, func(tree map[string]any) {
			for _, a := range tree["Attrs"].([]any) {
				if m := a.(map[string]any); m["Type"] == 5002.0 && m["Attr"] == 2596.0 {
					m["E4"] = bigRigBonus
				}
			}
		}), in, feeSnap())
		require.NoError(t, err)
		require.True(t, r.Totals.Incomplete, "%q", mode)
		jobs := jobsOf(r, 1001)
		require.Len(t, jobs, 1, "%q", mode)
		require.Nil(t, jobs[0].Fee, "%q", mode)
		ws := warnCodes(r, "rig_factor_nonpositive")
		require.Len(t, ws, 1, "%q", mode)
		require.Equal(t, SeverityBlocking, ws[0].Severity, "%q", mode)
		require.Contains(t, ws[0].Detail, "5002", "%q", mode)
		if mode == RigOverlapStrongest {
			require.Contains(t, ws[0].Detail, "(5002)", "%q", mode)
		}
	}
}

// A facility with no solar system has no cost index, even when the snapshot
// carries one under system 0.
func TestFeeSystemZero(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Manufacturing = raitaru(0)
	in.Manufacturing.SystemID = 0
	snap := feeSnap()
	snap.Indices = map[int64]map[int8]int64{0: {1: 500}}
	r, err := Plan(costPack(t, 100), in, snap)
	require.NoError(t, err)
	require.Nil(t, jobsOf(r, 1001)[0].Fee)
	require.Len(t, warnCodes(r, "index_missing"), 1)
	require.True(t, r.Totals.Incomplete)
}

// An Exordium facility warns that its rules are not modelled (not blocking)
// and pays TestFeeOmega's standard fee, 8,850,000.
func TestFeeExordium(t *testing.T) {
	fac := raitaru(0)
	fac.Exordium = true
	r := feePlan(t, fac, false)
	require.Equal(t, int64(8_850_000), onlyFee(t, r, 1001).Total)
	ws := warnCodes(r, "fee_rule_unverified")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "exordium")
	require.Equal(t, SeverityWarn, ws[0].Severity)
	require.False(t, r.Totals.Incomplete)
}

// A plan of several targets has a total but no cost per unit. 1001 takes
// 150 x 3001 and 1002 50 x 3001 and 3 x 57442: 200 x 1.00 ISK + 3 x 7.00 ISK
// = 20,000 + 2,100 = 22,100.
func TestPerUnitSeveralTargets(t *testing.T) {
	r, err := Plan(costPack(t, 150), miniInput(Target{1001, 1}, Target{1002, 1}),
		Snapshots{Prices: map[int32]PriceEntry{3001: {Unit: 100}, 57442: {Unit: 700}}})
	require.NoError(t, err)
	require.False(t, r.Totals.Incomplete)
	require.Equal(t, PlanCost{Buy: 22_100, Total: 22_100}, *r.Totals.Cost)
}
