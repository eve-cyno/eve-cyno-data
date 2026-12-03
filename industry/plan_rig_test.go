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
	return patchedPack(t, rigPlanPatch)
}

func rigPlanPatch(tree map[string]any) {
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
	return patchedPack(t, timeRigPlanPatch)
}

func timeRigPlanPatch(tree map[string]any) {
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
//	multiply:  0.958 x 0.958 = 0.917764; 28800 x 0.917764 = 26431.6032 -> 26432
//	           3840 x 0.917764 = 3524.21376 -> 3525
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
		{"", 26432, 3525, []int32{5001, 5002}},
		{RigOverlapMultiply, 26432, 3525, []int32{5001, 5002}},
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
		require.Equal(t, tc.rigs, termRigIDs(ij[0].Time.Rigs), "%q", tc.ov)
		require.Equal(t, tc.rigs, termRigIDs(cj[0].Time.Rigs), "%q", tc.ov)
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

// Two -2.0 % material rigs in null sec (x2.1) multiply by default (C9):
// 0.958 x 0.958 = 0.917764; 1000 x 0.9 x 0.99 x 0.917764 = 817.727724, round
// 817.73, ceil 818. Sum gives 1 - 2 x 0.042 = 0.916; 816.156, round 816.16,
// ceil 817. The wire modifier shows the sum of the bonuses either way.
func TestRigOverlapMultiplyDefault(t *testing.T) {
	for _, c := range []struct {
		ov   RigOverlap
		want int64
	}{{"", 818}, {RigOverlapMultiply, 818}, {RigOverlapSum, 817}} {
		r := rigPlan(t, c.ov, 5001, 5002)
		js := jobsOf(r, 1001)
		require.Len(t, js, 1)
		require.Equal(t, c.want, qtyOf(js[0].Inputs, 3001), "%q", c.ov)
		require.Equal(t, int64(-40000), termBonusSum(js[0].Material.Rigs))
		require.Equal(t, int64(21000), js[0].Material.SecurityE4)
		require.Equal(t, []int32{5001, 5002}, termRigIDs(js[0].Material.Rigs))
		require.False(t, r.Totals.Incomplete)
	}
}

// Strongest keeps one rig: 1 - 0.042 = 0.958; 891 x 0.958 = 853.578, round
// 853.58, ceil 854. One rig gives the same 854 in every mode.
func TestRigOverlapStrongest(t *testing.T) {
	r := rigPlan(t, RigOverlapStrongest, 5001, 5002)
	js := jobsOf(r, 1001)
	require.Len(t, js, 1)
	require.Equal(t, int64(854), qtyOf(js[0].Inputs, 3001))
	require.Equal(t, int64(-20000), termBonusSum(js[0].Material.Rigs))
	require.Equal(t, []int32{5001}, termRigIDs(js[0].Material.Rigs))
	for _, ov := range []RigOverlap{"", RigOverlapMultiply, RigOverlapSum, RigOverlapStrongest} {
		one := jobsOf(rigPlan(t, ov, 5001), 1001)
		require.Equal(t, int64(854), qtyOf(one[0].Inputs, 3001), "%q", ov)
	}
}

// The plan-level golden of the T19 plan: material per job is 818 multiplied,
// 817 summed, 854 strongest.
func TestRigOverlapMaterialGolden(t *testing.T) {
	require.Equal(t, int64(818), qtyOf(jobsOf(rigPlan(t, RigOverlapMultiply, 5001, 5002), 1001)[0].Inputs, 3001))
	require.Equal(t, int64(817), qtyOf(jobsOf(rigPlan(t, RigOverlapSum, 5001, 5002), 1001)[0].Inputs, 3001))
	require.Equal(t, int64(854), qtyOf(jobsOf(rigPlan(t, RigOverlapStrongest, 5001, 5002), 1001)[0].Inputs, 3001))
}

// Overlapping rigs give a rig_overlap warning per node that names the setting
// in force, and one plan-level rule_unverified for rig_overlap. One rig gives
// neither.
func TestRigOverlapWarns(t *testing.T) {
	for _, ov := range []RigOverlap{"", RigOverlapMultiply, RigOverlapSum, RigOverlapStrongest} {
		r := rigPlan(t, ov, 5001, 5002)
		ws := warnCodes(r, "rig_overlap")
		require.Len(t, ws, 1, "%q", ov)
		require.Equal(t, int32(1001), ws[0].TypeID)
		require.Equal(t, SeverityWarn, ws[0].Severity)
		want := ov
		if want == "" {
			want = RigOverlapMultiply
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

// Two -30 % material rigs in null sec (x2.1) give -0.63 each. Summed, the rig
// factor is 1 - 1.26 < 0: the node gets no job and a blocking
// rig_factor_nonpositive warning names it and both rigs. Multiplied (the
// default) the factor is 0.37 x 0.37 and strongest keeps 0.37: both plan.
func TestRigFactorNonPositiveBlocksNode(t *testing.T) {
	pack := patchedPack(t, func(tree map[string]any) {
		rigPlanPatch(tree)
		strongRigs(tree)
	})
	plan := func(overlap RigOverlap) *PlanResult {
		in := miniInput(Target{1001, 10})
		in.ME = 10
		in.RigOverlap = overlap
		in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001, 5002}, Security: "null"}
		r, err := Plan(pack, in, Snapshots{})
		require.NoError(t, err)
		return r
	}
	r := plan(RigOverlapSum)
	require.True(t, r.Totals.Incomplete)
	require.Empty(t, jobsOf(r, 1001))
	ws := warnCodes(r, "rig_factor_nonpositive")
	require.Len(t, ws, 1)
	require.Equal(t, SeverityBlocking, ws[0].Severity)
	require.Equal(t, int32(1001), ws[0].TypeID)
	require.Contains(t, ws[0].Detail, "5001")
	require.Contains(t, ws[0].Detail, "5002")
	require.Contains(t, ws[0].Detail, "rigOverlap=sum")
	for _, mode := range []RigOverlap{"", RigOverlapMultiply, RigOverlapStrongest} {
		r = plan(mode)
		require.Empty(t, warnCodes(r, "rig_factor_nonpositive"), "%q", mode)
		require.Len(t, jobsOf(r, 1001), 1, "%q", mode)
		require.False(t, r.Totals.Incomplete, "%q", mode)
	}
	// 1000 x 0.9 x 0.99 x 0.37 x 0.37 = 121.9779, round 121.98, ceil 122.
	require.Equal(t, int64(122), qtyOf(jobsOf(plan(""), 1001)[0].Inputs, 3001))
}

// strongRigs sets the bonus of rigs 5001 and 5002 to -30 % (-0.63 in null
// sec): summed, two of them give the rig factor 1 - 1.26 < 0.
func strongRigs(tree map[string]any) {
	for _, a := range tree["Attrs"].([]any) {
		m := a.(map[string]any)
		if (m["Type"] == 5001.0 || m["Type"] == 5002.0) && m["Attr"] == 2594.0 {
			m["E4"] = -300000.0
		}
	}
}

func nonPositiveOn(r *PlanResult, typeID int32) []PlanWarning {
	var out []PlanWarning
	for _, w := range warnCodes(r, "rig_factor_nonpositive") {
		if w.TypeID == typeID {
			out = append(out, w)
		}
	}
	return out
}

// Invention (2003) and copy (2001) take the same guard: under sum two -30 %
// time rigs block the node; multiplied it plans. Each case keeps the time rigs
// of one activity only, so the other node still asks for its job.
func TestRigFactorNonPositiveBlocksInventionAndCopy(t *testing.T) {
	for _, tc := range []struct {
		act     float64
		blocked int32
	}{{8, 2003}, {5, 2001}} {
		pack := patchedPack(t, func(tree map[string]any) {
			timeRigPlanPatch(tree)
			strongRigs(tree)
			var keep []any
			for _, m := range tree["ModSources"].([]any) {
				if a := m.(map[string]any)["Activity"]; a == tc.act || (a != 5.0 && a != 8.0) {
					keep = append(keep, m)
				}
			}
			tree["ModSources"] = keep
		})
		plan := func(overlap RigOverlap) *PlanResult {
			in := miniInput(Target{1003, 3})
			in.RigOverlap = overlap
			in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
			in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001, 5002}, Security: "null"}
			r, err := Plan(pack, in, Snapshots{})
			require.NoError(t, err)
			return r
		}
		r := plan(RigOverlapSum)
		require.True(t, r.Totals.Incomplete, "%d", tc.blocked)
		ws := nonPositiveOn(r, tc.blocked)
		require.Len(t, ws, 1, "%d", tc.blocked)
		require.Equal(t, SeverityBlocking, ws[0].Severity, "%d", tc.blocked)
		require.Contains(t, ws[0].Detail, "5001,5002", "%d", tc.blocked)
		require.Empty(t, jobsOf(r, tc.blocked), "%d", tc.blocked)
		r = plan(RigOverlapMultiply)
		require.Empty(t, warnCodes(r, "rig_factor_nonpositive"), "%d", tc.blocked)
		require.Len(t, jobsOf(r, tc.blocked), 1, "%d", tc.blocked)
	}
}

