package industry

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// hasReqSkills is false on mini.json (a pack from before ReqSkills, the D13
// fixture) and true on mini-assist.json, which carries them.
func TestHasReqSkills(t *testing.T) {
	require.False(t, loadTestPack(t, "mini.json").hasReqSkills())
	d := loadTestPack(t, "mini-assist.json")
	require.True(t, d.hasReqSkills())
	require.Equal(t, []ReqSkill{{Type: 3380, Level: 1}}, d.reqSkills(2001, ActManufacturing))
	require.Equal(t, []ReqSkill{{Type: 3402, Level: 1}}, d.reqSkills(2001, ActCopy))
	require.Equal(t, []ReqSkill{{Type: 3402, Level: 3}}, d.reqSkills(2001, ActInvention))
	require.Equal(t, []ReqSkill{{Type: 3380, Level: 5}, {Type: 3388, Level: 1}}, d.reqSkills(2003, ActManufacturing))
	require.Equal(t, []ReqSkill{{Type: 45746, Level: 1}}, d.reqSkills(2101, ActReaction))
	// An activity with no ReqSkills in a pack that has them requires none.
	require.Empty(t, d.reqSkills(2002, ActManufacturing))
	require.Empty(t, d.reqSkills(9999, ActManufacturing))
	// The accessor returns a copy.
	got := d.reqSkills(2001, ActManufacturing)
	got[0].Level = 9
	require.Equal(t, int8(1), d.reqSkills(2001, ActManufacturing)[0].Level)
}

// The loader takes ReqSkills strictly increasing by skill id, each level in
// 0..5 (the SDE holds levels 0..5 in industryActivitySkills), on any activity.
func TestLoadPackRejectsBadReqSkills(t *testing.T) {
	bp := func(act int, rs string) string {
		return `{"ID":100,"MaxRuns":1,"Acts":[{"ID":` + strconv.Itoa(act) +
			`,"Time":10,"Mats":[{"Type":1,"N":1}],"Prods":[{"Type":2,"N":1}],"ProbE4":0,"ReqSkills":[` + rs + `]}]}`
	}
	for _, c := range []struct {
		name, bp, err string
	}{
		{"duplicate", bp(1, `{"Type":3380,"Level":1},{"Type":3380,"Level":2}`), "not strictly increasing"},
		{"descending", bp(5, `{"Type":3402,"Level":1},{"Type":3380,"Level":1}`), "not strictly increasing"},
		{"level high", bp(11, `{"Type":45746,"Level":6}`), "level 6 out of range"},
		{"level negative", bp(8, `{"Type":3402,"Level":-1}`), "level -1 out of range"},
		{"skill id", bp(1, `{"Type":0,"Level":1}`), "skill id 0"},
	} {
		_, err := loadJSON(t, packWith(c.bp, ``))
		require.ErrorContains(t, err, c.err, c.name)
		require.ErrorContains(t, err, "blueprint 100", c.name)
	}
	// The bounds are accepted, on any activity.
	d, err := loadJSON(t, packWith(bp(11, `{"Type":3380,"Level":0},{"Type":3388,"Level":5}`), ``))
	require.NoError(t, err)
	require.True(t, d.hasReqSkills())
	require.Equal(t, []ReqSkill{{Type: 3380, Level: 0}, {Type: 3388, Level: 5}}, d.reqSkills(100, ActReaction))
	// An empty list is no ReqSkills.
	d, err = loadJSON(t, packWith(bp(1, ``), ``))
	require.NoError(t, err)
	require.False(t, d.hasReqSkills())
}
