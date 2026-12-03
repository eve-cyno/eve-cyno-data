package industry

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// researchPack is the mini pack with research activities (3 TE and 4 ME, base
// 4200 s each, as blueprint 971 has in the SDE) on blueprint 2001, and a
// Research skill (attr 453, -5 % per level, TE research) and a Metallurgy
// skill (attr 468, -5 % per level, ME research). The level table of the mini
// pack is [105, 250, 595] and its source "UNVERIFIED test".
func researchPack(t *testing.T, edit func(string) string) *Data {
	t.Helper()
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	s := string(raw)
	act5 := `{"ID":5,"Time":480,"Mats":[],"Prods":[],"ProbE4":0},`
	require.Equal(t, 1, strings.Count(s, act5))
	s = strings.Replace(s, act5, act5+
		`{"ID":3,"Time":4200,"Mats":[],"Prods":[],"ProbE4":0},`+
		`{"ID":4,"Time":4200,"Mats":[],"Prods":[],"ProbE4":0},`, 1)
	sk := `"Activities":[1,5,8,3,4]}]`
	require.Equal(t, 1, strings.Count(s, sk))
	s = strings.Replace(s, sk, `"Activities":[1,5,8,3,4]},`+
		`{"Type":7202,"Attr":453,"E4":-50000,"Activities":[3]},`+
		`{"Type":7203,"Attr":468,"E4":-50000,"Activities":[4]}]`, 1)
	if edit != nil {
		s = edit(s)
	}
	d, err := LoadPack(gz(t, []byte(s)))
	require.NoError(t, err)
	return d
}

func researchJob(t *testing.T, r *PlanResult, id string) PlanJob {
	t.Helper()
	for _, j := range r.Jobs {
		if j.ID == id {
			return j
		}
	}
	require.Failf(t, "job missing", "no job %s", id)
	return PlanJob{}
}

func blockingCodes(r *PlanResult, code string) []PlanWarning {
	var out []PlanWarning
	for _, w := range warnCodes(r, code) {
		if w.Severity == "blocking" {
			out = append(out, w)
		}
	}
	return out
}

// The level table is [105, 250, 595] and the level-1 multiplier 105 is the
// SDE base time (4200 s), so a research job takes
// 4200 x (table[to] - table[from]) / 105 seconds:
//
//	0 -> 1: 4200 x 105 / 105 = 4200
//	0 -> 2: 4200 x 250 / 105 = 10000
//	1 -> 3: 4200 x (595 - 105) / 105 = 4200 x 490 / 105 = 19600
func TestResearchOptIn(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{
		{Blueprint: 2001, Activity: 3, FromLevel: 0, ToLevel: 1},
		{Blueprint: 2001, Activity: 4, FromLevel: 1, ToLevel: 3},
	}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	te := researchJob(t, r, "2001:3:1")
	me := researchJob(t, r, "2001:4:1")
	require.Equal(t, int8(3), te.Activity)
	require.Equal(t, int8(4), me.Activity)
	require.Equal(t, int32(2001), te.BlueprintTypeID)
	require.Equal(t, int64(4200), te.Seconds)
	require.Equal(t, int64(19600), me.Seconds)
	require.Empty(t, te.Inputs)
	require.Empty(t, te.Outputs)
	require.Empty(t, te.Needs)
	require.Equal(t, 3, len(r.Jobs), "one manufacturing job and the two research jobs")
	var kinds []NodeKind
	for _, n := range r.Nodes {
		if n.Kind == KindResearch {
			kinds = append(kinds, n.Kind)
			require.Equal(t, int32(2001), n.TypeID)
			require.NotNil(t, n.Research)
		}
	}
	require.Len(t, kinds, 2)
	// Opted in: no suggestion for the ME research that was asked for.
	for _, s := range r.Suggestions {
		require.NotEqual(t, int8(4), s.Activity)
	}
	// Level 0 -> 2 in one job: 4200 x 250 / 105 = 10000.
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 3, FromLevel: 0, ToLevel: 2}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(10000), researchJob(t, r, "2001:3:1").Seconds)
}

