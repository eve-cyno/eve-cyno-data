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
			map[string]any{"ID": float64(vShipRig), "Group": float64(1859), "Category": float64(66), "Name": "Mini Ship Rig"})
		for i, hull := range []float64{vTitan, vSuper, vDread} {
			add(tree, "Blueprints", map[string]any{"ID": float64(2301 + i), "MaxRuns": float64(1), "Acts": []any{
				map[string]any{"ID": float64(1), "Time": float64(600), "ProbE4": float64(0),
					"Mats":  []any{map[string]any{"Type": float64(3001), "N": float64(10)}},
					"Prods": []any{map[string]any{"Type": hull, "N": float64(1)}}}}})
		}
		add(tree, "Filters",
			map[string]any{"ID": float64(11), "Name": "Mini Capital", "Groups": []any{float64(485)}, "Categories": []any{}},
			map[string]any{"ID": float64(3), "Name": "Mini Ships", "Groups": []any{}, "Categories": []any{float64(6)}})
		add(tree, "Structures",
			map[string]any{"Type": float64(35825), "Group": float64(1404), "RigSize": float64(2)},
			map[string]any{"Type": float64(35826), "Group": float64(1404), "RigSize": float64(3)},
			map[string]any{"Type": float64(35827), "Group": float64(1404), "RigSize": float64(4)},
			map[string]any{"Type": float64(vRefinry), "Group": float64(1406), "RigSize": float64(2)})
		add(tree, "ModSources",
			map[string]any{"Type": float64(35827), "Activity": float64(1), "Kind": "time", "StructAttr": float64(2591), "Filter": float64(0)},
			map[string]any{"Type": float64(vRefinry), "Activity": float64(11), "Kind": "time", "StructAttr": float64(2591), "Filter": float64(0)},
			map[string]any{"Type": float64(vCapRig), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(11), "BonusAttr": float64(2594)},
			map[string]any{"Type": float64(vShipRig), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(3), "BonusAttr": float64(2594)})
		add(tree, "Attrs",
			map[string]any{"Type": float64(vCapRig), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(vCapRig), "Attr": float64(2357), "E4": float64(21000)},
			map[string]any{"Type": float64(vShipRig), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(vShipRig), "Attr": float64(2357), "E4": float64(21000)})
		add(tree, "RigAttrs",
			map[string]any{"Type": float64(vCapRig), "Size": float64(3), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)},
			map[string]any{"Type": float64(vShipRig), "Size": float64(4), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)})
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
		// A Raitaru and an Azbel are not a Sotiyo; a Sotiyo in high sec is
		// empire security.
		for _, f := range []Facility{at(35825, "null", true), at(35826, "null", true), at(35827, "high", true)} {
			r := validatePlan(t, hull, func(in *PlanInput) { in.Manufacturing = f })
			requireBlocked(t, r, "supercap_requires_sotiyo", hull)
		}
		// A Sotiyo in low or null sec is allowed (the shipyard's security class).
		for _, sec := range []string{"low", "null"} {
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

// The supercap blocked node keeps its materials out of the plan, like every
// blocked node.
func TestSupercapBlockedNodeIsRolledBack(t *testing.T) {
	r := validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = at(35825, "null", true) })
	requireBlocked(t, r, "supercap_requires_sotiyo", vTitan)
	require.Empty(t, r.BuyList)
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
	// 35881 fits a Sotiyo and an Azbel, not a Raitaru, and not in high sec.
	for _, f := range []Facility{at(35825, "null", false), at(35826, "high", false), at(35827, "high", false)} {
		r := validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = f })
		requireBlocked(t, r, "capital_requires_35881", vDread)
	}
	// The zero-structure baseline (NPC station) is not judged.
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

func TestFacilityActivityUnsupported(t *testing.T) {
	// An engineering complex (group 1404) has no reaction service in the pack.
	r := validatePlan(t, 1101, func(in *PlanInput) { in.Reactions = at(35827, "null", false) })
	requireBlocked(t, r, "facility_activity_unsupported", 1101)
	// A refinery (group 1406) has no manufacturing service.
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = at(vRefinry, "null", false) })
	requireBlocked(t, r, "facility_activity_unsupported", 1001)
	// The matching pairs are fine, as are an NPC station and a structure the
	// pack does not know (structure_unknown speaks for it).
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = at(35827, "null", false) })
	requireNotBlocked(t, r, "facility_activity_unsupported", 1001)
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
	// The rig gives the titan no bonus: its terms are those of no rig.
	bare := rig(vTitan)
	require.Equal(t, bare.Jobs[0].Seconds, r.Jobs[0].Seconds)
	// The ship rig (filter 3, category 6) applies to the titan: no warning.
	require.Empty(t, warnCodes(rig(vTitan, vShipRig), "rig_filter_excludes"))
	// The capital rig applies to the dreadnought, in a Sotiyo too.
	require.Empty(t, warnCodes(rig(vDread, vCapRig), "rig_filter_excludes"))
	// One applicable rig is enough: the excluded one is still named.
	w = warnCodes(rig(vTitan, vShipRig, vCapRig), "rig_filter_excludes")
	require.Len(t, w, 1)
	require.Contains(t, w[0].Detail, "5101")
	// An unknown rig is rig_unknown, not a filter miss.
	require.Empty(t, warnCodes(rig(vTitan, 99998), "rig_filter_excludes"))
}
