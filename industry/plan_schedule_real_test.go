//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// Ishtar x10, no decryptor, Industry 5, Advanced Industry 5, Science 5, invention
// skills 5/5/5, an NPC station, every non-invention input bought. The numbers
// are derived by hand from the SDE base times and the skill rules, not read
// from the engine:
//
//	copy           3 jobs of 9 runs (27 invention attempts, copy limit 10).
//	               9 x 9,600 s base = 86,400 s x 0.85 (Advanced Industry 5, -3 %
//	               per level on copying) x 0.75 (Science 5, -5 % per level)
//	               = 55,080 s each, side by side: they all end at 55,080.
//	invention      9 runs x 128,100 s = 1,152,900 s x 0.85 (Advanced Industry 5)
//	               = 979,965 s each, 3 jobs side by side. Job i waits for copy
//	               job i; the manufacturing job waits for the LAST invention job.
//	manufacturing  10 jobs of 1 run (an invented copy carries 1 run, T24):
//	               240,000 s x 0.96 (TE 4, -1 % per level) x 0.68 (Industry 5
//	               -4 % per level = 0.80, Advanced Industry 5 = 0.85)
//	               = 156,672 s each, side by side.
//
// The chain is copy -> invention -> manufacturing, so the makespan is
// 55,080 + 979,965 + 156,672 = 1,191,717 s, over 16 jobs.
//
// The plan text's copy figure of 64,800 s omitted the 0.85 Advanced Industry
// factor; the right value is 55,080 s.
func TestScheduleIshtarCriticalPath(t *testing.T) {
	r, _ := ishtarInvention(t, func(in *industry.PlanInput) {
		in.DefaultPolicy = industry.PolicyBuy
		in.Skills.Industry = 5
		in.Skills.Science = 5
	})
	by := map[int8][]industry.PlanJob{}
	for _, j := range r.Jobs {
		by[j.Activity] = append(by[j.Activity], j)
	}
	require.Len(t, r.Jobs, 16) // 3 copies, 3 inventions, 10 manufacturing: all else bought
	require.Len(t, by[5], 3)
	for _, j := range by[5] {
		require.Equal(t, int64(9), j.Runs)
		require.Equal(t, int64(55_080), j.Seconds)
		require.Equal(t, int64(0), j.Start)
	}
	require.Len(t, by[8], 3)
	for _, j := range by[8] {
		require.Equal(t, int64(979_965), j.Seconds)
		require.Equal(t, int64(55_080), j.Start)
		require.Equal(t, int64(55_080+979_965), j.End)
	}
	require.Len(t, by[1], 10)
	const makespan = 55_080 + 979_965 + 156_672
	require.Equal(t, int64(1_191_717), int64(makespan))
	ids := map[string]bool{}
	for _, m := range by[1] {
		require.Equal(t, int32(12005), m.TypeID)
		require.Equal(t, int64(1), m.Runs)
		require.Equal(t, int64(156_672), m.Seconds)
		require.Equal(t, int64(55_080+979_965), m.Start)
		require.Equal(t, int64(makespan), m.End)
		ids[m.ID] = true
	}
	require.Equal(t, int64(makespan), r.Makespan)
	// The path ends at a manufacturing job and runs back through an
	// invention job of the consumer's prefix (all three end together, so the
	// tie goes to the lowest key, the first) to the copy that feeds it.
	require.Len(t, r.CriticalPath, 3)
	require.Equal(t, "971:5:1", by[5][0].ID)
	require.Equal(t, by[5][0].ID, r.CriticalPath[0])
	require.Equal(t, by[8][0].ID, r.CriticalPath[1])
	// All ten manufacturing jobs end together; the tie goes to the lowest job
	// key compared as numbers (ordinal 1, not "10" before "2").
	require.True(t, ids[r.CriticalPath[2]], r.CriticalPath[2])
	require.Equal(t, "12005:1:1", r.CriticalPath[2])
	require.Equal(t, int64(3), r.SlotPeak[industry.SlotScience])
	require.Equal(t, int64(10), r.SlotPeak[industry.SlotManufacturing])
	// The copies end as the inventions start, so science has no step at 55,080.
	require.Equal(t, []industry.SlotPoint{{Time: 0, Running: 3}, {Time: 55_080 + 979_965, Running: 0}},
		r.SlotLoad[industry.SlotScience])
	require.Equal(t, []industry.SlotPoint{{Time: 55_080 + 979_965, Running: 10}, {Time: makespan, Running: 0}},
		r.SlotLoad[industry.SlotManufacturing])
}
