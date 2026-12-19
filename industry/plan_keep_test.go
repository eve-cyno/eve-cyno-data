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
// blueprint_runs_short, a frozen copy and a run cap, and a deps row; the blocked
// node carries its placement warning only.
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

// demand_implausible and recipe_cycle come outside produce: they still roll
// back.
func TestNonPlacementBlocksStillRollBack(t *testing.T) {
	r := validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = at(35827, "null", true) })
	require.False(t, r.Totals.Incomplete)
	d := loadTestPack(t, "mini-cycle.json")
	rc, err := Plan(d, miniInput(Target{1, 1}), Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, rc, "recipe_cycle", 1)
}
