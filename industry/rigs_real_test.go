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

// Rig 47883 has none of the security attributes 2355-2357 (an unscaled rig, not
// modelled in M1): its bonus counts as 0 and rig_unmodelled says so.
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
				require.Equal(t, int64(0), tm.Material.RigE4)
				require.Equal(t, int64(0), tm.Time.RigE4)
			}
		}
	}
	require.True(t, found, "rig 47883 never warned")
}
