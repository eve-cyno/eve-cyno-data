package industry

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Places of the netting tests: A is the facility, B and C hold stock.
const (
	placeA int64 = 60003760
	placeB int64 = 60008494
	placeC int64 = 60011866
)

// netInput is the base case of the netting goldens, by hand: 1001 x427 at ME 9
// under the production limit (40 runs a job) is 10 jobs of 40 runs, 6298 of
// 3001 each (ceil(round(40 x 173 x 0.91, 2)) = ceil(6297.2)), and one job of 27
// runs, 4251 (ceil(4250.61)): 62980 + 4251 = 67231 of 3001 to buy. The
// facility sits at place A.
func netInput(goal TargetGoal) PlanInput {
	in := miniInput(Target{1001, 427})
	in.Targets[0].Goal = goal
	in.ME = 9
	in.Split = SplitPolicy{MaxProductionLimit: true}
	in.Manufacturing.PlaceID = placeA
	return in
}

func stockAt(place int64, typ int32, n int64) map[int64]map[int32]int64 {
	return map[int64]map[int32]int64{place: {typ: n}}
}

func planSnap(t *testing.T, in PlanInput, snap Snapshots) *PlanResult {
	t.Helper()
	r, err := Plan(loadTestPack(t, "mini.json"), in, snap)
	require.NoError(t, err)
	return r
}

func TestNettingStockEmpty(t *testing.T) {
	r := planSnap(t, netInput(""), Snapshots{})
	require.Equal(t, int64(67231), buyOf(r.BuyList, 3001))
	require.Empty(t, r.HaulList)
	require.NotNil(t, r.HaulList, "the haul list is always on the wire")
}

// 1000 of 3001 at the facility place meet the first job: 67231 - 1000 = 66231
// to buy, nothing to haul.
func TestNettingStock(t *testing.T) {
	in := netInput("")
	in.StockPlaces = []int64{placeA}
	r := planSnap(t, in, Snapshots{Stock: stockAt(placeA, 3001, 1000)})
	require.Equal(t, int64(66231), buyOf(r.BuyList, 3001))
	require.Empty(t, r.HaulList)
	require.Equal(t, int64(1000), nodeOf(t, r, 3001).Stock)
	require.Empty(t, warnCodes(r, "input_not_used"))

	// Stock at a place the plan does not list is not netted.
	in.StockPlaces = []int64{placeB}
	r = planSnap(t, in, Snapshots{Stock: stockAt(placeA, 3001, 1000)})
	require.Equal(t, int64(67231), buyOf(r.BuyList, 3001))
	require.Equal(t, int64(0), nodeOf(t, r, 3001).Stock)
}

// The same stock at another place is netted the same and hauled to the
// facility: one line of 1000 from B to A.
func TestHaulListOtherPlace(t *testing.T) {
	in := netInput("")
	in.StockPlaces = []int64{placeB}
	r := planSnap(t, in, Snapshots{Stock: stockAt(placeB, 3001, 1000)})
	require.Equal(t, int64(66231), buyOf(r.BuyList, 3001))
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 1000}}, r.HaulList)

	// A facility with no place hauls nothing.
	in.Manufacturing.PlaceID = 0
	r = planSnap(t, in, Snapshots{Stock: stockAt(placeB, 3001, 1000)})
	require.Equal(t, int64(66231), buyOf(r.BuyList, 3001))
	require.Empty(t, r.HaulList)
}

// The places are drawn in the order of StockPlaces. 1001 x1 at ME 9 needs 158
// of 3001 (ceil(157.43)); 100 sit at A, 100 at B and 500 at C, which is not
// listed. A first: 100 from A, 58 hauled from B. B first: 100 hauled from B,
// 58 from A. Nothing is bought either way.
func TestHaulListPlaceOrder(t *testing.T) {
	snap := Snapshots{Stock: map[int64]map[int32]int64{
		placeA: {3001: 100}, placeB: {3001: 100}, placeC: {3001: 500}}}
	in := miniInput(Target{1001, 1})
	in.ME = 9
	in.Manufacturing.PlaceID = placeA
	in.StockPlaces = []int64{placeA, placeB}
	r := planSnap(t, in, snap)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 58}}, r.HaulList)

	in.StockPlaces = []int64{placeB, placeA, placeB}
	r = planSnap(t, in, snap)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 100}}, r.HaulList)
	require.Equal(t, int64(158), nodeOf(t, r, 3001).Stock, "a place listed twice counts once")
}