// A research job whose time rigs give a factor at or below zero is not
// planned: blocking rig_factor_nonpositive on the blueprint.
func TestRigFactorNonPositiveBlocksResearch(t *testing.T) {
	pack := patchedPack(t, func(tree map[string]any) {
		rigPlanPatch(tree)
		bp := blueprintOf(tree, 2001)
		bp["Acts"] = append(bp["Acts"].([]any), map[string]any{"ID": 4.0, "Time": 4200.0, "Mats": []any{}, "Prods": []any{}, "ProbE4": 0.0})
		for _, rig := range []float64{5001, 5002} {
			tree["ModSources"] = append(tree["ModSources"].([]any), map[string]any{
				"Type": rig, "Activity": 4.0, "Kind": "time", "StructAttr": 2591.0, "Filter": 7.0, "BonusAttr": 2594.0})
		}
		strongRigs(tree)
	})
	plan := func(overlap RigOverlap) *PlanResult {
		in := miniInput(Target{1001, 1})
		in.RigOverlap = overlap
		in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001, 5002}, Security: "null"}
		in.Research = []ResearchRequest{{2001, 4, 0, 1}}
		r, err := Plan(pack, in, Snapshots{})
		require.NoError(t, err)
		return r
	}
	researchJobs := func(r *PlanResult) int {
		n := 0
		for _, j := range r.Jobs {
			if j.Activity == 4 {
				n++
			}
		}
		return n
	}
	r := plan(RigOverlapStrongest)
	require.Equal(t, 1, researchJobs(r))
	require.Empty(t, nonPositiveOn(r, 2001))
	r = plan(RigOverlapSum)
	require.True(t, r.Totals.Incomplete)
	require.Equal(t, 0, researchJobs(r))
	ws := nonPositiveOn(r, 2001)
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "research job is not planned")
}

