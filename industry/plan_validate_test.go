package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Mini ids of the validate tests. The structure type ids are the real ones
// (SDE: Raitaru 35825, Azbel 35826, Sotiyo 35827), because the rules name
// them; the product ids are the pack's own.
const (
	vTitan   = 1301 // group 30, titan
	vSuper   = 1302 // group 659, supercarrier
	vDread   = 1303 // group 485, in the capital filter 11
	vRefinry = 36001
	vCapRig  = 5101 // size 3, only the capital filter 11, manufacturing
	vShipRig = 5102 // size 4, filter 3 (ships), manufacturing
	vReactRg = 5103 // size 3, the capital filter 11, reactions only
	vMixRg   = 5104 // size 3, manufacturing: filter 11, then filter 3
	vAnyRg   = 5105 // size 3, manufacturing, no target filter
	vDualRg  = 5106 // size 3, manufacturing: filter 11, then filter 7, both exclude a titan
	vTitan2  = 1304 // group 30, built from a supercarrier (the child of a blocked node)
)

// validatePack is the mini pack with the capital hulls (a titan, a
// supercarrier and a dreadnought, one manufacturing blueprint each), the
// structure types the rules name, a refinery (activity 11 only) and two rigs.
func validatePack(t *testing.T) *Data {
	t.Helper()
	add := func(tree map[string]any, key string, rows ...any) {
		tree[key] = append(tree[key].([]any), rows...)
	}
	return patchedPack(t, func(tree map[string]any) {
		add(tree, "Types",
			map[string]any{"ID": float64(vTitan), "Group": float64(30), "Category": float64(6), "Name": "Mini Titan"},
			map[string]any{"ID": float64(vSuper), "Group": float64(659), "Category": float64(6), "Name": "Mini Supercarrier"},
			map[string]any{"ID": float64(vDread), "Group": float64(485), "Category": float64(6), "Name": "Mini Dreadnought"},
			map[string]any{"ID": float64(vCapRig), "Group": float64(1859), "Category": float64(66), "Name": "Mini Capital Rig"},
			map[string]any{"ID": float64(vShipRig), "Group": float64(1859), "Category": float64(66), "Name": "Mini Ship Rig"},
			map[string]any{"ID": float64(vReactRg), "Group": float64(1859), "Category": float64(66), "Name": "Mini Reaction Rig"},
			map[string]any{"ID": float64(vMixRg), "Group": float64(1859), "Category": float64(66), "Name": "Mini Mixed Rig"},
			map[string]any{"ID": float64(vAnyRg), "Group": float64(1859), "Category": float64(66), "Name": "Mini Any Rig"},
			map[string]any{"ID": float64(vDualRg), "Group": float64(1859), "Category": float64(66), "Name": "Mini Dual Rig"},
			map[string]any{"ID": float64(vTitan2), "Group": float64(30), "Category": float64(6), "Name": "Mini Titan Two"})
		// Titan Two is built from a supercarrier: a manufactured child.
		add(tree, "Blueprints", map[string]any{"ID": float64(2304), "MaxRuns": float64(1), "Acts": []any{
			map[string]any{"ID": float64(1), "Time": float64(600), "ProbE4": float64(0),
				"Mats":  []any{map[string]any{"Type": float64(vSuper), "N": float64(1)}},
				"Prods": []any{map[string]any{"Type": float64(vTitan2), "N": float64(1)}}}}})
		for i, hull := range []float64{vTitan, vSuper, vDread} {
			add(tree, "Blueprints", map[string]any{"ID": float64(2301 + i), "MaxRuns": float64(1), "Acts": []any{
				map[string]any{"ID": float64(1), "Time": float64(600), "ProbE4": float64(0),
					"Mats":  []any{map[string]any{"Type": float64(3001), "N": float64(10)}},
					"Prods": []any{map[string]any{"Type": hull, "N": float64(1)}}}}})
		}
		add(tree, "Filters",
			map[string]any{"ID": float64(11), "Name": "Mini Capital", "Groups": []any{float64(485)}, "Categories": []any{}},
			map[string]any{"ID": float64(3), "Name": "Mini Ships", "Groups": []any{}, "Categories": []any{float64(6)}},
			map[string]any{"ID": float64(7), "Name": "Mini Other", "Groups": []any{float64(9999)}, "Categories": []any{}})
		add(tree, "Structures",
			map[string]any{"Type": float64(35825), "Group": float64(1404), "RigSize": float64(2)},
			map[string]any{"Type": float64(35826), "Group": float64(1404), "RigSize": float64(3)},
			map[string]any{"Type": float64(35827), "Group": float64(1404), "RigSize": float64(4)},
			map[string]any{"Type": float64(vRefinry), "Group": float64(1406), "RigSize": float64(2)})
		add(tree, "ModSources",
			map[string]any{"Type": float64(35827), "Activity": float64(1), "Kind": "time", "StructAttr": float64(2591), "Filter": float64(0)},
			map[string]any{"Type": float64(vRefinry), "Activity": float64(11), "Kind": "time", "StructAttr": float64(2591), "Filter": float64(0)},
			map[string]any{"Type": float64(vCapRig), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(11), "BonusAttr": float64(2594)},
			map[string]any{"Type": float64(vShipRig), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(3), "BonusAttr": float64(2594)},
			map[string]any{"Type": float64(vReactRg), "Activity": float64(11), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(11), "BonusAttr": float64(2594)},
			// Mixed rig: filter 11 first (excludes a titan), then filter 3 (takes it).
			map[string]any{"Type": float64(vMixRg), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(11), "BonusAttr": float64(2594)},
			map[string]any{"Type": float64(vMixRg), "Activity": float64(1), "Kind": "time", "StructAttr": float64(2592), "Filter": float64(3), "BonusAttr": float64(2594)},
			map[string]any{"Type": float64(vAnyRg), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(0), "BonusAttr": float64(2594)},
			// Dual rig: filter 11 listed before filter 7, so a sorted warning says "7, 11".
			map[string]any{"Type": float64(vDualRg), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(11), "BonusAttr": float64(2594)},
			map[string]any{"Type": float64(vDualRg), "Activity": float64(1), "Kind": "time", "StructAttr": float64(2592), "Filter": float64(7), "BonusAttr": float64(2594)})
		add(tree, "Attrs",
			map[string]any{"Type": float64(vCapRig), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(vCapRig), "Attr": float64(2357), "E4": float64(21000)},
			map[string]any{"Type": float64(vShipRig), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(vShipRig), "Attr": float64(2357), "E4": float64(21000)},
			map[string]any{"Type": float64(vMixRg), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(vMixRg), "Attr": float64(2357), "E4": float64(21000)},
			map[string]any{"Type": float64(vAnyRg), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(vAnyRg), "Attr": float64(2357), "E4": float64(21000)},
			map[string]any{"Type": float64(vDualRg), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(vDualRg), "Attr": float64(2357), "E4": float64(21000)})
		add(tree, "RigAttrs",
			map[string]any{"Type": float64(vCapRig), "Size": float64(3), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)},
			map[string]any{"Type": float64(vShipRig), "Size": float64(4), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)},
			map[string]any{"Type": float64(vReactRg), "Size": float64(3), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)},
			map[string]any{"Type": float64(vMixRg), "Size": float64(3), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)},
			map[string]any{"Type": float64(vAnyRg), "Size": float64(3), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)},
			map[string]any{"Type": float64(vDualRg), "Size": float64(3), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)})
	})
}

