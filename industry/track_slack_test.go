package industry

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// slackDiamond is A -> {B, C} -> D: A (type 10) feeds B (300 s) and C
// (100 s), both feed D (50 s). Planned from scratch, A-B-D is critical and C
// has 200 s of slack.
func slackDiamond() []PlanJob {
	return []PlanJob{
		{ID: "10:1:1", TypeID: 10, Activity: 1, Seconds: 100, Needs: []Need{},
			Inputs: []PlanQty{{TypeID: 1, Quantity: 5}}},
		{ID: "20:1:1", TypeID: 20, Activity: 1, Seconds: 300, Needs: []Need{{Node: "10:1", Through: 0}},
			Inputs: []PlanQty{{TypeID: 10, Quantity: 1}}},
		{ID: "30:1:1", TypeID: 30, Activity: 1, Seconds: 100, Needs: []Need{{Node: "10:1", Through: 0}},
			Inputs: []PlanQty{{TypeID: 10, Quantity: 1}}},
		{ID: "40:1:1", TypeID: 40, Activity: 1, Seconds: 50,
			Needs:  []Need{{Node: "20:1", Through: 0}, {Node: "30:1", Through: 0}},
			Inputs: []PlanQty{{TypeID: 20, Quantity: 1}, {TypeID: 30, Quantity: 1}}},
	}
}

func slackStates(jobs []PlanJob, set map[string]TrackJobState) []TrackJobState {
	out := make([]TrackJobState, len(jobs))
	for i, j := range jobs {
		s := set[j.ID]
		s.ID = j.ID
		if s.State == "" {
			s.State = "planned"
		}
		out[i] = s
	}
	return out
}

// TestTrackSlackDiamondPlanned: nothing started; the schedule is the basis
// schedule and the slack is the backward pass over Needs.
func TestTrackSlackDiamondPlanned(t *testing.T) {
	jobs := slackDiamond()
	sch, slack, crit, _ := trackSchedule(jobs, slackStates(jobs, nil), nil, 1_000_000, nil, nil)
	require.Equal(t, TrackSchedule{Makespan: 450, CriticalPath: []string{"10:1:1", "20:1:1", "40:1:1"}, FinishUnknownBy: []string{}}, sch)
	require.Equal(t, map[string]int64{"10:1:1": 0, "20:1:1": 0, "30:1:1": 200, "40:1:1": 0}, slack)
	require.Equal(t, map[string]bool{"10:1:1": true, "20:1:1": true, "40:1:1": true}, crit)
}

// TestTrackSlackRunningShortensBranch: A is delivered and B runs with 50.5 s
// left (rounded up to 51); C is now the long branch, B has 49 s of slack.
// The running job starts now, whatever its producers.
func TestTrackSlackRunningShortensBranch(t *testing.T) {
	jobs := slackDiamond()
	const now = 1_000_000
	states := slackStates(jobs, map[string]TrackJobState{
		"10:1:1": {State: "delivered"},
		"20:1:1": {State: "running", EndAt: now + 50_500},
	})
	sch, slack, crit, _ := trackSchedule(jobs, states, nil, now, nil, nil)
	require.Equal(t, TrackSchedule{Makespan: 150, CriticalPath: []string{"10:1:1", "30:1:1", "40:1:1"}, FinishUnknownBy: []string{}}, sch)
	require.Equal(t, map[string]int64{"10:1:1": 0, "20:1:1": 49, "30:1:1": 0, "40:1:1": 0}, slack)
	require.Equal(t, map[string]bool{"10:1:1": true, "30:1:1": true, "40:1:1": true}, crit)
	// The basis jobs are not touched.
	require.Equal(t, slackDiamond(), jobs)
}