// The ME research suggestion takes the same guard. The material rigs keep
// -2.0 % (the manufacturing node plans in every mode); the ME research time
// rigs read a second bonus of -30 % (-0.63 in null sec). Summed, the research
// time factor is 1 - 1.26 < 0: no me_research suggestion (its seconds would
// be at or below zero). Strongest keeps 0.37 and suggests with positive time.
func TestRigFactorNonPositiveSkipsResearchSuggestion(t *testing.T) {
	pack := patchedPack(t, func(tree map[string]any) {
		rigPlanPatch(tree)
		bp := blueprintOf(tree, 2001)
		bp["Acts"] = append(bp["Acts"].([]any), map[string]any{"ID": 4.0, "Time": 4200.0, "Mats": []any{}, "Prods": []any{}, "ProbE4": 0.0})
		for _, rig := range []float64{5001, 5002} {
			tree["ModSources"] = append(tree["ModSources"].([]any), map[string]any{
				"Type": rig, "Activity": 4.0, "Kind": "time", "StructAttr": 2591.0, "Filter": 7.0, "BonusAttr": 2595.0})
			tree["Attrs"] = append(tree["Attrs"].([]any), map[string]any{"Type": rig, "Attr": 2595.0, "E4": -300000.0})
		}
	})
	plan := func(overlap RigOverlap) *PlanResult {
		in := miniInput(Target{1001, 1})
		in.RigOverlap = overlap
		in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001, 5002}, Security: "null"}
		r, err := Plan(pack, in, Snapshots{})
		require.NoError(t, err)
		return r
	}
	r := plan(RigOverlapStrongest)
	require.Len(t, r.Suggestions, 1)
	require.Equal(t, "me_research", r.Suggestions[0].Kind)
	require.Positive(t, r.Suggestions[0].Seconds)
	r = plan(RigOverlapSum)
	require.Len(t, jobsOf(r, 1001), 1, "the manufacturing node still plans")
	for _, s := range r.Suggestions {
		require.NotEqual(t, "me_research", s.Kind, "seconds %d", s.Seconds)
	}
}

