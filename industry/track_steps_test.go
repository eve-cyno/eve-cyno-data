package industry

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// nextJob is a basis job for the next-steps tests: type t, ordinal ord,
// runs, seconds, at facility fac, taking ins.
func nextJob(t int32, ord string, runs, secs int64, fac string, ins ...PlanQty) PlanJob {
	return PlanJob{
		ID: strconv.Itoa(int(t)) + ":1:" + ord, TypeID: t, Activity: 1, BlueprintTypeID: t + 1000,
		Runs: runs, Seconds: secs, Facility: fac, Inputs: ins,
	}
}

// nextCtx is a netting context over jobs and states, with the manufacturing
// facility at place 7 and a second facility "far" at place 9.
func nextCtx(jobs []PlanJob, states []TrackJobState) *netCtx {
	return &netCtx{
		in: &TrackInput{Input: PlanInput{
			Manufacturing: Facility{PlaceID: 7},
			Facilities:    map[string]Facility{"far": {PlaceID: 9}},
		}},
		jobs: jobs, states: states,
		facts: foldedFacts{Steps: map[string]factMark{}, Jobs: map[string]factMark{}},
	}
}

func nextKinds(l []TrackNext) []string {
	out := make([]string, len(l))
	for i, n := range l {
		out[i] = n.Kind
	}
	return out
}

func nextIDs(l []TrackNext) [][]string {
	out := make([][]string, len(l))
	for i, n := range l {
		out[i] = n.JobIDs
	}
	return out
}

// TestTrackNextSections: the sections come in the order deliver, start,
// haul, buy, blocked, whatever the order of the jobs and steps.
func TestTrackNextSections(t *testing.T) {
	m := "manufacturing"
	jobs := []PlanJob{
		nextJob(1001, "1", 1, 60, m, PlanQty{3001, 5}),
		nextJob(1002, "1", 1, 60, m, PlanQty{3002, 5}),
		nextJob(1003, "1", 1, 60, m),
		nextJob(1004, "1", 1, 60, m),
	}
	states := []TrackJobState{
		{ID: jobs[0].ID, State: "blocked", Reason: reasonInputShort, Action: "buy"},
		{ID: jobs[1].ID, State: "planned"},
		{ID: jobs[2].ID, State: "materials_ready"},
		{ID: jobs[3].ID, State: "ready", ESIJobID: 44, EndAt: 9},
	}
	c := nextCtx(jobs, states)
	c.buy = []BuyItem{{TypeID: 3001, Quantity: 5}}
	c.haul = []HaulItem{{TypeID: 3002, From: 9, To: 7, Quantity: 5}}
	steps := c.trackSteps(nil)
	got := nextSteps(c, steps, map[string]int64{}, nil, 0)
	require.Equal(t, []string{"deliver", "start", "haul", "buy", "blocked"}, nextKinds(got))
	for _, n := range got {
		require.Equal(t, n.Kind == "blocked", n.Action == "buy" && n.Reason != "", n.Kind)
		if n.Kind != "blocked" {
			require.Equal(t, n.Kind, n.Action, "a step's action is its kind")
		}
	}
	require.Equal(t, []int64{44}, got[0].ESIJobIDs)
}

// TestTrackNextDeliver: ready jobs by end time, then by job key (ordinal 2
// before 10), each with its ESI job id; a job of another state is not
// delivered.
func TestTrackNextDeliver(t *testing.T) {
	m := "manufacturing"
	jobs := []PlanJob{
		nextJob(1001, "10", 1, 60, m), nextJob(1001, "2", 1, 60, m), nextJob(1000, "1", 1, 60, m),
		nextJob(999, "1", 1, 60, m),
	}
	states := []TrackJobState{
		{ID: jobs[0].ID, State: "ready", ESIJobID: 10, EndAt: 500, Slack: 3, Critical: true},
		{ID: jobs[1].ID, State: "ready", ESIJobID: 2, EndAt: 500},
		{ID: jobs[2].ID, State: "ready", ESIJobID: 1, EndAt: 600},
		{ID: jobs[3].ID, State: "running", ESIJobID: 9, EndAt: 100},
	}
	got := nextSteps(nextCtx(jobs, states), nil, nil, nil, 0)
	require.Equal(t, []TrackNext{
		{Kind: "deliver", Action: "deliver", JobIDs: []string{"1001:1:2"}, Node: "1001:1", TypeID: 1001, ESIJobIDs: []int64{2}},
		{Kind: "deliver", Action: "deliver", JobIDs: []string{"1001:1:10"}, Node: "1001:1", TypeID: 1001, ESIJobIDs: []int64{10}, Slack: 3, Critical: true},
		{Kind: "deliver", Action: "deliver", JobIDs: []string{"1000:1:1"}, Node: "1000:1", TypeID: 1000, ESIJobIDs: []int64{1}},
	}, got)
}