func validatePlan(t *testing.T, target int32, mut func(*PlanInput)) *PlanResult {
	t.Helper()
	in := miniInput(Target{target, 1})
	mut(&in)
	r, err := Plan(validatePack(t), in, Snapshots{})
	require.NoError(t, err)
	return r
}

// requireNotBlocked is the counterpart of requireBlocked: no warning of the
// code, complete totals and jobs for the type.
func requireNotBlocked(t *testing.T, r *PlanResult, code string, typ int32) {
	t.Helper()
	require.Empty(t, warnCodes(r, code), "warnings: %+v", r.Warnings)
	require.False(t, r.Totals.Incomplete)
	require.NotEmpty(t, jobsOf(r, typ))
}

func at(structure int32, sec string, sov bool) Facility {
	return Facility{StructureTypeID: structure, Security: sec, SovUpgradeConfirmed: sov}
}

func TestSupercapNeedsSotiyo(t *testing.T) {
	for _, hull := range []int32{vTitan, vSuper} {
		// A Raitaru and an Azbel are not a Sotiyo; module 35877 carries
		// disallowInEmpireSpace, so a Sotiyo in high or low sec is out too.
		for _, f := range []Facility{at(35825, "null", true), at(35826, "null", true),
			at(35827, "high", true), at(35827, "low", true)} {
			r := validatePlan(t, hull, func(in *PlanInput) { in.Manufacturing = f })
			requireBlocked(t, r, "supercap_requires_sotiyo", hull)
		}
		// A Sotiyo in null sec is allowed; an unknown security class passes
		// (security_unknown speaks for it).
		for _, sec := range []string{"null", ""} {
			r := validatePlan(t, hull, func(in *PlanInput) { in.Manufacturing = at(35827, sec, true) })
			requireNotBlocked(t, r, "supercap_requires_sotiyo", hull)
		}
	}
	// The zero-structure baseline (NPC station) is not judged: the plan
	// tests and goldens plan every hull there.
	r := validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = at(0, "high", false) })
	requireNotBlocked(t, r, "supercap_requires_sotiyo", vTitan)
	require.Empty(t, warnCodes(r, "sov_upgrade_unconfirmed"))
	// A dreadnought is not a supercapital: a Sotiyo rule does not apply to it.
	r = validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = at(35826, "null", true) })
	require.Empty(t, warnCodes(r, "supercap_requires_sotiyo"))
}

