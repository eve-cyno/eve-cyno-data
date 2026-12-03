//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

func realPack(t *testing.T) *industry.Data {
	t.Helper()
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	return d
}

// firstProduct returns a product type id with a producer of the activity.
func firstProduct(d *industry.Data, activity int8) int32 {
	for id := int32(1); id < 120_000; id++ {
		for _, p := range d.Producers(id) {
			if p.Activity == activity {
				return id
			}
		}
	}
	return 0
}

// Hand-derived from the pack: Raitaru (35825) has material 0.99, time 0.85
// and cost 0.97 with no rigs; Sotiyo (35827) material 0.99, time 0.70, cost
// 0.95. The base structure factors are the whole result without rigs.
func TestRealStructureGoldensNoRig(t *testing.T) {
	d := realPack(t)
	s := industry.Skills{}
	prod := firstProduct(d, 1)
	require.NotZero(t, prod)
	for _, c := range []struct {
		name                   string
		id                     int32
		material, time, costE4 int64
	}{
		{"Raitaru", 35825, 9900, 8500, 9700},
		{"Sotiyo", 35827, 9900, 7000, 9500},
	} {
		tm := d.FacilityTerms(prod, 1, industry.Facility{StructureTypeID: c.id, Security: "null"}, 0, 0, s)
		require.Equal(t, c.material, tm.Material.StructureE4, c.name)
		require.Equal(t, c.time, tm.Time.StructureE4, c.name)
		require.Equal(t, c.costE4, tm.CostE4, c.name)
		require.Empty(t, tm.Warnings, c.name)
	}
}

// Rig 47883 has none of the security attributes 2355-2357 (an Outpost Conversion rig,
// group 1984, whose bonus is not security-scaled; not modelled in M1): its bonus counts as 0 and rig_unmodelled says so.
func TestRealRigWithoutSecurityScaleWarns(t *testing.T) {
	d := realPack(t)
	found := false
	for id := int32(1); id < 120_000 && !found; id++ {
		if len(d.Producers(id)) == 0 {
			continue
		}
		tm := d.FacilityTerms(id, 1, industry.Facility{StructureTypeID: 35826, RigTypeIDs: []int32{47883}, Security: "null"}, 0, 0, industry.Skills{})
		for _, w := range tm.Warnings {
			if w == "rig_unmodelled" {
				found = true
				require.Equal(t, int64(0), termBonusSum(tm.MaterialRigs.Rigs))
				require.Equal(t, int64(0), termBonusSum(tm.TimeRigs.Rigs))
			}
		}
	}
	require.True(t, found, "rig 47883 never warned")
}

// The XL-set laboratory rigs (group 1870) have crossed SDE rows: the
// researchMaterial rows (ME research, activity 4) point at structure
// attributes 2567/2568, the TE attributes, and the researchTime rows (TE
// research, activity 3) at 2565/2566, the ME attributes; the M and L sets
// are the other way round. The engine resolves rigs by activity, not by the
// structure attribute, and both XL time rows take their value from the same
// rig attribute (2593, -24 percent for rig 37182), so ME and TE research
// get the same bonus either way and the crossing cannot change a result.
// Hand: null sec x 2.1: 1 + (-24.0 x 2.1 = -50.4 %) = 0.496; high sec x 1.0.
func TestRealXLScienceRigResearch(t *testing.T) {
	d := realPack(t)
	prod := firstProduct(d, 1)
	require.NotZero(t, prod)
	for _, act := range []int8{3, 4} {
		for _, c := range []struct {
			sec string
			e4  int64
		}{{"high", 10000}, {"low", 19000}, {"null", 21000}} {
			f := industry.Facility{StructureTypeID: 35827, RigTypeIDs: []int32{37182}, Security: c.sec}
			tm := d.FacilityTerms(prod, act, f, 0, 0, industry.Skills{})
			require.Empty(t, tm.Warnings, "act %d %s", act, c.sec)
			require.Equal(t, []int32{37182}, tm.RigTypeIDs, "act %d %s", act, c.sec)
			require.Equal(t, int64(-240000), termBonusSum(tm.TimeRigs.Rigs), "act %d %s", act, c.sec)
			require.Equal(t, c.e4, tm.TimeRigs.SecurityE4, "act %d %s", act, c.sec)
			require.Equal(t, int64(7000), tm.Time.StructureE4, "act %d %s", act, c.sec)
		}
	}
}