// keep plans the shortfall: 100 of 1001 in stock leave 327 runs, 8 jobs of 40
// (6298 each) and one of 7 (ceil(round(7 x 173 x 0.91, 2)) = ceil(1102.01) =
// 1103): 50384 + 1103 = 51487 of 3001. A build target does not take its own
// type from stock.
func TestKeepGoalShortfall(t *testing.T) {
	in := netInput(GoalKeep)
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{Stock: stockAt(placeA, 1001, 100)}
	r := planSnap(t, in, snap)
	n := nodeOf(t, r, 1001)
	require.Equal(t, int64(427), n.Demand)
	require.Equal(t, int64(100), n.Stock)
	require.Equal(t, int64(327), n.Runs)
	require.Equal(t, int64(0), n.Surplus)
	require.Len(t, jobsOf(r, 1001), 9)
	require.Equal(t, int64(51487), buyOf(r.BuyList, 3001))
	require.Empty(t, warnCodes(r, "input_not_used"))
	require.Empty(t, r.HaulList, "stock kept for a target stays where it is")

	in.Targets[0].Goal = GoalBuild
	r = planSnap(t, in, snap)
	require.Equal(t, int64(427), nodeOf(t, r, 1001).Runs)
	require.Equal(t, int64(67231), buyOf(r.BuyList, 3001))

	// Stock that covers the whole keep target plans nothing.
	in.Targets[0].Goal = GoalKeep
	r = planSnap(t, in, Snapshots{Stock: stockAt(placeA, 1001, 500)})
	require.Empty(t, jobsOf(r, 1001))
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
	require.Empty(t, r.Surplus)

	// Stock that meets a keep target stays where it is, even when a job of
	// the plan consumes the same type elsewhere: keep 100 of 3001 and build
	// one 1001 (173 of 3001 at place A), with 100 of 3001 at place B. The
	// keep takes the 100; the job's 173 are bought, nothing is hauled.
	in2 := miniInput(Target{1001, 1})
	in2.Targets = append(in2.Targets, TargetInput{TypeID: 3001, Quantity: 100, Goal: GoalKeep})
	in2.Manufacturing.PlaceID = placeA
	in2.StockPlaces = []int64{placeB}
	r = planSnap(t, in2, Snapshots{Stock: stockAt(placeB, 3001, 100)})
	require.Equal(t, int64(173), buyOf(r.BuyList, 3001))
	require.Equal(t, int64(100), nodeOf(t, r, 3001).Stock)
	require.Empty(t, r.HaulList, "stock kept for a target is not hauled to a job")
}

// Work in progress is project stock and is counted once. Keep 427 of 1001 with
// 40 in stock and the job 1001:1:1 done (40 made): when the 40 were delivered
// they are the stock, so 427 - 40 = 387 runs; undelivered, the 40 in stock are
// others and 427 - 40 - 40 = 347. A build target takes WIP only: 387.
func TestWIPNotNettedTwice(t *testing.T) {
	in := netInput(GoalKeep)
	in.StockPlaces = []int64{placeA}
	snap := func(done, delivered int64) Snapshots {
		return Snapshots{Stock: stockAt(placeA, 1001, 40),
			WIP: map[string]WIPEntry{"1001:1:1": {Done: done, Delivered: delivered}}}
	}
	r := planSnap(t, in, snap(40, 40))
	n := nodeOf(t, r, 1001)
	require.Equal(t, int64(387), n.Runs)
	require.Equal(t, int64(0), n.Stock)
	require.Equal(t, int64(40), n.WIP)

	r = planSnap(t, in, snap(40, 0))
	n = nodeOf(t, r, 1001)
	require.Equal(t, int64(347), n.Runs)
	require.Equal(t, int64(40), n.Stock)
	require.Equal(t, int64(40), n.WIP)

	in.Targets[0].Goal = GoalBuild
	r = planSnap(t, in, Snapshots{WIP: map[string]WIPEntry{"1001:1:1": {Done: 40}}})
	n = nodeOf(t, r, 1001)
	require.Equal(t, int64(387), n.Runs)
	require.Equal(t, int64(40), n.WIP)
	// 9 jobs of 40 (6298) and one of 27 (4251).
	require.Equal(t, int64(60933), buyOf(r.BuyList, 3001))
}

