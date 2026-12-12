package industry

import (
	"encoding/json"
	"math"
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
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, RigFactorsE10: []int64{9_580_000_000}}, tm.Material)
	require.Equal(t, []int32{5001}, tm.RigTypeIDs)
	require.Empty(t, tm.Warnings)
	// mini.json carries only the Advanced Industry skill row (attribute 1961).
	require.Equal(t, TimeModifier{TE: 0, SkillsE4: []int64{8500}, StructureE4: 10000}, tm.Time)

	// A rig that does not apply to the product contributes nothing.
	tm = d.FacilityTerms(1002, 1, f, 10, 0, Skills{})
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900}, tm.Material)
	require.Empty(t, tm.RigTypeIDs)

	// NPC station: no structure bonus, no rigs.
	tm = d.FacilityTerms(1001, 1, Facility{Security: "high"}, 0, 0, Skills{})
	require.Equal(t, NoBonus, tm.Material)
}

// plainHull is a structure with no bonus and no rig size: rigs need a
// structure, and this one adds nothing of its own.
const plainHull int32 = 301

// rigPack builds a pack with an engineering rig (allowed everywhere), a
// null-only reactor rig, a reactor structure and plainHull, applying to
// categories.
func rigPack(t *testing.T) *Data {
	t.Helper()
	p := Pack{Format: 3, SDEBuild: "rigs",
		Types:   []TypeRow{{ID: 1, Group: 10, Category: 6, Name: "Ship"}, {ID: 2, Group: 20, Category: 4, Name: "Mineral"}},
		Filters: []Filter{{ID: 1, Categories: []int32{6}}, {ID: 2, Groups: []int32{20}}},
		ModSources: []ModSource{
			{Type: 100, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
			{Type: 100, Activity: 1, Kind: "time", StructAttr: 2591, Filter: 1, BonusAttr: 2593},
			{Type: 200, Activity: 11, Kind: "material", StructAttr: 2716, Filter: 2, BonusAttr: 2714},
			{Type: 200, Activity: 11, Kind: "time", StructAttr: 2715, Filter: 2, BonusAttr: 2713},
			{Type: 300, Activity: 11, Kind: "time", StructAttr: 2721, Filter: 0},
		},
		Skills: testSkills,
		Attrs: []Attr{
			{100, 2355, 10000}, {100, 2356, 19000}, {100, 2357, 21000}, {100, 2593, -200000}, {100, 2594, -20000},
			{200, 2357, 11000}, {200, 2713, -200000}, {200, 2714, -20000},
			{300, 2721, 7500},
		},
		Structures: []Structure{{Type: plainHull}}}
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
	f := Facility{StructureTypeID: plainHull, RigTypeIDs: []int32{100}, Security: "low"}
	tm := d.FacilityTerms(1, 1, f, 10, 20, sk)
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 10000, RigFactorsE10: []int64{9_620_000_000}}, tm.Material)
	require.Equal(t, TimeModifier{TE: 20, SkillsE4: []int64{8000, 8500}, StructureE4: 10000, RigFactorsE10: []int64{6_200_000_000}}, tm.Time)

	f.Security = "high"
	tm = d.FacilityTerms(1, 1, f, 0, 0, sk)
	require.Equal(t, int64(10000), tm.MaterialRigs.SecurityE4)

	// Reactor rig is null-only: nothing in high, a warning, no rig id.
	rf := Facility{StructureTypeID: 300, RigTypeIDs: []int32{200}, Security: "high"}
	tm = d.FacilityTerms(2, 11, rf, 7, 9, sk)
	require.Equal(t, []string{"rig_disallowed_highsec"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	require.Equal(t, NoBonus, tm.Material)
	require.Equal(t, TimeModifier{SkillsE4: []int64{8800}, StructureE4: 7500}, tm.Time)

	rf.Security = "null"
	tm = d.FacilityTerms(2, 11, rf, 7, 9, sk)
	require.Empty(t, tm.Warnings)
	require.Equal(t, []int32{200}, tm.RigTypeIDs)
	require.Equal(t, MaterialModifier{StructureE4: 10000, RigFactorsE10: []int64{9_780_000_000}}, tm.Material)
	require.Equal(t, TimeModifier{SkillsE4: []int64{8800}, StructureE4: 7500, RigFactorsE10: []int64{7_800_000_000}}, tm.Time)
}

func TestFacilityTermsUnknownProductNoPanic(t *testing.T) {
	d := rigPack(t)
	tm := d.FacilityTerms(424242, 1, Facility{StructureTypeID: plainHull, RigTypeIDs: []int32{100}, Security: "null"}, 0, 0, Skills{})
	require.Equal(t, []string{"product_type_unknown"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
}

// A rig's bonus follows the row's BonusAttr: a Thukker-style rig bonuses 2559
// through 2653 and 2557 through 2594, and the engine reads each as recorded.
func TestApplicableRigsBonusFollowsRowAttr(t *testing.T) {
	p := Pack{Format: 3, SDEBuild: "thukker",
		Types:   []TypeRow{{ID: 1, Group: 10, Category: 6, Name: "A"}, {ID: 2, Group: 20, Category: 4, Name: "B"}},
		Filters: []Filter{{ID: 1, Groups: []int32{10}}, {ID: 2, Groups: []int32{20}}},
		ModSources: []ModSource{
			{Type: 400, Activity: 1, Kind: "material", StructAttr: 2559, Filter: 1, BonusAttr: 2653},
			{Type: 400, Activity: 1, Kind: "material", StructAttr: 2557, Filter: 2, BonusAttr: 2594},
		},
		Attrs:      []Attr{{400, 2357, 10000}, {400, 2594, -20000}, {400, 2653, -37000}},
		Structures: []Structure{{Type: plainHull}}}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	require.Equal(t, int64(-37000), d.ApplicableRigs(1, 1)[0].BonusE4)
	require.Equal(t, int64(-20000), d.ApplicableRigs(2, 1)[0].BonusE4)
	tm := d.FacilityTerms(1, 1, Facility{StructureTypeID: plainHull, RigTypeIDs: []int32{400}, Security: "null"}, 0, 0, Skills{})
	require.Equal(t, int64(-37000), termBonusSum(tm.MaterialRigs.Rigs))
}

// testSkills are the six job-time skills of the real pack (attributes 440,
// 1961, 452, 453, 468 and 2660) with the activities the SDE assigns them.
var testSkills = []Skill{
	{Type: 3380, Attr: 440, E4: -40000, Activities: []int8{1}},
	{Type: 3388, Attr: 1961, E4: -30000, Activities: []int8{1, 3, 4, 5, 8}},
	{Type: 3402, Attr: 452, E4: -50000, Activities: []int8{5}},
	{Type: 3403, Attr: 453, E4: -50000, Activities: []int8{3}},
	{Type: 3409, Attr: 468, E4: -50000, Activities: []int8{4}},
	{Type: 45746, Attr: 2660, E4: -40000, Activities: []int8{11}},
}

// facPack is a pack with the Raitaru, the Sotiyo and a refinery-class reactor
// structure, rigs of three sizes, a rig without security attributes, skills and implants.
func facPack(t *testing.T) *Data {
	t.Helper()
	structRows := func(id int32) []ModSource {
		return []ModSource{
			{Type: id, Activity: 1, Kind: "material", StructAttr: 2600},
			{Type: id, Activity: 1, Kind: "time", StructAttr: 2599},
			{Type: id, Activity: 1, Kind: "cost", StructAttr: 2601},
		}
	}
	ms := append(structRows(35825), structRows(35827)...)
	ms = append(ms,
		ModSource{Type: 35836, Activity: 11, Kind: "time", StructAttr: 2721},
		ModSource{Type: 100, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		ModSource{Type: 100, Activity: 1, Kind: "time", StructAttr: 2591, Filter: 1, BonusAttr: 2593},
		ModSource{Type: 101, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		ModSource{Type: 102, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		ModSource{Type: 103, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		ModSource{Type: 200, Activity: 11, Kind: "material", StructAttr: 2716, Filter: 2, BonusAttr: 2714},
		ModSource{Type: 200, Activity: 11, Kind: "time", StructAttr: 2715, Filter: 2, BonusAttr: 2713},
		ModSource{Type: 500, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		// 104: null multiplier 1.1 (mixed with rig 100's 2.1); 105: rig size unknown;
		// 106: only a low-sec multiplier.
		ModSource{Type: 104, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		ModSource{Type: 105, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		ModSource{Type: 106, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		// 107 and 108: two filter rows that both match product 1, the stronger
		// one first (107) or second (108) in filter order.
		ModSource{Type: 107, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2653},
		ModSource{Type: 107, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 3, BonusAttr: 2594},
		ModSource{Type: 108, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 1, BonusAttr: 2594},
		ModSource{Type: 108, Activity: 1, Kind: "material", StructAttr: 2592, Filter: 3, BonusAttr: 2653},
		// 109: a standard science-style rig whose material row has filter 0
		// ("all blueprints"), next to full security attributes; 110: the same
		// row, but for reactions; 111: a filter-0 time row; 112: a filter-0
		// cost row, which no rig bonus reads.
		ModSource{Type: 109, Activity: 1, Kind: "material", StructAttr: 2600, BonusAttr: 2594},
		ModSource{Type: 110, Activity: 11, Kind: "material", StructAttr: 2600, BonusAttr: 2594},
		ModSource{Type: 111, Activity: 1, Kind: "time", StructAttr: 2599, BonusAttr: 2593},
		ModSource{Type: 112, Activity: 1, Kind: "cost", StructAttr: 2601, BonusAttr: 2594},
	)
	rig := func(id int32, bonus int64) []Attr {
		return []Attr{{id, 2355, 10000}, {id, 2356, 19000}, {id, 2357, 21000}, {id, 2593, -200000}, {id, 2594, bonus}}
	}
	attrs := []Attr{
		{35825, 2599, 8500}, {35825, 2600, 9900}, {35825, 2601, 9700},
		{35827, 2599, 7000}, {35827, 2600, 9900}, {35827, 2601, 9500},
		{35836, 2721, 7500},
		{200, 2356, 10000}, {200, 2357, 11000}, {200, 2713, -200000}, {200, 2714, -20000},
		{500, 2594, -10000},
		{104, 2355, 10000}, {104, 2356, 10000}, {104, 2357, 11000}, {104, 2594, -20000},
		{105, 2355, 10000}, {105, 2356, 19000}, {105, 2357, 21000}, {105, 2594, -20000},
		{106, 2356, 19000}, {106, 2594, -20000},
		{107, 2355, 10000}, {107, 2356, 19000}, {107, 2357, 21000}, {107, 2594, -10000}, {107, 2653, -30000},
		{108, 2355, 10000}, {108, 2356, 19000}, {108, 2357, 21000}, {108, 2594, -10000}, {108, 2653, -30000},
		{109, 2355, 10000}, {109, 2356, 19000}, {109, 2357, 21000}, {109, 2594, -20000},
		{110, 2355, 10000}, {110, 2356, 19000}, {110, 2357, 21000}, {110, 2594, -20000},
		{111, 2355, 10000}, {111, 2356, 19000}, {111, 2357, 21000}, {111, 2593, -200000},
		{112, 2355, 10000}, {112, 2356, 19000}, {112, 2357, 21000}, {112, 2594, -20000},
	}
	attrs = append(attrs, rig(100, -20000)...)
	attrs = append(attrs, rig(101, -20000)...)
	attrs = append(attrs, rig(102, -20000)...)
	attrs = append(attrs, rig(103, -10000)...)
	p := Pack{Format: 3, SDEBuild: "fac",
		Types:      []TypeRow{{ID: 1, Group: 10, Category: 6, Name: "Ship"}, {ID: 2, Group: 20, Category: 4, Name: "Mineral"}},
		Filters:    []Filter{{ID: 1, Categories: []int32{6}}, {ID: 2, Groups: []int32{20}}, {ID: 3, Groups: []int32{10}}},
		ModSources: ms, Attrs: attrs,
		Structures: []Structure{
			{Type: 35825, Group: 1404, RigSize: 2, MaterialE4: 9900, CostE4: 9700, TimeE4: 8500},
			{Type: 35827, Group: 1404, RigSize: 4, MaterialE4: 9900, CostE4: 9500, TimeE4: 7000},
			{Type: 35836, Group: 1406, RigSize: 3, ReactionTimeE4: 7500},
			{Type: 35830, Group: 1404}, // rig size unknown
		},
		RigAttrs: []RigAttr{
			{Type: 100, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 101, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 102, Size: 3, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 103, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 200, Size: 3, LowE4: 10000, NullE4: 11000},
			{Type: 500, Size: 2},
			{Type: 104, Size: 2, HighE4: 10000, LowE4: 10000, NullE4: 11000},
			{Type: 105, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 106, Size: 2, LowE4: 19000},
			{Type: 107, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 108, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 109, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 110, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 111, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 112, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
		},
		Skills: testSkills,
		Implants: []Implant{
			{Type: 27167, Attr: 440, E4: -20000, Activities: []int8{1}},
			{Type: 27171, Attr: 440, E4: -40000, Activities: []int8{1}},
			{Type: 27178, Attr: 452, E4: -30000, Activities: []int8{5}},
		}}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	return d
}

func skillProduct(f []int64) int64 {
	v := int64(10000)
	for _, x := range f {
		v = v * x / 10000
	}
	return v
}

func TestSkillFactorsPerFamily(t *testing.T) {
	d := facPack(t)
	all := Skills{Industry: 5, AdvancedIndustry: 5, Reactions: 5, Science: 5, Research: 5, Metallurgy: 5}
	for _, c := range []struct {
		name string
		act  int8
		sk   Skills
		want int64
	}{
		{"manufacturing Ind 5 AdvInd 5", 1, all, 6800},
		{"reactions 5", 11, all, 8000},
		{"invention AdvInd 5", 8, all, 8500},
		{"copy Science 5 AdvInd 5", 5, all, 6375},
		{"TE research Research 5 AdvInd 5", 3, all, 6375},
		{"ME research Metallurgy 5 AdvInd 5", 4, all, 6375},
		{"copy Science 5 AdvInd 0", 5, Skills{Science: 5}, 7500},
		{"TE research Research 5 AdvInd 0", 3, Skills{Research: 5}, 7500},
		{"ME research Metallurgy 5 AdvInd 0", 4, Skills{Metallurgy: 5}, 7500},
		{"manufacturing untrained", 1, Skills{}, 10000},
		{"manufacturing with BX-804", 1, Skills{Industry: 5, AdvancedIndustry: 5, Implants: []int32{27171}}, 6528},
	} {
		f, warns := d.skillFactors(c.act, c.sk)
		require.Empty(t, warns, c.name)
		require.Equal(t, c.want, skillProduct(f), c.name)
	}
	f, _ := d.skillFactors(1, all)
	require.Equal(t, []int64{8000, 8500}, f)
}

func TestSkillFactorsImplants(t *testing.T) {
	d := facPack(t)
	// An implant of another activity is ignored without a warning.
	f, w := d.skillFactors(11, Skills{Reactions: 5, Implants: []int32{27171}})
	require.Equal(t, []int64{8000}, f)
	require.Empty(t, w)
	// An unknown implant warns.
	_, w = d.skillFactors(1, Skills{Implants: []int32{999}})
	require.Equal(t, []string{"implant_unknown"}, w)
	// Two implants of one slot: the stronger counts, with a warning.
	f, w = d.skillFactors(1, Skills{Implants: []int32{27167, 27171}})
	require.Equal(t, []int64{10000, 10000, 9600}, f) // Industry 0, AdvInd 0, the stronger implant
	require.Equal(t, []string{"implant_slot_conflict"}, w)
}

func TestStructureTermsPerActivity(t *testing.T) {
	d := facPack(t)
	rai := d.FacilityTerms(1, 1, Facility{StructureTypeID: 35825, Security: "high"}, 0, 0, Skills{})
	require.Equal(t, int64(9900), rai.Material.StructureE4)
	require.Equal(t, int64(8500), rai.Time.StructureE4)
	require.Equal(t, int64(9700), rai.CostE4)
	sot := d.FacilityTerms(1, 1, Facility{StructureTypeID: 35827, Security: "high"}, 0, 0, Skills{})
	require.Equal(t, int64(9900), sot.Material.StructureE4)
	require.Equal(t, int64(7000), sot.Time.StructureE4)
	require.Equal(t, int64(9500), sot.CostE4)
	require.Empty(t, rai.Warnings)
	require.Empty(t, sot.Warnings)
	// NPC station: no structure term at all.
	npc := d.FacilityTerms(1, 1, Facility{Security: "high"}, 0, 0, Skills{})
	require.Equal(t, int64(10000), npc.CostE4)
}

func TestStructureUnknownWarns(t *testing.T) {
	d := facPack(t)
	tm := d.FacilityTerms(1, 1, Facility{StructureTypeID: 99999, Security: "high"}, 5, 0, Skills{})
	require.Equal(t, []string{"structure_unknown"}, tm.Warnings)
	require.Equal(t, MaterialModifier{ME: 5, StructureE4: 10000}, tm.Material)
	require.Equal(t, int64(10000), tm.Time.StructureE4)
	require.Equal(t, int64(10000), tm.CostE4)
}

func TestRigUnknownWarns(t *testing.T) {
	d := facPack(t)
	tm := d.FacilityTerms(1, 1, Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100, 4242}, Security: "null"}, 0, 0, Skills{})
	require.Equal(t, []string{"rig_unknown"}, tm.Warnings)
	require.Equal(t, []int32{100}, tm.RigTypeIDs)
	require.Equal(t, int64(-20000), termBonusSum(tm.MaterialRigs.Rigs))
}

func TestRigSizeMismatchIgnored(t *testing.T) {
	d := facPack(t)
	// Rig 102 is an L rig; the Raitaru takes M rigs.
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{102}, Security: "null"}
	tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Equal(t, []string{"rig_size_mismatch"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	require.Equal(t, MaterialModifier{StructureE4: 9900}, tm.Material)
	// A rig of the right size fits.
	f.RigTypeIDs = []int32{100}
	tm = d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Equal(t, []int32{100}, tm.RigTypeIDs)
}

func TestReactorRigHighSecDisallowed(t *testing.T) {
	d := facPack(t)
	f := Facility{StructureTypeID: 35836, RigTypeIDs: []int32{200}, Security: "high"}
	tm := d.FacilityTerms(2, 11, f, 0, 0, Skills{Reactions: 5})
	require.Equal(t, []string{"rig_disallowed_highsec"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	require.Equal(t, NoBonus, tm.Material)
	// Low sec multiplies the bonus by 1.0, null sec by 1.1.
	f.Security = "low"
	tm = d.FacilityTerms(2, 11, f, 0, 0, Skills{Reactions: 5})
	require.Empty(t, tm.Warnings)
	require.Equal(t, MaterialModifier{StructureE4: 10000, RigFactorsE10: []int64{9_800_000_000}}, tm.Material)
	f.Security = "null"
	tm = d.FacilityTerms(2, 11, f, 0, 0, Skills{Reactions: 5})
	require.Equal(t, MaterialModifier{StructureE4: 10000, RigFactorsE10: []int64{9_780_000_000}}, tm.Material)
	require.Equal(t, int64(7500), tm.Time.StructureE4)
}

// A rig with none of the security attributes 2355-2357 (the SDE's Outpost Conversion
// rig rows, group 1984, whose bonus is not security-scaled, for example type
// 47883) is not modelled in M1: the engine counts no
// bonus for it and says rig_unmodelled; it does not call the rig disallowed in
// high sec.
func TestRigWithoutSecurityAttributesWarns(t *testing.T) {
	d := facPack(t)
	for _, sec := range []string{"high", "low", "null"} {
		f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{500}, Security: sec}
		tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
		require.Equal(t, []string{"rig_unmodelled"}, tm.Warnings, sec)
		require.Empty(t, tm.RigTypeIDs, sec)
		require.Equal(t, MaterialModifier{StructureE4: 9900}, tm.Material, sec)
	}
}

func overlapFacility() Facility {
	return Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100, 101}, Security: "null"}
}

// The default rigOverlap is multiply (spec C9): one factor per rig.
func TestFacilityTermsOverlapMultiplyDefault(t *testing.T) {
	d := facPack(t)
	// Two T1 -2.0 % material rigs, null sec (x2.1): each 1 - 0.042 = 0.958.
	tm := d.FacilityTerms(1, 1, overlapFacility(), 10, 0, Skills{})
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, RigFactorsE10: []int64{9_580_000_000, 9_580_000_000}}, tm.Material)
	// 1000 x 0.9 x 0.99 x 0.958 x 0.958 = 817.727724, round 817.73, ceil 818.
	require.Equal(t, int64(818), RequiredMaterial(10, 100, tm.Material))
	require.Equal(t, []int32{100, 101}, tm.RigTypeIDs)
	require.Equal(t, []string{"rig_overlap"}, tm.Warnings)
	require.Equal(t, []RigOverlapNote{{Kind: "material", RigTypeIDs: []int32{100, 101}}}, tm.Overlaps)
	// The wire summary folds the used rigs: -2 x 20000 at x2.1.
	require.Equal(t, int64(-40000), termBonusSum(tm.MaterialRigs.Rigs))
	require.Equal(t, int64(21000), tm.MaterialRigs.SecurityE4)
	explicit := d.FacilityTermsOpt(1, 1, overlapFacility(), 10, 0, Skills{}, TermOptions{Overlap: RigOverlapMultiply})
	require.Equal(t, tm, explicit)
}

func TestFacilityTermsOverlapSum(t *testing.T) {
	d := facPack(t)
	// Two T1 -2.0 % material rigs, null sec (x2.1): 1 - 2 x 0.042 = 0.916.
	tm := d.FacilityTermsOpt(1, 1, overlapFacility(), 10, 0, Skills{}, TermOptions{Overlap: RigOverlapSum})
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, RigFactorsE10: []int64{9_160_000_000}}, tm.Material)
	// 1000 x 0.9 x 0.99 x 0.916 = 816.156, round 816.16, ceil 817.
	require.Equal(t, int64(817), RequiredMaterial(10, 100, tm.Material))
	require.Equal(t, []int32{100, 101}, tm.RigTypeIDs)
	require.Equal(t, []string{"rig_overlap"}, tm.Warnings)
	require.Equal(t, []RigOverlapNote{{Kind: "material", RigTypeIDs: []int32{100, 101}}}, tm.Overlaps)
}

func TestFacilityTermsOverlapStrongest(t *testing.T) {
	d := facPack(t)
	tm := d.FacilityTermsOpt(1, 1, overlapFacility(), 10, 0, Skills{}, TermOptions{Overlap: RigOverlapStrongest})
	// 1 - 0.042 = 9580; 1000 x 0.9 x 0.99 x 0.958 = 853.578, round 853.58, ceil 854.
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, RigFactorsE10: []int64{9_580_000_000}}, tm.Material)
	require.Equal(t, int64(854), RequiredMaterial(10, 100, tm.Material))
	require.Equal(t, []int32{100}, tm.RigTypeIDs)
	require.Equal(t, []string{"rig_overlap"}, tm.Warnings)
}

// Unequal rigs: -2 % and -1 % material. Strongest keeps the -2 % rig whatever
// the id order; the default (multiply) uses both, summarized as -30000.
func TestFacilityTermsOverlapStrongestPicksLargerBonus(t *testing.T) {
	d := facPack(t)
	for _, ids := range [][]int32{{100, 103}, {103, 100}} {
		f := Facility{StructureTypeID: 35825, RigTypeIDs: ids, Security: "null"}
		tm := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapStrongest})
		require.Equal(t, int64(-20000), termBonusSum(tm.MaterialRigs.Rigs), "%v", ids)
		require.Equal(t, []int32{100}, tm.RigTypeIDs, "%v", ids)
		both := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{})
		require.Equal(t, int64(-30000), termBonusSum(both.MaterialRigs.Rigs), "%v", ids)
		require.Equal(t, []int32{100, 103}, both.RigTypeIDs, "%v", ids)
	}
}

func TestFacilityTermsOverlapSingleRigBothModes(t *testing.T) {
	d := facPack(t)
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100}, Security: "null"}
	a := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapSum})
	b := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapStrongest})
	require.Equal(t, RigOverlapSum, a.Overlap)
	require.Equal(t, RigOverlapStrongest, b.Overlap)
	a.Overlap, b.Overlap = "", ""
	require.Equal(t, a, b)
	require.Equal(t, int64(-20000), termBonusSum(a.MaterialRigs.Rigs))
	require.Empty(t, a.Warnings)
	require.Empty(t, a.Overlaps)
	// 1 - 0.042 = 9580
	require.Equal(t, int64(9580), 10000+termBonusSum(a.MaterialRigs.Rigs)*a.MaterialRigs.SecurityE4/1_000_000)
}