// TestTrackNextStart: materials_ready jobs, critical first, then by slack,
// then by job key; identical jobs (node, runs, facility, character) are one
// step at the first member's place, its job ids in job-key order.
func TestTrackNextStart(t *testing.T) {
	m := "manufacturing"
	fee := func(v int64) *PlanJobFee { return &PlanJobFee{Total: v} }
	jobs := []PlanJob{
		nextJob(1002, "1", 10, 600, m, PlanQty{3001, 50}), // X: slack 50
		nextJob(1002, "2", 10, 600, m, PlanQty{3001, 50}), // Y: critical, groups with X
		nextJob(1001, "1", 1, 60, m),                      // Z: slack 10
		nextJob(1003, "1", 1, 60, m),                      // W: slack 5
		nextJob(1002, "9", 7, 420, m),                     // U: slack 50, other runs
		nextJob(1002, "10", 7, 420, "far"),                // V: slack 50, other facility
		nextJob(1002, "3", 10, 600, m),                    // planned: not started
	}
	jobs[0].Fee, jobs[1].Fee = fee(120), fee(120)
	states := []TrackJobState{
		{ID: jobs[0].ID, State: "materials_ready", Slack: 50},
		{ID: jobs[1].ID, State: "materials_ready", Critical: true},
		{ID: jobs[2].ID, State: "materials_ready", Slack: 10},
		{ID: jobs[3].ID, State: "materials_ready", Slack: 5},
		{ID: jobs[4].ID, State: "materials_ready", Slack: 50},
		{ID: jobs[5].ID, State: "materials_ready", Slack: 50},
		{ID: jobs[6].ID, State: "planned"},
	}
	c := nextCtx(jobs, states)
	c.in.Input.AssignmentUnit = map[string]AssignmentUnit{
		"1002:1": {Member: "m1", CharacterID: 90},
		"1001:1": {Member: "m2"},
	}
	mat := map[string][]StockClaim{
		"1002:1:1": {{TypeID: 3001, Place: 7, Quantity: 30}, {TypeID: 3001, Place: 8, Quantity: 20}},
		"1002:1:2": {{TypeID: 3001, Place: 7, Quantity: 50}},
	}
	got := nextSteps(c, nil, nil, mat, 0)
	require.Equal(t, [][]string{
		{"1002:1:1", "1002:1:2"}, {"1003:1:1"}, {"1001:1:1"}, {"1002:1:9"}, {"1002:1:10"},
	}, nextIDs(got))
	require.Equal(t, TrackNext{
		Kind: "start", Action: "start", JobIDs: []string{"1002:1:1", "1002:1:2"}, Node: "1002:1", TypeID: 1002,
		Runs: 10, Seconds: 600, Fee: ptr64(120), Facility: m, CharacterID: 90, Member: "m1",
		MaterialsAt: []StockClaim{{TypeID: 3001, Place: 7, Quantity: 80}, {TypeID: 3001, Place: 8, Quantity: 20}},
		Critical:    true,
	}, got[0])
	require.Equal(t, "m2", got[2].Member)
	require.Zero(t, got[2].CharacterID)
	require.Nil(t, got[2].Fee)
	require.Equal(t, int64(5), got[1].Slack)
	require.Equal(t, "far", got[4].Facility)
	require.Equal(t, int64(7), got[3].Runs)
	require.Equal(t, int64(420), got[3].Seconds)
}

func ptr64(v int64) *int64 { return &v }

// TestTrackNextAssignment: the worker is looked up by the job's node key;
// a node with no entry gets none, and a stage name is not read (Q13: the
// engine has no stage names), nor a job key.
func TestTrackNextAssignment(t *testing.T) {
	m := "manufacturing"
	jobs := []PlanJob{nextJob(1002, "1", 10, 600, m), nextJob(1005, "1", 1, 60, m)}
	states := []TrackJobState{{ID: jobs[0].ID, State: "materials_ready"}, {ID: jobs[1].ID, State: "materials_ready"}}
	c := nextCtx(jobs, states)
	c.in.Input.AssignmentUnit = map[string]AssignmentUnit{
		"1002:1": {Member: "a", CharacterID: 1}, "manufacturing": {Member: "stage"}, "1005:1:1": {Member: "job"},
	}
	got := nextSteps(c, nil, nil, nil, 0)
	require.Len(t, got, 2)
	require.Equal(t, []string{"1002:1:1"}, got[0].JobIDs)
	require.Equal(t, "a", got[0].Member)
	require.Equal(t, int64(1), got[0].CharacterID)
	require.Empty(t, got[1].Member)
	require.Zero(t, got[1].CharacterID)
}