func TestSnapshotValidation(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	for name, snap := range map[string]Snapshots{
		"negative stock":     {Stock: stockAt(placeA, 3001, -1)},
		"bad wip key":        {WIP: map[string]WIPEntry{"1001:1": {Done: 1}}},
		"text wip key":       {WIP: map[string]WIPEntry{"a:1:1": {Done: 1}}},
		"negative done":      {WIP: map[string]WIPEntry{"1001:1:1": {Done: -1}}},
		"delivered past":     {WIP: map[string]WIPEntry{"1001:1:1": {Done: 1, Delivered: 2}}},
		"blueprint me":       {Blueprints: []BlueprintSnap{{Type: 2001, ME: 11}}},
		"blueprint te":       {Blueprints: []BlueprintSnap{{Type: 2001, TE: 21}}},
		"blueprint runs":     {Blueprints: []BlueprintSnap{{Type: 2001, Runs: -1, IsCopy: true}}},
		"blueprint negative": {Blueprints: []BlueprintSnap{{Type: 2001, ME: -1}}},
		"padded wip key":     {WIP: map[string]WIPEntry{"1001:1:01": {Done: 1}}},
		"plus wip key":       {WIP: map[string]WIPEntry{"+1001:1:1": {Done: 1}}},
		"aliased wip keys": {WIP: map[string]WIPEntry{
			"1001:1:1": {Done: 1}, "1001:1:01": {Done: 1}, "+1001:1:1": {Done: 1}}},
		"blueprints past bound": {Blueprints: make([]BlueprintSnap, maxSnapBlueprints+1)},
	} {
		_, err := Plan(d, miniInput(Target{1001, 1}), snap)
		require.True(t, errors.Is(err, ErrBadInput), name)
	}
	in := miniInput(Target{1001, 1})
	in.Blueprints = map[int32]BlueprintInput{2001: {ME: 11}}
	_, err := Plan(d, in, Snapshots{})
	require.True(t, errors.Is(err, ErrBadInput))
	in.Blueprints = map[int32]BlueprintInput{2001: {TE: 21}}
	_, err = Plan(d, in, Snapshots{})
	require.True(t, errors.Is(err, ErrBadInput))
}

// The skills snapshot is carried, with input_not_used; prices and indices
// are read by the cost pass since T21.
func TestSnapshotCarriedParts(t *testing.T) {
	r := planSnap(t, miniInput(Target{1001, 1}), Snapshots{
		Skills: map[int64]Skills{7: {}}})
	ws := warnCodes(r, "input_not_used")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "snapshots.skills")
	in := miniInput(Target{1001, 1})
	in.Blueprints = map[int32]BlueprintInput{2001: {Runs: 5}}
	r = planSnap(t, in, Snapshots{})
	ws = warnCodes(r, "input_not_used")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "blueprints[].runs")
}

// An owned original at a listed place sets the ME and TE: 10 runs of 1001 at
// ME 10 take ceil(round(10 x 173 x 0.9, 2)) = 1557 of 3001. The best original
// wins; the input overrides its levels (ME 5: ceil(1643.5) = 1644); one at an
// unlisted place is not owned (in.ME 0: 1730).
func TestBlueprintOwnedME(t *testing.T) {
	in := miniInput(Target{1001, 10})
	in.StockPlaces = []int64{placeA}
	bpo := func(place, me, te int64) BlueprintSnap {
		return BlueprintSnap{Type: 2001, ME: me, TE: te, Place: place}
	}
	r := planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpo(placeA, 8, 16), bpo(placeA, 10, 20), bpo(placeA, 10, 18)}})
	js := jobsOf(r, 1001)
	require.Len(t, js, 1)
	require.Equal(t, int64(10), js[0].ME)
	require.Equal(t, int64(20), js[0].TE)
	require.Equal(t, int64(1557), qtyOf(js[0].Inputs, 3001))
	n := nodeOf(t, r, 1001)
	require.Equal(t, &PlanBlueprint{TypeID: 2001, Source: "owned", ME: 10, TE: 20}, n.Blueprint)
	require.Equal(t, int64(10), *n.ME)

	in.Blueprints = map[int32]BlueprintInput{2001: {ME: 5, TE: 10}}
	r = planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpo(placeA, 10, 20)}})
	js = jobsOf(r, 1001)
	require.Equal(t, int64(5), js[0].ME)
	require.Equal(t, int64(10), js[0].TE)
	require.Equal(t, int64(1644), qtyOf(js[0].Inputs, 3001))
	require.Equal(t, "owned", nodeOf(t, r, 1001).Blueprint.Source)

	in.Blueprints = nil
	r = planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpo(placeB, 10, 20)}})
	require.Equal(t, int64(1730), qtyOf(jobsOf(r, 1001)[0].Inputs, 3001))
	require.Nil(t, nodeOf(t, r, 1001).Blueprint)

	// An unowned blueprint takes the input's assumed levels over in.ME.
	in.Blueprints = map[int32]BlueprintInput{2001: {ME: 5}}
	r = planSnap(t, in, Snapshots{})
	require.Equal(t, int64(1644), qtyOf(jobsOf(r, 1001)[0].Inputs, 3001))
}

