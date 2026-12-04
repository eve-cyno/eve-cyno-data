package tools

import (
	"context"
	"errors"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

// planInputFor parses, resolves and builds the PlanInput of one get_production_chain call,
// the way the tool does (P2-3 then P2-4), with no live data.
func planInputFor(t *testing.T, s *sde.SDE, d *industry.Data, args map[string]any) (resolved, industry.PlanInput, error) {
	t.Helper()
	r, _, err := parseProductionRequest(args)
	require.NoError(t, err)
	res, err := resolveProductionRequest(context.Background(), s, d, r)
	require.NoError(t, err)
	if err := resolveProductionItem(s, d, &res); err != nil {
		return res, industry.PlanInput{}, err
	}
	in, err := buildPlanInput(d, res)
	return res, in, err
}

func mustPlanInput(t *testing.T, s *sde.SDE, d *industry.Data, args map[string]any) (resolved, industry.PlanInput) {
	t.Helper()
	res, in, err := planInputFor(t, s, d, args)
	require.NoError(t, err)
	return res, in
}

func typeIDByName(t *testing.T, s *sde.SDE, name string) int32 {
	t.Helper()
	id, ok := s.ResolveNames([]string{name})[name]
	require.True(t, ok, "%s is in the SDE", name)
	return int32(id)
}

func isBadRequest(err error) bool {
	var br *badRequestError
	return errors.As(err, &br)
}

func TestBuildPlanInputResolvesTheItem(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)

	res, in := mustPlanInput(t, s, d, map[string]any{"item_name": "rifter", "runs": 3})
	assert.Equal(t, int32(587), res.TypeID)
	assert.Equal(t, "Rifter", res.ItemName)
	assert.Equal(t, []industry.TargetInput{{TypeID: 587, Quantity: 3}}, in.Targets)

	_, _, err := planInputFor(t, s, d, map[string]any{"item_name": "Qwertyuiop Zxcvbnm"})
	require.Error(t, err)
	assert.True(t, isBadRequest(err))
	assert.Contains(t, err.Error(), "search_item_by_name")

	// A type nothing produces is not a chain.
	_, _, err = planInputFor(t, s, d, map[string]any{"item_name": "Tritanium"})
	require.Error(t, err)
	assert.True(t, isBadRequest(err))
	assert.Contains(t, err.Error(), "Tritanium")
}

func TestBuildPlanInputFixedFields(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	_, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Rifter", "me_level": 7, "te_level": 14,
		"policy": "buy", "alpha": true, "skills": map[string]any{"industry": 4, "advanced_industry": 3}})

	assert.Equal(t, industry.SplitPolicy{MaxProductionLimit: true, ThirtyDays: false}, in.Split, "Q8")
	assert.Equal(t, int64(7), in.ME)
	assert.Equal(t, int64(14), in.TE)
	assert.Equal(t, industry.PolicyBuy, in.DefaultPolicy)
	assert.True(t, in.Alpha)
	assert.Equal(t, int64(4), in.Skills.Industry)
	assert.Equal(t, int64(3), in.Skills.AdvancedIndustry)
	assert.Equal(t, industry.PIBought, in.PI)
	assert.Empty(t, in.Decisions, "a T1 hull has no reaction node")
	assert.Empty(t, in.Blueprints, "a T1 hull gets no T2 default")
	assert.False(t, in.Invention.Enabled)
	// The fields the tool never sends.
	assert.Nil(t, in.Facilities)
	assert.Nil(t, in.Assign)
	assert.Nil(t, in.Splits)
	assert.Nil(t, in.StockPlaces)
	assert.Nil(t, in.Research)
	assert.Equal(t, industry.RigOverlap(""), in.RigOverlap)

	_, in = mustPlanInput(t, s, d, map[string]any{"item_name": "Rifter"})
	assert.Equal(t, int64(10), in.ME)
	assert.Equal(t, int64(20), in.TE)
	assert.Equal(t, industry.PolicyBuild, in.DefaultPolicy)
}