// TestTrackSlackRemaining covers B's remaining duration (C and D take 150 s
// after the delivered A): a running job past its end or with no end and a
// ready and a delivered job take 0 s; a running job's remainder is rounded up
// to the second; any other state, a cancelled job (it restarts) and a blocked
// one included, takes Seconds after its producers.
func TestTrackSlackRemaining(t *testing.T) {
	jobs := slackDiamond()
	const now = 5_000
	for _, tc := range []struct {
		name     string
		b        TrackJobState
		makespan int64
	}{
		{"past end", TrackJobState{State: "running", EndAt: now - 1}, 150},
		{"no end", TrackJobState{State: "running"}, 150},
		{"one ms", TrackJobState{State: "running", EndAt: now + 1}, 150},
		{"one s and one ms", TrackJobState{State: "running", EndAt: now + 120_001}, 171},
		{"exact second", TrackJobState{State: "running", EndAt: now + 250_000}, 300},
		{"ready", TrackJobState{State: "ready", EndAt: now + 999_000}, 150},
		{"delivered", TrackJobState{State: "delivered"}, 150},
		{"cancelled", TrackJobState{State: "cancelled"}, 350},
		{"blocked", TrackJobState{State: "blocked"}, 350},
	} {
		t.Run(tc.name, func(t *testing.T) {
			states := slackStates(jobs, map[string]TrackJobState{"10:1:1": {State: "delivered"}, "20:1:1": tc.b})
			sch, _, _, _ := trackSchedule(jobs, states, nil, now, nil, nil)
			require.Equal(t, tc.makespan, sch.Makespan)
		})
	}
}

// TestTrackSlackCancelledRestarts: a cancelled job is scheduled like an open
// one (full Seconds, after its producers), because it must restart; the
// makespan is the all-planned one and the long branch stays critical.
func TestTrackSlackCancelledRestarts(t *testing.T) {
	jobs := slackDiamond()
	states := slackStates(jobs, map[string]TrackJobState{"20:1:1": {State: "cancelled"}})
	sch, slack, crit, start := trackSchedule(jobs, states, nil, 1_000_000, nil, nil)
	require.EqualValues(t, 450, sch.Makespan)
	require.Equal(t, []string{"10:1:1", "20:1:1", "40:1:1"}, sch.CriticalPath)
	require.Equal(t, map[string]int64{"10:1:1": 0, "20:1:1": 0, "30:1:1": 200, "40:1:1": 0}, slack)
	require.True(t, crit["20:1:1"])
	require.EqualValues(t, 100, start["20:1:1"])
}

// TestTrackScheduleFinishUnknown: blocked and cancelled jobs are listed in
// job order; with none the list is [] on the wire, never null.
func TestTrackScheduleFinishUnknown(t *testing.T) {
	jobs := slackDiamond()
	states := slackStates(jobs, map[string]TrackJobState{
		"10:1:1": {State: "cancelled"}, "20:1:1": {State: "blocked"}, "30:1:1": {State: "running"}})
	sch, _, _, start := trackSchedule(jobs, states, nil, 1_000_000, nil, nil)
	require.Equal(t, []string{"10:1:1", "20:1:1"}, sch.FinishUnknownBy)
	// The cancelled producer restarts (100 s); its blocked consumer runs its
	// 300 s after it, then D (50 s): 450.
	require.EqualValues(t, 100, start["20:1:1"])
	require.EqualValues(t, 450, sch.Makespan)

	sch, _, _, _ = trackSchedule(jobs, slackStates(jobs, nil), nil, 1_000_000, nil, nil)
	require.NotNil(t, sch.FinishUnknownBy)
	require.Empty(t, sch.FinishUnknownBy)
	b, err := json.Marshal(sch)
	require.NoError(t, err)
	require.Contains(t, string(b), `"finishUnknownBy":[]`)
}