// A placement block (F1-E): the supercap node has no job, but its inputs keep
// their demand, so the buy list holds the leaves of its inputs.
func TestSupercapBlockedNodeKeepsInputs(t *testing.T) {
	r := validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = at(35825, "null", true) })
	requireBlocked(t, r, "supercap_requires_sotiyo", vTitan)
	require.NotEmpty(t, r.BuyList)
	require.Equal(t, int64(10), buyOf(r.BuyList, 3001))
	for _, n := range r.Nodes {
		if n.TypeID == 3001 {
			require.Equal(t, int64(10), n.Demand)
		}
	}
}

func TestSupercapSovUnconfirmed(t *testing.T) {
	for _, hull := range []int32{vTitan, vSuper} {
		r := validatePlan(t, hull, func(in *PlanInput) { in.Manufacturing = at(35827, "null", false) })
		w := warnCodes(r, "sov_upgrade_unconfirmed")
		require.Len(t, w, 1)
		require.Equal(t, SeverityWarn, w[0].Severity)
		require.False(t, r.Totals.Incomplete, "an unconfirmed upgrade does not block")
		require.NotEmpty(t, jobsOf(r, hull))

		r = validatePlan(t, hull, func(in *PlanInput) { in.Manufacturing = at(35827, "null", true) })
		require.Empty(t, warnCodes(r, "sov_upgrade_unconfirmed"))
	}
	// A hull that is no supercapital never asks for the upgrade.
	r := validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = at(35827, "null", false) })
	require.Empty(t, warnCodes(r, "sov_upgrade_unconfirmed"))
	// A blocked placement reports its own code, not the upgrade.
	r = validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = at(35825, "null", false) })
	require.Empty(t, warnCodes(r, "sov_upgrade_unconfirmed"))
}