// TestTrackNextHaul: an open haul step whose to place feeds a job not yet
// started (planned, blocked, materials_ready), by that job's earliest start,
// then the step key. A done or skipped step, a step with no such consumer
// (another place, another type, a started consumer) is left out.
func TestTrackNextHaul(t *testing.T) {
	m := "manufacturing"
	jobs := []PlanJob{
		nextJob(1001, "1", 1, 60, m, PlanQty{3001, 5}, PlanQty{3002, 5}, PlanQty{3003, 1}),
		nextJob(1001, "2", 1, 60, m, PlanQty{3001, 5}, PlanQty{3004, 1}),
		nextJob(1002, "1", 1, 60, m, PlanQty{3005, 5}),
		nextJob(1003, "1", 1, 60, "far", PlanQty{3006, 5}),
	}
	states := []TrackJobState{
		{ID: jobs[0].ID, State: "planned", Slack: 40},
		{ID: jobs[1].ID, State: "blocked", Reason: reasonInputShort, Action: "buy", Slack: 7, Critical: true},
		{ID: jobs[2].ID, State: "running"},
		{ID: jobs[3].ID, State: "materials_ready"},
	}
	start := map[string]int64{"1001:1:1": 300, "1001:1:2": 100, "1002:1:1": 0, "1003:1:1": 0}
	c := nextCtx(jobs, states)
	c.haul = []HaulItem{
		{TypeID: 3002, From: 5, To: 7, Quantity: 4}, // feeds 1001:1:1 at 300
		{TypeID: 3001, From: 5, To: 7, Quantity: 2}, // feeds both: 100
		{TypeID: 3004, From: 5, To: 7, Quantity: 1}, // feeds 1001:1:2 at 100, key after 3001
		{TypeID: 3001, From: 5, To: 9, Quantity: 2}, // no consumer of 3001 at 9
		{TypeID: 3005, From: 5, To: 7, Quantity: 2}, // consumer running
		{TypeID: 3006, From: 5, To: 7, Quantity: 2}, // consumer at 9
		{TypeID: 3003, From: 5, To: 7, Quantity: 1}, // done
		{TypeID: 3003, From: 6, To: 7, Quantity: 1}, // skipped
		{TypeID: 3002, From: 5, To: 7, Quantity: 3}, // the same step: summed
		{TypeID: 3002, From: 6, To: 7, Quantity: 5}, // done 2 of 5: the remainder 3
	}
	c.facts.Steps[haulStepKey(3003, 5, 7)] = factMark{State: "done", Quantity: 1}
	c.facts.Steps[haulStepKey(3002, 6, 7)] = factMark{State: "done", Quantity: 2}
	c.facts.Steps[haulStepKey(3003, 6, 7)] = factMark{State: "skipped"}
	got := nextSteps(c, c.trackSteps(nil), start, nil, 0)
	var hauls []TrackNext
	for _, n := range got {
		if n.Kind == "haul" {
			hauls = append(hauls, n)
		}
	}
	require.Equal(t, []TrackNext{
		{Kind: "haul", Action: "haul", TypeID: 3001, Quantity: 2, From: 5, To: 7, Slack: 7, Critical: true},
		{Kind: "haul", Action: "haul", TypeID: 3004, Quantity: 1, From: 5, To: 7, Slack: 7, Critical: true},
		{Kind: "haul", Action: "haul", TypeID: 3002, Quantity: 7, From: 5, To: 7, Slack: 40},
		{Kind: "haul", Action: "haul", TypeID: 3002, Quantity: 3, From: 6, To: 7, Slack: 40},
	}, hauls)
}