// bigRigBonus x 2.1 (null sec) is about -1.8e19, past int64; unchecked it
// wraps to -8384, a weaker product than -2.0 % x 2.1 = -420M.
const bigRigBonus = -878416384462360.0

// A rig with two material rows keeps the row whose bonus x sec overflows, so
// the node blocks instead of quietly keeping the -2.0 % row.
func TestRigPickOverflowRowBlocks(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		rigPlanPatch(tree)
		tree["ModSources"] = append(tree["ModSources"].([]any), map[string]any{
			"Type": 5001.0, "Activity": 1.0, "Kind": "material", "StructAttr": 2592.0, "Filter": 7.0, "BonusAttr": 2599.0})
		tree["Attrs"] = append(tree["Attrs"].([]any), map[string]any{"Type": 5001.0, "Attr": 2599.0, "E4": bigRigBonus})
	})
	f := Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001}, Security: "null"}
	for _, mode := range []RigOverlap{"", RigOverlapMultiply, RigOverlapSum, RigOverlapStrongest} {
		tm := d.FacilityTermsOpt(1001, 1, f, 0, 0, Skills{}, TermOptions{Overlap: mode})
		require.Equal(t, []RigOverlapNote{{Kind: "material", RigTypeIDs: []int32{5001}, Overflow: true}}, tm.NonPositive, "%q", mode)
		require.Nil(t, tm.Material.RigFactorsE10, "%q", mode)
	}
}

// Under strongest, the rig whose bonus x sec overflows is the one kept and
// named, not the lowest id with a product that fits.
func TestRigStrongestNamesOverflowRig(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		rigPlanPatch(tree)
		for _, a := range tree["Attrs"].([]any) {
			if m := a.(map[string]any); m["Type"] == 5002.0 && m["Attr"] == 2594.0 {
				m["E4"] = bigRigBonus
			}
		}
	})
	f := Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001, 5002}, Security: "null"}
	tm := d.FacilityTermsOpt(1001, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapStrongest})
	require.Equal(t, []RigOverlapNote{{Kind: "material", RigTypeIDs: []int32{5002}, Overflow: true}}, tm.NonPositive)
	require.Equal(t, []int32{5002}, tm.RigTypeIDs)
	require.Nil(t, tm.Material.RigFactorsE10)
}

// termRigIDs are the type ids of a wire block's rigs.
func termRigIDs(rs []PlanRigTerm) []int32 {
	out := []int32{}
	for _, r := range rs {
		out = append(out, r.TypeID)
	}
	return out
}

// termBonusSum is the sum of the raw bonuses of a wire block's rigs.
func termBonusSum(rs []PlanRigTerm) int64 {
	var n int64
	for _, r := range rs {
		n += r.BonusE4
	}
	return n
}

// A bonus x security product past int64 blocks like a factor at or below
// zero, but the detail does not say "at or below zero".
func TestRigOverflowWording(t *testing.T) {
	pack := patchedPack(t, func(tree map[string]any) {
		rigPlanPatch(tree)
		for _, a := range tree["Attrs"].([]any) {
			if m := a.(map[string]any); m["Type"] == 5001.0 && m["Attr"] == 2594.0 {
				m["E4"] = bigRigBonus
			}
		}
	})
	in := miniInput(Target{1001, 10})
	in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001}, Security: "null"}
	r, err := Plan(pack, in, Snapshots{})
	require.NoError(t, err)
	ws := warnCodes(r, "rig_factor_nonpositive")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "outside the range (0, int64)")
	require.NotContains(t, ws[0].Detail, "at or below zero")
	// a plain non-positive factor keeps its wording
	pack = patchedPack(t, func(tree map[string]any) { rigPlanPatch(tree); strongRigs(tree) })
	in.Manufacturing.RigTypeIDs = []int32{5001, 5002}
	in.RigOverlap = RigOverlapSum
	r, err = Plan(pack, in, Snapshots{})
	require.NoError(t, err)
	ws = warnCodes(r, "rig_factor_nonpositive")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "at or below zero")
}