// Skills: Research V is 1 - 0.25 = 0.75 on TE research, Metallurgy V the same
// on ME research, Advanced Industry V (attr 1961, -3 % per level) is 0.85 on
// both (ruling S4). 4200 x 0.85 = 3570; 4200 x 0.85 x 0.75 = 2677.5, rounded
// up once to 2678.
func TestResearchSkillTimes(t *testing.T) {
	d := researchPack(t, nil)
	base := func(act int8) PlanInput {
		in := miniInput(Target{1001, 1})
		in.Research = []ResearchRequest{{Blueprint: 2001, Activity: act, FromLevel: 0, ToLevel: 1}}
		return in
	}
	for _, act := range []int8{3, 4} {
		in := base(act)
		in.Skills.AdvancedIndustry = 5
		r, err := Plan(d, in, Snapshots{})
		require.NoError(t, err)
		id := map[int8]string{3: "2001:3:1", 4: "2001:4:1"}[act]
		require.Equal(t, int64(3570), researchJob(t, r, id).Seconds, "AdvInd V on activity %d", act)
		in.Skills.Research, in.Skills.Metallurgy = 5, 5
		r, err = Plan(d, in, Snapshots{})
		require.NoError(t, err)
		require.Equal(t, int64(2678), researchJob(t, r, id).Seconds, "AdvInd V and the research skill on activity %d", act)
	}
	// The other research skill does not apply: Metallurgy V on TE research.
	in := base(3)
	in.Skills.Metallurgy = 5
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(4200), researchJob(t, r, "2001:3:1").Seconds)
}

// Without opt-in the plan carries one suggestion for blueprint 2001: ME
// research from the plan's ME 0 to the top of the table (level 3 here).
// Time 4200 x 595 / 105 = 23800 s. The plan makes 1 x Mini Product from 173
// Material A; at ME 3 the need is 173 x 0.97 = 167.81, rounded up to 168, so
// 5 are saved. Nothing is applied: the plan's jobs are those of the plan
// without the suggestion.
func TestResearchSuggestionNotApplied(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, r.Suggestions, 1)
	s := r.Suggestions[0]
	require.Equal(t, "me_research", s.Kind)
	require.Equal(t, int32(2001), s.BlueprintTypeID)
	require.Equal(t, int8(4), s.Activity)
	require.Equal(t, "assumed", s.Source)
	require.Equal(t, int64(0), s.FromLevel)
	require.Equal(t, int64(3), s.ToLevel)
	require.Equal(t, int64(23800), s.Seconds)
	require.Equal(t, []PlanQty{{3001, 5}}, s.MaterialSaved)
	// Not applied: one manufacturing job at ME 0 with 173 Material A.
	require.Len(t, r.Jobs, 1)
	require.Equal(t, int64(0), r.Jobs[0].ME)
	require.Equal(t, int64(173), qtyOf(r.Jobs[0].Inputs, 3001))
	for _, j := range r.Jobs {
		require.NotContains(t, []int8{3, 4}, j.Activity)
	}
	for _, n := range r.Nodes {
		require.NotEqual(t, KindResearch, n.Kind)
	}
	// The claim matches a plan that applies ME 3.
	in3 := miniInput(Target{1001, 1})
	in3.ME = 3
	r3, err := Plan(d, in3, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(168), qtyOf(r3.Jobs[0].Inputs, 3001))
	require.Empty(t, r3.Suggestions, "ME is already at the top of the table")
}