// TestTrackNextBuy: an open buy step without a looks_done hint, by the
// earliest start of the jobs not yet started that take its type, then the
// type; a step no such job takes comes last, with the makespan as its slack
// (nothing waits on it). Done, skipped and looks_done steps are left out; a
// partly step stays, and a partial done step gives its remainder.
func TestTrackNextBuy(t *testing.T) {
	m := "manufacturing"
	jobs := []PlanJob{
		nextJob(1001, "1", 1, 60, m, PlanQty{3001, 5}, PlanQty{3002, 5}),
		nextJob(1002, "1", 1, 60, "far", PlanQty{3003, 5}, PlanQty{3002, 1}),
		nextJob(1003, "1", 1, 60, m, PlanQty{3009, 5}),
	}
	states := []TrackJobState{
		{ID: jobs[0].ID, State: "planned", Slack: 20},
		{ID: jobs[1].ID, State: "planned", Slack: 30},
		{ID: jobs[2].ID, State: "delivered"},
	}
	start := map[string]int64{"1001:1:1": 200, "1002:1:1": 100, "1003:1:1": 0}
	c := nextCtx(jobs, states)
	c.buy = []BuyItem{
		{TypeID: 3009, Quantity: 1}, // only a started consumer: last, by type
		{TypeID: 3001, Quantity: 5}, // 200
		{TypeID: 3002, Quantity: 6}, // 100 (the far job), partly
		{TypeID: 3003, Quantity: 5}, // 100, type after 3002
		{TypeID: 3005, Quantity: 5}, // looks done
		{TypeID: 3006, Quantity: 5}, // done 2 of 5: no consumer, the remainder 3
		{TypeID: 3010, Quantity: 4}, // done in full
		{TypeID: 3007, Quantity: 5}, // skipped
		{TypeID: 3008, Quantity: 5}, // no consumer: last, by type
	}
	c.facts.Steps[buyStepKey(3006)] = factMark{State: "done", Quantity: 2}
	c.facts.Steps[buyStepKey(3010)] = factMark{State: "done", Quantity: 4}
	c.facts.Steps[buyStepKey(3007)] = factMark{State: "skipped"}
	hints := map[string]string{buyStepKey(3005): "looks_done", buyStepKey(3002): "partly"}
	got := nextSteps(c, c.trackSteps(hints), start, nil, 900)
	require.Equal(t, []TrackNext{
		{Kind: "buy", Action: "buy", TypeID: 3002, Quantity: 6, Slack: 20},
		{Kind: "buy", Action: "buy", TypeID: 3003, Quantity: 5, Slack: 30},
		{Kind: "buy", Action: "buy", TypeID: 3001, Quantity: 5, Slack: 20},
		{Kind: "buy", Action: "buy", TypeID: 3006, Quantity: 3, Slack: 900},
		{Kind: "buy", Action: "buy", TypeID: 3008, Quantity: 5, Slack: 900},
		{Kind: "buy", Action: "buy", TypeID: 3009, Quantity: 1, Slack: 900},
	}, got)
}

// TestTrackNextBlocked: blocked jobs by slack, then by job key, each with
// its reason and action.
func TestTrackNextBlocked(t *testing.T) {
	m := "manufacturing"
	jobs := []PlanJob{nextJob(1001, "10", 1, 60, m), nextJob(1001, "2", 1, 60, m), nextJob(1000, "1", 1, 60, m)}
	states := []TrackJobState{
		{ID: jobs[0].ID, State: "blocked", Reason: reasonNodeBlocked, Action: "replan", Slack: 5},
		{ID: jobs[1].ID, State: "blocked", Reason: reasonNoBlueprint, Action: "buy_instead", Slack: 5},
		{ID: jobs[2].ID, State: "blocked", Reason: reasonProducerCancelled, Action: "restart", Slack: 9, Critical: true},
	}
	got := nextSteps(nextCtx(jobs, states), nil, nil, nil, 0)
	require.Equal(t, []TrackNext{
		{Kind: "blocked", JobIDs: []string{"1001:1:2"}, Node: "1001:1", TypeID: 1001, Reason: reasonNoBlueprint, Action: "buy_instead", Slack: 5},
		{Kind: "blocked", JobIDs: []string{"1001:1:10"}, Node: "1001:1", TypeID: 1001, Reason: reasonNodeBlocked, Action: "replan", Slack: 5},
		{Kind: "blocked", JobIDs: []string{"1000:1:1"}, Node: "1000:1", TypeID: 1000, Reason: reasonProducerCancelled, Action: "restart", Slack: 9, Critical: true},
	}, got)
}