func TestFacilityTermsOverlapUnusedRigsDoNotWarn(t *testing.T) {
	d := facPack(t)
	// Rig 101 has no time row: only one rig applies to the time kind.
	tm := d.FacilityTerms(1, 1, overlapFacility(), 0, 0, Skills{})
	require.Equal(t, int64(-200000), termBonusSum(tm.TimeRigs.Rigs))
	for _, o := range tm.Overlaps {
		require.NotEqual(t, "time", o.Kind)
	}
}

// Only "all three absent" marks an unmodelled rig: a rig that has just the
// low-sec multiplier is a normal rig (no rig_unmodelled), unusable in high
// sec and scaled by its low multiplier in low sec.
func TestRigWithOnlyLowMultiplier(t *testing.T) {
	d := facPack(t)
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{106}, Security: "low"}
	tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Equal(t, []int32{106}, tm.RigTypeIDs)
	require.Equal(t, MaterialModifier{StructureE4: 9900, RigFactorsE10: []int64{9_620_000_000}}, tm.Material)
	f.Security = "high"
	tm = d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Equal(t, []string{"rig_disallowed_highsec"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
}

// A material or time row with filter 0 on a rig that carries the security
// attributes means "all blueprints" (the standard science rigs): it applies
// to every product with the normal security scale and adds no warning. A
// cost row with filter 0 is read by no rig bonus. A filter-0 row of a
// structure (no security attributes) is the structure's own bonus, not a rig
// row.
func TestRigFilterZeroRowsApplyToAllProducts(t *testing.T) {
	d := facPack(t)
	has := func(ms []RigMatch, rig int32, kind string) bool {
		for _, m := range ms {
			if m.RigTypeID == rig && m.Kind == kind && m.FilterID == 0 {
				return true
			}
		}
		return false
	}
	for _, prod := range []int32{1, 2} {
		require.True(t, has(d.ApplicableRigs(prod, 1), 109, "material"), prod)
		require.True(t, has(d.ApplicableRigs(prod, 1), 111, "time"), prod)
	}
	// Other activity, cost kind and structure rows do not match.
	require.False(t, has(d.ApplicableRigs(1, 11), 109, "material"))
	require.False(t, has(d.ApplicableRigs(1, 1), 112, "cost"))
	for _, m := range d.ApplicableRigs(1, 1) {
		require.NotEqual(t, int32(112), m.RigTypeID)
		require.NotEqual(t, int32(35825), m.RigTypeID)
	}
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{109}, Security: "null"}
	tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Equal(t, MaterialModifier{StructureE4: 9900, RigFactorsE10: []int64{9_580_000_000}}, tm.Material)
	f.Security = "high"
	tm = d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Equal(t, MaterialModifier{StructureE4: 9900, RigFactorsE10: []int64{9_800_000_000}}, tm.Material)
	// Rig 110's row belongs to reactions: nothing for manufacturing.
	f.RigTypeIDs = []int32{110}
	tm = d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	// A filter-0 time row counts as a time bonus.
	f.RigTypeIDs = []int32{111}
	f.Security = "null"
	tm = d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Equal(t, int64(-200000), termBonusSum(tm.TimeRigs.Rigs))
	require.Equal(t, int64(21000), tm.TimeRigs.SecurityE4)
	// A cost-only filter-0 row changes nothing and warns of nothing.
	f.RigTypeIDs = []int32{112}
	tm = d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	require.Equal(t, MaterialModifier{StructureE4: 9900}, tm.Material)
}

