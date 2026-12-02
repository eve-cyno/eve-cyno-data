package industry

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplicableRigsMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	require.Equal(t, []RigMatch{{RigTypeID: 5001, FilterID: 7, Kind: "material", StructAttr: 2592,
		BonusE4: -20000, NullE4: 21000}}, d.ApplicableRigs(1001, 1))
	require.Empty(t, d.ApplicableRigs(1002, 1))
	require.Empty(t, d.ApplicableRigs(999999, 1))
}

func TestFacilityTermsMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	f := Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001}, Security: "null"}
	tm := d.FacilityTerms(1001, 1, f, 10, 0, Skills{Industry: 5, AdvancedIndustry: 5})
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, RigE4: -20000, SecurityE4: 21000}, tm.Material)
	require.Equal(t, []int32{5001}, tm.RigTypeIDs)
	require.Empty(t, tm.Warnings)
	require.Equal(t, TimeModifier{TE: 0, SkillsE4: []int64{8000, 8500}, StructureE4: 10000, SecurityE4: 10000}, tm.Time)

	// A rig that does not apply to the product contributes nothing.
	tm = d.FacilityTerms(1002, 1, f, 10, 0, Skills{})
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, SecurityE4: 10000}, tm.Material)
	require.Empty(t, tm.RigTypeIDs)

	// NPC station: no structure bonus, no rigs.
	tm = d.FacilityTerms(1001, 1, Facility{Security: "high"}, 0, 0, Skills{})
	require.Equal(t, NoBonus, tm.Material)
}

// rigPack builds a pack with an engineering rig (allowed everywhere), a
// null-only reactor rig and a reactor structure, applying to categories.
func rigPack(t *testing.T) *Data {
	t.Helper()
	p := Pack{Format: 2, SDEBuild: "rigs",
		Types:   []TypeRow{{ID: 1, Group: 10, Category: 6, Name: "Ship"}, {ID: 2, Group: 20, Category: 4, Name: "Mineral"}},
		Filters: []Filter{{ID: 1, Categories: []int32{6}}, {ID: 2, Groups: []int32{20}}},
		ModSources: []ModSource{
			{Type: 100, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
			{Type: 100, Activity: 1, Kind: "time", StructAttr: 2591, Filter: 1, BonusAttr: 2593},
			{Type: 200, Activity: 11, Kind: "material", StructAttr: 2716, Filter: 2, BonusAttr: 2714},
			{Type: 200, Activity: 11, Kind: "time", StructAttr: 2715, Filter: 2, BonusAttr: 2713},
			{Type: 300, Activity: 11, Kind: "time", StructAttr: 2721, Filter: 0},
		},
		Attrs: []Attr{
			{100, 2355, 10000}, {100, 2356, 19000}, {100, 2357, 21000}, {100, 2593, -200000}, {100, 2594, -20000},
			{200, 2357, 11000}, {200, 2713, -200000}, {200, 2714, -20000},
			{300, 2721, 7500},
		}}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	return d
}

func TestApplicableRigsCategoryAndGroup(t *testing.T) {
	d := rigPack(t)
	m := d.ApplicableRigs(1, 1)
	require.Len(t, m, 2)
	require.Equal(t, "material", m[0].Kind)
	require.Equal(t, "time", m[1].Kind)
	require.True(t, m[0].HighAllowed)
	require.Equal(t, int64(10000), m[0].HighE4)
	require.Equal(t, int64(19000), m[0].LowE4)
	require.Equal(t, int64(-200000), m[1].BonusE4)
	require.Empty(t, d.ApplicableRigs(2, 1))
	r := d.ApplicableRigs(2, 11)
	require.Len(t, r, 2)
	require.Equal(t, int32(200), r[0].RigTypeID)
	require.False(t, r[0].HighAllowed)
	require.Equal(t, int64(-20000), r[0].BonusE4)
}

func TestFacilityTermsSecurityTimeAndHighsec(t *testing.T) {
	d := rigPack(t)
	sk := Skills{Industry: 5, AdvancedIndustry: 5, Reactions: 3}
	f := Facility{RigTypeIDs: []int32{100}, Security: "low"}
	tm := d.FacilityTerms(1, 1, f, 10, 20, sk)
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 10000, RigE4: -20000, SecurityE4: 19000}, tm.Material)
	require.Equal(t, TimeModifier{TE: 20, SkillsE4: []int64{8000, 8500}, StructureE4: 10000, RigE4: -200000, SecurityE4: 19000}, tm.Time)

	f.Security = "high"
	tm = d.FacilityTerms(1, 1, f, 0, 0, sk)
	require.Equal(t, int64(10000), tm.Material.SecurityE4)

	// Reactor rig is null-only: nothing in high, a warning, no rig id.
	rf := Facility{StructureTypeID: 300, RigTypeIDs: []int32{200}, Security: "high"}
	tm = d.FacilityTerms(2, 11, rf, 7, 9, sk)
	require.Equal(t, []string{"rig_disallowed_highsec"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	require.Equal(t, NoBonus, tm.Material)
	require.Equal(t, TimeModifier{SkillsE4: []int64{8800}, StructureE4: 7500, SecurityE4: 10000}, tm.Time)

	rf.Security = "null"
	tm = d.FacilityTerms(2, 11, rf, 7, 9, sk)
	require.Empty(t, tm.Warnings)
	require.Equal(t, []int32{200}, tm.RigTypeIDs)
	require.Equal(t, MaterialModifier{StructureE4: 10000, RigE4: -20000, SecurityE4: 11000}, tm.Material)
	require.Equal(t, TimeModifier{SkillsE4: []int64{8800}, StructureE4: 7500, RigE4: -200000, SecurityE4: 11000}, tm.Time)
}

func TestFacilityTermsUnknownProductNoPanic(t *testing.T) {
	d := rigPack(t)
	tm := d.FacilityTerms(424242, 1, Facility{RigTypeIDs: []int32{100}, Security: "null"}, 0, 0, Skills{})
	require.Equal(t, []string{"product_type_unknown"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
}

// A rig's bonus follows the row's BonusAttr: a Thukker-style rig bonuses 2559
// through 2653 and 2557 through 2594, and the engine reads each as recorded.
func TestApplicableRigsBonusFollowsRowAttr(t *testing.T) {
	p := Pack{Format: 2, SDEBuild: "thukker",
		Types:   []TypeRow{{ID: 1, Group: 10, Category: 6, Name: "A"}, {ID: 2, Group: 20, Category: 4, Name: "B"}},
		Filters: []Filter{{ID: 1, Groups: []int32{10}}, {ID: 2, Groups: []int32{20}}},
		ModSources: []ModSource{
			{Type: 400, Activity: 1, Kind: "material", StructAttr: 2559, Filter: 1, BonusAttr: 2653},
			{Type: 400, Activity: 1, Kind: "material", StructAttr: 2557, Filter: 2, BonusAttr: 2594},
		},
		Attrs: []Attr{{400, 2357, 10000}, {400, 2594, -20000}, {400, 2653, -37000}}}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	require.Equal(t, int64(-37000), d.ApplicableRigs(1, 1)[0].BonusE4)
	require.Equal(t, int64(-20000), d.ApplicableRigs(2, 1)[0].BonusE4)
	tm := d.FacilityTerms(1, 1, Facility{RigTypeIDs: []int32{400}, Security: "null"}, 0, 0, Skills{})
	require.Equal(t, int64(-37000), tm.Material.RigE4)
}