// TestTrackSlackCarriedWIP: carried units of type 10 that a running row
// makes for another 500 s hold back every open job that takes type 10, and
// the makespan is at least their time (as Plan's wipReady).
func TestTrackSlackCarriedWIP(t *testing.T) {
	jobs := slackDiamond()
	states := slackStates(jobs, map[string]TrackJobState{"10:1:1": {State: "delivered"}})
	sch, slack, _, _ := trackSchedule(jobs, states, map[int32]int64{10: 500}, 0, nil, nil)
	require.Equal(t, TrackSchedule{Makespan: 850, CriticalPath: []string{"20:1:1", "40:1:1"}, FinishUnknownBy: []string{}}, sch)
	require.Equal(t, int64(200), slack["30:1:1"])

	// Units of a type no open job takes only floor the makespan.
	sch, slack, crit, _ := trackSchedule(jobs, states, map[int32]int64{99: 1_000}, 0, nil, nil)
	require.Equal(t, int64(1_000), sch.Makespan)
	require.Equal(t, int64(650), slack["20:1:1"])
	require.Empty(t, crit)

	// A started job does not wait for carried units.
	states[1].State, states[1].EndAt = "running", 10_000
	sch, _, _, _ = trackSchedule(jobs, states, map[int32]int64{10: 500}, 0, nil, nil)
	require.Equal(t, int64(650), sch.Makespan) // C 500..600, D 600..650
}

// TestTrackSlackPrefixNeed: a Need waits for the first Through+1 jobs of the
// node, so a consumer of both jobs of node 10:1 waits for the open first job
// even when the second, the one its Need names, is ready. The first job is
// then critical with no slack, and the makespan counts it (100 + 300).
func TestTrackSlackPrefixNeed(t *testing.T) {
	jobs := []PlanJob{
		{ID: "10:1:1", TypeID: 10, Activity: 1, Seconds: 100, Inputs: []PlanQty{{TypeID: 1, Quantity: 5}}},
		{ID: "10:1:2", TypeID: 10, Activity: 1, Seconds: 100, Inputs: []PlanQty{{TypeID: 1, Quantity: 5}}},
		{ID: "20:1:1", TypeID: 20, Activity: 1, Seconds: 300, Needs: []Need{{Node: "10:1", Through: 1}},
			Inputs: []PlanQty{{TypeID: 10, Quantity: 2}}},
	}
	states := slackStates(jobs, map[string]TrackJobState{"10:1:2": {State: "ready"}})
	sch, slack, crit, start := trackSchedule(jobs, states, nil, 0, nil, nil)
	require.Equal(t, TrackSchedule{Makespan: 400, CriticalPath: []string{"10:1:1", "20:1:1"}, FinishUnknownBy: []string{}}, sch)
	require.Equal(t, map[string]int64{"10:1:1": 0, "10:1:2": 100, "20:1:1": 0}, slack)
	require.Equal(t, map[string]bool{"10:1:1": true, "20:1:1": true}, crit)
	require.Equal(t, int64(100), start["20:1:1"])
	// The basis jobs keep their single Need.
	require.Equal(t, []Need{{Node: "10:1", Through: 1}}, jobs[2].Needs)

	// A Need runSchedule cannot resolve (past the node's jobs, negative, or
	// an unknown node) is still ignored, as runSchedule does.
	for _, nd := range []Need{{Node: "10:1", Through: 2}, {Node: "10:1", Through: 5}, {Node: "10:1", Through: -1}, {Node: "99:1"}} {
		jobs[2].Needs = []Need{nd}
		sch, _, _, _ = trackSchedule(jobs, states, nil, 0, nil, nil)
		require.Equal(t, int64(300), sch.Makespan, nd)
	}
}

