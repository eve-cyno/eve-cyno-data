package industry

import (
	"encoding/json"
	"errors"
	"strconv"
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
	p := Pack{Format: 3, SDEBuild: "ts",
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

// The term of required skills with attribute 1982 (analysis 34, spec 2026-12-02 line 327): each required skill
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

// The loader takes TimeSkills only on manufacturing, sorted strictly by skill
// id, with E4 in -100000..0 (at most -10 % per level, never a slowdown).
func TestLoadPackRejectsBadTimeSkills(t *testing.T) {
	bp := func(act int, ts string) string {
		return `{"ID":100,"MaxRuns":1,"Acts":[{"ID":` + strconv.Itoa(act) +
			`,"Time":10,"Mats":[{"Type":1,"N":1}],"Prods":[{"Type":2,"N":1}],"ProbE4":0,"TimeSkills":[` + ts + `]}]}`
	}
	for _, c := range []struct {
		name, bp, err string
	}{
		{"copying", bp(5, `{"Type":3397,"E4":-10000}`), "activity 5 has TimeSkills"},
		{"reaction", bp(11, `{"Type":3397,"E4":-10000}`), "activity 11 has TimeSkills"},
		{"duplicate", bp(1, `{"Type":3397,"E4":-10000},{"Type":3397,"E4":-10000}`), "not strictly increasing"},
		{"descending", bp(1, `{"Type":11452,"E4":-10000},{"Type":3397,"E4":-10000}`), "not strictly increasing"},
		{"slowdown", bp(1, `{"Type":3397,"E4":1}`), "E4 1 out of range"},
		{"too fast", bp(1, `{"Type":3397,"E4":-100001}`), "E4 -100001 out of range"},
	} {
		_, err := loadJSON(t, packWith(c.bp, ``))
		require.ErrorContains(t, err, c.err, c.name)
		require.ErrorContains(t, err, "blueprint 100", c.name)
	}
	// The bounds are accepted.
	d, err := loadJSON(t, packWith(bp(1, `{"Type":3397,"E4":-100000},{"Type":3398,"E4":0}`), ``))
	require.NoError(t, err)
	require.Equal(t, []TimeSkill{{Type: 3397, E4: -100000}, {Type: 3398, E4: 0}}, d.TimeSkills(100))
}

// Two manufacturing blueprints make one product: the loader keeps the lower
// id, and the time term reads the TimeSkills of that kept blueprint only.
func TestTimeSkillsTwoProducers(t *testing.T) {
	act := func(ts []TimeSkill) []Activity {
		return []Activity{{ID: 1, Time: 10000, Mats: []Qty{{2, 1}}, Prods: []Qty{{20, 1}}, TimeSkills: ts}}
	}
	for _, c := range []struct {
		name     string
		bps      []Blueprint
		wantE4   []int64
		wantKept int32
	}{
		{"low id has the skill", []Blueprint{
			{ID: 2000, MaxRuns: 1, Acts: act([]TimeSkill{{Type: 3397, E4: -10000}})},
			{ID: 2500, MaxRuns: 1, Acts: act([]TimeSkill{{Type: 81896, E4: -20000}})},
		}, []int64{10000, 10000, 9500}, 2000},
		{"high id listed first", []Blueprint{
			{ID: 2500, MaxRuns: 1, Acts: act([]TimeSkill{{Type: 3397, E4: -10000}})},
			{ID: 2000, MaxRuns: 1, Acts: act([]TimeSkill{{Type: 81896, E4: -20000}})},
		}, []int64{10000, 10000, 9000}, 2000},
		{"kept has none", []Blueprint{
			{ID: 2000, MaxRuns: 1, Acts: act(nil)},
			{ID: 2500, MaxRuns: 1, Acts: act([]TimeSkill{{Type: 3397, E4: -10000}})},
		}, []int64{10000, 10000}, 2000},
	} {
		p := Pack{Format: 3, SDEBuild: "ts",
			Types:      []TypeRow{{ID: 2, Group: 18, Category: 4, Name: "Mineral"}, {ID: 20, Group: 358, Category: 6, Name: "T2"}},
			Blueprints: c.bps, Skills: testSkills}
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		d, err := LoadPack(gz(t, raw))
		require.NoError(t, err)
		pr, ok := d.Producer(20)
		require.True(t, ok)
		require.Equal(t, c.wantKept, pr.BlueprintID, c.name)
		s := Skills{Levels: map[int32]int64{3397: 5, 81896: 5}}
		require.Equal(t, c.wantE4, d.FacilityTerms(20, 1, Facility{}, 0, 0, s).Time.SkillsE4, c.name)
	}
}

// Recipe lists the manufacturing TimeSkills (attribute 1982, E4 per level),
// asked by blueprint id or by product; other activities have none.
func TestRecipeTimeSkills(t *testing.T) {
	d := timeSkillPack(t)
	want := []RecipeSkill{{TypeID: 3397, Attr: 1982, E4: -10000}, {TypeID: 11452, Attr: 1982, E4: -10000}}
	for _, id := range []int32{2000, 20} {
		r, err := Recipe(d, RecipeInput{TypeID: id})
		require.NoError(t, err)
		require.Len(t, r.Activities, 1)
		require.Equal(t, want, r.Activities[0].TimeSkills, "%d", id)
	}
	r, err := Recipe(d, RecipeInput{TypeID: 10})
	require.NoError(t, err)
	require.Nil(t, r.Activities[0].TimeSkills)
	raw, err := json.Marshal(r.Activities[0])
	require.NoError(t, err)
	require.NotContains(t, string(raw), "timeSkills")
	r, err = Recipe(d, RecipeInput{TypeID: 2000})
	require.NoError(t, err)
	raw, err = json.Marshal(r.Activities[0])
	require.NoError(t, err)
	require.Contains(t, string(raw), `"timeSkills":[{"typeId":3397,"name":"","attr":1982,"e4":-10000}`)
}

// time_skills_unset (info) names a manufacturing node whose blueprint has
// TimeSkills when Skills.Levels holds none of them; one level given, even 0,
// silences it.
func TestTimeSkillsUnsetWarning(t *testing.T) {
	d := timeSkillPack(t)
	plan := func(target int32, lv map[int32]int64) []PlanWarning {
		in := PlanInput{Targets: []TargetInput{{TypeID: target, Quantity: 1}}, PI: PIPlanned,
			Skills: Skills{Industry: 5, Levels: lv}}
		r, err := Plan(d, in, Snapshots{})
		require.NoError(t, err)
		return warnCodes(r, "time_skills_unset")
	}
	for _, lv := range []map[int32]int64{nil, {11450: 5}} {
		ws := plan(20, lv)
		require.Len(t, ws, 1, "%v", lv)
		require.Equal(t, int32(20), ws[0].TypeID)
		require.Equal(t, SeverityInfo, ws[0].Severity)
		require.Contains(t, ws[0].Detail, "3397, 11452")
	}
	require.Empty(t, plan(20, map[int32]int64{11452: 0}))
	require.Empty(t, plan(20, map[int32]int64{3397: 5}))
	require.Empty(t, plan(10, nil), "a Tech I blueprint has no TimeSkills")
	require.Equal(t, SeverityInfo, warningSeverity["time_skills_unset"])

	// A node blocked by its run split (job_limit) plans no job, so it gets no
	// time_skills_unset: the warning names only a job that is planned.
	in := PlanInput{Targets: []TargetInput{{TypeID: 20, Quantity: 200000}}, PI: PIPlanned,
		Skills: Skills{Industry: 5}, Split: SplitPolicy{MaxRuns: 1}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, warnCodes(r, "job_limit"), 1)
	require.Empty(t, warnCodes(r, "time_skills_unset"))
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
