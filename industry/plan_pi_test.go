package industry

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// piPack is mini.json with the schematic of 1201 changed: it takes inNum of
// 3004 per cycle and gives outNum of 1201.
func piPack(t *testing.T, inNum, outNum float64) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		s := tree["Schematics"].([]any)[0].(map[string]any)
		s["In"].([]any)[0].(map[string]any)["N"] = inNum
		s["Out"].(map[string]any)["N"] = outNum
	})
}

func piInput(pi PIPolicy, q int64) PlanInput {
	in := miniInput(Target{1201, q})
	in.PI = pi
	return in
}

func TestPICyclesRoundUp(t *testing.T) {
	// Output 3 per cycle, input 4 of 3004 per cycle. Demand 7 gives
	// ceil(7/3) = 3 cycles, 9 units made, 2 surplus, 12 of 3004. Demand 6 and
	// 9 are exact (2 and 3 cycles), 1 is one cycle.
	d := piPack(t, 4, 3)
	for _, c := range []struct{ dem, cycles, surplus int64 }{{7, 3, 2}, {6, 2, 0}, {9, 3, 0}, {1, 1, 2}} {
		r, err := Plan(d, piInput(PIPlanned, c.dem), Snapshots{})
		require.NoError(t, err)
		js := jobsOf(r, 1201)
		require.Len(t, js, 1, "demand %d", c.dem)
		require.Equal(t, c.cycles, js[0].Runs, "demand %d", c.dem)
		require.Equal(t, c.cycles*3600, js[0].Seconds, "demand %d", c.dem)
		require.Equal(t, []PlanQty{{1201, c.cycles * 3}}, js[0].Outputs, "demand %d", c.dem)
		require.Equal(t, c.cycles*4, qtyOf(js[0].Inputs, 3004), "demand %d", c.dem)
		require.Equal(t, c.cycles*4, buyOf(r.BuyList, 3004), "demand %d", c.dem)
		require.Equal(t, c.cycles, r.Totals.SchematicCycles)
		for _, n := range r.Nodes {
			if n.TypeID == 1201 {
				require.Equal(t, c.cycles, n.Runs)
				require.Equal(t, int64(3), n.UnitsPerRun)
				require.Equal(t, c.cycles*3, n.Produced)
				require.Equal(t, c.surplus, n.Surplus)
			}
		}
	}
}

func TestPICyclesAddAcrossConsumers(t *testing.T) {
	// The cycles are rounded once per node over the whole demand, not once
	// per consumer: demand 7 from two targets (4 + 3 is one target of 7).
	d := piPack(t, 4, 3)
	in := miniInput(Target{1201, 4}, Target{1201, 3})
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(3), r.Totals.SchematicCycles)
}

func TestPIDefaultIsLeaf(t *testing.T) {
	d := piPack(t, 4, 3)
	in := piInput("", 7)
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))
	require.Equal(t, int64(7), buyOf(r.BuyList, 1201))
	require.Equal(t, int64(0), r.Totals.SchematicCycles)
}

func TestPIPerNodeOverride(t *testing.T) {
	d := piPack(t, 4, 3)
	key := NodeKey{1201, 0}
	other := NodeKey{1001, 1}

	// Global bought, the node planned: the override wins.
	in := piInput(PIBought, 7)
	in.Decisions = map[NodeKey]NodeDecision{key: {Choice: ChoiceBuild}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1201), 1)
	require.Equal(t, int64(3), r.Totals.SchematicCycles)
	require.Equal(t, int64(12), buyOf(r.BuyList, 3004))
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1201))

	// Global planned, the node bought: it is a leaf.
	in = piInput(PIPlanned, 7)
	in.Decisions = map[NodeKey]NodeDecision{key: {Choice: ChoiceBuy}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))
	require.Equal(t, int64(7), buyOf(r.BuyList, 1201))

	// An empty node PI inherits the global policy.
	in = piInput(PIPlanned, 7)
	in.Decisions = map[NodeKey]NodeDecision{key: {}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1201), 1)

	// A decision on another node leaves this one on the global policy.
	in = piInput(PIBought, 7)
	in.Decisions = map[NodeKey]NodeDecision{other: {Choice: ChoiceBuild}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))

	// A decision whose key has another activity is not this node.
	in = piInput(PIBought, 7)
	in.Decisions = map[NodeKey]NodeDecision{{1201, 1}: {Choice: ChoiceBuild}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))

	// A decision with a bad policy is bad input.
	in = piInput(PIPlanned, 7)
	in.Decisions = map[NodeKey]NodeDecision{key: {Choice: "maybe"}}
	_, err = Plan(d, in, Snapshots{})
	require.ErrorIs(t, err, ErrBadInput)
}