// An owned Tech I original makes the copy node owned, without
// blueprint_assumed.
func TestBlueprintOwnedCopySource(t *testing.T) {
	r, err := miniInvention(t, 1, func(in *PlanInput) { in.StockPlaces = []int64{placeA} })
	require.NoError(t, err)
	require.Len(t, warnCodes(r, "blueprint_assumed"), 1)
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 1})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.StockPlaces = []int64{placeA}
	r, err = Plan(d, in, Snapshots{Blueprints: []BlueprintSnap{{Type: 2001, ME: 3, TE: 6, Place: placeA}}})
	require.NoError(t, err)
	require.Empty(t, warnCodes(r, "blueprint_assumed"))
	var cp *PlanBlueprint
	for _, n := range r.Nodes {
		if n.Kind == KindCopy {
			cp = n.Blueprint
		}
	}
	require.Equal(t, &PlanBlueprint{TypeID: 2001, Source: "owned", ME: 3, TE: 6}, cp)
}

// Copies are used in snapshot order, each capped at its runs. A copy of 10
// runs at ME 10 makes the first job (1557 of 3001); the other 20 runs fall
// back to in.ME 0 (3460) with blueprint_runs_short. An original makes it moot.
func TestBPCRunsShort(t *testing.T) {
	in := miniInput(Target{1001, 30})
	in.StockPlaces = []int64{placeA}
	bpc := BlueprintSnap{Type: 2001, ME: 10, TE: 20, Runs: 10, IsCopy: true, Place: placeA}
	r := planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpc}})
	js := jobsOf(r, 1001)
	require.Len(t, js, 2)
	require.Equal(t, "1001:1:1", js[0].ID)
	require.Equal(t, int64(10), js[0].Runs)
	require.Equal(t, int64(10), js[0].ME)
	require.Equal(t, int64(1557), qtyOf(js[0].Inputs, 3001))
	require.Equal(t, "1001:1:2", js[1].ID)
	require.Equal(t, int64(20), js[1].Runs)
	require.Equal(t, int64(0), js[1].ME)
	require.Equal(t, int64(3460), qtyOf(js[1].Inputs, 3001))
	require.Equal(t, int64(5017), buyOf(r.BuyList, 3001))
	ws := warnCodes(r, "blueprint_runs_short")
	require.Len(t, ws, 1)
	require.Equal(t, SeverityWarn, ws[0].Severity)
	require.False(t, r.Totals.Incomplete)
	require.Equal(t, int64(30), r.Totals.ManufacturingRuns)

	// Two copies of 10 and 25: 10 + 20 runs, no shortfall.
	bpc2 := bpc
	bpc2.Runs, bpc2.ME = 25, 4
	r = planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpc, bpc2}})
	js = jobsOf(r, 1001)
	require.Len(t, js, 2)
	require.Equal(t, int64(20), js[1].Runs)
	require.Equal(t, int64(4), js[1].ME)
	require.Empty(t, warnCodes(r, "blueprint_runs_short"))

	// A copy cut by the production limit (40 runs a job) splits.
	in.Targets[0].Quantity = 50
	in.Split = SplitPolicy{MaxProductionLimit: true}
	bpc2.Runs = 50
	r = planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpc2}})
	js = jobsOf(r, 1001)
	require.Len(t, js, 2)
	require.Equal(t, []int64{40, 10}, []int64{js[0].Runs, js[1].Runs})
}