func TestCapitalNeedsShipyard(t *testing.T) {
	// 35881 fits the Azbel, Sotiyo, Keepstar, Fortizar and the other
	// capital-class hulls of the SDE fit data (canFitShipType1-10: 35826,
	// 35827, 35833, 35834, 40340, 47512-47516), not a Raitaru, and it is not
	// allowed in high sec.
	for _, f := range []Facility{at(35825, "null", false), at(35826, "high", false), at(35827, "high", false)} {
		r := validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = f })
		requireBlocked(t, r, "capital_requires_35881", vDread)
	}
	// The zero-structure baseline (NPC station) is not judged; low sec is
	// allowed for 35881 (only 35877 is barred from low sec).
	for _, st := range []int32{35826, 35827, 35833, 35834, 40340, 47512, 47513, 47514, 47515, 47516} {
		r := validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = at(st, "null", false) })
		requireNotBlocked(t, r, "capital_requires_35881", vDread)
	}
	for _, f := range []Facility{at(35826, "low", false), at(35826, "null", false), at(35827, "null", false), at(0, "high", false)} {
		r := validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = f })
		requireNotBlocked(t, r, "capital_requires_35881", vDread)
	}
	// A supercapital reports the supercapital rule, not the capital one.
	r := validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = at(35825, "null", true) })
	require.Empty(t, warnCodes(r, "capital_requires_35881"))
}

func TestReactionHighSecBlocking(t *testing.T) {
	r := validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(vRefinry, "high", false) })
	requireBlocked(t, r, "reaction_highsec", 1101)
	r = validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(0, "high", false) })
	requireBlocked(t, r, "reaction_highsec", 1101)
	for _, sec := range []string{"low", "null"} {
		r = validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(vRefinry, sec, false) })
		requireNotBlocked(t, r, "reaction_highsec", 1101)
	}
	// High-sec manufacturing is no reaction.
	r = validatePlan(t, 1001, func(in *PlanInput) {})
	require.Empty(t, warnCodes(r, "reaction_highsec"))
}

// The fit data proves one activity rule: the reactors (45537-45539) fit only
// a refinery (group 1406), so a reaction in an engineering complex (1404) is
// blocked. The manufacturing plant 35878 fits groups 1657, 1404 and 1406, so
// a refinery builds, copies, researches and invents too.
func TestFacilityActivityUnsupported(t *testing.T) {
	r := validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(35827, "null", false) })
	requireBlocked(t, r, "facility_activity_unsupported", 1101)
	r = validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(vRefinry, "null", false) })
	requireNotBlocked(t, r, "facility_activity_unsupported", 1101)
	// A refinery manufactures: nothing in the fit data bars it.
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = at(vRefinry, "null", false) })
	requireNotBlocked(t, r, "facility_activity_unsupported", 1001)
	// The matching pairs are fine, as are an NPC station and a structure the
	// pack does not know (structure_unknown speaks for it).
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = at(35827, "null", false) })
	requireNotBlocked(t, r, "facility_activity_unsupported", 1001)
	// An unknown structure id passes for a reaction too, without a panic.
	r = validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(99999, "null", false) })
	requireNotBlocked(t, r, "facility_activity_unsupported", 1101)
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = at(99999, "null", false) })
	requireNotBlocked(t, r, "facility_activity_unsupported", 1001)
	r = validatePlan(t, 1001, func(in *PlanInput) {})
	requireNotBlocked(t, r, "facility_activity_unsupported", 1001)
}

