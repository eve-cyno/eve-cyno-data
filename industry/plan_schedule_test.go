package industry

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// sj makes a job for the pure schedule tests: id "<type>:<act>:<ordinal>".
func sj(typ int32, act int8, ord int, secs int64, needs ...Need) PlanJob {
	return PlanJob{
		ID:     itoa(int64(typ)) + ":" + itoa(int64(act)) + ":" + itoa(int64(ord)),
		TypeID: typ, Activity: act, Seconds: secs, Needs: needs,
	}
}

func itoa(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func idsOf(jobs []PlanJob, idx []int) []string {
	out := []string{}
	for _, i := range idx {
		out = append(out, jobs[i].ID)
	}
	return out
}

// No needs: every job starts at 0, ends at its seconds, the longest is the
// makespan and the critical path.
func TestScheduleNoNeeds(t *testing.T) {
	jobs := []PlanJob{sj(10, 1, 1, 100), sj(11, 1, 1, 250), sj(12, 1, 1, 40)}
	s := runSchedule(jobs)
	require.Equal(t, []int64{0, 0, 0}, s.start)
	require.Equal(t, []int64{100, 250, 40}, s.end)
	require.Equal(t, int64(250), s.makespan)
	require.Equal(t, []string{"11:1:1"}, idsOf(jobs, s.critical))
	require.Empty(t, s.overflow)
}

// No jobs: makespan 0, no critical path.
func TestScheduleEmpty(t *testing.T) {
	s := runSchedule(nil)
	require.Zero(t, s.makespan)
	require.Empty(t, s.critical)
}

// A job starts at the MAX of the producer ends, not the min and not the sum,
// and the producer with the later end is on the critical path.
func TestScheduleNeedsMaxOverProducers(t *testing.T) {
	jobs := []PlanJob{
		sj(20, 1, 1, 100),
		sj(21, 1, 1, 300),
		sj(22, 1, 1, 200),
		sj(30, 1, 1, 50, Need{"20:1", 0}, Need{"21:1", 0}, Need{"22:1", 0}),
	}
	s := runSchedule(jobs)
	require.Equal(t, int64(300), s.start[3])
	require.Equal(t, int64(350), s.end[3])
	require.Equal(t, int64(350), s.makespan)
	require.Equal(t, []string{"21:1:1", "30:1:1"}, idsOf(jobs, s.critical))
}

// Through picks the producer job: the end of that job, not of the node's last.
// Producer node 40 has two jobs of 100 s and 700 s; the consumer waits for
// job index 0 only, so it starts at 100.
func TestScheduleThroughIndex(t *testing.T) {
	jobs := []PlanJob{
		sj(40, 1, 1, 100),
		sj(40, 1, 2, 700),
		sj(41, 1, 1, 10, Need{"40:1", 0}),
		sj(42, 1, 1, 10, Need{"40:1", 1}),
	}
	s := runSchedule(jobs)
	require.Equal(t, int64(100), s.start[2])
	require.Equal(t, int64(700), s.start[3])
	require.Equal(t, int64(710), s.makespan)
	require.Equal(t, []string{"40:1:2", "42:1:1"}, idsOf(jobs, s.critical))
}

// A consumer of an invention node waits for its last job (through = the last
// index), whatever the earlier invention jobs took.
func TestScheduleInventionThroughLastJob(t *testing.T) {
	jobs := []PlanJob{
		sj(50, 8, 1, 900), sj(50, 8, 2, 900), sj(50, 8, 3, 1000),
		sj(51, 1, 1, 10, Need{"50:8", 2}),
	}
	s := runSchedule(jobs)
	require.Equal(t, int64(1000), s.start[3])
	require.Equal(t, []string{"50:8:3", "51:1:1"}, idsOf(jobs, s.critical))
}

// A chain of three, listed consumer first: the order of the job list does not
// matter, only the needs.
func TestScheduleChainOfThree(t *testing.T) {
	jobs := []PlanJob{
		sj(70, 1, 1, 7, Need{"60:1", 0}),
		sj(60, 1, 1, 5, Need{"61:11", 0}),
		sj(61, 11, 1, 3),
	}
	s := runSchedule(jobs)
	require.Equal(t, []int64{8, 3, 0}, s.start)
	require.Equal(t, []int64{15, 8, 3}, s.end)
	require.Equal(t, int64(15), s.makespan)
	require.Equal(t, []string{"61:11:1", "60:1:1", "70:1:1"}, idsOf(jobs, s.critical))
}

// Ties go to the lowest job key, compared as numbers: type 9 before type 10
// (the string "10:1:1" sorts before "9:1:1"), then activity, then ordinal.
func TestScheduleTieBreakDeterministic(t *testing.T) {
	jobs := []PlanJob{sj(10, 1, 1, 100), sj(9, 1, 1, 100), sj(9, 1, 2, 100)}
	s := runSchedule(jobs)
	require.Equal(t, []string{"9:1:1"}, idsOf(jobs, s.critical))
	rev := []PlanJob{jobs[2], jobs[1], jobs[0]}
	require.Equal(t, []string{"9:1:1"}, idsOf(rev, runSchedule(rev).critical))
	// same type: the lower activity, then the lower ordinal
	jobs = []PlanJob{sj(5, 11, 1, 100), sj(5, 1, 12, 100), sj(5, 1, 2, 100)}
	require.Equal(t, []string{"5:1:2"}, idsOf(jobs, runSchedule(jobs).critical))
	// a tie between binding predecessors of the same end
	jobs = []PlanJob{
		sj(80, 1, 1, 100), sj(79, 1, 1, 100),
		sj(90, 1, 1, 5, Need{"80:1", 0}, Need{"79:1", 0}),
	}
	require.Equal(t, []string{"79:1:1", "90:1:1"}, idsOf(jobs, runSchedule(jobs).critical))
}

// start + seconds past int64 saturates the end and is reported; the pass does
// not panic or wrap.
func TestScheduleOverflowSaturates(t *testing.T) {
	jobs := []PlanJob{
		sj(1, 1, 1, math.MaxInt64-5),
		sj(2, 1, 1, 100, Need{"1:1", 0}),
	}
	s := runSchedule(jobs)
	require.Equal(t, []int{1}, s.overflow)
	require.Equal(t, int64(math.MaxInt64), s.end[1])
	require.Equal(t, int64(math.MaxInt64-5), s.start[1])
	require.Equal(t, int64(math.MaxInt64), s.makespan)
	// exactly MaxInt64 fits
	jobs = []PlanJob{sj(1, 1, 1, math.MaxInt64-5), sj(2, 1, 1, 5, Need{"1:1", 0})}
	s = runSchedule(jobs)
	require.Empty(t, s.overflow)
	require.Equal(t, int64(math.MaxInt64), s.end[1])
}

// A need the plan does not carry (unknown node, through past the jobs) is
// ignored.
func TestScheduleStrayNeedIgnored(t *testing.T) {
	jobs := []PlanJob{sj(1, 1, 1, 10), sj(2, 1, 1, 10, Need{"9:9", 0}, Need{"1:1", 5}, Need{"1:1", -1})}
	s := runSchedule(jobs)
	require.Equal(t, int64(0), s.start[1])
}

// A job of zero seconds holds no slot; steps at one instant merge.
func TestSlotLoadMergeAtEqualTimes(t *testing.T) {
	jobs := []PlanJob{
		sj(1, 1, 1, 10),                // 0..10
		sj(2, 1, 1, 5, Need{"1:1", 0}), // 10..15: starts as 1 ends, load stays 1
		sj(3, 1, 1, 0, Need{"1:1", 0}), // zero length, no slot
		sj(4, 11, 1, 20),               // reactions 0..20
		sj(5, 0, 1, 99),                // planetary schematic: no family
		sj(6, 8, 1, 4), sj(7, 5, 1, 4), // science: two jobs 0..4
	}
	s := runSchedule(jobs)
	load, peak := slotLoadOf(jobs, s)
	require.Equal(t, map[string][]SlotPoint{
		SlotManufacturing: {{0, 1}, {15, 0}},
		SlotReactions:     {{0, 1}, {20, 0}},
		SlotScience:       {{0, 2}, {4, 0}},
	}, load)
	require.Equal(t, map[string]int64{SlotManufacturing: 1, SlotReactions: 1, SlotScience: 2}, peak)
}

// The peak is the maximum of the steps, not the last or the first.
func TestSlotLoadPeakIsMax(t *testing.T) {
	jobs := []PlanJob{
		sj(1, 1, 1, 100), sj(2, 1, 1, 10), sj(3, 1, 1, 10), sj(4, 1, 1, 10, Need{"2:1", 0}),
	}
	s := runSchedule(jobs)
	load, peak := slotLoadOf(jobs, s)
	require.Equal(t, []SlotPoint{{0, 3}, {10, 2}, {20, 1}, {100, 0}}, load[SlotManufacturing])
	require.Equal(t, int64(3), peak[SlotManufacturing])
}

// The slot families of the activities.
func TestSlotFamilyOfActivity(t *testing.T) {
	want := map[int8]string{0: "", 1: SlotManufacturing, 3: SlotScience, 4: SlotScience, 5: SlotScience,
		8: SlotScience, 9: SlotReactions, 11: SlotReactions, 2: "", 7: ""}
	for a, f := range want {
		require.Equal(t, f, slotFamily(a), a)
	}
}

// --- plan level on the mini pack ---

func TestSlotLoadSteps(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 81})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	// 81 runs at the blueprint's limit of 40: jobs of 40, 40 and 1 runs;
	// 600 s per run on an NPC station.
	js := jobsOf(r, 1001)
	require.Len(t, js, 3)
	wantSecs := []int64{24_000, 24_000, 600}
	for i, j := range js {
		require.Equal(t, wantSecs[i], j.Seconds)
		require.Equal(t, int64(0), j.Start)
		require.Equal(t, wantSecs[i], j.End)
	}
	require.Equal(t, map[string][]SlotPoint{SlotManufacturing: {{0, 3}, {600, 2}, {24_000, 0}}}, r.SlotLoad)
	require.Equal(t, map[string]int64{SlotManufacturing: 3}, r.SlotPeak)
	require.Equal(t, int64(24_000), r.Makespan)
	require.Equal(t, []string{"1001:1:1"}, r.CriticalPath) // tie of two: the lower ordinal
}