func TestPIOverrideBothPoliciesOneRun(t *testing.T) {
	// The override is per node: two PI nodes on one plan take different
	// policies. 1201 is planned, a second schematic output 1202 is bought.
	d := patchedPack(t, func(tree map[string]any) {
		tree["Types"] = append(tree["Types"].([]any),
			map[string]any{"ID": 1202, "Group": 103, "Category": 43, "Name": "Mini PI Product B"})
		tree["Schematics"] = append(tree["Schematics"].([]any), map[string]any{"ID": 4002, "CycleSeconds": 1800,
			"In":  []any{map[string]any{"Type": 3004, "N": 10}},
			"Out": map[string]any{"Type": 1202, "N": 2}})
	})
	in := miniInput(Target{1201, 5}, Target{1202, 5})
	in.PI = PIBought
	in.Decisions = map[NodeKey]NodeDecision{{1201, 0}: {Choice: ChoiceBuild}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1201), 1)
	require.Empty(t, jobsOf(r, 1202))
	require.Equal(t, int64(5), buyOf(r.BuyList, 1202))
	require.Equal(t, int64(40), buyOf(r.BuyList, 3004)) // 1 cycle of 1201 x 40
}

func TestPIMarketOnlyStaysLeaf(t *testing.T) {
	// A schematic whose output is a market-only type (3004) is never planned,
	// whatever the global policy or the node decision says.
	d := patchedPack(t, func(tree map[string]any) {
		s := tree["Schematics"].([]any)[0].(map[string]any)
		s["Out"].(map[string]any)["Type"] = float64(3004)
		s["In"].([]any)[0].(map[string]any)["Type"] = float64(3001)
	})
	in := miniInput(Target{3004, 7})
	in.PI = PIPlanned
	in.Decisions = map[NodeKey]NodeDecision{{3004, 0}: {Choice: ChoiceBuild}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 3004))
	require.Equal(t, int64(7), buyOf(r.BuyList, 3004))
	require.Equal(t, int64(0), r.Totals.SchematicCycles)
	require.Len(t, warnCodes(r, "market_only"), 1)
}

func TestPIOverflowIsBlockingWarning(t *testing.T) {
	// 3 cycles of 2^62 per cycle leave int64: the node gets a blocking
	// int64_overflow warning, no job and no demand on its input; the plan is
	// still returned (ruling 1).
	d := piPack(t, float64(1<<62), 3)
	r, err := Plan(d, piInput(PIPlanned, 7), Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))
	require.Equal(t, int64(0), r.Totals.SchematicCycles)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3004))
	ws := warnCodes(r, "int64_overflow")
	require.Len(t, ws, 1)
	require.Equal(t, "blocking", ws[0].Severity)
	require.Equal(t, int32(1201), ws[0].TypeID)
}

func TestNodeKeyText(t *testing.T) {
	var k NodeKey
	require.NoError(t, k.UnmarshalText([]byte("1201:0")))
	require.Equal(t, NodeKey{1201, 0}, k)
	b, err := NodeKey{971, 5}.MarshalText()
	require.NoError(t, err)
	require.Equal(t, "971:5", string(b))
	for _, bad := range []string{"", "12", "a:1", "1:b", "1:2:3", "1:999", "4294967296:0", "+1201:0", "01201:0", "-5:-1", "-5:1", "1201:+0", "1201:00", " 1201:0"} {
		require.Error(t, (&k).UnmarshalText([]byte(bad)), bad)
	}
}

// piTwoPack adds Mini PI Product 1202 and edits the schematic list of the mini
// pack. Numbers that leave float64 precision are json.Number.
func piTwoPack(t *testing.T, edit func(s1, s2 map[string]any, mini map[string]any)) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		tys := tree["Types"].([]any)
		tree["Types"] = append(tys, map[string]any{"ID": 1202, "Group": 103, "Category": 43, "Name": "Mini PI Product 2"})
		ss := tree["Schematics"].([]any)
		s1 := ss[0].(map[string]any)
		s2 := map[string]any{"ID": 4002, "CycleSeconds": 3600,
			"In":  []any{map[string]any{"Type": 3003, "N": 1}},
			"Out": map[string]any{"Type": 1202, "N": 1}}
		tree["Schematics"] = append(ss, s2)
		edit(s1, s2, tree)
	})
}