// TestTrackSlackMatchesPlan: at zero progress (no rows, no facts) Track's
// live schedule is Plan's: the same start of every job, the same makespan
// and the same critical path, over targets x splits x ME x free stock (144
// cases). Plan and Track share one schedule rule.
func TestTrackSlackMatchesPlan(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	targets := []struct {
		name string
		tg   []TargetInput
	}{
		{"single", []TargetInput{{TypeID: 1001, Quantity: 37}}},
		{"buildAlsoIn", []TargetInput{{TypeID: 1001, Quantity: 37}, {TypeID: 1002, Quantity: 15}}},
		{"keepAndBuild", []TargetInput{{TypeID: 1001, Quantity: 37}, {TypeID: 1002, Quantity: 15}, {TypeID: 1002, Quantity: 10, Goal: GoalKeep}}},
		{"twoTargets", []TargetInput{{TypeID: 1001, Quantity: 20}, {TypeID: 1001, Quantity: 17}}},
		{"keepOnlyIn", []TargetInput{{TypeID: 1001, Quantity: 37}, {TypeID: 1002, Quantity: 15, Goal: GoalKeep}}},
		{"build1002x2", []TargetInput{{TypeID: 1001, Quantity: 23}, {TypeID: 1002, Quantity: 7}, {TypeID: 1002, Quantity: 8}}},
	}
	splits := []struct {
		name string
		sp   SplitPolicy
	}{
		{"mpl", SplitPolicy{MaxProductionLimit: true}}, {"jobs2", SplitPolicy{Jobs: 2}},
		{"jobs3", SplitPolicy{Jobs: 3}}, {"maxRuns7", SplitPolicy{MaxRuns: 7}},
	}
	cases := 0
	for _, tc := range targets {
		for _, sc := range splits {
			for _, me := range []int64{0, 4, 10} {
				for _, free := range []int64{0, 20} {
					name := fmt.Sprintf("%s/%s/me%d/free%d", tc.name, sc.name, me, free)
					in := c1Input(1)
					in.Targets = append([]TargetInput(nil), tc.tg...)
					in.Split, in.ME = sc.sp, me
					st := stockAt(placeA, 3001, 1500)
					if free > 0 {
						st[placeA][1002] = free
					}
					r, base := revisionOf(t, d, in, Snapshots{Stock: st})
					base.Revision.CreatedAt = 1000
					got, err := Track(d, c1Track(base, r.Jobs, nil, 0, 0, nil))
					require.NoError(t, err, name)
					require.Equal(t, r.Makespan, got.Schedule.Makespan, name)
					require.Equal(t, r.CriticalPath, got.Schedule.CriticalPath, name)

					sch, _, _, start := trackSchedule(r.Jobs, slackStates(r.Jobs, nil), nil, 0, nil, nil)
					require.Equal(t, r.Makespan, sch.Makespan, name)
					for _, j := range r.Jobs {
						require.Equal(t, j.Start, start[j.ID], "%s %s", name, j.ID)
					}
					cases++
				}
			}
		}
	}
	require.Equal(t, 144, cases)
}

// TestTrackSlackEmpty: no jobs give an empty schedule with a non-nil path.
func TestTrackSlackEmpty(t *testing.T) {
	sch, slack, crit, _ := trackSchedule(nil, nil, nil, 0, nil, nil)
	require.Equal(t, TrackSchedule{CriticalPath: []string{}, FinishUnknownBy: []string{}}, sch)
	require.Empty(t, slack)
	require.Empty(t, crit)
}

