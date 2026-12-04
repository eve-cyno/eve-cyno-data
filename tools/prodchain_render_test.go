package tools

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

var updateRender = flag.Bool("update", false, "rewrite the prodchain-render goldens (plan JSON and text) from the engine")

const renderDir = "testdata/prodchain-render"

// renderCase is one golden: the call, and whether it is priced from the synthetic fixture below.
type renderCase struct {
	name   string
	args   map[string]any
	priced bool
}

var renderCases = []renderCase{
	{"rifter", map[string]any{"item_name": "Rifter", "runs": 1, "system_cost_index": 0.05, "include_cost": true}, true},
	{"revelation-sotiyo", map[string]any{"item_name": "Revelation", "system": "1DQ1-A",
		"facility": map[string]any{"structure": "Sotiyo"}, "reactions": "build",
		"reaction_facility": map[string]any{"structure": "Tatara"}}, false},
	{"fermionic", map[string]any{"item_name": "Fermionic Condensates", "runs": 2, "system": "1DQ1-A", "reactions": "build",
		"reaction_facility": map[string]any{"structure": "Tatara"}}, false},
	{"robotics", map[string]any{"item_name": "Robotics"}, false},
	{"ishtar", map[string]any{"item_name": "Ishtar", "runs": 2, "me_level": 8}, false},
}

// renderPrices is the synthetic price list of the Rifter cost (Tritanium, Pyerite, Mexallon,
// Isogen and the hull), in ISK.
func renderPrices() *priceSnapshot {
	return &priceSnapshot{
		Average:  map[int]float64{34: 4, 35: 10, 36: 60, 37: 120, 587: 900000},
		Adjusted: map[int]float64{34: 3, 35: 8, 36: 50, 37: 100, 587: 450000},
	}
}

// enginePlan runs the engine for a case the way the tool will: parse, resolve, build, plan.
func enginePlan(t *testing.T, s *sde.SDE, d *industry.Data, c renderCase) (resolved, []removedParam, *industry.PlanResult, map[int8]int64) {
	t.Helper()
	r, removed, err := parseProductionRequest(c.args)
	require.NoError(t, err)
	res, err := resolveProductionRequest(context.Background(), s, d, r)
	require.NoError(t, err)
	require.NoError(t, resolveProductionItem(s, d, &res))
	in, err := buildPlanInput(d, res)
	require.NoError(t, err)
	var snap industry.Snapshots
	var idx map[int8]int64
	if c.priced {
		idx = productionIndices(res.Req, nil)
		snap = buildSnapshots(renderPrices(), idx, res.SystemID, true)
	}
	plan, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	return res, removed, plan, idx
}

func loadStoredPlan(t *testing.T, name string) *industry.PlanResult {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(renderDir, name+".plan.json"))
	require.NoError(t, err)
	var p industry.PlanResult
	require.NoError(t, json.Unmarshal(b, &p))
	return &p
}

// renderGolden renders a case from its stored plan JSON; with -update it first reruns the engine
// and rewrites the plan JSON and the text.
func renderGolden(t *testing.T, c renderCase) (string, *ProductionChain, *industry.PlanResult) {
	t.Helper()
	s, d := testSDE(t), packForRequestTest(t)
	res, removed, plan, idx := enginePlan(t, s, d, c)
	if *updateRender {
		b, err := json.MarshalIndent(plan, "", " ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(renderDir, c.name+".plan.json"), append(b, '\n'), 0o644))
	} else {
		plan = loadStoredPlan(t, c.name)
	}
	sys := ""
	if res.SystemID > 1 {
		sys = *s.GetSystemName(int(res.SystemID))
	}
	text, chain := renderProductionChain(chainRenderInput{
		SDE: s, Data: d, Req: res, Plan: plan, Removed: removed, SystemName: sys, Indices: idx, WithCost: c.priced,
		PricesAsOf: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), IndexAsOf: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC),
	})
	return text, chain, plan
}

func TestRenderProductionChainGoldens(t *testing.T) {
	for _, c := range renderCases {
		t.Run(c.name, func(t *testing.T) {
			text, chain, _ := renderGolden(t, c)
			path := filepath.Join(renderDir, c.name+".txt")
			if *updateRender {
				require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
			}
			want, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, string(want), text)
			require.NotNil(t, chain)
			// The typed result serializes with no null list.
			b, err := json.Marshal(chain)
			require.NoError(t, err)
			for _, k := range []string{`"materials":null`, `"steps":null`, `"jobs":null`, `"warnings":null`, `"surplus":null`, `"assumptions":null`, `"notes":null`} {
				assert.NotContains(t, string(b), k)
			}
		})
	}
}

