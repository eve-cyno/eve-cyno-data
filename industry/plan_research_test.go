package industry

import (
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
	r, err := Plan(d, in)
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
	require.Empty(t, te.DependsOn)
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
	r, err = Plan(d, in)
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
		r, err := Plan(d, in)
		require.NoError(t, err)
		id := map[int8]string{3: "2001:3:1", 4: "2001:4:1"}[act]
		require.Equal(t, int64(3570), researchJob(t, r, id).Seconds, "AdvInd V on activity %d", act)
		in.Skills.Research, in.Skills.Metallurgy = 5, 5
		r, err = Plan(d, in)
		require.NoError(t, err)
		require.Equal(t, int64(2678), researchJob(t, r, id).Seconds, "AdvInd V and the research skill on activity %d", act)
	}
	// The other research skill does not apply: Metallurgy V on TE research.
	in := base(3)
	in.Skills.Metallurgy = 5
	r, err := Plan(d, in)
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
	r, err := Plan(d, in)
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
	r3, err := Plan(d, in3)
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
	r, err := Plan(d, in)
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
	r, err = Plan(d, in)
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
		r, err := Plan(d, in)
		require.NoError(t, err, c.name)
		bw := blockingCodes(r, "research_invalid")
		require.Len(t, bw, 1, c.name)
		require.Contains(t, bw[0].Detail, c.want, c.name)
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
	r, err := Plan(d, in)
	require.NoError(t, err)
	require.Empty(t, blockingCodes(r, "research_invalid"))
	require.Equal(t, int64(23800), researchJob(t, r, "2001:4:1").Seconds)
	// The same (blueprint, activity) twice: the second is blocked.
	in.Research = []ResearchRequest{{2001, 4, 0, 1}, {2001, 4, 1, 2}}
	r, err = Plan(d, in)
	require.NoError(t, err)
	bw := blockingCodes(r, "research_invalid")
	require.Len(t, bw, 1)
	require.Contains(t, bw[0].Detail, "twice")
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
	r, err := Plan(d, in)
	require.NoError(t, err)
	bw := blockingCodes(r, "research_overflow")
	require.Len(t, bw, 1)
	for _, j := range r.Jobs {
		require.NotEqual(t, int8(3), j.Activity)
	}
	// Level 1 of the same table is 1 x 4200 / 1 = 4200: valid.
	in.Research = []ResearchRequest{{2001, 3, 0, 1}}
	r, err = Plan(d, in)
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
