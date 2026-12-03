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
//	manufacturing  one job of 10 runs: 10 x 240,000 s = 2,400,000 s
//	               x 0.96 (TE 4, -1 % per level) x 0.68 (Industry 5 -4 % per
//	               level = 0.80, Advanced Industry 5 = 0.85) = 1,566,720 s.
//
// The chain is copy -> invention -> manufacturing, so the makespan is
// 55,080 + 979,965 + 1,566,720 = 2,601,765 s.
//
// The plan text's 1,201,437 s differs by 1,201,437 s from this for two reasons.
// (a) The plan's copy figure of 64,800 s omitted the 0.85 Advanced Industry
// factor; the right value is 55,080 s. (b) Manufacturing is not a sketch: after
// T24 (per-copy run caps) the invented copies carry 1 run each, so manufacturing
// becomes 10 jobs of 1 run, 16 jobs in all, and the expected makespan is
// 55,080 + 979,965 + 156,672 = 1,191,717 s. Today's single 10-run job is a known
// gap until T24; this test must change then.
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
	require.Len(t, r.Jobs, 7) // 3 copies, 3 inventions, 1 manufacturing: all else bought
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
	require.Len(t, by[1], 1)
	m := by[1][0]
	require.Equal(t, int32(12005), m.TypeID)
	require.Equal(t, int64(10), m.Runs)
	require.Equal(t, int64(1_566_720), m.Seconds)

	const makespan = 55_080 + 979_965 + 1_566_720
	require.Equal(t, int64(2_601_765), int64(makespan))
	require.Equal(t, int64(55_080+979_965), m.Start)
	require.Equal(t, int64(makespan), m.End)
	require.Equal(t, int64(makespan), r.Makespan)
	// The path ends at the manufacturing job and runs back through the last
	// invention job (the consumer's Through) to the copy that feeds it.
	require.Equal(t, []string{by[5][2].ID, by[8][2].ID, m.ID}, r.CriticalPath)
	require.Equal(t, int64(3), r.SlotPeak[industry.SlotScience])
	require.Equal(t, int64(1), r.SlotPeak[industry.SlotManufacturing])
	// The copies end as the inventions start, so science has no step at 55,080.
	require.Equal(t, []industry.SlotPoint{{Time: 0, Running: 3}, {Time: 55_080 + 979_965, Running: 0}},
		r.SlotLoad[industry.SlotScience])
	require.Equal(t, []industry.SlotPoint{{Time: 55_080 + 979_965, Running: 1}, {Time: makespan, Running: 0}},
		r.SlotLoad[industry.SlotManufacturing])
}