// The research table, its source and the research SCC label are in the plan
// as unverified rules.
func TestResearchTableSourceRecorded(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 3, FromLevel: 0, ToLevel: 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var table, scc string
	for _, w := range warnCodes(r, "rule_unverified") {
		switch {
		case strings.HasPrefix(w.Detail, "research_table:"):
			table = w.Detail
		case strings.HasPrefix(w.Detail, "research_scc:"):
			scc = w.Detail
		}
	}
	require.Contains(t, table, "UNVERIFIED test")
	require.Contains(t, scc, "UNVERIFIED")
	require.Contains(t, scc, "2 %")
	// A plan without research jobs or suggestions makes no research claim.
	in = miniInput(Target{1002, 1})
	in.ME = 3
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	for _, w := range warnCodes(r, "rule_unverified") {
		require.False(t, strings.HasPrefix(w.Detail, "research_"), w.Detail)
	}
}

// Bad research requests give a blocking warning and no job; the rest of the
// plan is planned and Plan returns no error.
func TestResearchInvalidRequests(t *testing.T) {
	d := researchPack(t, nil)
	cases := []struct {
		name string
		req  ResearchRequest
		want string
	}{
		{"copy activity", ResearchRequest{2001, 5, 0, 1}, "activity"},
		{"manufacturing activity", ResearchRequest{2001, 1, 0, 1}, "activity"},
		{"from equals to", ResearchRequest{2001, 3, 1, 1}, "from"},
		{"from above to", ResearchRequest{2001, 3, 2, 1}, "from"},
		{"negative from", ResearchRequest{2001, 3, -1, 1}, "range"},
		{"to above ten", ResearchRequest{2001, 3, 0, 11}, "range"},
		{"beyond the table", ResearchRequest{2001, 3, 0, 4}, "table"},
		{"unknown blueprint", ResearchRequest{9999, 3, 0, 1}, "blueprint"},
		{"no research activity", ResearchRequest{2002, 3, 0, 1}, "blueprint"},
	}
	for _, c := range cases {
		in := miniInput(Target{1001, 1})
		in.Research = []ResearchRequest{c.req}
		r, err := Plan(d, in, Snapshots{})
		require.NoError(t, err, c.name)
		bw := blockingCodes(r, "research_invalid")
		require.Len(t, bw, 1, c.name)
		require.Contains(t, bw[0].Detail, c.want, c.name)
		require.True(t, r.Totals.Incomplete, c.name)
		for _, j := range r.Jobs {
			require.NotContains(t, []int8{3, 4}, j.Activity, c.name)
		}
		for _, n := range r.Nodes {
			require.NotEqual(t, KindResearch, n.Kind, c.name)
		}
		require.Equal(t, int64(173), qtyOf(jobsOf(r, 1001)[0].Inputs, 3001), c.name+": the target is still planned")
	}
	// The boundaries are valid: 0 -> 3 at the top of the table.
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 4, 0, 3}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, blockingCodes(r, "research_invalid"))
	require.Equal(t, int64(23800), researchJob(t, r, "2001:4:1").Seconds)
	// The same (blueprint, activity) twice: the second is blocked.
	in.Research = []ResearchRequest{{2001, 4, 0, 1}, {2001, 4, 1, 2}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	bw := blockingCodes(r, "research_invalid")
	require.Len(t, bw, 1)
	require.Contains(t, bw[0].Detail, "twice")
	require.True(t, r.Totals.Incomplete)
	require.Equal(t, int64(4200), researchJob(t, r, "2001:4:1").Seconds)
}

// A table entry near int64 makes the job time leave int64: blocking warning,
// no job, no error.
func TestResearchTimeOverflow(t *testing.T) {
	d := researchPack(t, func(s string) string {
		require.Equal(t, 1, strings.Count(s, `"Levels":[105,250,595]`))
		return strings.Replace(s, `"Levels":[105,250,595]`, `"Levels":[1,9223372036854775807]`, 1)
	})
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 3, 0, 2}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	bw := blockingCodes(r, "research_overflow")
	require.Len(t, bw, 1)
	require.True(t, r.Totals.Incomplete)
	for _, j := range r.Jobs {
		require.NotEqual(t, int8(3), j.Activity)
	}
	// Level 1 of the same table is 1 x 4200 / 1 = 4200: valid.
	in.Research = []ResearchRequest{{2001, 3, 0, 1}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(4200), researchJob(t, r, "2001:3:1").Seconds)
}