// Unequal jobs give a staircase: 2 jobs of 40 runs and one of 1 run.
func TestSlotLoadStaircase(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 81})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	in.ME = 0
	d2 := patchedPack(t, func(tree map[string]any) { blueprintOf(tree, 2001)["MaxRuns"] = 40.0 })
	_ = d
	r, err := Plan(d2, in, Snapshots{})
	require.NoError(t, err)
	// ceil(81/40) = 3 jobs, balanced 27 each: same as above. Make them unequal
	// with two targets instead: 1001 x 40 (one job, 24,000 s) beside 1002 x 1
	// (one job, 600 s).
	in = miniInput(Target{1001, 40}, Target{1002, 1})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	r, err = Plan(d2, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, []SlotPoint{{0, 2}, {600, 1}, {24_000, 0}}, r.SlotLoad[SlotManufacturing])
	require.Equal(t, int64(2), r.SlotPeak[SlotManufacturing])
	require.Equal(t, int64(24_000), r.Makespan)
	require.Equal(t, []string{"1001:1:1"}, r.CriticalPath)
}

// A chain of three through the planner: reaction 1101 (10,800 s) feeds 1001
// (600 s, 100 units of 1101), which feeds 1002 (600 s).
func TestScheduleChainPlan(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		activityOf(blueprintOf(tree, 2001), 1)["Mats"] = []any{map[string]any{"Type": 1101.0, "N": 100.0}}
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001.0, "N": 1.0})
	})
	r, err := Plan(d, miniInput(Target{1002, 1}), Snapshots{})
	require.NoError(t, err)
	byID := map[string]PlanJob{}
	for _, j := range r.Jobs {
		byID[j.ID] = j
	}
	require.Equal(t, int64(10_800), byID["1101:11:1"].End)
	require.Equal(t, int64(10_800), byID["1001:1:1"].Start)
	require.Equal(t, int64(11_400), byID["1001:1:1"].End)
	require.Equal(t, int64(11_400), byID["1002:1:1"].Start)
	require.Equal(t, int64(12_000), r.Makespan)
	require.Equal(t, []string{"1101:11:1", "1001:1:1", "1002:1:1"}, r.CriticalPath)
	require.Equal(t, map[string][]SlotPoint{
		SlotReactions:     {{0, 1}, {10_800, 0}},
		SlotManufacturing: {{10_800, 1}, {12_000, 0}},
	}, r.SlotLoad)
}