// Services stay nil for every profile (plan 3.3): the tool cannot know a structure's service
// modules, so it never claims any, even when the resolved facility carried some.
func TestBuildPlanInputServicesNil(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	res, _ := mustPlanInput(t, s, d, map[string]any{"item_name": "Rifter"})

	ids := []int32{0}
	for _, st := range d.Structures() {
		ids = append(ids, st.Type)
	}
	require.Greater(t, len(ids), 1)
	for _, id := range ids {
		r := res
		for _, f := range []*industry.Facility{&r.Manufacturing, &r.Reactions} {
			*f = industry.Facility{StructureTypeID: id, SystemID: 30000142, Security: "high", TaxE4: 100,
				Services: []int32{35878}, ActivityTaxE4: map[int8]int64{1: 5}, Exordium: true, PlaceID: 7}
		}
		in, err := buildPlanInput(d, r)
		require.NoError(t, err, "structure %d", id)
		for name, f := range map[string]industry.Facility{"manufacturing": in.Manufacturing, "reactions": in.Reactions} {
			assert.Nil(t, f.Services, "%s services at structure %d", name, id)
			assert.Nil(t, f.ActivityTaxE4, "%s activityTaxE4 at structure %d", name, id)
			assert.False(t, f.Exordium, "%s exordium at structure %d", name, id)
			assert.Zero(t, f.PlaceID, "%s placeId at structure %d", name, id)
			assert.Equal(t, id, f.StructureTypeID)
			assert.Equal(t, int64(30000142), f.SystemID)
			assert.Equal(t, "high", f.Security)
			assert.Equal(t, int64(100), f.TaxE4)
		}
	}
}

// reactionNodes is every activity-11 node of the full graph that is not a target: the oracle
// of plan 3.4, step 2.
func reactionNodes(t *testing.T, d *industry.Data, in industry.PlanInput) map[industry.NodeKey]bool {
	t.Helper()
	targets := []industry.Target{}
	isTarget := map[int32]bool{}
	for _, tg := range in.Targets {
		targets = append(targets, industry.Target{TypeID: tg.TypeID, Quantity: tg.Quantity})
		isTarget[tg.TypeID] = true
	}
	g, err := industry.Expand(d, targets, industry.ExpandOptions{PI: in.PI, CutCycles: true,
		Invention: in.Invention.Enabled, Decryptor: in.Invention.DecryptorTypeID})
	require.NoError(t, err)
	out := map[industry.NodeKey]bool{}
	for _, n := range g.Nodes {
		if n.Activity == industry.ActReaction && !isTarget[n.TypeID] {
			out[n.Key()] = true
		}
	}
	return out
}

func TestBuildPlanInputReactionDecisions(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)

	_, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Hammerhead II"})
	want := reactionNodes(t, d, in)
	require.NotEmpty(t, want, "Hammerhead II has reaction products in its chain")
	require.Len(t, in.Decisions, len(want))
	for k := range want {
		assert.Equal(t, industry.NodeDecision{Choice: industry.ChoiceBuy, DecidedBy: "default"}, in.Decisions[k], "node %v", k)
	}
	res, err := industry.Plan(d, in, industry.Snapshots{})
	require.NoError(t, err)
	for _, j := range res.Jobs {
		assert.NotEqual(t, int8(industry.ActReaction), j.Activity, "job %s is a reaction under reactions=buy", j.ID)
	}

	_, in = mustPlanInput(t, s, d, map[string]any{"item_name": "Hammerhead II", "reactions": "build",
		"reaction_facility": map[string]any{"structure": "Tatara", "security": "null"}})
	assert.Empty(t, in.Decisions, "reactions=build decides nothing")
	res, err = industry.Plan(d, in, industry.Snapshots{})
	require.NoError(t, err)
	reactionJobs := 0
	for _, j := range res.Jobs {
		if j.Activity == int8(industry.ActReaction) {
			reactionJobs++
		}
	}
	assert.Positive(t, reactionJobs, "reactions=build plans the reactions")
}

// A reaction target is never decided buy; under reactions=buy there is no refinery to build it
// in, so the call is a bad_request naming reaction_facility (plan 4.1 and 2.4).
func TestBuildPlanInputReactionTarget(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)

	_, _, err := planInputFor(t, s, d, map[string]any{"item_name": "Fermionic Condensates"})
	require.Error(t, err)
	assert.True(t, isBadRequest(err))
	assert.Contains(t, err.Error(), "reaction_facility")

	res, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Fermionic Condensates", "runs": 2, "reactions": "build",
		"reaction_facility": map[string]any{"structure": "Tatara", "security": "null"}})
	p, ok := d.Producer(res.TypeID)
	require.True(t, ok)
	require.Equal(t, industry.ProducerReaction, p.Kind)
	assert.Equal(t, []industry.TargetInput{{TypeID: res.TypeID, Quantity: 2 * p.OutQty}}, in.Targets)
	_, decided := in.Decisions[industry.NodeKey{Type: res.TypeID, Activity: industry.ActReaction}]
	assert.False(t, decided)
}