// Stock against invention (Need): a job on an owned Tech II copy has no
// invention entry; a job on invented runs waits for the last invention job.
// 1003 x3 with an owned copy of 2003 of 2 runs: job 1 runs 2 on the copy, job
// 2 runs the one invented run. A copy of 3 runs covers all: no invention.
func TestStockVersusInventionNeeds(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.StockPlaces = []int64{placeA}
	copyOf := func(runs int64) Snapshots {
		return Snapshots{Blueprints: []BlueprintSnap{{Type: 2003, ME: 7, TE: 14, Runs: runs, IsCopy: true, Place: placeA}}}
	}
	r, err := Plan(d, in, copyOf(2))
	require.NoError(t, err)
	js := jobsOf(r, 1003)
	require.Len(t, js, 2)
	require.Equal(t, int64(2), js[0].Runs)
	require.Equal(t, int64(7), js[0].ME)
	require.Equal(t, int64(1), js[1].Runs)
	require.Equal(t, int64(2), js[1].ME, "invented runs keep the invented ME")
	inv := inventionNode(t, r)
	require.Equal(t, int64(1), inv.Demand)
	require.NotEmpty(t, inv.JobIDs)
	require.Equal(t, -1, throughOf(r, js[0].ID, "2003:8"))
	require.Equal(t, len(inv.JobIDs)-1, throughOf(r, js[1].ID, "2003:8"))
	require.Empty(t, warnCodes(r, "blueprint_runs_short"), "invention makes up the runs")

	r, err = Plan(d, in, copyOf(3))
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1003), 1)
	require.Equal(t, -1, throughOf(r, "1003:1:1", "2003:8"))
	require.Empty(t, inventionNode(t, r).JobIDs)
	require.Equal(t, int64(0), r.Totals.InventionAttempts)

	// Stock of the product itself under keep: no job, no invention.
	in.Targets[0].Goal = GoalKeep
	r, err = Plan(d, in, Snapshots{Stock: stockAt(placeA, 1003, 3)})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1003))
	require.Empty(t, inventionNode(t, r).JobIDs)
}

// A stock decision nets the stock and buys the rest.
func TestStockDecisionNets(t *testing.T) {
	r := chainPlan(t, func(in *PlanInput) {
		in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceStock}}
	})
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	in := miniInput(Target{1002, 1})
	in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceStock}}
	in.StockPlaces = []int64{placeA}
	r, err := Plan(chainPack(t), in, Snapshots{Stock: stockAt(placeA, 1001, 1)})
	require.NoError(t, err)
	require.Equal(t, int64(1), buyOf(r.BuyList, 1001))
}

// WIP is hauled from the place its entry names, never from a guess. The
// planetary product 1201 (one per 1001, bought by default) has one unit done
// by the job 1201:0:1: with no place it meets the demand and is not hauled;
// at place B it is hauled to the facility at A.
func TestWIPHaulSourcePlace(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Manufacturing.PlaceID = placeA
	r, err := Plan(piChain(t), in, Snapshots{WIP: map[string]WIPEntry{"1201:0:1": {Done: 1}}})
	require.NoError(t, err)
	require.Equal(t, int64(1), nodeOf(t, r, 1201).WIP)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1201))
	require.Empty(t, r.HaulList, "WIP with no place is not hauled")

	r, err = Plan(piChain(t), in, Snapshots{WIP: map[string]WIPEntry{"1201:0:1": {Done: 1, Place: placeB}}})
	require.NoError(t, err)
	require.Equal(t, []HaulItem{{TypeID: 1201, From: placeB, To: placeA, Quantity: 1}}, r.HaulList)

	// The place is optional on the wire and decodes strictly.
	var snap Snapshots
	dec := json.NewDecoder(strings.NewReader(`{"wip":{"1201:0:1":{"done":1,"place":60008494}}}`))
	dec.DisallowUnknownFields()
	require.NoError(t, dec.Decode(&snap))
	require.Equal(t, WIPEntry{Done: 1, Place: placeB}, snap.WIP["1201:0:1"])
}