// The Rifter at the NPC baseline needs 28,800 / 5,400 / 2,250 / 450 units (ME 10), from the engine.
func TestRenderProductionChainRifterNumbers(t *testing.T) {
	text, chain, _ := renderGolden(t, renderCases[0])
	for _, want := range []string{"28,800", "5,400", "2,250", "450"} {
		assert.Contains(t, text, want)
	}
	got := map[string]int{}
	for _, m := range chain.Materials {
		got[m.Name] = m.Quantity
	}
	assert.Equal(t, map[string]int{"Tritanium": 28800, "Pyerite": 5400, "Mexallon": 2250, "Isogen": 450}, got)
	assert.Equal(t, "blueprint", chain.Kind)
	require.NotNil(t, chain.Cost)
	require.NotNil(t, chain.Cost.Total)
	require.NotNil(t, chain.Cost.PerUnit)
	assert.Contains(t, text, "Total: ")
	assert.Contains(t, text, "Engine 2.0.0, SDE build ")
	assert.Equal(t, "NPC station", chain.Facility.Structure)
	assert.Nil(t, chain.ReactionFacility)
	assert.Equal(t, "buy", chain.Policies.Reactions)
}

func TestRenderProductionChainKindsAndSections(t *testing.T) {
	text, chain, _ := renderGolden(t, renderCases[1])
	assert.Equal(t, "blueprint", chain.Kind)
	require.NotNil(t, chain.Facility)
	assert.Equal(t, "Sotiyo", chain.Facility.Structure)
	require.NotNil(t, chain.Facility.System)
	assert.Equal(t, "1DQ1-A", *chain.Facility.System)
	assert.Equal(t, "null", chain.Facility.Security)
	require.NotNil(t, chain.ReactionFacility)
	assert.Equal(t, "Tatara", chain.ReactionFacility.Structure)
	assert.Contains(t, text, "Sotiyo in 1DQ1-A (null sec)")

	text, chain, _ = renderGolden(t, renderCases[2])
	assert.Equal(t, "reaction", chain.Kind)
	assert.Contains(t, text, "reaction chain")
	assert.Nil(t, chain.MELevel)

	text, chain, _ = renderGolden(t, renderCases[3])
	assert.Equal(t, "planetary", chain.Kind)
	assert.Nil(t, chain.MELevel)
	assert.NotEmpty(t, chain.Steps)
	assert.Contains(t, text, "planetary chain")
	assert.Contains(t, text, "P3")
	assert.Contains(t, text, "cycle")
}

// Q4: a T2 item with no levels says what it assumed, only the absent field.
func TestRenderProductionChainAssumptions(t *testing.T) {
	_, chain, _ := renderGolden(t, renderCases[4]) // Ishtar at me_level 8, no te_level
	require.Len(t, chain.Assumptions, 1)
	assert.Contains(t, chain.Assumptions[0], "TE 4")
	assert.NotContains(t, chain.Assumptions[0], "ME 2")

	_, chain, _ = renderGolden(t, renderCases[0]) // a T1 hull assumes nothing
	assert.Empty(t, chain.Assumptions)
}