// The rig size is checked only when both sides know it.
func TestRigSizeGuards(t *testing.T) {
	d := facPack(t)
	// Structure 35830 has no rig size: an L rig (102) is not a mismatch.
	f := Facility{StructureTypeID: 35830, RigTypeIDs: []int32{102}, Security: "null"}
	tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Equal(t, []int32{102}, tm.RigTypeIDs)
	// Rig 105 has no size: it fits the Raitaru.
	f = Facility{StructureTypeID: 35825, RigTypeIDs: []int32{105}, Security: "null"}
	tm = d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Empty(t, tm.Warnings)
	require.Equal(t, []int32{105}, tm.RigTypeIDs)
}

// One rig with two rows of one kind that both match the product counts its
// stronger row, whatever the filter order, and is not an overlap of two rigs.
func TestRigStrongestOfTwoFilterRows(t *testing.T) {
	d := facPack(t)
	for _, id := range []int32{107, 108} {
		f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{id}, Security: "null"}
		tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
		require.Equal(t, int64(-30000), termBonusSum(tm.MaterialRigs.Rigs), "%d", id)
		require.Equal(t, []int32{id}, tm.RigTypeIDs, "%d", id)
		require.Empty(t, tm.Warnings, "%d", id)
		require.Empty(t, tm.Overlaps, "%d", id)
	}
}

