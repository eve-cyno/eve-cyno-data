//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// Real rig type ids (SDE): the L-Set Basic Capital Component Manufacturing
// Efficiency I and the XL-Set Ship Manufacturing Efficiency I.
const (
	rigLCapComponentME int32 = 43718
	rigXLShipME        int32 = 37180
)

// The Nyx of the layer 7 goldens with two facility profiles: every
// manufacturing node in a rigged Azbel, the hull (node 23913:1) in a rigged
// Sotiyo. Each job carries its profile id, and its terms are the terms of
// that profile.
func TestFacilityProfilesNyx(t *testing.T) {
	d := realPack(t)
	var in industry.PlanInput
	for _, c := range layer7Cases() {
		if c.name == "nyx" {
			in = c.in
		}
	}
	require.NotEmpty(t, in.Targets)
	profiles := map[string]industry.Facility{
		"azbel":  {StructureTypeID: l7Azbel, Security: "null", RigTypeIDs: []int32{rigLCapComponentME}},
		"sotiyo": {StructureTypeID: l7Sotiyo, Security: "null", SovUpgradeConfirmed: true, RigTypeIDs: []int32{rigXLShipME}},
	}
	in.Facilities = profiles
	in.Assign = map[string]string{"activity:1": "azbel", "node:23913:1": "sotiyo"}
	r := realPlan(t, d, in)
	for _, w := range r.Warnings {
		require.NotEqual(t, industry.SeverityBlocking, w.Severity, "%+v", w)
		require.NotEqual(t, "input_not_used", w.Code, "%+v", w)
	}
	require.False(t, r.Totals.Incomplete)

	var hull, comps, rigged int
	var hullMat, compMat industry.PlanMaterialTerms
	for _, j := range r.Jobs {
		want := map[int8]string{1: "azbel", 11: "reactions"}[j.Activity]
		if j.TypeID == 23913 && j.Activity == 1 {
			want = "sotiyo"
		}
		require.Equal(t, want, j.Facility, "job %s", j.ID)
		fac := in.Reactions
		if p, ok := profiles[j.Facility]; ok {
			fac = p
		}
		tm := d.FacilityTermsOpt(j.TypeID, j.Activity, fac, j.ME, j.TE, in.Skills, industry.TermOptions{Overlap: in.RigOverlap})
		require.Equal(t, tm.MaterialBlock(), j.Material, "job %s", j.ID)
		require.Equal(t, tm.TimeBlock(), j.Time, "job %s", j.ID)
		switch j.Facility {
		case "sotiyo":
			hull++
			hullMat = j.Material
		case "azbel":
			comps++
			compMat = j.Material
			for _, rg := range j.Material.Rigs {
				if rg.TypeID == rigLCapComponentME {
					rigged++
					break
				}
			}
		}
	}
	require.Equal(t, 1, hull)
	require.Positive(t, comps)
	require.Positive(t, rigged, "no component job took the capital component rig")
	require.NotEqual(t, hullMat, compMat, "the two profiles' rigs give the same material terms")
}

// Every job of every layer 7 plan names its facility: the default profiles,
// as no plan assigns any.
func TestFacilityLayer7EveryJobHasFacility(t *testing.T) {
	d := realPack(t)
	for _, c := range layer7Cases() {
		t.Run(c.name, func(t *testing.T) {
			r := realPlan(t, d, c.in)
			require.NotEmpty(t, r.Jobs)
			for _, j := range r.Jobs {
				want := "manufacturing"
				if j.Activity == 11 {
					want = "reactions"
				}
				require.Equal(t, want, j.Facility, "job %s", j.ID)
			}
		})
	}
}