func TestRenderProductionChainWarnings(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	c := renderCases[0]
	res, removed, plan, idx := enginePlan(t, s, d, c)
	removed = append(removed, removedParam{Name: "station_rig_level", Message: "station_rig_level is no longer read: describe the facility instead (structure, rigs and system)."})
	in := chainRenderInput{SDE: s, Data: d, Req: res, Plan: plan, Removed: removed, Indices: idx, WithCost: true,
		PricesAsOf: time.Now(), IndexAsOf: time.Now()}

	// price_top_of_book is dropped from the text and the removed parameter is a warning in both.
	in.Plan = withWarnings(plan,
		industry.PlanWarning{Code: "price_top_of_book", Detail: "price is top of book", Severity: industry.SeverityWarn},
		industry.PlanWarning{Code: "market_only", TypeID: 34, Detail: "no SDE source; buy on the market", Severity: industry.SeverityWarn},
		industry.PlanWarning{Code: "market_only", TypeID: 35, Detail: "no SDE source; buy on the market", Severity: industry.SeverityWarn})
	text, chain := renderProductionChain(in)
	assert.NotContains(t, text, "price_top_of_book")
	assert.Contains(t, text, "market_only")
	assert.Contains(t, text, "station_rig_level is no longer read")
	codes := map[string]int{}
	for _, w := range chain.Warnings {
		codes[w.Code]++
	}
	assert.Equal(t, 1, codes["param_removed"])
	assert.Equal(t, 2, codes["market_only"])
	for _, w := range chain.Warnings {
		if w.Code == "param_removed" {
			assert.Equal(t, "warn", w.Severity)
			assert.Nil(t, w.TypeID)
		}
	}
	assert.True(t, strings.HasPrefix(text, "station_rig_level is no longer read"), "the removed-parameter line comes first: %q", text[:60])

	// A blocking warning suppresses the total.
	in.Plan = withWarnings(plan, industry.PlanWarning{Code: "index_missing", Detail: "no cost index for system 1, activity 1; its jobs have no fee", Severity: industry.SeverityBlocking})
	text, chain = renderProductionChain(in)
	assert.Contains(t, text, "Total: not given (")
	assert.Contains(t, text, "index_missing")
	require.NotNil(t, chain.Cost)
	assert.Nil(t, chain.Cost.Total)
	assert.Nil(t, chain.Cost.PerUnit)
}

func withWarnings(p *industry.PlanResult, ws ...industry.PlanWarning) *industry.PlanResult {
	cp := *p
	cp.Warnings = append([]industry.PlanWarning{}, ws...)
	return &cp
}

func TestRenderISKHundredths(t *testing.T) {
	for in, want := range map[int64]string{0: "0.00", 1: "0.01", 99: "0.99", 100: "1.00", 123456789: "1,234,567.89",
		-5: "-0.05", -123456: "-1,234.56", 100000000000: "1,000,000,000.00"} {
		assert.Equal(t, want, iskHundredths(in), "%d", in)
	}
}

func TestRenderBuyListCut(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	res, _, plan, _ := enginePlan(t, s, d, renderCases[0])
	cp := *plan
	cp.BuyList = nil
	for i := 0; i < 35; i++ {
		cp.BuyList = append(cp.BuyList, industry.BuyItem{TypeID: int32(34 + i), Quantity: int64(1000 - i)})
	}
	text, chain := renderProductionChain(chainRenderInput{SDE: s, Data: d, Req: res, Plan: &cp})
	plain := 0
	for _, m := range chain.Materials {
		if m.Activity == nil {
			plain++
		}
	}
	require.Greater(t, plain, chainBuyListLines)
	assert.Contains(t, text, fmt.Sprintf("and %d more", plain-chainBuyListLines))
	assert.Len(t, chain.Materials, 35, "the typed answer carries every line")
	assert.Equal(t, 1000, chain.Materials[0].Quantity, "most units first")
}

// pricedRender plans a request with a synthetic price for every type the plan touches (a fixed
// point over adjusted_price_missing) and renders it with the cost block on.
func pricedRender(t *testing.T, args map[string]any, withCost bool) (string, *ProductionChain, *industry.PlanResult, chainRenderInput) {
	t.Helper()
	s, d := testSDE(t), packForRequestTest(t)
	r, removed, err := parseProductionRequest(args)
	require.NoError(t, err)
	res, err := resolveProductionRequest(context.Background(), s, d, r)
	require.NoError(t, err)
	require.NoError(t, resolveProductionItem(s, d, &res))
	in, err := buildPlanInput(d, res)
	require.NoError(t, err)
	idx := productionIndices(res.Req, nil)
	prices := &priceSnapshot{Average: map[int]float64{}, Adjusted: map[int]float64{}}
	var plan *industry.PlanResult
	for round := 0; round < 12; round++ {
		plan, err = industry.Plan(d, in, buildSnapshots(prices, idx, res.SystemID, true))
		require.NoError(t, err)
		grew := false
		add := func(id int32) {
			if _, ok := prices.Adjusted[int(id)]; !ok && id != 0 {
				prices.Adjusted[int(id)] = float64(3 + id%97)
				prices.Average[int(id)] = float64(5 + id%89)
				grew = true
			}
		}
		for _, b := range plan.BuyList {
			add(b.TypeID)
		}
		for _, w := range plan.Warnings {
			if w.Code == "adjusted_price_missing" || w.Code == "price_missing" {
				add(w.TypeID)
			}
		}
		if !grew {
			break
		}
	}
	sys := ""
	if res.SystemID > 1 {
		sys = *s.GetSystemName(int(res.SystemID))
	}
	ri := chainRenderInput{SDE: s, Data: d, Req: res, Plan: plan, Removed: removed, SystemName: sys, Indices: idx, WithCost: withCost,
		PricesAsOf: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), IndexAsOf: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)}
	text, chain := renderProductionChain(ri)
	return text, chain, plan, ri
}