// Rigs with different security multipliers each keep their own multiplier:
// multiply gives one factor per rig, sum one factor 1e10 + the sum of the
// bonus x multiplier products, exact.
func TestFacilityTermsMixedSecurityRigs(t *testing.T) {
	d := facPack(t)
	// Rig 100 (-2 %, null x2.1) and rig 104 (-2 %, null x1.1):
	// 1e10 - 20000 x 21000 = 9.58e9 and 1e10 - 20000 x 11000 = 9.78e9.
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100, 104}, Security: "null"}
	tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Equal(t, MaterialModifier{StructureE4: 9900, RigFactorsE10: []int64{9_580_000_000, 9_780_000_000}}, tm.Material)
	require.Equal(t, []string{"rig_overlap"}, tm.Warnings)
	// Sum: 1e10 - 420,000,000 - 220,000,000 = 9.36e9.
	tm = d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapSum})
	require.Equal(t, MaterialModifier{StructureE4: 9900, RigFactorsE10: []int64{9_360_000_000}}, tm.Material)
	// Strongest keeps rig 100 (-42000 against -22000) with its own multiplier.
	tm = d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapStrongest})
	require.Equal(t, MaterialModifier{StructureE4: 9900, RigFactorsE10: []int64{9_580_000_000}}, tm.Material)
}

