package industry

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// rigPlanPack is the mini pack with a second null-sec material rig (5002) like
// 5001 (-2.0 % material, x2.1 in null sec, size 2) and a base of 100 of
// material 3001 per run for Mini Product, so the plan reproduces the T19
// golden: runs 10, base 100, ME 10, structure 0.99.
func rigPlanPack(t *testing.T) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		tree["Types"] = append(tree["Types"].([]any), map[string]any{"ID": float64(5002), "Group": float64(400), "Category": float64(66), "Name": "Mini Rig B"})
		tree["ModSources"] = append(tree["ModSources"].([]any), map[string]any{
			"Type": float64(5002), "Activity": float64(1), "Kind": "material", "StructAttr": float64(2592), "Filter": float64(7), "BonusAttr": float64(2594)})
		tree["Attrs"] = append(tree["Attrs"].([]any),
			map[string]any{"Type": float64(5002), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(5002), "Attr": float64(2357), "E4": float64(21000)})
		tree["RigAttrs"] = append(tree["RigAttrs"].([]any),
			map[string]any{"Type": float64(5002), "Size": float64(2), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)})
		mats := activityOf(blueprintOf(tree, 2001), 1)["Mats"].([]any)
		mats[0].(map[string]any)["N"] = float64(100)
	})
}

func rigPlan(t *testing.T, overlap RigOverlap, rigs ...int32) *PlanResult {
	t.Helper()
	in := miniInput(Target{1001, 10})
	in.ME = 10
	in.RigOverlap = overlap
	in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: rigs, Security: "null"}
	r, err := Plan(rigPlanPack(t), in, Snapshots{})
	require.NoError(t, err)
	return r
}

// timeRigPlanPack adds to rigPlanPack a time bonus of both rigs (-2.0 %, x2.1
// in null sec, like the material bonus) for invention (activity 8) and copy
// (activity 5). The filter holds group 104 (the T2 blueprint, the invention
// node's type) and group 100 (Mini Product, the product that keys the copy of
// blueprint 2001).
func timeRigPlanPack(t *testing.T) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		tree["Types"] = append(tree["Types"].([]any),
			map[string]any{"ID": float64(5002), "Group": float64(400), "Category": float64(66), "Name": "Mini Rig B"})
		tree["Filters"] = append(tree["Filters"].([]any), map[string]any{"ID": float64(8), "Name": "Mini BPs", "Groups": []any{float64(100), float64(104)}, "Categories": []any{}})
		for _, rig := range []float64{5001, 5002} {
			for _, act := range []float64{5, 8} {
				tree["ModSources"] = append(tree["ModSources"].([]any), map[string]any{
					"Type": rig, "Activity": act, "Kind": "time", "StructAttr": float64(2591), "Filter": float64(8), "BonusAttr": float64(2594)})
			}
		}
		tree["Attrs"] = append(tree["Attrs"].([]any),
			map[string]any{"Type": float64(5002), "Attr": float64(2594), "E4": float64(-20000)},
			map[string]any{"Type": float64(5002), "Attr": float64(2357), "E4": float64(21000)})
		tree["RigAttrs"] = append(tree["RigAttrs"].([]any),
			map[string]any{"Type": float64(5002), "Size": float64(2), "HighE4": float64(0), "LowE4": float64(0), "NullE4": float64(21000)})
	})
}

func timeRigPlan(t *testing.T, overlap RigOverlap) *PlanResult {
	t.Helper()
	in := miniInput(Target{1003, 3})
	in.RigOverlap = overlap
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001, 5002}, Security: "null"}
	r, err := Plan(timeRigPlanPack(t), in, Snapshots{})
	require.NoError(t, err)
	return r
}

// The invention and copy jobs take the rig overlap setting too. Eight attempts
// of base 3600 s and eight copy runs of base 480 s, two -2.0 % time rigs in
// null sec (x2.1), no structure time bonus, no skills:
//
//	sum:       1 - 2 x 0.042 = 0.916; 28800 x 0.916 = 26380.8 -> 26381
//	           3840 x 0.916 = 3517.44 -> 3518
//	strongest: 1 - 0.042 = 0.958;     28800 x 0.958 = 27590.4 -> 27591
//	           3840 x 0.958 = 3678.72 -> 3679
func TestRigOverlapInventionAndCopyTime(t *testing.T) {
	for _, tc := range []struct {
		ov        RigOverlap
		inv, copy int64
		rigs      []int32
	}{
		{"", 26381, 3518, []int32{5001, 5002}},
		{RigOverlapSum, 26381, 3518, []int32{5001, 5002}},
		{RigOverlapStrongest, 27591, 3679, []int32{5001}},
	} {
		r := timeRigPlan(t, tc.ov)
		ij, cj := jobsOf(r, 2003), jobsOf(r, 2001)
		require.Len(t, ij, 1, "%q", tc.ov)
		require.Len(t, cj, 1, "%q", tc.ov)
		require.Equal(t, int64(8), ij[0].Runs)
		require.Equal(t, tc.inv, ij[0].Seconds, "invention %q", tc.ov)
		require.Equal(t, tc.copy, cj[0].Seconds, "copy %q", tc.ov)
		require.Equal(t, tc.rigs, ij[0].Modifier.RigTypeIDs, "%q", tc.ov)
		require.Equal(t, tc.rigs, cj[0].Modifier.RigTypeIDs, "%q", tc.ov)
		require.NotEmpty(t, warnCodes(r, "rig_overlap"))
		require.Len(t, ruleWarnings(r, "rig_overlap"), 1)
	}
}