// TestTrackNextStepsList: the buy steps then the haul steps, in list order
// with one step per key (quantities summed); the state is the fact mark
// (done, a partial done included, or skipped), else planned; the hint is a
// buy step's only.
func TestTrackNextStepsList(t *testing.T) {
	c := nextCtx(nil, nil)
	c.buy = []BuyItem{{TypeID: 3002, Quantity: 4}, {TypeID: 3001, Quantity: 5}, {TypeID: 3002, Quantity: 1}}
	c.haul = []HaulItem{{TypeID: 3001, From: 5, To: 7, Quantity: 3}, {TypeID: 3003, From: 5, To: 7, Quantity: 2}}
	c.facts.Steps[buyStepKey(3001)] = factMark{State: "done", Quantity: 2}
	c.facts.Steps[haulStepKey(3003, 5, 7)] = factMark{State: "skipped"}
	hints := map[string]string{buyStepKey(3002): "partly", haulStepKey(3001, 5, 7): "looks_done"}
	require.Equal(t, []TrackStep{
		{Kind: "buy", Step: "buy:3002", TypeID: 3002, Quantity: 5, State: "planned", Hint: "partly"},
		{Kind: "buy", Step: "buy:3001", TypeID: 3001, Quantity: 5, State: "done"},
		{Kind: "haul", Step: "haul:3001:5:7", TypeID: 3001, Quantity: 3, From: 5, To: 7, State: "planned"},
		{Kind: "haul", Step: "haul:3003:5:7", TypeID: 3003, Quantity: 2, From: 5, To: 7, State: "skipped"},
	}, c.trackSteps(hints))
	require.Equal(t, []TrackStep{}, nextCtx(nil, nil).trackSteps(nil))
	require.Equal(t, []TrackNext{}, nextSteps(nextCtx(nil, nil), nil, nil, nil, 0))
}

// TestTrackNextPoolDraws: take returns what it drew, by place: a job at a
// place takes there; a job with no place draws from 0, then the stock
// places in order, and the rest from 0.
func TestTrackNextPoolDraws(t *testing.T) {
	p := &netPool{stock: map[netPT]int64{{0, 3001}: 5, {100, 3001}: 10, {200, 3001}: 4}, places: []int64{100, 200}}
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 3}}, p.take(100, 3001, 3))
	require.Equal(t, []StockClaim{
		{TypeID: 3001, Place: 0, Quantity: 5}, {TypeID: 3001, Place: 100, Quantity: 7}, {TypeID: 3001, Place: 200, Quantity: 2},
	}, p.take(0, 3001, 14))
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 200, Quantity: 2}, {TypeID: 3001, Place: 0, Quantity: 3}}, p.take(0, 3001, 5))
	require.Empty(t, p.take(0, 3001, 0))
	require.Nil(t, p.take(100, 3001, 0))
	require.Zero(t, p.stock[netPT{100, 3001}])
}

// TestTrackNextMergeClaims: the claims summed by place and type, sorted by
// place then type.
func TestTrackNextMergeClaims(t *testing.T) {
	require.Equal(t, []StockClaim{
		{TypeID: 3002, Place: 0, Quantity: 1}, {TypeID: 3001, Place: 7, Quantity: 5}, {TypeID: 3002, Place: 7, Quantity: 2},
	}, mergeClaims([]StockClaim{
		{TypeID: 3002, Place: 7, Quantity: 2}, {TypeID: 3001, Place: 7, Quantity: 3}, {TypeID: 3002, Place: 0, Quantity: 1},
		{TypeID: 3001, Place: 7, Quantity: 2},
	}))
}

// TestTrackNextMaterialsAt: the netting keeps what each materials_ready job
// took, by place then type; a planned or blocked job has none.
func TestTrackNextMaterialsAt(t *testing.T) {
	m := "manufacturing"
	jobs := []PlanJob{
		nextJob(1001, "1", 1, 60, m, PlanQty{3002, 5}, PlanQty{3001, 5}),
		nextJob(1002, "1", 1, 60, m, PlanQty{3001, 50}),
	}
	c := nextCtx(jobs, []TrackJobState{{ID: jobs[0].ID}, {ID: jobs[1].ID}})
	c.in.Input.StockPlaces = []int64{7}
	c.in.Snapshots.Stock = map[int64]map[int32]int64{7: {3001: 20, 3002: 5}}
	out := netJobs(*c)
	require.Equal(t, "materials_ready", c.states[0].State)
	require.Equal(t, "blocked", c.states[1].State)
	require.Equal(t, map[string][]StockClaim{
		"1001:1:1": {{TypeID: 3001, Place: 7, Quantity: 5}, {TypeID: 3002, Place: 7, Quantity: 5}},
	}, out.MaterialsAt)
}

// TestTrackNextScheduleStarts: trackSchedule also gives each job's live
// start, in seconds from now.
func TestTrackNextScheduleStarts(t *testing.T) {
	jobs := slackDiamond()
	_, _, _, start := trackSchedule(jobs, slackStates(jobs, nil), nil, 0, nil, nil)
	require.Equal(t, map[string]int64{"10:1:1": 0, "20:1:1": 100, "30:1:1": 100, "40:1:1": 400}, start)
}