func TestCombineRigs(t *testing.T) {
	for _, c := range []struct {
		name       string
		bonus, sec []int64
		rig, secE4 int64
	}{
		{"same multiplier sums the bonuses", []int64{-20000, -10000}, []int64{21000, 21000}, -30000, 21000},
		{"one rig", []int64{-20000}, []int64{19000}, -20000, 19000},
		{"mixed multipliers", []int64{-20000, -10000}, []int64{21000, 19000}, -61000, 10000},
		{"mixed, truncated toward zero", []int64{-3, -3}, []int64{5000, 5001}, -1 + -1, 10000},
		{"mixed, positive truncated", []int64{3, 3}, []int64{5000, 5001}, 1 + 1, 10000},
		{"mixed, one product is zero", []int64{-20000, 0}, []int64{10000, 21000}, -20000, 10000},
		// The wire sum saturates instead of wrapping (a positive modifier
		// never reads as a negative RigE4, nor the other way round).
		{"same multiplier, sum past int64", []int64{math.MaxInt64 - 1e10, math.MaxInt64 - 1e10}, []int64{1, 1}, math.MaxInt64, 1},
		{"same multiplier, sum below int64", []int64{math.MinInt64 + 1e10, math.MinInt64 + 1e10}, []int64{1, 1}, math.MinInt64, 1},
		{"mixed, product past int64", []int64{math.MaxInt64 / 2, -20000}, []int64{30000, 10000}, math.MaxInt64, 10000},
		{"mixed, sum past int64", []int64{math.MaxInt64, math.MaxInt64}, []int64{10000, 9999}, math.MaxInt64, 10000},
	} {
		rig, sec := combineRigs(c.bonus, c.sec)
		require.Equal(t, c.rig, rig, c.name)
		require.Equal(t, c.secE4, sec, c.name)
	}
}