func TestRigFilterExcludesTitan(t *testing.T) {
	// The capital rig's filter 11 holds the dreadnought, not the titan.
	rig := func(h int32, rigs ...int32) *PlanResult {
		return validatePlan(t, h, func(in *PlanInput) {
			in.Manufacturing = Facility{StructureTypeID: 35827, RigTypeIDs: rigs, Security: "null", SovUpgradeConfirmed: true}
		})
	}
	r := rig(vTitan, vCapRig)
	w := warnCodes(r, "rig_filter_excludes")
	require.Len(t, w, 1)
	require.Equal(t, SeverityWarn, w[0].Severity)
	require.Contains(t, w[0].Detail, "5101")
	require.False(t, r.Totals.Incomplete, "a warn does not block")
	require.NotEmpty(t, jobsOf(r, vTitan))
	// It replaces no_rig: the one warning says why no rig applies.
	require.Empty(t, warnCodes(r, "no_rig"))
	// The rig gives the titan no bonus: its terms are those of no rig.
	bare := rig(vTitan)
	require.Equal(t, bare.Jobs[0].Seconds, r.Jobs[0].Seconds)
	// The ship rig (filter 3, category 6) applies to the titan: no warning.
	require.Empty(t, warnCodes(rig(vTitan, vShipRig), "rig_filter_excludes"))
	// The capital rig applies to the dreadnought, in a Sotiyo too.
	require.Empty(t, warnCodes(rig(vDread, vCapRig), "rig_filter_excludes"))
	// One applicable rig is enough: the excluded one is not a warning, it is
	// the usual case (every node used to flood the golden plans).
	r = rig(vTitan, vShipRig, vCapRig)
	require.Empty(t, warnCodes(r, "rig_filter_excludes"))
	require.Empty(t, warnCodes(r, "no_rig"))
	// An unknown rig is rig_unknown (and no_rig), not a filter miss.
	r = rig(vTitan, 99998)
	require.Empty(t, warnCodes(r, "rig_filter_excludes"))
	require.Len(t, warnCodes(r, "no_rig"), 1)
}

// A rig for another activity is no filter miss: a reaction rig whose filter
// 11 excludes the titan says nothing about a manufacturing job, which only
// gets no_rig.
func TestRigFilterExcludesIgnoresOtherActivity(t *testing.T) {
	r := validatePlan(t, vTitan, func(in *PlanInput) {
		in.Manufacturing = Facility{StructureTypeID: 35827, RigTypeIDs: []int32{vReactRg}, Security: "null", SovUpgradeConfirmed: true}
	})
	require.Empty(t, warnCodes(r, "rig_filter_excludes"))
	require.Len(t, warnCodes(r, "no_rig"), 1)
}

// A rig that fails for another reason than its filters (its size 3 does not
// fit the Sotiyo's size 4) is no filter miss when one of its filters takes the
// product, even after an excluding filter.
func TestRigFilterExcludesNeedsEveryFilterToMiss(t *testing.T) {
	r := validatePlan(t, vTitan, func(in *PlanInput) {
		in.Manufacturing = Facility{StructureTypeID: 35827, RigTypeIDs: []int32{vMixRg}, Security: "null", SovUpgradeConfirmed: true}
	})
	require.Empty(t, warnCodes(r, "rig_filter_excludes"))
	require.Len(t, warnCodes(r, "no_rig"), 1)
}

// A filterless rig takes every product: when it fails for another reason (its
// size 3 does not fit the Sotiyo) it is no filter miss.
func TestRigFilterExcludesFilterlessRigIsNoMiss(t *testing.T) {
	r := validatePlan(t, vTitan, func(in *PlanInput) {
		in.Manufacturing = Facility{StructureTypeID: 35827, RigTypeIDs: []int32{vAnyRg}, Security: "null", SovUpgradeConfirmed: true}
	})
	require.Empty(t, warnCodes(r, "rig_filter_excludes"))
	require.Len(t, warnCodes(r, "no_rig"), 1)
}

// A rig with several excluding filters lists them sorted, whatever the pack order.
func TestRigFilterExcludesListsFiltersSorted(t *testing.T) {
	r := validatePlan(t, vTitan, func(in *PlanInput) {
		in.Manufacturing = Facility{StructureTypeID: 35827, RigTypeIDs: []int32{vDualRg}, Security: "null", SovUpgradeConfirmed: true}
	})
	ws := warnCodes(r, "rig_filter_excludes")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "filter(s) 7, 11,")
	require.Empty(t, warnCodes(r, "no_rig"))
}