func bigN(v string) json.Number { return json.Number(v) }

// 1202 takes 2^62 of 1201 per cycle; 7 cycles leave int64, so 1202 has a
// blocking warning and no job, and 1201 gets no demand: it has no job either
// (a job of 0 runs would be wrong).
func TestPIOverflowLeavesInputWithoutDemand(t *testing.T) {
	d := piTwoPack(t, func(s1, s2, tree map[string]any) {
		s2["In"] = []any{map[string]any{"Type": 1201, "N": bigN("4611686018427387904")}}
	})
	r, err := Plan(d, miniInput(Target{1202, 7}), Snapshots{})
	require.NoError(t, err)
	require.Len(t, warnCodes(r, "int64_overflow"), 1)
	require.Equal(t, int32(1202), warnCodes(r, "int64_overflow")[0].TypeID)
	require.Empty(t, jobsOf(r, 1202))
	require.Empty(t, jobsOf(r, 1201))
	require.Equal(t, int64(0), r.Totals.SchematicCycles)
}

// 2001 takes 1.5 x 2^62 of 1201, over maxDemand: 1201 is blocked by
// demand_implausible before its cycles are counted, and the rest of the plan
// stands.
func TestPIHugeDemandIsImplausible(t *testing.T) {
	d := piTwoPack(t, func(s1, s2, tree map[string]any) {
		s1["Out"].(map[string]any)["N"] = bigN("4611686018427387904")
		s1["In"].([]any)[0].(map[string]any)["N"] = 1
		act := activityOf(blueprintOf(tree, 2001), 1)
		act["Mats"] = []any{map[string]any{"Type": 1201, "N": bigN("6917529027641081856")}}
	})
	r, err := Plan(d, miniInput(Target{1001, 1}), Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, r, "demand_implausible", 1201)
	require.Empty(t, warnCodes(r, "int64_overflow"))
	require.Len(t, jobsOf(r, 1001), 1)
}

// 2001 takes 1e15 of 1201 (inside maxDemand); a cycle of 2^62 seconds times
// 1e15 cycles leaves int64, so 1201 is blocked by int64_overflow.
func TestPISecondsOverflow(t *testing.T) {
	d := piTwoPack(t, func(s1, s2, tree map[string]any) {
		s1["Out"].(map[string]any)["N"] = 1
		s1["In"].([]any)[0].(map[string]any)["N"] = 1
		s1["CycleSeconds"] = bigN("4611686018427387904")
		act := activityOf(blueprintOf(tree, 2001), 1)
		act["Mats"] = []any{map[string]any{"Type": 1201, "N": bigN("1000000000000000")}}
	})
	r, err := Plan(d, miniInput(Target{1001, 1}), Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, r, "int64_overflow", 1201)
	require.Equal(t, int64(0), r.Totals.SchematicCycles)
	require.Len(t, jobsOf(r, 1001), 1)
}

// The schematic cycles total of the plan cannot leave int64: maxDemand keeps a
// real plan far from it, so the pass is driven directly. The node is blocked
// and the total is unchanged.
func TestPICycleTotalOverflow(t *testing.T) {
	p := &planner{res: &PlanResult{}, byType: map[int32]int{}}
	p.res.Totals.SchematicCycles = math.MaxInt64 - 1
	gn := GraphNode{TypeID: 1201, Kind: KindSchematic, Producer: &Producer{OutQty: 1, Time: 1}}
	var pn PlanNode
	be := p.schematic(gn, &pn, 2)
	require.NotNil(t, be)
	require.Equal(t, "int64_overflow", be.code)
	require.Equal(t, int64(math.MaxInt64-1), p.res.Totals.SchematicCycles)
	require.Empty(t, p.res.Jobs)
	// One cycle less fits and is counted.
	require.Nil(t, p.schematic(gn, &pn, 1))
	require.Equal(t, int64(math.MaxInt64), p.res.Totals.SchematicCycles)
}