func ruleWarnings(r *PlanResult, rule string) []PlanWarning {
	var out []PlanWarning
	for _, w := range warnCodes(r, "rule_unverified") {
		if strings.HasPrefix(w.Detail, rule+": ") {
			out = append(out, w)
		}
	}
	return out
}

// Two -2.0 % material rigs in null sec (x2.1) sum to 1 - 2 x 0.042 = 0.916.
// 1000 x 0.9 x 0.99 x 0.916 = 816.156, round 816.16, ceil 817. The default
// (no setting) is sum.
func TestRigOverlapSumDefault(t *testing.T) {
	for _, ov := range []RigOverlap{"", RigOverlapSum} {
		r := rigPlan(t, ov, 5001, 5002)
		js := jobsOf(r, 1001)
		require.Len(t, js, 1)
		require.Equal(t, int64(817), qtyOf(js[0].Inputs, 3001), "%q", ov)
		require.Equal(t, int64(-40000), js[0].Modifier.RigE4)
		require.Equal(t, []int32{5001, 5002}, js[0].Modifier.RigTypeIDs)
	}
}

// Strongest keeps one rig: 1 - 0.042 = 0.958; 891 x 0.958 = 853.578, round
// 853.58, ceil 854. One rig gives the same 854 in both modes.
func TestRigOverlapStrongest(t *testing.T) {
	r := rigPlan(t, RigOverlapStrongest, 5001, 5002)
	js := jobsOf(r, 1001)
	require.Len(t, js, 1)
	require.Equal(t, int64(854), qtyOf(js[0].Inputs, 3001))
	require.Equal(t, int64(-20000), js[0].Modifier.RigE4)
	require.Equal(t, []int32{5001}, js[0].Modifier.RigTypeIDs)
	for _, ov := range []RigOverlap{RigOverlapSum, RigOverlapStrongest} {
		one := jobsOf(rigPlan(t, ov, 5001), 1001)
		require.Equal(t, int64(854), qtyOf(one[0].Inputs, 3001), "%q", ov)
	}
}

// The plan-level golden of the T19 plan: material per job with the summed
// modifier is 817, the strongest 854, a single rig 854.
func TestRigOverlapMaterialGolden(t *testing.T) {
	require.Equal(t, int64(817), qtyOf(jobsOf(rigPlan(t, RigOverlapSum, 5001, 5002), 1001)[0].Inputs, 3001))
	require.Equal(t, int64(854), qtyOf(jobsOf(rigPlan(t, RigOverlapStrongest, 5001, 5002), 1001)[0].Inputs, 3001))
}

// Overlapping rigs give a rig_overlap warning per node that names the setting
// in force, and one plan-level rule_unverified for rig_overlap. One rig gives
// neither.
func TestRigOverlapWarns(t *testing.T) {
	for _, ov := range []RigOverlap{"", RigOverlapSum, RigOverlapStrongest} {
		r := rigPlan(t, ov, 5001, 5002)
		ws := warnCodes(r, "rig_overlap")
		require.Len(t, ws, 1, "%q", ov)
		require.Equal(t, int32(1001), ws[0].TypeID)
		require.Equal(t, SeverityWarn, ws[0].Severity)
		want := ov
		if want == "" {
			want = RigOverlapSum
		}
		require.Contains(t, ws[0].Detail, "rigOverlap="+string(want))
		require.Contains(t, ws[0].Detail, "UNVERIFIED")
		require.Len(t, ruleWarnings(r, "rig_overlap"), 1, "%q", ov)
		require.Empty(t, warnCodes(r, "input_not_used"), "%q: rigOverlap is used, not carried", ov)
		// The note lists the kind and the rigs readably, not as a struct dump.
		require.Contains(t, ws[0].Detail, "material: 5001,5002")
		require.NotContains(t, ws[0].Detail, "{")
	}
	r := rigPlan(t, RigOverlapSum, 5001)
	require.Empty(t, warnCodes(r, "rig_overlap"))
	require.Empty(t, ruleWarnings(r, "rig_overlap"))
}

// rig_applicability is a rule warning only when a rig is in a facility used.
func TestRigApplicabilityOnlyWithRigs(t *testing.T) {
	r := rigPlan(t, "")
	require.Empty(t, ruleWarnings(r, "rig_applicability"))
	r = rigPlan(t, "", 5001)
	require.Len(t, ruleWarnings(r, "rig_applicability"), 1)
	// The reactions facility holds a rig but no reaction is planned.
	in := miniInput(Target{1001, 10})
	in.Reactions = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001}, Security: "null"}
	r, err := Plan(rigPlanPack(t), in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, ruleWarnings(r, "rig_applicability"))
}