// The rig warning is not limited to capital products: a manufactured product
// outside filter 11 with only the capital rig installed gets it too.
func TestRigFilterExcludesNonCapitalProduct(t *testing.T) {
	r := validatePlan(t, 1001, func(in *PlanInput) {
		in.Manufacturing = Facility{StructureTypeID: 35827, RigTypeIDs: []int32{vCapRig}, Security: "null"}
	})
	w := warnCodes(r, "rig_filter_excludes")
	require.Len(t, w, 1)
	require.Equal(t, int32(1001), w[0].TypeID)
	require.Empty(t, warnCodes(r, "no_rig"))
	// With no structure (an NPC station) the rigs are not installed: the one
	// warning is rig_no_structure, and no rig warning follows it.
	r = validatePlan(t, 1001, func(in *PlanInput) {
		in.Manufacturing = Facility{RigTypeIDs: []int32{vCapRig}, Security: "null"}
	})
	require.Len(t, warnCodes(r, "rig_no_structure"), 1)
	require.Equal(t, SeverityWarn, warnCodes(r, "rig_no_structure")[0].Severity)
	require.Empty(t, warnCodes(r, "rig_filter_excludes"))
	require.Empty(t, warnCodes(r, "no_rig"))
}

// A blocking rule fires only for a job that exists.
func TestValidateSkipsZeroRunNodes(t *testing.T) {
	stocked := func(typ int32, mut func(*PlanInput)) *PlanResult {
		in := miniInput(Target{typ, 1})
		in.Targets[0].Goal = GoalKeep // keep takes the stock of the target itself
		in.StockPlaces = []int64{placeA}
		mut(&in)
		r, err := Plan(validatePack(t), in, Snapshots{Stock: stockAt(placeA, typ, 1)})
		require.NoError(t, err)
		return r
	}
	// A reaction product fully in stock, high-sec reactions facility.
	r := stocked(1101, func(in *PlanInput) {
		in.Reactions = Facility{StructureTypeID: vRefinry, Security: "high", PlaceID: placeA}
	})
	require.Empty(t, warnCodes(r, "reaction_highsec"), "%+v", r.Warnings)
	require.False(t, r.Totals.Incomplete)
	// A titan fully in stock, planned in a Raitaru.
	r = stocked(vTitan, func(in *PlanInput) {
		in.Manufacturing = Facility{StructureTypeID: 35825, Security: "null", PlaceID: placeA}
	})
	require.Empty(t, warnCodes(r, "supercap_requires_sotiyo"), "%+v", r.Warnings)
	require.False(t, r.Totals.Incomplete)
	// A dreadnought fully in stock, planned in a Raitaru.
	r = stocked(vDread, func(in *PlanInput) {
		in.Manufacturing = Facility{StructureTypeID: 35825, Security: "null", PlaceID: placeA}
	})
	require.Empty(t, warnCodes(r, "capital_requires_35881"), "%+v", r.Warnings)
	require.False(t, r.Totals.Incomplete)
}

// Titan Two needs a supercarrier, both barred in a Raitaru: the titan keeps
// its input's demand (F1-E), so the supercarrier is blocked too, and its own
// inputs keep their demand.
func TestValidateChildOfBlockedNodeBlockedToo(t *testing.T) {
	r := validatePlan(t, vTitan2, func(in *PlanInput) { in.Manufacturing = at(35825, "null", true) })
	requireBlockedNode(t, r, "supercap_requires_sotiyo", vTitan2)
	requireBlockedNode(t, r, "supercap_requires_sotiyo", vSuper)
	require.Empty(t, jobsOf(r, vSuper))
	require.Equal(t, int64(10), buyOf(r.BuyList, 3001))
}
