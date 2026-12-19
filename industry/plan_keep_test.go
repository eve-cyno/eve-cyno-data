package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// F1-E: a placement block keeps the demand of the node's inputs, and dry mode
// plans nothing else of the node.

// A reaction in high security space is blocked, and its inputs keep demand.
func TestReactionHighSecKeepsInputs(t *testing.T) {
	r := validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(vRefinry, "high", false) })
	requireBlocked(t, r, "reaction_highsec", 1101)
	require.Equal(t, int64(100), buyOf(r.BuyList, 3002))
	require.Equal(t, int64(5), buyOf(r.BuyList, 3003))
	require.Zero(t, r.Totals.ReactionRuns, "no total of the blocked node")
}

// Dry mode keeps the inputs and nothing else: an owned short copy would give
// blueprint_runs_short, a frozen copy and a run cap; the blocked node carries
// its placement warning only. (No deps row is observable: decideNodes
// truncates the rows a blocked node added.)
func TestDryModeLeavesOnlyThePlacementWarning(t *testing.T) {
	in := miniInput(Target{1001, 30})
	in.StockPlaces = []int64{placeA}
	in.Frozen = &PlanFrozen{}
	in.Manufacturing = withServices(at(35825, "null", true), svcCapShipyard) // no 35878
	bpc := BlueprintSnap{Type: 2001, ME: 10, TE: 20, Runs: 10, IsCopy: true, Place: placeA}
	r := planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpc}})
	serviceBlocked(t, r, 1001, svcManufacturing)
	var mine []string
	for _, w := range r.Warnings {
		if w.TypeID == 1001 {
			mine = append(mine, w.Code)
		}
	}
	require.Equal(t, []string{"service_missing"}, mine, "%+v", r.Warnings)
	require.Empty(t, warnCodes(r, "blueprint_runs_short"))
	require.Empty(t, r.Frozen.Blueprints)
	require.Empty(t, r.Frozen.RunCaps)
	require.Empty(t, r.Jobs)
	require.Zero(t, r.Totals.Jobs)
	// The inputs use the owned copy's levels (10 runs at ME 10: 1557) and the
	// assumed blueprint for the other 20 (3460), as a real job would.
	require.Equal(t, int64(1557+3460), buyOf(r.BuyList, 3001))
}

// A blocked Tech II node keeps its invention node's attempts.
func TestBlockedT2NodeKeepsInvention(t *testing.T) {
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Manufacturing = withServices(at(35825, "null", true), svcCapShipyard, svcInventionLab)
	r := planSnap(t, in, Snapshots{})
	requireBlockedNode(t, r, "service_missing", 1003)
	inv := inventionNode(t, r)
	require.NotZero(t, inv.Demand)
	require.NotEmpty(t, inv.JobIDs)
	require.Positive(t, r.Totals.InventionAttempts)
	require.Positive(t, buyOf(r.BuyList, 3005), "the attempts' materials")
	require.Equal(t, int64(12), buyOf(r.BuyList, 3006))
}

// A later block in dry mode wins: the node rolls back in full and its one
// warning carries the later code, not the placement code.
func TestDryModeLaterBlockRollsBack(t *testing.T) {
	in := miniInput(Target{1001, 1_000_000_000_000})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	in.Manufacturing = withServices(at(35825, "null", true), svcCapShipyard)
	r := planSnap(t, in, Snapshots{})
	requireBlocked(t, r, "job_limit", 1001)
	require.Empty(t, warnCodes(r, "service_missing"))
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
}

// recipe_cycle and demand_implausible come outside produce: they still roll
// back. A node over maxDemand keeps no demand on its inputs.
func TestNonPlacementBlocksStillRollBack(t *testing.T) {
	d := loadTestPack(t, "mini-cycle.json")
	rc, err := Plan(d, miniInput(Target{1, 1}), Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, rc, "recipe_cycle", 1)

	// 1002 needs 10000 of 1001 per run: 1e12 runs ask 1e16 of 1001, over
	// maxDemand. 1001's own input 3001 (173 per unit) would add 1.7e18; only
	// 1002's own 50 per run (about 5e13) may remain.
	d = patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001, "N": 10000})
	})
	r, err := Plan(d, miniInput(Target{1002, 1_000_000_000_000}), Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, r, "demand_implausible", 1001)
	require.Positive(t, buyOf(r.BuyList, 3001))
	require.Less(t, buyOf(r.BuyList, 3001), int64(1e14), "the inputs of an implausible node keep no demand")
}

// A node blocked for its place is not timed: an assigned character with no
// skills entry adds no skills_unknown, and the blocked node does not read the
// snapshot skills (they stay input_not_used). Skills change job time, not the
// inputs' quantities.
func TestDryModeReadsNoSkills(t *testing.T) {
	in := miniInput(Target{1001, 30})
	in.Manufacturing = withServices(at(35825, "null", true), svcCapShipyard) // no 35878
	in.AssignmentUnit = map[string]AssignmentUnit{"1001:1": {CharacterID: 93, Member: "m"}}
	r := planSnap(t, in, Snapshots{Skills: map[int64]Skills{94: {}}})
	serviceBlocked(t, r, 1001, svcManufacturing)
	var mine []string
	for _, w := range r.Warnings {
		if w.TypeID == 1001 {
			mine = append(mine, w.Code)
		}
	}
	require.Equal(t, []string{"service_missing"}, mine, "%+v", r.Warnings)

	in.AssignmentUnit = map[string]AssignmentUnit{"1001:1": {CharacterID: 94, Member: "m"}}
	r = planSnap(t, in, Snapshots{Skills: map[int64]Skills{94: {}}})
	require.Len(t, warnCodes(r, "input_not_used"), 1, "the blocked node did not use the snapshot skills")
}

// A blocked node with no run time and a thirty-day split has no job to warn
// about: no thirty_day_unbounded.
func TestDryModeNoThirtyDayUnbounded(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		activityOf(blueprintOf(tree, 2001), 1)["Time"] = 0
	})
	in := miniInput(Target{1001, 30})
	in.Split = SplitPolicy{ThirtyDays: true}
	in.Manufacturing = withServices(at(35825, "null", true), svcCapShipyard)
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	serviceBlocked(t, r, 1001, svcManufacturing)
	require.Empty(t, warnCodes(r, "thirty_day_unbounded"))
	// Control: the same node built in a placeable facility does warn.
	in.Manufacturing = at(35825, "null", true)
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.NotEmpty(t, warnCodes(r, "thirty_day_unbounded"))
}

// A blocked node freezes no original blueprint: an owned BPO would be
// recorded for a real job.
func TestDryModeFreezesNoOriginal(t *testing.T) {
	in := miniInput(Target{1001, 30})
	in.StockPlaces = []int64{placeA}
	in.Frozen = &PlanFrozen{}
	in.Manufacturing = withServices(at(35825, "null", true), svcCapShipyard)
	bpo := BlueprintSnap{Type: 2001, ME: 10, TE: 20, Runs: 0, Place: placeA}
	r := planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpo}})
	serviceBlocked(t, r, 1001, svcManufacturing)
	require.Empty(t, r.Frozen.Blueprints)
	// Control: built in a placeable facility, the original is frozen.
	in.Manufacturing = at(35825, "null", true)
	r = planSnap(t, in, Snapshots{Blueprints: []BlueprintSnap{bpo}})
	require.NotEmpty(t, r.Frozen.Blueprints)
}