// Q4: T2 blueprints default to ME 2 / TE 4 only when me_level or te_level is absent and
// invention is off; a given level wins.
func TestBuildPlanInputT2Default(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	hh := typeIDByName(t, s, "Hammerhead II")
	p, ok := d.Producer(hh)
	require.True(t, ok)
	bp := p.BlueprintID
	_, isT2 := d.Inventor(bp)
	require.True(t, isT2)

	for _, tc := range []struct {
		name string
		args map[string]any
		want *industry.BlueprintInput
	}{
		{"absent", map[string]any{}, &industry.BlueprintInput{ME: 2, TE: 4, Assumed: true}},
		{"me given", map[string]any{"me_level": 5}, &industry.BlueprintInput{ME: 5, TE: 4, Assumed: true}},
		{"te given", map[string]any{"te_level": 12}, &industry.BlueprintInput{ME: 2, TE: 12, Assumed: true}},
		{"both given", map[string]any{"me_level": 10, "te_level": 20}, nil},
		{"invention", map[string]any{"invention": true}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"item_name": "Hammerhead II"}
			for k, v := range tc.args {
				args[k] = v
			}
			_, in := mustPlanInput(t, s, d, args)
			got, has := in.Blueprints[bp]
			if tc.want == nil {
				assert.False(t, has)
				assert.Empty(t, in.Blueprints)
				return
			}
			require.True(t, has)
			assert.Equal(t, *tc.want, got)
			for id := range in.Blueprints {
				_, t2 := d.Inventor(id)
				assert.True(t, t2, "blueprint %d in the T2 default is a T2 blueprint", id)
			}
		})
	}
}

// A seeded T2 blueprint (an NPC corporation sells it) is not invented, so it gets no assumed
// ME 2 / TE 4. The SDE has exactly one: Medium Industrial Core II.
func TestBuildPlanInputT2DefaultSkipsSeeded(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	id := typeIDByName(t, s, "Medium Industrial Core II")
	p, ok := d.Producer(id)
	require.True(t, ok)
	_, isT2 := d.Inventor(p.BlueprintID)
	require.True(t, isT2)
	require.True(t, d.Seeded(p.BlueprintID))
	_, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Medium Industrial Core II"})
	_, has := in.Blueprints[p.BlueprintID]
	assert.False(t, has)
}

// P2-5 renders only the absent level as assumed.
func TestT2AssumedFields(t *testing.T) {
	for _, tc := range []struct {
		r      productionRequestV2
		me, te bool
	}{
		{productionRequestV2{}, true, true},
		{productionRequestV2{MESet: true}, false, true},
		{productionRequestV2{TESet: true}, true, false},
		{productionRequestV2{MESet: true, TESet: true}, false, false},
	} {
		me, te := t2AssumedFields(tc.r)
		assert.Equal(t, tc.me, me)
		assert.Equal(t, tc.te, te)
	}
}

// A Standup T2 blueprint lists Outpost Construction (group 268) before its science skills; it
// must not take a science slot.
func TestBuildPlanInputInventionSkillsStandup(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	op := typeIDByName(t, s, "Outpost Construction")
	np := typeIDByName(t, s, "Nuclear Physics")
	rs := typeIDByName(t, s, "Rocket Science")
	enc := typeIDByName(t, s, "Caldari Encryption Methods")
	res, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Standup Guided Bomb Launcher II", "invention": true,
		"skills": map[string]any{"levels": map[string]any{"Nuclear Physics": 3, "Outpost Construction": 1}}})
	assert.NotContains(t, res.InventionSkills[:2], op)
	assert.ElementsMatch(t, []int32{np, rs}, res.InventionSkills[:2])
	assert.Equal(t, enc, res.InventionSkills[2])
	levels := map[int32]int64{res.InventionSkills[0]: in.Invention.Science1, res.InventionSkills[1]: in.Invention.Science2}
	assert.Equal(t, map[int32]int64{np: 3, rs: 5}, levels)
	assert.Equal(t, int64(5), in.Invention.Encryption)
}

func TestBuildPlanInputInventionSkills(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)

	res, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Hammerhead II", "invention": true})
	assert.Equal(t, industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}, in.Invention)
	enc := typeIDByName(t, s, "Gallente Encryption Methods")
	ee := typeIDByName(t, s, "Electronic Engineering")
	gp := typeIDByName(t, s, "Graviton Physics")
	assert.Equal(t, enc, res.InventionSkills[2])
	assert.ElementsMatch(t, []int32{ee, gp}, res.InventionSkills[:2])

	res, in = mustPlanInput(t, s, d, map[string]any{"item_name": "Hammerhead II", "invention": true,
		"skills": map[string]any{"levels": map[string]any{"Graviton Physics": 4, "Gallente Encryption Methods": 3}}})
	assert.Equal(t, int64(3), in.Invention.Encryption)
	levels := map[int32]int64{res.InventionSkills[0]: in.Invention.Science1, res.InventionSkills[1]: in.Invention.Science2}
	assert.Equal(t, map[int32]int64{gp: 4, ee: 5}, levels)
}

