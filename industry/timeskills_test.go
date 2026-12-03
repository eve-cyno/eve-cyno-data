package industry

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// timeSkillPack has a Tech I blueprint (1000 makes 10), a Tech II blueprint
// (2000 makes 20) whose manufacturing requires two skills with
// manufactureTimePerLevel -1 (3397, 11452) and a blueprint (3000 makes 30)
// whose skill has -2 (81896, as Mutagenic Stabilization), with the named
// skills of testSkills.
func timeSkillPack(t *testing.T) *Data {
	t.Helper()
	act := func(prod int32, time int64, ts []TimeSkill) []Activity {
		return []Activity{{ID: 1, Time: time, Mats: []Qty{{2, 100}}, Prods: []Qty{{prod, 1}}, TimeSkills: ts}}
	}
	p := Pack{Format: 2, SDEBuild: "ts",
		Types: []TypeRow{{ID: 2, Group: 18, Category: 4, Name: "Mineral"}, {ID: 10, Group: 25, Category: 6, Name: "T1"},
			{ID: 20, Group: 358, Category: 6, Name: "T2"}, {ID: 30, Group: 25, Category: 6, Name: "Mutated"}},
		Blueprints: []Blueprint{
			{ID: 1000, MaxRuns: 10, Acts: act(10, 6000, nil)},
			{ID: 2000, MaxRuns: 10, Acts: act(20, 10000, []TimeSkill{{Type: 3397, E4: -10000}, {Type: 11452, E4: -10000}})},
			{ID: 3000, MaxRuns: 10, Acts: act(30, 10000, []TimeSkill{{Type: 81896, E4: -20000}})},
		},
		Skills: testSkills}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	return d
}

// The Tech II term (analysis 34, spec 2026-12-02 line 327): each required skill
// with manufactureTimePerLevel adds a factor (1 + attr x level / 100), here
// 1 - 0.01 x level, after Industry and Advanced Industry.
func TestTimeSkillsTechII(t *testing.T) {
	d := timeSkillPack(t)
	base := Skills{Industry: 5, AdvancedIndustry: 5}
	terms := func(prod int32, lv map[int32]int64) TimeModifier {
		s := base
		s.Levels = lv
		return d.FacilityTerms(prod, 1, Facility{}, 0, 0, s).Time
	}

	// Levels 5 and 3: 0.95 and 0.97. 10000 s x 0.8 x 0.85 x 0.95 x 0.97 = 6266.2, rounded up once.
	tm := terms(20, map[int32]int64{3397: 5, 11452: 3})
	require.Equal(t, []int64{8000, 8500, 9500, 9700}, tm.SkillsE4)
	require.Equal(t, int64(6267), JobSeconds(1, 10000, tm))
	// Ten runs: 62662 s exactly.
	require.Equal(t, int64(62662), JobSeconds(10, 10000, tm))

	// Level 0 (or no level given) changes nothing: 10000 x 0.68 = 6800.
	for _, lv := range []map[int32]int64{nil, {3397: 0, 11452: 0}} {
		tm = terms(20, lv)
		require.Equal(t, []int64{8000, 8500}, tm.SkillsE4, "%v", lv)
		require.Equal(t, int64(6800), JobSeconds(1, 10000, tm))
	}

	// A Tech I blueprint has no such skill: its time is unchanged.
	tm = terms(10, map[int32]int64{3397: 5, 11452: 5})
	require.Equal(t, []int64{8000, 8500}, tm.SkillsE4)
	require.Equal(t, int64(4080), JobSeconds(1, 6000, tm))

	// A level of a skill the blueprint does not require is ignored.
	tm = terms(20, map[int32]int64{11450: 5})
	require.Equal(t, []int64{8000, 8500}, tm.SkillsE4)

	// Attribute -2 at level 4: 0.92.
	tm = terms(30, map[int32]int64{81896: 4})
	require.Equal(t, []int64{8000, 8500, 9200}, tm.SkillsE4)
	require.Equal(t, int64(6256), JobSeconds(1, 10000, tm))

	// Only manufacturing carries the term: copying the same product does not.
	s := base
	s.Levels = map[int32]int64{3397: 5, 11452: 5}
	require.Equal(t, []int64{8500, 10000}, d.FacilityTerms(20, 5, Facility{}, 0, 0, s).Time.SkillsE4) // AdvInd 5, Science 0

	require.Equal(t, []TimeSkill{{Type: 3397, E4: -10000}, {Type: 11452, E4: -10000}}, d.TimeSkills(2000))
	require.Empty(t, d.TimeSkills(1000))
}

func TestValidateSkillLevels(t *testing.T) {
	in := validInput()
	in.Skills.Levels = map[int32]int64{3397: 5, 11452: 0, 999_999: 3}
	require.NoError(t, validate(in))
	for _, lv := range []map[int32]int64{{3397: 6}, {3397: -1}, {0: 5}, {-3: 1}} {
		in.Skills.Levels = lv
		err := validate(in)
		require.True(t, errors.Is(err, ErrBadInput), "%v: %v", lv, err)
		require.Contains(t, err.Error(), "levels")
	}
	big := map[int32]int64{}
	for i := int32(1); i <= maxSkillLevels; i++ {
		big[i] = 1
	}
	in.Skills.Levels = big
	require.NoError(t, validate(in))
	big[maxSkillLevels+1] = 1
	require.True(t, errors.Is(validate(in), ErrBadInput))
}