// ResearchSeconds refuses a step that is not positive or a table without a
// positive first entry, and a blueprint key outside the type table raises the
// unknown-product warning for manufacturing but not for research.
func TestResearchSecondsGuards(t *testing.T) {
	neutral := TimeModifier{StructureE4: 10000}
	_, ok := ResearchSeconds(0, 105, 4200, neutral)
	require.False(t, ok)
	_, ok = ResearchSeconds(-5, 105, 4200, neutral)
	require.False(t, ok)
	_, ok = ResearchSeconds(105, 0, 4200, neutral)
	require.False(t, ok)
	s, ok := ResearchSeconds(105, 105, 4200, neutral)
	require.True(t, ok)
	require.Equal(t, int64(4200), s)

	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	for _, act := range []int8{3, 4} {
		tm := d.FacilityTerms(987654, act, in.Manufacturing, 0, 0, in.Skills)
		require.NotContains(t, tm.Warnings, warnProduct, "activity %d", act)
	}
	tm := d.FacilityTerms(987654, 1, in.Manufacturing, 0, 0, in.Skills)
	require.Contains(t, tm.Warnings, warnProduct)
}

// labPack adds to the research pack: a research time bonus on the Mini
// Engineering Complex (6001, time attribute 2599 = 0.85) and research
// activities on blueprint 2002.
func labPack(t *testing.T) *Data {
	return researchPack(t, func(s string) string {
		a := `{"Type":6001,"Activity":1,"Kind":"material","StructAttr":2600,"Filter":0},`
		require.Equal(t, 1, strings.Count(s, a))
		s = strings.Replace(s, a, a+
			`{"Type":6001,"Activity":3,"Kind":"time","StructAttr":2599,"Filter":0},`+
			`{"Type":6001,"Activity":4,"Kind":"time","StructAttr":2599,"Filter":0},`, 1)
		b := `{"Type":6001,"Attr":2600,"E4":9900},`
		require.Equal(t, 1, strings.Count(s, b))
		s = strings.Replace(s, b, b+`{"Type":6001,"Attr":2599,"E4":8500},`, 1)
		c := `{"ID":5,"Time":600,"Mats":[],"Prods":[],"ProbE4":0},`
		require.Equal(t, 1, strings.Count(s, c))
		return strings.Replace(s, c, c+
			`{"ID":3,"Time":4200,"Mats":[],"Prods":[],"ProbE4":0},`+
			`{"ID":4,"Time":4200,"Mats":[],"Prods":[],"ProbE4":0},`, 1)
	})
}

var complexLab = Facility{StructureTypeID: 6001, Security: "high"}

// ME 1 -> 3 is 4200 x (595 - 105) / 105 = 19600 s. The plan makes 1 Mini
// Product: at ME 1 the need is 173 x 0.99 = 171.27, 172 rounded up; at ME 3
// 173 x 0.97 = 167.81, 168; 4 saved.
func TestResearchSuggestionFromPlanME(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.ME = 1
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, r.Suggestions, 1)
	s := r.Suggestions[0]
	require.Equal(t, int64(1), s.FromLevel)
	require.Equal(t, int64(3), s.ToLevel)
	require.Equal(t, int64(19600), s.Seconds)
	require.Equal(t, []PlanQty{{3001, 4}}, s.MaterialSaved)
}