// A PI target always sets pi: planned, or the target would be a leaf (plan 2.3).
func TestBuildPlanInputPITarget(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)

	res, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Robotics", "runs": 4})
	assert.Equal(t, industry.PIPlanned, in.PI)
	ps := d.Producers(res.TypeID)
	require.Len(t, ps, 1)
	require.Equal(t, industry.ProducerSchematic, ps[0].Kind)
	assert.Equal(t, []industry.TargetInput{{TypeID: res.TypeID, Quantity: 4 * ps[0].OutQty}}, in.Targets)
	plan, err := industry.Plan(d, in, industry.Snapshots{})
	require.NoError(t, err)
	assert.Positive(t, plan.Totals.SchematicCycles)

	_, in = mustPlanInput(t, s, d, map[string]any{"item_name": "Rifter", "pi": "build"})
	assert.Equal(t, industry.PIPlanned, in.PI)

	// Engine 2.0.0 with pi=bought on a PI target: the target is a bought leaf and no schematic
	// runs. The override (pi: planned) stays; this pins what it protects against.
	bought := in
	bought.Targets = []industry.TargetInput{{TypeID: res.TypeID, Quantity: 1}}
	bought.PI = industry.PIBought
	plan, err = industry.Plan(d, bought, industry.Snapshots{})
	require.NoError(t, err)
	assert.Zero(t, plan.Totals.SchematicCycles)
	assert.Zero(t, plan.Totals.Jobs)
	isBought := false
	for _, b := range plan.BuyList {
		isBought = isBought || b.TypeID == res.TypeID
	}
	assert.True(t, isBought, "the bought PI target is a bought leaf")
}

// Q5: system_cost_index without system uses the placeholder system id 1, on every facility and as
// the indices key; an explicit index wins over the live one.
func TestBuildPlanInputPlaceholderSystem(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	res, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Rifter", "system_cost_index": 0.0523, "include_cost": true})
	assert.Equal(t, int64(explicitIndexSystemID), in.Manufacturing.SystemID)
	assert.Equal(t, int64(1), in.Manufacturing.SystemID)

	idx := productionIndices(res.Req, nil)
	assert.Equal(t, map[int8]int64{1: 523, 5: 523, 8: 523, 11: 523}, idx)
	snap := buildSnapshots(&priceSnapshot{Average: map[int]float64{34: 5}, Adjusted: map[int]float64{34: 4}}, idx, res.SystemID, true)
	assert.Equal(t, map[int64]map[int8]int64{1: {1: 523, 5: 523, 8: 523, 11: 523}}, snap.Indices)

	// The explicit index wins over the live one.
	live := map[int8]int64{1: 100, 3: 200, 11: 300}
	res.Req.CostIndex, res.Req.CostIndexSet = 0.07, true
	assert.Equal(t, map[int8]int64{1: 700, 5: 700, 8: 700, 11: 700}, productionIndices(res.Req, live))
	res.Req.CostIndexSet = false
	assert.Equal(t, live, productionIndices(res.Req, live))

	// With a system, its id keys the indices.
	res, in = mustPlanInput(t, s, d, map[string]any{"item_name": "Rifter", "system": "Jita"})
	assert.Equal(t, int64(30000142), in.Manufacturing.SystemID)
	snap = buildSnapshots(&priceSnapshot{Average: map[int]float64{34: 5}, Adjusted: map[int]float64{34: 4}}, live, res.SystemID, true)
	assert.Equal(t, map[int64]map[int8]int64{30000142: live}, snap.Indices)
}