// TestTrackSlackCarriedReady: the overlay of a carried key gives its
// seconds to go, rounded up; a key cancelled or delivered (by a fact or its
// row) gives nothing, and of two keys of one type the later counts, in
// either order.
func TestTrackSlackCarriedReady(t *testing.T) {
	end := func(v int64) *int64 { return &v }
	c := netCtx{
		in: &TrackInput{Now: 10_000},
		links: map[string]trackLink{
			"10:1:1": {ESIJobID: 1}, "10:1:2": {ESIJobID: 2}, "20:1:1": {ESIJobID: 3}, "30:1:1": {ESIJobID: 4},
			"60:1:1": {ESIJobID: 6}, "60:1:2": {ESIJobID: 7}, "70:1:1": {ESIJobID: 8}, "80:1:1": {ESIJobID: 9},
		},
		rows: map[int64]*TrackJob{
			1: {JobID: 1, Status: "active", EndAt: end(15_001)},
			2: {JobID: 2, Status: "active", EndAt: end(40_000)},
			3: {JobID: 3, Status: "cancelled", EndAt: end(90_000)},
			4: {JobID: 4, Status: "active", EndAt: end(90_000)},
			6: {JobID: 6, Status: "active", EndAt: end(20_001)},
			7: {JobID: 7, Status: "active", EndAt: end(12_000)},
			8: {JobID: 8, Status: "delivered", EndAt: end(90_000)},
			9: {JobID: 9, Status: "reverted", EndAt: end(90_000)},
		},
		facts: foldedFacts{Jobs: map[string]factMark{
			"30:1:1": {State: "delivered"}, "10:1:2": {State: "running"}, "60:1:2": {}, "80:1:1": {},
			"90:1:1": {State: "cancelled"},
		}},
	}
	carried := []carriedLive{
		{Key: "10:1:1", TypeID: 10, Units: 1, ReadyAt: 15_001},
		{Key: "10:1:2", TypeID: 10, Units: 1, ReadyAt: 40_000},
		{Key: "20:1:1", TypeID: 20, Units: 1, ReadyAt: 90_000},
		{Key: "30:1:1", TypeID: 30, Units: 1, ReadyAt: 90_000},
		{Key: "50:1:1", TypeID: 50, Units: 1, ReadyAt: 5_000},
		{Key: "60:1:1", TypeID: 60, Units: 1, ReadyAt: 20_001},
		{Key: "60:1:2", TypeID: 60, Units: 1, ReadyAt: 12_000},
		{Key: "70:1:1", TypeID: 70, Units: 1, ReadyAt: 90_000},
		{Key: "80:1:1", TypeID: 80, Units: 1, ReadyAt: 90_000},
		{Key: "90:1:1", TypeID: 90, Units: 1, ReadyAt: 90_000},
	}
	require.Equal(t, map[int32]int64{10: 30, 50: 0, 60: 11}, c.carriedReady(carried))
}

// TestTrackSlackRunningIgnoresProducers: a running job holds its inputs, so
// it does not wait for a producer that is still open (here a blocked A).
func TestTrackSlackRunningIgnoresProducers(t *testing.T) {
	jobs := slackDiamond()
	const now = 0
	states := slackStates(jobs, map[string]TrackJobState{
		"10:1:1": {State: "blocked"},
		"20:1:1": {State: "running", EndAt: 50_500},
	})
	sch, slack, _, _ := trackSchedule(jobs, states, nil, now, nil, nil)
	// A 0..100, C 100..200, D 200..250; B 0..51 needs nothing.
	require.Equal(t, TrackSchedule{Makespan: 250, CriticalPath: []string{"10:1:1", "30:1:1", "40:1:1"}, FinishUnknownBy: []string{"10:1:1"}}, sch)
	require.Equal(t, int64(149), slack["20:1:1"])
}

// TestTrackSlackNodeSkipped: a job cancelled by a node-level skip is not
// restarted (action replan), so it takes 0 s with no Needs, is not critical,
// and is still listed in FinishUnknownBy: the makespan is a lower bound. Its
// consumers stay blocked and take their Seconds.
func TestTrackSlackNodeSkipped(t *testing.T) {
	jobs := slackDiamond()
	states := slackStates(jobs, map[string]TrackJobState{"10:1:1": {State: "cancelled"}})
	sch, slack, crit, start := trackSchedule(jobs, states, nil, 1_000_000, []bool{true, false, false, false}, nil)
	require.EqualValues(t, 350, sch.Makespan)
	require.Equal(t, []string{"20:1:1", "40:1:1"}, sch.CriticalPath)
	require.Equal(t, []string{"10:1:1"}, sch.FinishUnknownBy)
	require.Equal(t, map[string]bool{"20:1:1": true, "40:1:1": true}, crit)
	require.EqualValues(t, 0, start["20:1:1"])
	require.Equal(t, map[string]int64{"10:1:1": 0, "20:1:1": 0, "30:1:1": 200, "40:1:1": 0}, slack)

	// A job-level cancel (skipped false) is still a restart.
	sch, _, _, _ = trackSchedule(jobs, states, nil, 1_000_000, []bool{false, false, false, false}, nil)
	require.EqualValues(t, 450, sch.Makespan)
}

