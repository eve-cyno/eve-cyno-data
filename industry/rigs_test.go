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
	// mini.json carries only the Advanced Industry skill row (attribute 1961).
	require.Equal(t, TimeModifier{TE: 0, SkillsE4: []int64{8500}, StructureE4: 10000, SecurityE4: 10000}, tm.Time)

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
		Skills: testSkills,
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

// facPack is a pack with the Raitaru, the Sotiyo and a Tatara, rigs of three
// sizes, a rig without security attributes, skills and implants.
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
	}
	attrs = append(attrs, rig(100, -20000)...)
	attrs = append(attrs, rig(101, -20000)...)
	attrs = append(attrs, rig(102, -20000)...)
	attrs = append(attrs, rig(103, -10000)...)
	p := Pack{Format: 2, SDEBuild: "fac",
		Types:      []TypeRow{{ID: 1, Group: 10, Category: 6, Name: "Ship"}, {ID: 2, Group: 20, Category: 4, Name: "Mineral"}},
		Filters:    []Filter{{ID: 1, Categories: []int32{6}}, {ID: 2, Groups: []int32{20}}},
		ModSources: ms, Attrs: attrs,
		Structures: []Structure{
			{Type: 35825, Group: 1404, RigSize: 2, MaterialE4: 9900, CostE4: 9700, TimeE4: 8500},
			{Type: 35827, Group: 1404, RigSize: 4, MaterialE4: 9900, CostE4: 9500, TimeE4: 7000},
			{Type: 35836, Group: 1406, RigSize: 3, ReactionTimeE4: 7500},
		},
		RigAttrs: []RigAttr{
			{Type: 100, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 101, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 102, Size: 3, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 103, Size: 2, HighE4: 10000, LowE4: 19000, NullE4: 21000},
			{Type: 200, Size: 3, LowE4: 10000, NullE4: 11000},
			{Type: 500, Size: 2},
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
	require.Equal(t, MaterialModifier{ME: 5, StructureE4: 10000, SecurityE4: 10000}, tm.Material)
	require.Equal(t, int64(10000), tm.Time.StructureE4)
	require.Equal(t, int64(10000), tm.CostE4)
}

func TestRigUnknownWarns(t *testing.T) {
	d := facPack(t)
	tm := d.FacilityTerms(1, 1, Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100, 4242}, Security: "null"}, 0, 0, Skills{})
	require.Equal(t, []string{"rig_unknown"}, tm.Warnings)
	require.Equal(t, []int32{100}, tm.RigTypeIDs)
	require.Equal(t, int64(-20000), tm.Material.RigE4)
}

func TestRigSizeMismatchIgnored(t *testing.T) {
	d := facPack(t)
	// Rig 102 is an L rig; the Raitaru takes M rigs.
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{102}, Security: "null"}
	tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
	require.Equal(t, []string{"rig_size_mismatch"}, tm.Warnings)
	require.Empty(t, tm.RigTypeIDs)
	require.Equal(t, MaterialModifier{StructureE4: 9900, SecurityE4: 10000}, tm.Material)
	// The same rig fits a Tatara (large) and a rig of the right size fits.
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
	require.Equal(t, MaterialModifier{StructureE4: 10000, RigE4: -20000, SecurityE4: 10000}, tm.Material)
	f.Security = "null"
	tm = d.FacilityTerms(2, 11, f, 0, 0, Skills{Reactions: 5})
	require.Equal(t, MaterialModifier{StructureE4: 10000, RigE4: -20000, SecurityE4: 11000}, tm.Material)
	require.Equal(t, int64(7500), tm.Time.StructureE4)
}

// A rig with no security attributes at all (the SDE's "Upwell ... Outpost
// Rig" rows, for example type 47883) has an unknown security scale. The
// engine counts no bonus for it and says so; it does not call the rig
// disallowed in high sec and it does not guess a scale.
func TestRigWithoutSecurityAttributesWarns(t *testing.T) {
	d := facPack(t)
	for _, sec := range []string{"high", "low", "null"} {
		f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{500}, Security: sec}
		tm := d.FacilityTerms(1, 1, f, 0, 0, Skills{})
		require.Equal(t, []string{"rig_security_unknown"}, tm.Warnings, sec)
		require.Empty(t, tm.RigTypeIDs, sec)
		require.Equal(t, MaterialModifier{StructureE4: 9900, SecurityE4: 10000}, tm.Material, sec)
	}
}

func overlapFacility() Facility {
	return Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100, 101}, Security: "null"}
}

func TestFacilityTermsOverlapSumDefault(t *testing.T) {
	d := facPack(t)
	// Two T1 -2.0 % material rigs, null sec (x2.1): 1 - 2 x 0.042 = 9160.
	tm := d.FacilityTerms(1, 1, overlapFacility(), 10, 0, Skills{})
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, RigE4: -40000, SecurityE4: 21000}, tm.Material)
	// runs 10, base 100, ME 10, Raitaru 0.99, sum 0.916:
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
	require.Equal(t, MaterialModifier{ME: 10, StructureE4: 9900, RigE4: -20000, SecurityE4: 21000}, tm.Material)
	require.Equal(t, int64(854), RequiredMaterial(10, 100, tm.Material))
	require.Equal(t, []int32{100}, tm.RigTypeIDs)
	require.Equal(t, []string{"rig_overlap"}, tm.Warnings)
}

// Unequal rigs: -2 % and -1 % material. Strongest keeps the -2 % rig whatever
// the id order; sum adds both (1 - 0.042 - 0.021 = 9370).
func TestFacilityTermsOverlapStrongestPicksLargerBonus(t *testing.T) {
	d := facPack(t)
	for _, ids := range [][]int32{{100, 103}, {103, 100}} {
		f := Facility{StructureTypeID: 35825, RigTypeIDs: ids, Security: "null"}
		tm := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapStrongest})
		require.Equal(t, int64(-20000), tm.Material.RigE4, "%v", ids)
		require.Equal(t, []int32{100}, tm.RigTypeIDs, "%v", ids)
		sum := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{})
		require.Equal(t, int64(-30000), sum.Material.RigE4, "%v", ids)
		require.Equal(t, []int32{100, 103}, sum.RigTypeIDs, "%v", ids)
	}
}

func TestFacilityTermsOverlapSingleRigBothModes(t *testing.T) {
	d := facPack(t)
	f := Facility{StructureTypeID: 35825, RigTypeIDs: []int32{100}, Security: "null"}
	a := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapSum})
	b := d.FacilityTermsOpt(1, 1, f, 0, 0, Skills{}, TermOptions{Overlap: RigOverlapStrongest})
	require.Equal(t, a, b)
	require.Equal(t, int64(-20000), a.Material.RigE4)
	require.Empty(t, a.Warnings)
	require.Empty(t, a.Overlaps)
	// 1 - 0.042 = 9580
	require.Equal(t, int64(9580), 10000+a.Material.RigE4*a.Material.SecurityE4/1_000_000)
}

func TestFacilityTermsOverlapUnusedRigsDoNotWarn(t *testing.T) {
	d := facPack(t)
	// Rig 101 has no time row: only one rig applies to the time kind.
	tm := d.FacilityTerms(1, 1, overlapFacility(), 0, 0, Skills{})
	require.Equal(t, int64(-200000), tm.Time.RigE4)
	for _, o := range tm.Overlaps {
		require.NotEqual(t, "time", o.Kind)
	}
}