// The mini complex has time 0.85 for research: 4200 x 0.85 = 3570 s, and the
// suggestion's time uses the same facility (23800 x 0.85 = 20230).
func TestResearchFacilityTerms(t *testing.T) {
	d := labPack(t)
	in := miniInput(Target{1001, 1})
	in.Manufacturing = complexLab
	in.Research = []ResearchRequest{{2001, 3, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	te := researchJob(t, r, "2001:3:1")
	require.Equal(t, int64(3570), te.Seconds)
	require.Equal(t, int64(8500), te.Modifier.StructureE4)
	in.Research = nil
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, r.Suggestions, 1)
	require.Equal(t, int64(20230), r.Suggestions[0].Seconds)
	// The material the suggestion saves uses the plan's facility: structure
	// 0.99 on top of ME: now 173 x 0.99 = 171.27 -> 172; ME 3: 173 x 0.97 x 0.99
	// = 166.1 -> 167 (the rounding is once, on the product of the factors); 5 saved.
	require.Equal(t, []PlanQty{{3001, 5}}, r.Suggestions[0].MaterialSaved)
}

// A TE request does not stand for the ME research: the ME suggestion stays.
func TestResearchTERequestKeepsMESuggestion(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 3, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, r.Suggestions, 1)
	require.Equal(t, int8(4), r.Suggestions[0].Activity)
	in.Research = []ResearchRequest{{2001, 4, 0, 1}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, r.Suggestions)
}

// With the blueprint's run limit (40), 50 runs of Mini Product are two jobs, of
// 40 and 10 runs. Now they need 173 x 40 = 6920 and 1730. At ME 3: 6920 x 0.97
// = 6712.4 -> 6713 and 1730 x 0.97 = 1678.1 -> 1679. Saved 207 + 51 = 258.
func TestResearchSuggestionSumsAllJobsOfANode(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 50})
	in.Split.MaxProductionLimit = true
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1001), 2)
	require.Len(t, r.Suggestions, 1)
	require.Equal(t, []PlanQty{{3001, 258}}, r.Suggestions[0].MaterialSaved)
}

// Blueprint 2002 takes 50 Material A and 3 Unsourced. At ME 3 the 3 stay 3
// (2.91 -> 3) and the 50 become 49 (48.5 -> 49): only Material A is listed.
func TestResearchSuggestionOmitsUnsavedTypes(t *testing.T) {
	d := labPack(t)
	r, err := Plan(d, miniInput(Target{1002, 1}), Snapshots{})
	require.NoError(t, err)
	var s *PlanSuggestion
	for i := range r.Suggestions {
		if r.Suggestions[i].BlueprintTypeID == 2002 {
			s = &r.Suggestions[i]
		}
	}
	require.NotNil(t, s)
	require.Equal(t, []PlanQty{{3001, 1}}, s.MaterialSaved)
}