func feePartsHundredths(p *ChainFeeParts) int64 {
	var sum int64
	for _, v := range []float64{p.Index, p.StructureCost, p.RigCost, p.Tax, p.SCC, p.Alpha} {
		sum += int64(math.Round(v * 100))
	}
	return sum
}

// The fee parts add up exactly to the engine's fee, on a many-job plan with rigs and on an
// invention plan.
func TestChainFeePartsSumToFees(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		jobs int
	}{
		{"revelation", map[string]any{"item_name": "Revelation", "runs": 7, "system": "1DQ1-A", "system_cost_index": 0.0523,
			"facility":  map[string]any{"structure": "Sotiyo", "rigs": []any{"Standup XL-Set Ship Manufacturing Efficiency I"}},
			"reactions": "build", "reaction_facility": map[string]any{"structure": "Tatara"}}, 50},
		{"invention", map[string]any{"item_name": "Hammerhead II", "runs": 3, "invention": true, "system": "1DQ1-A", "system_cost_index": 0.0471,
			"facility": map[string]any{"structure": "Raitaru"}}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, chain, plan, _ := pricedRender(t, tc.args, true)
			require.GreaterOrEqual(t, len(plan.Jobs), tc.jobs)
			require.NotNil(t, plan.Totals.Cost)
			require.NotNil(t, chain.Cost)
			require.NotNil(t, chain.Cost.FeeParts)
			assert.Equal(t, plan.Totals.Cost.Fees, feePartsHundredths(chain.Cost.FeeParts))
			require.NotNil(t, chain.Cost.JobFee)
			assert.Equal(t, plan.Totals.Cost.Fees, int64(math.Round(*chain.Cost.JobFee*100)))
		})
	}
}

func cloneJobs(p *industry.PlanResult, edit func(f *industry.PlanJobFee)) *industry.PlanResult {
	cp := *p
	cp.Jobs = nil
	for _, j := range p.Jobs {
		if j.Fee != nil {
			f := *j.Fee
			edit(&f)
			j.Fee = &f
		}
		cp.Jobs = append(cp.Jobs, j)
	}
	return &cp
}

// The fee line prints the rates of the plan, not a constant.
func TestChainFeeLineRatesFromPlan(t *testing.T) {
	_, _, plan, ri := pricedRender(t, map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05}, true)
	ri.Plan = cloneJobs(plan, func(f *industry.PlanJobFee) { f.SCC, f.Alpha = 200, 100 })
	text, _ := renderProductionChain(ri)
	assert.Contains(t, text, "SCC 2.00%")
	assert.Contains(t, text, "alpha 1.00%")
	assert.NotContains(t, text, "SCC 4%")

	ri.Plan = cloneJobs(plan, func(f *industry.PlanJobFee) { f.Alpha = 0 })
	text, _ = renderProductionChain(ri)
	assert.NotContains(t, text, "alpha")
	assert.Contains(t, text, "Job fees in 1DQ1-A")
}

// Prices are averages, dated, said once.
func TestChainTextPricesLine(t *testing.T) {
	text, _, _, _ := pricedRender(t, map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05}, true)
	assert.Equal(t, 1, strings.Count(text, "average prices as of 2026-12-04"))
}