// buildable3001 is the mini pack with a manufacturing recipe for 3001 (the
// blueprint 2004: 2 of 3002 a run), so a WIP entry 3001:1:n is the work of a
// job that makes it.
func buildable3001(t *testing.T) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		tree["Blueprints"] = append(tree["Blueprints"].([]any), map[string]any{
			"ID": 2004, "MaxRuns": 1000, "Acts": []any{map[string]any{
				"ID": 1, "Time": 60, "Mats": []any{map[string]any{"Type": 3002, "N": 2}},
				"Prods": []any{map[string]any{"Type": 3001, "N": 1}}, "ProbE4": 0}}})
	})
}

func planBuildable3001(t *testing.T, in PlanInput, snap Snapshots) *PlanResult {
	t.Helper()
	r, err := Plan(buildable3001(t), in, snap)
	require.NoError(t, err)
	return r
}

// A WIP entry nets only the node of its own type and activity (C10). 1001 x1
// at ME 9 needs 158 of 3001, built by default: of the WIP 3001:11:1 (100 done)
// and 3001:1:1 (30 done) only the manufacturing entry counts, so 128 are left
// to build.
func TestWIPNetsOnlyItsActivity(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	r := planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{
		"3001:11:1": {Done: 100},
		"3001:1:1":  {Done: 30},
	}})
	n := nodeOf(t, r, 3001)
	require.Equal(t, KindManufacturing, n.Kind)
	require.Equal(t, int64(158), n.Demand)
	require.Equal(t, int64(30), n.WIP)
	require.Equal(t, int64(128), n.Runs)

	r = planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{"3001:11:1": {Done: 100}}})
	n = nodeOf(t, r, 3001)
	require.Zero(t, n.WIP)
	require.Equal(t, int64(158), n.Runs)
}

// A buildable type the policy buys is a leaf with the rebuild key {3001, 1}:
// the WIP of an earlier revision's job 3001:1:1 still nets it, a WIP entry of
// another activity does not.
func TestWIPNetsBoughtBuildableLeaf(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	in.DefaultPolicy = PolicyBuy
	r := planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{"3001:1:1": {Done: 30}}})
	n := nodeOf(t, r, 3001)
	require.Equal(t, KindLeaf, n.Kind)
	require.Equal(t, &NodeKey{3001, 1}, n.RebuildKey)
	require.Equal(t, int64(30), n.WIP)
	require.Equal(t, int64(128), buyOf(r.BuyList, 3001))

	r = planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{"3001:11:1": {Done: 30}}})
	require.Zero(t, nodeOf(t, r, 3001).WIP)
	require.Equal(t, int64(158), buyOf(r.BuyList, 3001))
}

// A leaf with no recipe has no job that makes it, so no WIP entry nets it,
// not even one with activity 0.
func TestWIPRecipelessLeafNetsNothing(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	for _, k := range []string{"3001:1:1", "3001:0:1", "3001:11:1"} {
		r := planSnap(t, in, Snapshots{WIP: map[string]WIPEntry{k: {Done: 50}}})
		n := nodeOf(t, r, 3001)
		require.Nil(t, n.RebuildKey, k)
		require.Zero(t, n.WIP, k)
		require.Equal(t, int64(158), buyOf(r.BuyList, 3001), k)
	}
}

// The delivered WIP comes off the front of the stock before the consumers
// take it. 1001 x1 at ME 9 needs 158 of 3001 (buildable, see buildable3001)
// at the facility C; 100 sit at A and 100 at B, and the job 3001:1:1 made 50
// at B and delivered them. Free stock is 150: A gives 100 - 50 = 50, B 100;
// the WIP gives the last 8, from B. Nothing is left to build or buy.
func TestHaulSkipsDeliveredWIP(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	in.Manufacturing.PlaceID = placeC
	in.StockPlaces = []int64{placeA, placeB}
	snap := Snapshots{
		Stock: map[int64]map[int32]int64{placeA: {3001: 100}, placeB: {3001: 100}},
		WIP:   map[string]WIPEntry{"3001:1:1": {Done: 50, Delivered: 50, Place: placeB}},
	}
	r := planBuildable3001(t, in, snap)
	n := nodeOf(t, r, 3001)
	require.Equal(t, KindManufacturing, n.Kind)
	require.Zero(t, n.Runs)
	require.Equal(t, int64(150), n.Stock)
	require.Equal(t, int64(8), n.WIP)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
	require.Equal(t, []HaulItem{
		{TypeID: 3001, From: placeA, To: placeC, Quantity: 50},
		{TypeID: 3001, From: placeB, To: placeC, Quantity: 108},
	}, r.HaulList)
}