// An NPC station (no structure) takes no rigs: none is installed and the call
// warns once, whatever the rigs are.
func TestRigsWithoutStructureIgnored(t *testing.T) {
	d := facPack(t)
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100}, Security: "null"}
	in := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Less(t, termBonusSum(in.MaterialRigs.Rigs), int64(0), "the rig has a material bonus in a structure")

	f.StructureTypeID, f.RigTypeIDs = 0, []int32{100, 102, 4242}
	tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Equal(t, []string{"rig_no_structure"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	require.Empty(t, tm.MaterialRigs.Rigs)
	require.Equal(t, MaterialModifier{StructureE4: 10000}, tm.Material)

	f.RigTypeIDs = nil
	require.Empty(t, d.FacilityTerms(1, 1, f, 0, 0, Skills{}).Warnings)
}

// The cost rigs follow the material and time rigs: none without a structure.
func TestCostRigsWithoutStructureIgnored(t *testing.T) {
	p := &planner{d: facPack(t)}
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{112}, Security: "null"}
	_, _, fed, ok := p.costRigs(f, 1)
	require.True(t, ok)
	require.Equal(t, []int32{112}, fed, "the rig feeds the fee in a structure")

	f.StructureTypeID = 0
	factors, rigE4, fed, ok := p.costRigs(f, 1)
	require.True(t, ok)
	require.Empty(t, factors)
	require.Empty(t, fed)
	require.Equal(t, int64(10000), rigE4)
}