// Notes: a code with different details lists each; the unverified-rule codes collapse into one
// footer; an info code needs its input.
func TestChainNotesGrouping(t *testing.T) {
	_, _, plan, ri := pricedRender(t, map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05}, true)
	ri.Plan = withWarnings(plan,
		industry.PlanWarning{Code: "rig_unknown", TypeID: 34, Detail: "first detail", Severity: industry.SeverityWarn},
		industry.PlanWarning{Code: "rig_unknown", TypeID: 35, Detail: "second detail", Severity: industry.SeverityWarn},
		industry.PlanWarning{Code: "rule_unverified", Detail: "tie rule", Severity: industry.SeverityWarn},
		industry.PlanWarning{Code: "fee_rule_unverified", Detail: "scc is UNVERIFIED", Severity: industry.SeverityWarn},
		industry.PlanWarning{Code: "fee_rule_unverified", Detail: "copy_base is UNVERIFIED", Severity: industry.SeverityWarn},
		industry.PlanWarning{Code: "slots_short", Detail: "slots short", Severity: industry.SeverityInfo})
	text, chain := renderProductionChain(ri)
	assert.Contains(t, text, "first detail")
	assert.Contains(t, text, "second detail")
	assert.NotContains(t, text, "tie rule")
	assert.NotContains(t, text, "UNVERIFIED")
	assert.NotContains(t, text, "fee_rule_unverified")
	assert.NotContains(t, text, "slots short", "no structure was given")
	assert.Equal(t, 1, strings.Count(text, "Some game rules are modelled but unverified; see the JSON warnings."))
	codes := map[string]int{}
	for _, w := range chain.Warnings {
		codes[w.Code]++
	}
	assert.Equal(t, 2, codes["fee_rule_unverified"], "the JSON keeps them")
	assert.Equal(t, 1, codes["rule_unverified"])

	ri.Plan = withWarnings(plan)
	text, _ = renderProductionChain(ri)
	assert.NotContains(t, text, "unverified")
}

// The header shows the root job's levels.
func TestChainHeaderLevelsFromRootJob(t *testing.T) {
	for _, args := range []map[string]any{
		{"item_name": "Ishtar"},
		{"item_name": "Hammerhead II", "invention": true},
	} {
		text, chain, plan, _ := pricedRender(t, args, false)
		var root *industry.PlanJob
		for i := range plan.Jobs {
			if int(plan.Jobs[i].TypeID) == chain.TypeID && plan.Jobs[i].Activity == 1 {
				root = &plan.Jobs[i]
			}
		}
		require.NotNil(t, root)
		require.NotNil(t, chain.MELevel)
		assert.Equal(t, int(root.ME), *chain.MELevel)
		assert.Equal(t, int(root.TE), *chain.TELevel)
		assert.Contains(t, text, fmt.Sprintf("; ME %d, TE %d)", root.ME, root.TE))
		assert.NotEqual(t, 10, *chain.MELevel, "%v", args)
	}
}

// Only include_cost turns the cost block and the value column on; a system alone gives the fee
// line.
func TestChainSystemAloneShowsOnlyFeeLine(t *testing.T) {
	args := map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05}
	_, _, plan, ri := pricedRender(t, args, true)
	require.NotNil(t, plan.Totals.Cost)
	ri.WithCost = false
	text, chain := renderProductionChain(ri)
	assert.Nil(t, chain.Cost)
	assert.NotContains(t, text, "Value (ISK)")
	assert.NotContains(t, text, "Total:")
	assert.Contains(t, text, "Job fees in 1DQ1-A")
	for _, j := range chain.Jobs {
		assert.Nil(t, j.Fee)
	}
	for _, m := range chain.Materials {
		assert.Nil(t, m.Value)
	}
}

// ISK in the text comes from the plan's integers: a total above 2^53 hundredths keeps its last digit.
func TestChainISKTextIsExact(t *testing.T) {
	_, _, plan, ri := pricedRender(t, map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05}, true)
	cp := *plan
	pc := *plan.Totals.Cost
	pc.Total, pc.Fees = 9007199254740993, 9007199254740991
	cp.Totals.Cost = &pc
	ri.Plan = &cp
	text, _ := renderProductionChain(ri)
	assert.Contains(t, text, "90,071,992,547,409.93")
	assert.Contains(t, text, "90,071,992,547,409.91")
}

// A planetary chain has no facility.
func TestChainPlanetaryHasNoFacility(t *testing.T) {
	text, chain, _ := renderGolden(t, renderCases[3])
	assert.Nil(t, chain.Facility)
	assert.Contains(t, text, "no facility")
	assert.NotContains(t, text, "NPC station")
}