func TestBuildSnapshotsConversions(t *testing.T) {
	snap := &priceSnapshot{
		Average:  map[int]float64{34: 5.005, 35: 0.125, 36: 1.994999, 37: 1234567.891},
		Adjusted: map[int]float64{34: 4.995, 35: 0.015, 38: 2.5},
	}
	got := buildSnapshots(snap, map[int8]int64{1: 523}, 30000142, true)
	assert.Equal(t, map[int32]industry.PriceEntry{
		34: {Unit: 501, Source: "own"},
		35: {Unit: 13, Source: "own"},
		36: {Unit: 199, Source: "own"},
		37: {Unit: 123456789, Source: "own"},
	}, got.Prices)
	assert.Equal(t, map[int32]int64{34: 500, 35: 2, 38: 250}, got.AdjustedPrices)
	assert.Equal(t, map[int64]map[int8]int64{30000142: {1: 523}}, got.Indices)
	for _, p := range got.Prices {
		assert.Nil(t, p.Ladder)
	}
	// The snapshot sources the tool never sends.
	assert.Nil(t, got.Stock)
	assert.Nil(t, got.Blueprints)
	assert.Nil(t, got.WIP)

	// Half up, to hundredths and to E4.
	for v, want := range map[float64]int64{0: 0, 0.004: 0, 0.005: 1, 0.015: 2, 0.125: 13, 1.005: 101, 2.675: 268, 1e9: 1e11} {
		assert.Equal(t, want, toHundredths(v), "%v", v)
	}
	for v, want := range map[float64]int64{0: 0, 0.00005: 1, 0.00004: 0, 0.0523: 523, 0.14535: 1454} {
		assert.Equal(t, want, indexToE4(v), "%v", v)
	}
}

func TestBuildSnapshotsNoCost(t *testing.T) {
	snap := &priceSnapshot{Average: map[int]float64{34: 5}, Adjusted: map[int]float64{34: 4}}
	assert.Equal(t, industry.Snapshots{}, buildSnapshots(snap, map[int8]int64{1: 523}, 30000142, false), "without include_cost")
	assert.Equal(t, industry.Snapshots{}, buildSnapshots(nil, map[int8]int64{1: 523}, 30000142, true), "no snapshot")

	// No index known: adjusted prices still travel, so the engine reports index_missing (plan 3.2 rule 2).
	got := buildSnapshots(snap, nil, 0, true)
	assert.NotEmpty(t, got.AdjustedPrices)
	assert.NotEmpty(t, got.Prices)
	assert.Nil(t, got.Indices)
	got = buildSnapshots(snap, map[int8]int64{1: 523}, 0, true)
	assert.Nil(t, got.Indices, "an index needs a system id")
}

// Prices never travel without adjusted prices (plan 3.2 rule 1), whatever the snapshot holds.
func TestBuildSnapshotsPricesNeverAlone(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	gen := func() map[int]float64 {
		m := map[int]float64{}
		for i := rng.Intn(4); i > 0; i-- {
			m[34+rng.Intn(6)] = rng.Float64() * 1000
		}
		if rng.Intn(5) == 0 {
			return nil
		}
		return m
	}
	for i := 0; i < 500; i++ {
		snap := &priceSnapshot{Average: gen(), Adjusted: gen()}
		var idx map[int8]int64
		if rng.Intn(2) == 0 {
			idx = map[int8]int64{1: int64(rng.Intn(1000))}
		}
		got := buildSnapshots(snap, idx, int64(rng.Intn(2)*30000142), rng.Intn(4) != 0)
		if len(got.Prices) > 0 {
			require.NotEmpty(t, got.AdjustedPrices, "case %d: %+v", i, snap)
		}
	}
	got := buildSnapshots(&priceSnapshot{Average: map[int]float64{34: 5}}, nil, 0, true)
	assert.Empty(t, got.Prices, "an average-only snapshot sends no prices")
}

// Invariant I1 (plan 6.2): at the NPC-station baseline and ME 10, the engine gives the old tool's
// Rifter quantities.
func TestProductionPlanRifter(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	_, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Rifter"})
	assert.Equal(t, int32(0), in.Manufacturing.StructureTypeID)
	res, err := industry.Plan(d, in, buildSnapshots(nil, nil, 0, false))
	require.NoError(t, err)
	got := map[int32]int64{}
	for _, b := range res.BuyList {
		got[b.TypeID] = b.Quantity
	}
	assert.Equal(t, map[int32]int64{34: 28800, 35: 5400, 36: 2250, 37: 450}, got)
}

// A recipe with fewer than three invention skills leaves a slot empty (id 0); that slot has level 0,
// not the default 5.
func TestBuildPlanInputInventionMissingSlotLevelZero(t *testing.T) {
	s, d := testSDE(t), packForRequestTest(t)
	res, in := mustPlanInput(t, s, d, map[string]any{"item_name": "Occult S", "invention": true})
	levels := []int64{in.Invention.Science1, in.Invention.Science2, in.Invention.Encryption}
	empty := 0
	for i, id := range res.InventionSkills {
		if id == 0 {
			empty++
			assert.Zero(t, levels[i], "slot %d has no skill", i)
		} else {
			assert.Equal(t, int64(5), levels[i], "slot %d", i)
		}
	}
	assert.Positive(t, empty, "the recipe has an empty skill slot")
}