// TestTrackSlackNodeSkippedFlows: the skipped flag comes from a real
// node-level step_skipped fact through foldFacts and jobStates; a job-level
// skip of the same job gives no flag and the job restarts.
func TestTrackSlackNodeSkippedFlows(t *testing.T) {
	jobs := slackDiamond()
	run := func(f TrackFact) (jobStateOut, TrackSchedule) {
		folded := foldFacts([]TrackFact{f}, nil, jobs, nil, nil, nil)
		out := jobStates(jobs, nil, folded, nil, 1_000_000)
		sch, _, _, _ := trackSchedule(jobs, out.States, nil, 1_000_000, out.Skipped, nil)
		return out, sch
	}
	out, sch := run(TrackFact{ID: "s", At: 1, Kind: "step_skipped", NodeKey: "10:1"})
	require.Equal(t, []bool{true, false, false, false}, out.Skipped)
	require.Equal(t, "cancelled", out.States[0].State)
	require.Equal(t, "producer_skipped", out.States[1].Reason)
	require.EqualValues(t, 350, sch.Makespan)
	require.Equal(t, []string{"10:1:1", "20:1:1", "30:1:1", "40:1:1"}, sch.FinishUnknownBy)

	out, sch = run(TrackFact{ID: "s", At: 1, Kind: "step_skipped", JobKey: "10:1:1"})
	require.Equal(t, []bool{false, false, false, false}, out.Skipped)
	require.EqualValues(t, 450, sch.Makespan)
}

// TestTrackNodeSkippedSchedule (E7 review 2): Track passes the node-skip
// flags to trackSchedule. A node-level step_skipped on mini.json's only node
// cancels its 11 jobs with action replan; each takes 0 s, so the makespan is
// 0, the critical path is empty, no job is critical or has slack, and every
// job is listed in FinishUnknownBy. Without the flags the jobs restart:
// makespan 24000 and 1001:1:1 critical. A job-level skip keeps restart.
func TestTrackNodeSkippedSchedule(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Facts = []TrackFact{{ID: "s", At: 4_000, Kind: "step_skipped", NodeKey: "1001:1"}}
	r, err := Track(d, in)
	require.NoError(t, err)
	ids := make([]string, 11)
	for i := range ids {
		ids[i] = fmt.Sprintf("1001:1:%d", i+1)
	}
	require.EqualValues(t, 0, r.Schedule.Makespan)
	require.Equal(t, []string{}, r.Schedule.CriticalPath)
	require.Equal(t, ids, r.Schedule.FinishUnknownBy)
	require.Len(t, r.Jobs, len(ids))
	for i, s := range r.Jobs {
		require.Equal(t, ids[i], s.ID)
		require.Equal(t, "cancelled", s.State, s.ID)
		require.Equal(t, "replan", s.Action, s.ID)
		require.False(t, s.Critical, s.ID)
		require.EqualValues(t, 0, s.Slack, s.ID)
	}

	in.Facts = []TrackFact{{ID: "s", At: 4_000, Kind: "step_skipped", JobKey: "1001:1:1"}}
	r, err = Track(d, in)
	require.NoError(t, err)
	require.Equal(t, "cancelled", r.Jobs[0].State)
	require.Equal(t, "restart", r.Jobs[0].Action, "a job-level skip restarts")
}