// The fee line names the index of every activity that has jobs, and no other: a reaction-only
// chain never prints a manufacturing index.
func TestChainFeeLineIndexPerActivity(t *testing.T) {
	args := map[string]any{"item_name": "Fermionic Condensates", "system": "1DQ1-A", "system_cost_index": 0.05, "reactions": "build",
		"reaction_facility": map[string]any{"structure": "Tatara"}}
	text, _, plan, ri := pricedRender(t, args, false)
	// The real chain builds its fuel blocks, so both activities have jobs.
	assert.Contains(t, text, "manufacturing index 5.00%")
	assert.Contains(t, text, "reaction index 5.00%")

	onlyReactions := *plan
	onlyReactions.Jobs = nil
	for _, j := range plan.Jobs {
		if j.Activity == 11 {
			onlyReactions.Jobs = append(onlyReactions.Jobs, j)
		}
	}
	require.NotEmpty(t, onlyReactions.Jobs)
	require.Less(t, len(onlyReactions.Jobs), len(plan.Jobs))
	ri.Plan = &onlyReactions
	text, chain := renderProductionChain(ri)
	for _, j := range chain.Jobs {
		require.Equal(t, "reaction", j.Activity)
	}
	assert.Contains(t, text, "Job fees in 1DQ1-A")
	assert.Contains(t, text, "reaction index 5.00%")
	assert.NotContains(t, text, "manufacturing index")

	text, _, _, _ = pricedRender(t, map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05}, false)
	assert.Contains(t, text, "manufacturing index 5.00%")
	assert.NotContains(t, text, "reaction index")
}

// A reaction-only chain carries no manufacturing index in the typed answer; its reaction index is
// in reaction_cost_index. A chain with manufacturing jobs still carries both.
func TestChainCostIndexFollowsActivitiesWithJobs(t *testing.T) {
	args := map[string]any{"item_name": "Fermionic Condensates", "system": "1DQ1-A", "system_cost_index": 0.05, "reactions": "build",
		"reaction_facility": map[string]any{"structure": "Tatara"}}
	_, chain, plan, ri := pricedRender(t, args, true)
	require.NotNil(t, chain.Cost)
	require.NotNil(t, chain.Cost.CostIndex)
	require.NotNil(t, chain.Cost.ReactionCostIndex)

	onlyReactions := *plan
	onlyReactions.Jobs = nil
	for _, j := range plan.Jobs {
		if j.Activity == 11 {
			onlyReactions.Jobs = append(onlyReactions.Jobs, j)
		}
	}
	ri.Plan = &onlyReactions
	_, chain = renderProductionChain(ri)
	require.NotNil(t, chain.Cost)
	assert.Nil(t, chain.Cost.CostIndex, "no manufacturing job: no manufacturing index")
	assert.Nil(t, chain.Cost.CostIndexAsOf)
	require.NotNil(t, chain.Cost.ReactionCostIndex)
	assert.InDelta(t, 0.05, *chain.Cost.ReactionCostIndex, 1e-9)
}

// Research jobs of both kinds (3 time, 4 material) with different indices: the fee line shows both.
func TestChainFeeLineResearchBothIndices(t *testing.T) {
	_, _, plan, ri := pricedRender(t, map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05}, false)
	withResearch := func(acts ...int8) string {
		p := *plan
		p.Jobs = append([]industry.PlanJob(nil), plan.Jobs...)
		for _, a := range acts {
			j := plan.Jobs[0]
			j.Activity = a
			p.Jobs = append(p.Jobs, j)
		}
		ri.Plan = &p
		ri.Indices = map[int8]int64{1: 500, 3: 300, 4: 700}
		text, _ := renderProductionChain(ri)
		return text
	}
	both := withResearch(3, 4)
	assert.Contains(t, both, "research index 7.00% (material), 3.00% (time)")
	assert.Contains(t, withResearch(4), "research index 7.00%")
	assert.NotContains(t, withResearch(4), "(time)")
	assert.Contains(t, withResearch(3), "research index 3.00%")
	assert.NotContains(t, withResearch(3), "(material)")
	ri.Indices = map[int8]int64{1: 500, 3: 300, 4: 300}
	p := *plan
	p.Jobs = append(append([]industry.PlanJob(nil), plan.Jobs...), plan.Jobs[0], plan.Jobs[0])
	p.Jobs[len(p.Jobs)-2].Activity, p.Jobs[len(p.Jobs)-1].Activity = 3, 4
	ri.Plan = &p
	text, _ := renderProductionChain(ri)
	assert.Contains(t, text, "research index 3.00%")
	assert.NotContains(t, text, "(time)")
}