// slots_short is an info warning when the peak load tops the snapshot's slots,
// never when it only meets them; it does not set Incomplete.
func TestSlotsShortInfo(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 81})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	slots := func(m int64) Snapshots {
		return Snapshots{Slots: map[int64]SlotCount{1: {Manufacturing: m}}}
	}
	find := func(r *PlanResult) []PlanWarning {
		var out []PlanWarning
		for _, w := range r.Warnings {
			if w.Code == "slots_short" {
				out = append(out, w)
			}
		}
		return out
	}
	r, err := Plan(d, in, slots(2)) // peak 3 > 2
	require.NoError(t, err)
	w := find(r)
	require.Len(t, w, 1)
	require.Equal(t, SeverityInfo, w[0].Severity)
	require.Equal(t, "manufacturing: peak 3 running jobs, 2 slots in the snapshot", w[0].Detail)
	require.False(t, r.Totals.Incomplete)
	r, err = Plan(d, in, slots(3)) // peak 3 meets 3
	require.NoError(t, err)
	require.Empty(t, find(r))
	r, err = Plan(d, in, Snapshots{}) // no snapshot, no warning
	require.NoError(t, err)
	require.Empty(t, find(r))
	// two characters add up
	r, err = Plan(d, in, Snapshots{Slots: map[int64]SlotCount{1: {Manufacturing: 1}, 2: {Manufacturing: 2}}})
	require.NoError(t, err)
	require.Empty(t, find(r))
	// a snapshot without the family counts it as zero
	r, err = Plan(d, in, Snapshots{Slots: map[int64]SlotCount{1: {Reactions: 5}}})
	require.NoError(t, err)
	require.Len(t, find(r), 1)
	// out of range
	_, err = Plan(d, in, slots(-1))
	require.ErrorIs(t, err, ErrBadInput)
	_, err = Plan(d, in, slots(maxSlotCount+1))
	require.ErrorIs(t, err, ErrBadInput)
}

