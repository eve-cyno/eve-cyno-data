//go:build industrypack

package industrypack

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/golden"
)

// These tests pin that the built pack carries every research term by SDE
// attribute and dogma effect, with no type-id list in the test: the Raitaru
// role bonuses, the research accelerator rigs, the research skills and the
// research implants (IND-RESEARCH, plan D3). Hand values: Revelation (product
// 19720, blueprint 19721, base 28000 s for both research activities) at a
// null-sec Raitaru (35825: time 0.85, cost 0.97), rigs 43883 (ME) and 43889
// (TE), each -20 % time at security multiplier 2.1 in null sec.

const (
	revelation = int32(19720)
	raitaruID  = int32(35825)
	rigME      = int32(43883)
	rigTE      = int32(43889)
)

func researchData(t *testing.T) *industry.Data {
	t.Helper()
	path := os.Getenv("EVE_CORE_SDE_PATH")
	if path == "" {
		t.Skip("EVE_CORE_SDE_PATH unset: real-SDE builder test skipped")
	}
	d, err := Load(path)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	return d
}

// researchImplant finds the first pack implant of an activity with a -5 %
// bonus (E4 -50000), by attribute and never by a type id list.
func researchImplant(t *testing.T, d *industry.Data, activity int8) int32 {
	t.Helper()
	for _, im := range d.Implants() {
		if im.E4 != -50000 {
			continue
		}
		for _, a := range im.Activities {
			if a == activity {
				return im.Type
			}
		}
	}
	require.Failf(t, "no implant", "activity %d", activity)
	return 0
}

// Every term of one research activity: the structure time and cost terms, the
// rig time factor 0.85 x (1 - 0.20 x 2.1) in null sec, the skills 0.75 x 0.85
// (Metallurgy or Research, and Advanced Industry) and the -5 % implant.
func TestResearchTermsRealRaitaru(t *testing.T) {
	d := researchData(t)
	fac := func(rig int32) industry.Facility {
		return industry.Facility{StructureTypeID: raitaruID, RigTypeIDs: []int32{rig}, Security: "null"}
	}
	for _, c := range []struct {
		activity int8
		rig      int32
	}{{4, rigME}, {3, rigTE}} {
		imp := researchImplant(t, d, c.activity)
		s := industry.Skills{Metallurgy: 5, Research: 5, AdvancedIndustry: 5, Implants: []int32{imp}}
		tr := d.FacilityTerms(revelation, c.activity, fac(c.rig), 0, 0, s)
		require.Empty(t, tr.Warnings, "activity %d", c.activity)
		require.Equal(t, int64(8500), tr.Time.StructureE4, "Raitaru research time role bonus, activity %d", c.activity)
		require.Equal(t, int64(9700), tr.CostE4, "Raitaru research cost role bonus, activity %d", c.activity)
		require.ElementsMatch(t, []int64{7500, 8500, 9500}, tr.Time.SkillsE4, "activity %d", c.activity)
		require.Equal(t, int64(21000), tr.TimeRigs.SecurityE4, "null-sec multiplier 2.1")
		// 1 + (-0.20 x 2.1) = 0.58, in E10.
		require.Equal(t, []int64{5_800_000_000}, tr.Time.RigFactorsE10, "activity %d", c.activity)
	}
}

// The research accelerator is not a material rig: the test fits no rig and
// checks the time terms; the structure's cost bonus applies to the fee through
// CostE4 (attribute 2601 = 0.97).
func TestResearchTermsRealStructureCost(t *testing.T) {
	d := researchData(t)
	f := industry.Facility{StructureTypeID: raitaruID, Security: "null"}
	for _, a := range []int8{3, 4} {
		tr := d.FacilityTerms(revelation, a, f, 0, 0, industry.Skills{})
		require.Equal(t, int64(9700), tr.CostE4, "activity %d", a)
		require.Equal(t, int64(8500), tr.Time.StructureE4, "activity %d", a)
		for _, f := range tr.Time.SkillsE4 {
			require.Equal(t, int64(10000), f, "no skill levels given, activity %d", a)
		}
		require.Empty(t, tr.Time.RigFactorsE10, "no rig fitted")
	}
}

// The research cost rigs 43885 (ME) and 43887 (TE) take 10 % x the null-sec
// multiplier 2.1 = 21 % off the fee rate: RigCost 7900 (E4), on their own
// activity only. Read through a plan, as the fee reads them.
func TestResearchTermsRealCostRigs(t *testing.T) {
	d := researchData(t)
	snap := industry.Snapshots{
		AdjustedPrices: map[int32]int64{},
		Indices:        map[int64]map[int8]int64{30000142: {3: 14, 4: 14}},
	}
	pr, ok := d.Producer(revelation)
	require.True(t, ok)
	for _, q := range pr.Inputs {
		snap.AdjustedPrices[q.Type] = 100
	}
	fee := func(rig int32, activity int8) industry.PlanJobFee {
		fac := industry.Facility{StructureTypeID: raitaruID, RigTypeIDs: []int32{rig}, Security: "null", SystemID: 30000142}
		in := industry.PlanInput{
			Targets:   []industry.TargetInput{{TypeID: revelation, Quantity: 1}},
			Decisions: map[industry.NodeKey]industry.NodeDecision{{Type: revelation, Activity: 1}: {Choice: industry.ChoiceBuy}},
			PI:        industry.PIBought, Manufacturing: fac, Reactions: fac,
			Research: []industry.ResearchRequest{{Blueprint: 19721, Activity: activity, FromLevel: 0, ToLevel: 1}},
		}
		r, err := industry.Plan(d, in, snap)
		require.NoError(t, err)
		for _, j := range r.Jobs {
			if j.Activity == activity && j.Fee != nil {
				return *j.Fee
			}
		}
		require.Failf(t, "no research fee", "rig %d activity %d", rig, activity)
		return industry.PlanJobFee{}
	}
	require.Equal(t, int64(7900), fee(43885, 4).RigCost)
	require.Equal(t, int64(10000), fee(43885, 3).RigCost, "the ME cost rig leaves TE research alone")
	require.Equal(t, int64(7900), fee(43887, 3).RigCost)
	require.Equal(t, int64(10000), fee(43887, 4).RigCost, "the TE cost rig leaves ME research alone")
	require.Equal(t, int64(9700), fee(43885, 4).StructureCost)
}
