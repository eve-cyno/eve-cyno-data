//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// Blueprint 971 has a TE research and an ME research activity of 4200 s each
// in the SDE. Level 1 of the research table is the multiplier at which that
// base time is stated, so level 0 -> 1 takes 4200 x table[1] / table[1] =
// 4200 s; level 0 -> 2 takes 4200 x table[2] / table[1] with the pack's table
// (UNVERIFIED, ruling S3): 4200 x 250 / 105 = 10000 s.
func TestRealResearchBlueprint971(t *testing.T) {
	d := realPack(t)
	require.Equal(t, []int64{105, 250, 595, 1414, 3360, 8000, 19000, 45255, 107700, 256000}, d.ResearchTable().Levels)
	require.Contains(t, d.ResearchTable().Source, "UNVERIFIED")
	te, ok := d.ResearchRecipe(971, 3)
	require.True(t, ok)
	me, ok := d.ResearchRecipe(971, 4)
	require.True(t, ok)
	require.Equal(t, int64(4200), te.Time)
	require.Equal(t, int64(4200), me.Time)
	target := me.Product
	require.NotZero(t, target, "blueprint 971 makes a product")
	npc := industry.Facility{Security: "high"}
	plan := func(rq ...industry.ResearchRequest) *industry.PlanResult {
		r, err := industry.Plan(d, industry.PlanInput{
			Targets: []industry.TargetInput{{TypeID: target, Quantity: 1}}, PI: industry.PIBought,
			Manufacturing: npc, Reactions: industry.Facility{Security: "null"}, Research: rq,
		}, industry.Snapshots{})
		require.NoError(t, err)
		return r
	}
	secs := func(r *industry.PlanResult, id string) int64 {
		for _, j := range r.Jobs {
			if j.ID == id {
				return j.Seconds
			}
		}
		require.Failf(t, "no job", id)
		return 0
	}
	r := plan(industry.ResearchRequest{Blueprint: 971, Activity: 3, FromLevel: 0, ToLevel: 1},
		industry.ResearchRequest{Blueprint: 971, Activity: 4, FromLevel: 0, ToLevel: 1})
	require.Equal(t, int64(4200), secs(r, "971:3:1"))
	require.Equal(t, int64(4200), secs(r, "971:4:1"))
	r = plan(industry.ResearchRequest{Blueprint: 971, Activity: 4, FromLevel: 0, ToLevel: 2})
	require.Equal(t, int64(10000), secs(r, "971:4:1"))
	// Without opt-in the plan suggests ME research for 971 to level 10 and
	// applies nothing.
	r = plan()
	var found bool
	for _, s := range r.Suggestions {
		if s.BlueprintTypeID == 971 {
			found = true
			require.Equal(t, int64(10), s.ToLevel)
			require.Equal(t, int64(4200*256000/105), s.Seconds)
		}
	}
	require.True(t, found, "suggestions: %+v", r.Suggestions)
}

// A Sotiyo with the XL laboratory rig 37182 in null sec: the rig has filter 0
// rows for research and copying, so the job's rig term is found by the product
// type, not by the blueprint id. Hand: the rig term is -24 % = -240000 E4; the
// null-sec scaling x2.1 is carried apart in SecurityE4 = 21000 (so the rig
// takes -24.0 x 2.1 = -50.4 % off the time).
func TestRealResearchAndCopyRigTerm(t *testing.T) {
	d := realPack(t)
	lab := industry.Facility{StructureTypeID: 35827, RigTypeIDs: []int32{37182}, Security: "null"}
	plan := func(in industry.PlanInput) *industry.PlanResult {
		in.Manufacturing, in.Reactions = lab, lab
		r, err := industry.Plan(d, in, industry.Snapshots{})
		require.NoError(t, err)
		return r
	}
	me, ok := d.ResearchRecipe(971, 4)
	require.True(t, ok)
	r := plan(industry.PlanInput{
		Targets: []industry.TargetInput{{TypeID: me.Product, Quantity: 1}}, PI: industry.PIBought,
		Research: []industry.ResearchRequest{
			{Blueprint: 971, Activity: 3, FromLevel: 0, ToLevel: 1},
			{Blueprint: 971, Activity: 4, FromLevel: 0, ToLevel: 1}},
	})
	var seen int
	for _, j := range r.Jobs {
		if j.Activity == 3 || j.Activity == 4 {
			seen++
			require.Equal(t, int64(-240000), termBonusSum(j.Time.Rigs), j.ID)
			require.Equal(t, int64(21000), j.Time.SecurityE4, j.ID)
			require.Equal(t, []int32{37182}, termRigIDs(j.Time.Rigs), j.ID)
		}
	}
	require.Equal(t, 2, seen)
	r = plan(industry.PlanInput{
		Targets: []industry.TargetInput{{TypeID: 11176, Quantity: 11}}, PI: industry.PIBought,
		Skills:    industry.Skills{AdvancedIndustry: 5},
		Invention: industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5},
	})
	seen = 0
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			seen++
			require.Equal(t, int64(-240000), termBonusSum(j.Time.Rigs), j.ID)
			require.Equal(t, int64(21000), j.Time.SecurityE4, j.ID)
		}
	}
	require.NotZero(t, seen)
}
