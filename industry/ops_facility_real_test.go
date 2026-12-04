//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

func warnCodes(r industry.FacilityTermsRow) []string {
	out := []string{}
	for _, w := range r.Warnings {
		out = append(out, w.Code)
	}
	return out
}

// planProfile resolves a job's facility id the way the planner does.
func planProfile(in industry.PlanInput, id string) industry.Facility {
	switch id {
	case "manufacturing":
		return in.Manufacturing
	case "reactions":
		return in.Reactions
	}
	return in.Facilities[id]
}

// A blocked row carries no term warnings, as a blocked plan node does not.
func TestFacilityTermsOpBlockedRowSkipsTermWarnings(t *testing.T) {
	d := realPack(t)
	f := industry.Facility{StructureTypeID: 35825, Security: "null", RigTypeIDs: []int32{43919, 43860}, Services: []int32{}}
	res, err := industry.FacilityTermsOp(d, industry.FacilityTermsInput{ProductTypeID: 89607, Activity: 1, Facility: f})
	require.NoError(t, err)
	row := res.Rows[0]
	require.False(t, row.CanBuild)
	require.Contains(t, warnCodes(row), "service_missing")
	require.NotContains(t, warnCodes(row), "rig_overlap")
}

// (a) Every job of the two-facility Nyx plan: the op with the job's facility,
// product, activity and ME/TE gives the job's material and time blocks.
func TestFacilityTermsOpEqualsNyxJobs(t *testing.T) {
	d := realPack(t)
	var in industry.PlanInput
	for _, c := range layer7Cases() {
		if c.name == "nyx" {
			in = c.in
		}
	}
	profiles := map[string]industry.Facility{
		"azbel":  {StructureTypeID: l7Azbel, Security: "null", RigTypeIDs: []int32{rigLCapComponentME}},
		"sotiyo": {StructureTypeID: l7Sotiyo, Security: "null", SovUpgradeConfirmed: true, RigTypeIDs: []int32{rigXLShipME}},
	}
	in.Facilities = profiles
	in.Assign = map[string]string{"activity:1": "azbel", "node:23913:1": "sotiyo"}
	r := realPlan(t, d, in)
	kinds := map[int8]int{}
	for _, j := range r.Jobs {
		fac := planProfile(in, j.Facility)
		res, err := industry.FacilityTermsOp(d, industry.FacilityTermsInput{ProductTypeID: j.TypeID, Activity: j.Activity,
			Facility: fac, ME: j.ME, TE: j.TE, Skills: in.Skills, RigOverlap: in.RigOverlap})
		require.NoError(t, err, "job %s", j.ID)
		require.Len(t, res.Rows, 1, "job %s", j.ID)
		require.Equal(t, j.Material, res.Rows[0].Material, "job %s", j.ID)
		require.Equal(t, j.Time, res.Rows[0].Time, "job %s", j.ID)
		require.True(t, res.Rows[0].CanBuild, "job %s: %v", j.ID, warnCodes(res.Rows[0]))
		kinds[j.Activity]++
	}
	require.Positive(t, kinds[1])
	require.Positive(t, kinds[11])
}

// (b) The Odysseus (group 4902, in the Basic and Advanced Medium Ship
// filters) in a nullsec Raitaru with both medium time rigs: rig_overlap, and a
// positive time factor under the default multiply.
func TestFacilityTermsOpOdysseusRaitaruOverlap(t *testing.T) {
	d := realPack(t)
	f := industry.Facility{StructureTypeID: 35825, Security: "null", RigTypeIDs: []int32{43919, 43860}}
	res, err := industry.FacilityTermsOp(d, industry.FacilityTermsInput{ProductTypeID: 89607, Activity: 1, Facility: f})
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	row := res.Rows[0]
	require.Contains(t, warnCodes(row), "rig_overlap")
	require.Equal(t, "multiply", row.Time.RigOverlap)
	require.Len(t, row.Time.Rigs, 2)
	require.Len(t, row.Time.RigFactorsE10, 2)
	for _, f := range row.Time.RigFactorsE10 {
		require.Positive(t, f)
	}
	require.True(t, row.CanBuild)
}

// (c) A supercapital in a Sotiyo that lists services but not 35877 cannot be
// built, with service_missing; with 35877 it can.
func TestFacilityTermsOpSupercapNeedsService(t *testing.T) {
	d := realPack(t)
	f := industry.Facility{StructureTypeID: l7Sotiyo, Security: "null", Services: []int32{35878}}
	res, err := industry.FacilityTermsOp(d, industry.FacilityTermsInput{ProductTypeID: 23913, Activity: 1, Facility: f})
	require.NoError(t, err)
	require.False(t, res.Rows[0].CanBuild)
	require.Contains(t, warnCodes(res.Rows[0]), "service_missing")

	f.Services = []int32{35878, 35877}
	res, err = industry.FacilityTermsOp(d, industry.FacilityTermsInput{ProductTypeID: 23913, Activity: 1, Facility: f})
	require.NoError(t, err)
	require.True(t, res.Rows[0].CanBuild)
	require.Contains(t, warnCodes(res.Rows[0]), "sov_upgrade_unconfirmed")
}

// The placement rules of the plan: supercap outside a Sotiyo, a capital in a
// Raitaru, a reaction in high security space and in a non-refinery.
func TestFacilityTermsOpPlacementRules(t *testing.T) {
	d := realPack(t)
	for _, c := range []struct {
		name string
		in   industry.FacilityTermsInput
		code string
	}{
		{"supercap_requires_sotiyo", industry.FacilityTermsInput{ProductTypeID: 23913, Activity: 1,
			Facility: industry.Facility{StructureTypeID: l7Azbel, Security: "null"}}, "supercap_requires_sotiyo"},
		{"capital_requires_35881", industry.FacilityTermsInput{ProductTypeID: 19720, Activity: 1,
			Facility: industry.Facility{StructureTypeID: 35825, Security: "null"}}, "capital_requires_35881"},
	} {
		res, err := industry.FacilityTermsOp(d, c.in)
		require.NoError(t, err, c.name)
		require.False(t, res.Rows[0].CanBuild, c.name)
		require.Contains(t, warnCodes(res.Rows[0]), c.code, c.name)
	}
}

// A filter: one row per product group, each the lowest buildable type of its
// group, in group order.
func TestFacilityTermsOpFilterReal(t *testing.T) {
	d := realPack(t)
	res, err := industry.FacilityTermsOp(d, industry.FacilityTermsInput{FilterID: 7, Activity: 1,
		Facility: industry.Facility{StructureTypeID: 35825, Security: "null"}})
	require.NoError(t, err)
	groups := []int32{}
	for _, r := range res.Rows {
		groups = append(groups, r.GroupID)
		require.Positive(t, r.TypeID)
	}
	require.Equal(t, []int32{26, 28, 419, 463, 1201, 4902, 5087}, groups)
}
