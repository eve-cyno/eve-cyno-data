//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// termRigIDs are the type ids of a wire block's rigs.
func termRigIDs(rs []industry.PlanRigTerm) []int32 {
	out := []int32{}
	for _, r := range rs {
		out = append(out, r.TypeID)
	}
	return out
}

// termBonusSum is the sum of the raw bonuses of a wire block's rigs.
func termBonusSum(rs []industry.PlanRigTerm) int64 {
	var n int64
	for _, r := range rs {
		n += r.BonusE4
	}
	return n
}

// Fable request 1 (null-sec rigs on both facilities): every job carries a
// material and a time block, the time block's skillsE4 are the job's skill
// factors, and the blocks equal the terms the facility gives for the job.
func TestFableJobsCarryMaterialAndTimeBlocks(t *testing.T) {
	d := realPack(t)
	in, snap := fableLine(t, "req.jsonl", "1")
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	require.NotEmpty(t, r.Jobs)
	var withRigs, withSkills int
	for _, j := range r.Jobs {
		require.NotZero(t, j.Material.StructureE4, j.ID)
		require.NotZero(t, j.Time.StructureE4, j.ID)
		require.NotZero(t, j.Material.SecurityE4, j.ID)
		require.NotZero(t, j.Time.SecurityE4, j.ID)
		require.NotNil(t, j.Material.Rigs, j.ID)
		require.NotNil(t, j.Time.Rigs, j.ID)
		require.NotNil(t, j.Material.RigFactorsE10, j.ID)
		require.NotNil(t, j.Time.RigFactorsE10, j.ID)
		require.NotNil(t, j.Time.SkillsE4, j.ID)
		require.Equal(t, "multiply", j.Material.RigOverlap, j.ID)
		require.Equal(t, "multiply", j.Time.RigOverlap, j.ID)
		if j.Activity != 1 && j.Activity != 11 {
			continue
		}
		fac := in.Manufacturing
		if j.Activity == 11 {
			fac = in.Reactions
		}
		tm := d.FacilityTermsOpt(j.TypeID, j.Activity, fac, j.ME, j.TE, in.Skills, industry.TermOptions{Overlap: in.RigOverlap})
		require.Equal(t, tm.MaterialBlock(), j.Material, j.ID)
		require.Equal(t, tm.TimeBlock(), j.Time, j.ID)
		require.Equal(t, tm.Time.SkillsE4, j.Time.SkillsE4, j.ID)
		require.Len(t, j.Time.RigFactorsE10, len(j.Time.Rigs), j.ID) // multiply: one factor per rig
		if len(j.Time.Rigs) > 0 {
			withRigs++
		}
		if len(j.Time.SkillsE4) > 0 {
			withSkills++
		}
	}
	require.NotZero(t, withRigs, "no job with rigs: the test proves nothing")
	require.NotZero(t, withSkills)
}

// Invention (8), copy (5), ME research (4) and TE research (3) jobs have no
// ME or TE of their own: their material.me and time.te are 0 (plan T5).
func TestInventionCopyResearchJobsCarryZeroMeTe(t *testing.T) {
	r := realInventionWith(t, func(in *industry.PlanInput) {
		in.ME, in.TE = 10, 20
		in.Research = []industry.ResearchRequest{
			{Blueprint: 971, Activity: 3, FromLevel: 0, ToLevel: 1},
			{Blueprint: 971, Activity: 4, FromLevel: 0, ToLevel: 1}}
	}, industry.Target{TypeID: 11176, Quantity: 11})
	seen := map[int8]int{}
	for _, j := range r.Jobs {
		switch j.Activity {
		case 3, 4, 5, 8:
			seen[j.Activity]++
			require.Zero(t, j.Material.ME, j.ID)
			require.Zero(t, j.Time.TE, j.ID)
		}
	}
	for _, act := range []int8{3, 4, 5, 8} {
		require.NotZero(t, seen[act], "no job of activity %d: the test proves nothing", act)
	}
}