// The keep claim comes off the front of the WIP sources, so the inner demand
// is hauled from the later job, not from the first job's place. 3001 is
// buildable here (buildable3001), so its jobs' WIP counts.
func TestHaulSkipsKeepWIPOffset(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	in.Manufacturing.PlaceID = placeC
	in.Targets = append(in.Targets, TargetInput{3001, 10, GoalKeep})
	in.StockPlaces = []int64{placeA, placeB}
	snap := Snapshots{
		WIP: map[string]WIPEntry{
			"3001:1:1": {Done: 10, Place: placeA},
			"3001:1:2": {Done: 200, Place: placeB},
		},
	}
	r := planBuildable3001(t, in, snap)
	require.Zero(t, nodeOf(t, r, 3001).Runs)
	require.Equal(t, []HaulItem{
		{TypeID: 3001, From: placeB, To: placeC, Quantity: 158},
	}, r.HaulList)
}

// A node that stock or WIP meets in full makes no runs and reports no
// blueprint, even with an owned original.
func TestOwnedBlueprintWithoutRuns(t *testing.T) {
	in := miniInput(Target{1001, 10})
	in.Targets[0].Goal = GoalKeep
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{Stock: stockAt(placeA, 1001, 10),
		Blueprints: []BlueprintSnap{{Type: 2001, ME: 10, TE: 20, Place: placeA}}}
	r := planSnap(t, in, snap)
	n := nodeOf(t, r, 1001)
	require.Zero(t, n.Runs)
	require.Empty(t, jobsOf(r, 1001))
	require.Nil(t, n.Blueprint)

	// One unit short: one run on the owned original.
	snap.Stock = stockAt(placeA, 1001, 9)
	r = planSnap(t, in, snap)
	require.Equal(t, &PlanBlueprint{TypeID: 2001, Source: "owned", ME: 10, TE: 20}, nodeOf(t, r, 1001).Blueprint)
}

// The job limit counts the jobs of all blueprints of a node: 100001 owned
// copies of one run each are 100001 jobs, past maxJobsPerNode, though each
// copy alone makes one.
func TestJobLimitAcrossOwnedCopies(t *testing.T) {
	const n = maxJobsPerNode + 1
	bps := make([]BlueprintSnap, n)
	for i := range bps {
		bps[i] = BlueprintSnap{Type: 2001, Runs: 1, IsCopy: true, Place: placeA}
	}
	in := miniInput(Target{1001, n})
	in.StockPlaces = []int64{placeA}
	r := planSnap(t, in, Snapshots{Blueprints: bps})
	requireBlocked(t, r, "job_limit", 1001)
	require.Contains(t, blockingCodes(r, "job_limit")[0].Detail, "100001")
	require.Zero(t, r.Totals.ManufacturingRuns)

	// At the limit the node plans.
	in.Targets[0].Quantity = maxJobsPerNode
	r = planSnap(t, in, Snapshots{Blueprints: bps[:maxJobsPerNode]})
	require.Len(t, jobsOf(r, 1001), maxJobsPerNode)
	require.False(t, r.Totals.Incomplete)
}

// A haul line whose quantity saturates at MaxInt64 warns int64_overflow and
// marks the totals incomplete, as a dropped volume does.
func TestHaulQuantityOverflowWarns(t *testing.T) {
	p := &planner{d: &Data{}, warns: warnSet{}, res: &PlanResult{}}
	h := &hauler{p: p, at: map[int32]int{}, lines: map[haulKey]int64{}}
	h.addLine(3001, 1, 2, math.MaxInt64)
	require.Empty(t, p.warns.sorted())
	h.addLine(3001, 1, 2, 5)
	require.Equal(t, int64(math.MaxInt64), h.lines[haulKey{3001, 1, 2}])
	ws := p.warns.sorted()
	require.Len(t, ws, 1)
	require.Equal(t, "int64_overflow", ws[0].Code)
	require.Equal(t, SeverityBlocking, ws[0].Severity)
	require.Equal(t, int32(3001), ws[0].TypeID)
	require.True(t, p.res.Totals.Incomplete)
}