// Facility terms of a research job (an unknown rig here) reach the plan as a
// warning on the blueprint.
func TestResearchJobFacilityWarnings(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Manufacturing = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{99999}, Security: "high"}
	in.Research = []ResearchRequest{{2001, 3, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var onBlueprint int
	for _, w := range warnCodes(r, "rig_unknown") {
		if w.TypeID == 2001 {
			onBlueprint++
		}
	}
	require.Equal(t, 1, onBlueprint)
}

// Research is never free: the materials of the research recipe are consumed
// once per job, whatever the levels, and are bought. Blueprint 2001's ME
// research here takes 6 Material A and 2 Material B; the plan also buys 173
// Material A for the product.
func TestResearchMaterialsOncePerJob(t *testing.T) {
	d := researchPack(t, func(s string) string {
		old := `{"ID":4,"Time":4200,"Mats":[],"Prods":[],"ProbE4":0}`
		require.Equal(t, 1, strings.Count(s, old))
		return strings.Replace(s, old,
			`{"ID":4,"Time":4200,"Mats":[{"Type":3001,"N":6},{"Type":3002,"N":2}],"Prods":[],"ProbE4":0}`, 1)
	})
	rr, ok := d.ResearchRecipe(2001, 4)
	require.True(t, ok)
	require.Equal(t, []Qty{{3001, 6}, {3002, 2}}, rr.Mats)
	in := miniInput(Target{1001, 1})
	for _, to := range []int64{1, 3} {
		in.Research = []ResearchRequest{{2001, 4, 0, to}}
		r, err := Plan(d, in, Snapshots{})
		require.NoError(t, err)
		me := researchJob(t, r, "2001:4:1")
		require.Equal(t, []PlanQty{{3001, 6}, {3002, 2}}, me.Inputs)
		require.Equal(t, int64(179), buyOf(r.BuyList, 3001))
		require.Equal(t, int64(2), buyOf(r.BuyList, 3002))
	}
	// The TE research of the same blueprint has no materials.
	in.Research = []ResearchRequest{{2001, 3, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, researchJob(t, r, "2001:3:1").Inputs)
	require.Equal(t, int64(173), buyOf(r.BuyList, 3001))
}

// The research node says which activity it is, and a job with no inputs or
// outputs is "[]" in JSON, not null.
func TestResearchNodeActivityAndEmptyListsMarshal(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 3, 0, 1}, {2001, 4, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var acts []int8
	for _, n := range r.Nodes {
		if n.Kind == KindResearch {
			acts = append(acts, n.Research.Activity)
		}
	}
	require.Equal(t, []int8{3, 4}, acts)
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"inputs":null`)
	require.NotContains(t, string(raw), `"outputs":null`)
	require.Contains(t, string(raw), `"activity":3,"fromLevel":0`)
}

// A copy job with no recipe materials has [] inputs in JSON, not null.
func TestCopyJobWithoutMatsInputsMarshal(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1003, 1})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var copies int
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			copies++
			require.NotNil(t, j.Inputs)
			require.Empty(t, j.Inputs)
		}
	}
	require.NotZero(t, copies)
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"inputs":null`)
	// Copy jobs exist, so the rule is recorded even when no recipe has mats.
	require.Equal(t, 1, countRule(r, "research_materials"))
}

// copyMatsPack gives both Tech I blueprints a copy recipe with materials:
// 4 Material B (3002) and 2 Material D (3004, market-only in the mini pack).
func copyMatsPack(t *testing.T) *Data {
	t.Helper()
	return researchPack(t, func(s string) string {
		for _, old := range []string{`{"ID":5,"Time":480,"Mats":[]`, `{"ID":5,"Time":600,"Mats":[]`} {
			require.Equal(t, 1, strings.Count(s, old))
			s = strings.Replace(s, old, strings.TrimSuffix(old, `[]`)+`[{"Type":3002,"N":4},{"Type":3004,"N":2}]`, 1)
		}
		return s
	})
}

// Copying is never free (spec 6.3): each copy job consumes the materials of
// the copy recipe once, whatever its runs, and they are bought. The type
// 3004 has no source, so its buy line is market-only with a warning, and the
// plan records the research_materials rule as unverified.
func TestCopyMaterialsBoughtOncePerJob(t *testing.T) {
	d := copyMatsPack(t)
	cr, ok := d.CopyRecipe(2001)
	require.True(t, ok)
	require.Equal(t, []Qty{{3002, 4}, {3004, 2}}, cr.Mats)
	in := miniInput(Target{1003, 1})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var copies int
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			copies++
			require.Equal(t, []PlanQty{{3002, 4}, {3004, 2}}, j.Inputs, j.ID)
		}
	}
	require.NotZero(t, copies)
	require.Equal(t, int64(2*copies), buyOf(r.BuyList, 3004))
	for _, b := range r.BuyList {
		require.Equal(t, b.TypeID == 3004, b.MarketOnly, "type %d", b.TypeID)
	}
	var mo int
	for _, w := range warnCodes(r, "market_only") {
		if w.TypeID == 3004 {
			mo++
		}
	}
	require.Equal(t, 1, mo)
	require.Equal(t, 1, countRule(r, "research_materials"))
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"inputs":null`)
}

// requireOneLinePerType checks that no type has two buy lines and that each
// market-only type has exactly one market_only warning and its flag.
func requireOneLinePerType(t *testing.T, d *Data, r *PlanResult) {
	t.Helper()
	seen := map[int32]bool{}
	for i, b := range r.BuyList {
		require.False(t, seen[b.TypeID], "type %d has two buy lines", b.TypeID)
		seen[b.TypeID] = true
		require.Equal(t, d.IsMarketOnly(b.TypeID), b.MarketOnly, "type %d", b.TypeID)
		if i > 0 {
			require.Less(t, r.BuyList[i-1].TypeID, b.TypeID, "the buy list is sorted by type id")
		}
	}
	mo := map[int32]int{}
	for _, w := range warnCodes(r, "market_only") {
		mo[w.TypeID]++
	}
	for typ, n := range mo {
		require.Equal(t, 1, n, "type %d", typ)
		require.True(t, seen[typ], "type %d is warned but not bought", typ)
	}
	for _, b := range r.BuyList {
		if b.MarketOnly {
			require.Equal(t, 1, mo[b.TypeID], "type %d", b.TypeID)
		}
	}
}

// A copy material that is also a graph leaf (here a target) is one demand:
// one buy line of the target plus the copy jobs' need, one market_only
// warning. The copy job waits for nothing: the leaf has no job.
func TestCopyMaterialAlsoTargetOneBuyLine(t *testing.T) {
	d := copyMatsPack(t)
	in := miniInput(Target{1003, 1}, Target{3004, 5})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var copies int64
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			copies++
			require.Equal(t, []PlanQty{{3002, 4}, {3004, 2}}, j.Inputs, j.ID)
			require.Empty(t, j.Needs, j.ID)
		}
	}
	require.Positive(t, copies)
	requireOneLinePerType(t, d, r)
	require.Equal(t, 5+2*copies, buyOf(r.BuyList, 3004))
	require.Equal(t, 4*copies, buyOf(r.BuyList, 3002))
	require.Len(t, warnCodes(r, "market_only"), 1)
}

// A copy material that is also an invention input (3005 is consumed by every
// invention attempt of the mini pack) is one demand with one buy line.
func TestCopyMaterialAlsoInventionInputOneBuyLine(t *testing.T) {
	d := researchPack(t, func(s string) string {
		old := `{"ID":5,"Time":480,"Mats":[]`
		require.Equal(t, 1, strings.Count(s, old))
		return strings.Replace(s, old, `{"ID":5,"Time":480,"Mats":[{"Type":3005,"N":4}]`, 1)
	})
	in := miniInput(Target{1003, 1})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var copies, attempts int64
	for _, j := range r.Jobs {
		switch j.Activity {
		case 5:
			copies++
		case 8:
			attempts += j.Runs
		}
	}
	require.Positive(t, copies)
	requireOneLinePerType(t, d, r)
	require.Equal(t, 4*copies+8*attempts, buyOf(r.BuyList, 3005))
}

// Over a plan of several targets with copy, research and invention, every type
// has one buy line and every market-only type one market_only warning; the
// quantities are the sums of all demands: targets, copy jobs and research.
func TestBuyListOneLinePerTypeMultiTarget(t *testing.T) {
	d := researchPack(t, func(s string) string {
		for _, old := range []string{`{"ID":5,"Time":480,"Mats":[]`, `{"ID":5,"Time":600,"Mats":[]`} {
			require.Equal(t, 1, strings.Count(s, old))
			s = strings.Replace(s, old, strings.TrimSuffix(old, `[]`)+`[{"Type":3002,"N":4},{"Type":3004,"N":2}]`, 1)
		}
		old := `{"ID":4,"Time":4200,"Mats":[]`
		require.Equal(t, 1, strings.Count(s, old))
		return strings.Replace(s, old, `{"ID":4,"Time":4200,"Mats":[{"Type":3004,"N":7},{"Type":3002,"N":2}]`, 1)
	})
	in := miniInput(Target{1003, 3}, Target{1001, 2}, Target{3004, 5}, Target{3002, 7})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Research = []ResearchRequest{{2001, 4, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	var copies int64
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			copies++
		}
	}
	require.Positive(t, copies)
	requireOneLinePerType(t, d, r)
	require.Equal(t, 5+2*copies+7, buyOf(r.BuyList, 3004))
	require.Equal(t, 7+4*copies+2, buyOf(r.BuyList, 3002))
	require.Len(t, warnCodes(r, "market_only"), 1)
}

// countRule counts the unverified-rule warnings of a rule name.
func countRule(r *PlanResult, name string) int {
	var n int
	for _, w := range warnCodes(r, "rule_unverified") {
		if strings.HasPrefix(w.Detail, name+":") {
			n++
		}
	}
	return n
}

// The research_materials rule is recorded for a research job too, says the
// per-level question is open, and is absent from a plan with neither a
// research job nor a copy job.
func TestResearchMaterialsRuleRecorded(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 4, 0, 2}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, 1, countRule(r, "research_materials"))
	for _, w := range warnCodes(r, "rule_unverified") {
		if strings.HasPrefix(w.Detail, "research_materials:") {
			require.Contains(t, w.Detail, "UNVERIFIED")
			require.Contains(t, w.Detail, "x1 per job")
			require.Contains(t, w.Detail, "open question")
		}
	}
	in.Research = nil
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Zero(t, countRule(r, "research_materials"))
}

// A research material that is market-only gets the flag and the warning on
// its new buy line.
func TestResearchMaterialMarketOnly(t *testing.T) {
	d := researchPack(t, func(s string) string {
		old := `{"ID":4,"Time":4200,"Mats":[]`
		require.Equal(t, 1, strings.Count(s, old))
		return strings.Replace(s, old, `{"ID":4,"Time":4200,"Mats":[{"Type":3004,"N":7}]`, 1)
	})
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 4, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(7), buyOf(r.BuyList, 3004))
	for _, b := range r.BuyList {
		require.Equal(t, b.TypeID == 3004, b.MarketOnly, "type %d", b.TypeID)
	}
	require.Len(t, warnCodes(r, "market_only"), 1)
	require.Equal(t, int32(3004), warnCodes(r, "market_only")[0].TypeID)
}

// A research material quantity that would push the buy line past int64 gives
// a blocking int64_overflow warning; the line keeps its earlier quantity.
func TestResearchMaterialBuyOverflow(t *testing.T) {
	d := researchPack(t, func(s string) string {
		old := `{"ID":4,"Time":4200,"Mats":[]`
		require.Equal(t, 1, strings.Count(s, old))
		return strings.Replace(s, old, `{"ID":4,"Time":4200,"Mats":[{"Type":3001,"N":9223372036854775807}]`, 1)
	})
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 4, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(173), buyOf(r.BuyList, 3001))
	ws := blockingCodes(r, "int64_overflow")
	require.Len(t, ws, 1)
	require.Equal(t, int32(3001), ws[0].TypeID)
	require.True(t, r.Totals.Incomplete)
}

// Research materials whose merged quantity leaves int64 block that research
// job only: a blocking int64_overflow on the blueprint, no research job, and
// incomplete totals. The product plan is unchanged.
func TestResearchMaterialMergeOverflow(t *testing.T) {
	d := researchPack(t, func(s string) string {
		old := `{"ID":4,"Time":4200,"Mats":[]`
		require.Equal(t, 1, strings.Count(s, old))
		return strings.Replace(s, old,
			`{"ID":4,"Time":4200,"Mats":[{"Type":3002,"N":9223372036854775807},{"Type":3002,"N":1}]`, 1)
	})
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{{2001, 4, 0, 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	ws := blockingCodes(r, "int64_overflow")
	require.Len(t, ws, 1)
	require.Equal(t, int32(2001), ws[0].TypeID)
	require.True(t, r.Totals.Incomplete)
	for _, j := range r.Jobs {
		require.NotEqual(t, int8(4), j.Activity)
	}
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3002))
	require.Equal(t, int64(173), buyOf(r.BuyList, 3001))
}