// Overflow of a start + seconds sum is a blocking warning and Incomplete, not
// an error: a reaction of 2^62 s feeding a manufacturing job of 2^62 s ... sums
// past int64.
func TestScheduleOverflowBlocking(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		activityOf(blueprintOf(tree, 2001), 1)["Mats"] = []any{map[string]any{"Type": 1101.0, "N": 100.0}}
		activityOf(blueprintOf(tree, 2001), 1)["Time"] = 5e18
		activityOf(blueprintOf(tree, 2101), 11)["Time"] = 5e18
	})
	r, err := Plan(d, miniInput(Target{1001, 1}), Snapshots{})
	require.NoError(t, err)
	var got []PlanWarning
	for _, w := range r.Warnings {
		if w.Code == "int64_overflow" && w.JobID != "" {
			got = append(got, w)
		}
	}
	require.Len(t, got, 1)
	require.Equal(t, "1001:1:1", got[0].JobID)
	require.Equal(t, SeverityBlocking, got[0].Severity)
	require.True(t, r.Totals.Incomplete)
	require.Equal(t, int64(math.MaxInt64), r.Makespan)
}

// An old request (no slots) still plans, and the schedule fields are on the
// wire even for the smallest plan.
func TestScheduleFieldsOnTheWire(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	r, err := Plan(d, miniInput(Target{1001, 1}), Snapshots{})
	require.NoError(t, err)
	b, err := json.Marshal(r)
	require.NoError(t, err)
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(b, &m))
	for _, k := range []string{"makespan", "criticalPath", "slotLoad", "slotPeak"} {
		require.Contains(t, m, k)
	}
	require.JSONEq(t, `["1001:1:1"]`, string(m["criticalPath"]))
	require.JSONEq(t, `{"manufacturing":[{"time":0,"running":1},{"time":600,"running":0}]}`, string(m["slotLoad"]))
}

// --- the 30-day cap (M0 rule, kept) ---

func TestThirtyDayCapRegression(t *testing.T) {
	// 10,800 s per run: floor(2,592,000 / 10,800) = 240, plus one = 241.
	plain := TimeModifier{SkillsE4: []int64{10000}, StructureE4: 10000, SecurityE4: 10000}
	c, ok := ThirtyDayCap(10_800, plain)
	require.True(t, ok)
	require.Equal(t, int64(241), c)
	// 10,799 s per run: floor(2,592,000 / 10,799) = 240 still (240.02), 241.
	c, _ = ThirtyDayCap(10_799, plain)
	require.Equal(t, int64(241), c)
	// 10,801 s per run: 239.9 floors to 239, plus one = 240.
	c, _ = ThirtyDayCap(10_801, plain)
	require.Equal(t, int64(240), c)
	// The 1,987,776 s Avatar job in a Sotiyo: floor(2,592,000 / 1,987,776) = 1,
	// plus one = 2 runs fit the cap.
	sot := TimeModifier{TE: 20, SkillsE4: []int64{8000, 8500}, StructureE4: 7000, RigE4: -200000, SecurityE4: 21000}
	eq(t, JobSeconds(1, 9_000_000, sot), 1_987_776)
	c, ok = ThirtyDayCap(9_000_000, sot)
	require.True(t, ok)
	require.Equal(t, int64(2), c)

	// Through the planner: a blueprint of 10,800 s per run. 241 runs make one
	// job (2,602,800 s, the cap rule allows one run more than fits), 242 runs
	// make two.
	d := patchedPack(t, func(tree map[string]any) {
		bp := blueprintOf(tree, 2001)
		bp["MaxRuns"] = 1000.0
		activityOf(bp, 1)["Time"] = 10800.0
	})
	for _, c := range []struct {
		runs int64
		jobs int
	}{{241, 1}, {242, 2}} {
		in := miniInput(Target{1001, c.runs})
		in.Split = SplitPolicy{ThirtyDays: true}
		r, err := Plan(d, in, Snapshots{})
		require.NoError(t, err)
		js := jobsOf(r, 1001)
		require.Len(t, js, c.jobs, "%d runs", c.runs)
		if c.jobs == 1 {
			require.Equal(t, int64(241), js[0].Runs)
			require.Equal(t, int64(241*10_800), js[0].Seconds)
			require.Equal(t, int64(241*10_800), r.Makespan)
		} else {
			require.Equal(t, int64(241), js[0].Runs)
			require.Equal(t, int64(1), js[1].Runs)
		}
	}
}
