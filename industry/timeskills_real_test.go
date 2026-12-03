//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// The Tech II time term on the real pack. The Ishtar Blueprint (12006)
// requires Advanced Medium Ship Construction (3397), Gallente Starship
// Engineering (11450) and Mechanical Engineering (11452) for manufacturing,
// each with manufactureTimePerLevel -1 in the SDE (attribute 1982); its base
// time is 240000 s. At level 5 each: 240000 x 0.8 x 0.85 x 0.95^3 =
// 139923.6, rounded up once to 139924 (163200 without them). The Avatar
// Blueprint (11568) requires only Capital Ship Construction, which has no
// such attribute.
func TestRealTimeSkillsIshtar(t *testing.T) {
	d := realPack(t)
	require.Equal(t, []industry.TimeSkill{{Type: 3397, E4: -10000}, {Type: 11450, E4: -10000}, {Type: 11452, E4: -10000}},
		d.TimeSkills(12006))
	require.Empty(t, d.TimeSkills(11568))
	p, ok := d.Producer(12005)
	require.True(t, ok)
	require.Equal(t, int32(12006), p.BlueprintID)
	require.Equal(t, int64(240000), p.Time)

	s := industry.Skills{Industry: 5, AdvancedIndustry: 5}
	require.Equal(t, int64(163200), industry.JobSeconds(1, p.Time, d.FacilityTerms(12005, 1, industry.Facility{}, 0, 0, s).Time))
	s.Levels = map[int32]int64{3397: 5, 11450: 5, 11452: 5}
	tm := d.FacilityTerms(12005, 1, industry.Facility{}, 0, 0, s).Time
	require.Equal(t, []int64{8000, 8500, 9500, 9500, 9500}, tm.SkillsE4)
	require.Equal(t, int64(139924), industry.JobSeconds(1, p.Time, tm))
}
