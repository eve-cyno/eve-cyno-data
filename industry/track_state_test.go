package industry

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

// The state tests run on a synthetic list: sA is a manufacturing job of node
// 1001:1, sPI a PI job (facility "", activity 0) and the chain p1, p2 -> c ->
// g a producer node 3001:1 with two jobs, a consumer that needs the first one
// only, and a consumer of the consumer.
const stateNow = int64(10_000)

func sjob(id string, typ int32, act int8, fac string, needs ...Need) PlanJob {
	j := mjob(id, typ, act, 1, 1, fac)
	j.Needs = needs
	return j
}

var (
	sA  = sjob("1001:1:1", 1001, 1, "manufacturing")
	sPI = sjob("2401:0:1", 2401, 0, "")
	sP1 = sjob("3001:1:1", 3001, 1, "manufacturing")
	sP2 = sjob("3001:1:2", 3001, 1, "manufacturing")
	sC  = sjob("3101:1:1", 3101, 1, "manufacturing", Need{Node: "3001:1", Through: 0})
	sG  = sjob("3201:1:1", 3201, 1, "manufacturing", Need{Node: "3101:1", Through: 0})
)

// srow is a live row of the given status; endAt 0 leaves EndAt nil.
func srow(id int64, status string, endAt int64) TrackJob {
	r := TrackJob{JobID: id, Activity: 1, Status: status, Holder: "character"}
	if endAt != 0 {
		r.EndAt = &endAt
	}
	return r
}

func runStates(jobs []PlanJob, links map[string]trackLink, f foldedFacts, rows ...TrackJob) jobStateOut {
	return jobStates(jobs, links, f, rows, stateNow)
}

func linkedState(id, state string, esi int64, by string) TrackJobState {
	return TrackJobState{ID: id, State: state, ESIJobID: esi, LinkedBy: by}
}

// One linked job per ESI status, first match wins (plan 3.3 rows 1-4).
func TestTrackStatesLinkedRow(t *testing.T) {
	seen := func(esi int64) []TrackRecord {
		return []TrackRecord{{Kind: "delivered_seen", JobKey: sA.ID, ESIJobID: esi, At: stateNow}}
	}
	withEnd := func(s TrackJobState, end int64) TrackJobState { s.EndAt = end; return s }
	paused := linkedState(sA.ID, "running", 9, "match")
	paused.Paused = true
	cancelled := linkedState(sA.ID, "cancelled", 9, "match")
	cancelled.Action = "restart"
	cases := []struct {
		name    string
		row     TrackJob
		marks   map[string]factMark
		want    TrackJobState
		records []TrackRecord
	}{
		{"active", srow(9, "active", stateNow+1), nil, withEnd(linkedState(sA.ID, "running", 9, "match"), stateNow+1), nil},
		{"active, no endAt", srow(9, "active", 0), nil, linkedState(sA.ID, "running", 9, "match"), nil},
		{"active, endAt now", srow(9, "active", stateNow), nil, withEnd(linkedState(sA.ID, "ready", 9, "match"), stateNow), nil},
		{"active, endAt past", srow(9, "active", stateNow-1), nil, withEnd(linkedState(sA.ID, "ready", 9, "match"), stateNow-1), nil},
		{"paused", srow(9, "paused", 0), nil, paused, nil},
		{"paused, endAt past", srow(9, "paused", stateNow-1), nil, withEnd(paused, stateNow-1), nil},
		{"ready", srow(9, "ready", stateNow+5), nil, withEnd(linkedState(sA.ID, "ready", 9, "match"), stateNow+5), nil},
		{"delivered, no fact", srow(9, "delivered", 0), nil, linkedState(sA.ID, "delivered", 9, "match"), seen(9)},
		{"delivered, fact", srow(9, "delivered", 0), map[string]factMark{sA.ID: {State: "delivered", At: 5}},
			linkedState(sA.ID, "delivered", 9, "match"), nil},
		{"cancelled", srow(9, "cancelled", 0), nil, cancelled, nil},
		{"reverted", srow(9, "reverted", 0), nil, cancelled, nil},
		{"unknown status reads running", srow(9, "weird", 0), nil, linkedState(sA.ID, "running", 9, "match"), nil},
		{"a cancelled row beats a delivered fact", srow(9, "cancelled", 0),
			map[string]factMark{sA.ID: {State: "delivered", At: 5}}, cancelled, nil},
		{"a skip beats a delivered row", srow(9, "delivered", 0),
			map[string]factMark{sA.ID: {State: "cancelled", At: 5}}, cancelled, nil},
		{"a delivered fact beats a ready row", srow(9, "ready", 0),
			map[string]factMark{sA.ID: {State: "delivered", At: 5}}, linkedState(sA.ID, "delivered", 9, "match"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runStates([]PlanJob{sA}, map[string]trackLink{sA.ID: byMatch(9)}, folded(nil, nil, c.marks), c.row)
			require.Equal(t, []TrackJobState{c.want}, got.States)
			require.Equal(t, c.records, got.Records)
			require.Empty(t, got.Warnings)
		})
	}

	// A fact link carries linkedBy fact.
	got := runStates([]PlanJob{sA}, map[string]trackLink{sA.ID: byFact(9)}, noFacts(), srow(9, "active", 0))
	require.Equal(t, []TrackJobState{linkedState(sA.ID, "running", 9, "fact")}, got.States)
}

// A fact link whose row is gone stays running and warns linked_job_missing;
// a delivered_seen fact keeps it delivered after the row left ESI (retention).
func TestTrackStatesLinkWithoutRow(t *testing.T) {
	links := map[string]trackLink{sA.ID: byFact(77)}
	got := runStates([]PlanJob{sA}, links, noFacts(), srow(78, "active", 0))
	require.Equal(t, []TrackJobState{linkedState(sA.ID, "running", 77, "fact")}, got.States)
	require.Empty(t, got.Records)
	require.Equal(t, []PlanWarning{{Code: "linked_job_missing", TypeID: 1001, JobID: sA.ID, Detail: "job 77",
		Severity: SeverityWarn}}, got.Warnings)
	require.Equal(t, SeverityWarn, warningSeverity["linked_job_missing"])

	got = runStates([]PlanJob{sA}, links, folded(nil, nil, map[string]factMark{sA.ID: {State: "delivered", At: 5}}))
	require.Equal(t, []TrackJobState{linkedState(sA.ID, "delivered", 77, "fact")}, got.States)
	require.Empty(t, got.Records)
	require.Empty(t, got.Warnings)

	got = runStates([]PlanJob{sA}, links, folded(nil, nil, map[string]factMark{sA.ID: {State: "cancelled", At: 5}}))
	want := linkedState(sA.ID, "cancelled", 77, "fact")
	want.Action = "restart"
	require.Equal(t, []TrackJobState{want}, got.States)
	require.Empty(t, got.Warnings, "a cancelled job does not miss its row")
}

// The facts decide an unlinked job: a PI job is delivered by
// step_done_manual only, a skipped job is cancelled, an open job is left
// undecided for the netting (T7).
func TestTrackStatesFacts(t *testing.T) {
	jobs := []PlanJob{sA, sPI}
	got := runStates(jobs, nil, noFacts())
	require.Equal(t, []TrackJobState{{ID: sA.ID}, {ID: sPI.ID}}, got.States, "open jobs wait for the netting")

	got = runStates(jobs, nil, folded(nil, nil, map[string]factMark{sPI.ID: {State: "delivered", At: 5}}))
	require.Equal(t, []TrackJobState{{ID: sA.ID}, {ID: sPI.ID, State: "delivered"}}, got.States)
	require.Empty(t, got.Records, "a delivered fact asks for no record")

	got = runStates(jobs, nil, folded(nil, nil, map[string]factMark{sA.ID: {State: "cancelled", At: 5, Node: true}}))
	require.Equal(t, []TrackJobState{{ID: sA.ID, State: "cancelled", Action: "replan"}, {ID: sPI.ID}}, got.States,
		"a node skip replans")

	got = runStates(jobs, nil, folded(nil, nil, map[string]factMark{sA.ID: {State: "cancelled", At: 5}}))
	require.Equal(t, []TrackJobState{{ID: sA.ID, State: "cancelled", Action: "restart"}, {ID: sPI.ID}}, got.States,
		"a job-level skip restarts")
}

// A job behind a cancelled producer job in its Needs prefix is blocked:
// producer_cancelled (restart) for a cancelled job, producer_skipped
// (replan) for a job of a skipped node; it carries on through blocked jobs.
func TestTrackStatesProducerBlocked(t *testing.T) {
	jobs := []PlanJob{sG, sC, sP1, sP2}
	cancel := func(node bool, keys ...string) foldedFacts {
		m := map[string]factMark{}
		for _, k := range keys {
			m[k] = factMark{State: "cancelled", At: 5, Node: node}
		}
		return folded(nil, nil, m)
	}
	blocked := func(id, reason, action string) TrackJobState {
		return TrackJobState{ID: id, State: "blocked", Reason: reason, Action: action}
	}
	cancelled := func(id string) TrackJobState { return TrackJobState{ID: id, State: "cancelled", Action: "restart"} }
	skipped := func(id string) TrackJobState { return TrackJobState{ID: id, State: "cancelled", Action: "replan"} }

	got := runStates(jobs, nil, cancel(false, sP2.ID))
	require.Equal(t, []TrackJobState{{ID: sG.ID}, {ID: sC.ID}, {ID: sP1.ID}, cancelled(sP2.ID)}, got.States,
		"a cancelled job past the prefix blocks nothing")

	got = runStates(jobs, nil, cancel(false, sP1.ID))
	require.Equal(t, []TrackJobState{blocked(sG.ID, "producer_cancelled", "restart"),
		blocked(sC.ID, "producer_cancelled", "restart"), cancelled(sP1.ID), {ID: sP2.ID}}, got.States)

	got = runStates(jobs, nil, cancel(true, sP1.ID, sP2.ID))
	require.Equal(t, []TrackJobState{blocked(sG.ID, "producer_skipped", "replan"),
		blocked(sC.ID, "producer_skipped", "replan"), skipped(sP1.ID), skipped(sP2.ID)}, got.States)

	// A skip upstream wins over a cancel: a restart cannot bring a skipped
	// node back.
	c2 := sjob("3101:1:1", 3101, 1, "manufacturing", Need{Node: "3001:1", Through: 0}, Need{Node: "1001:1", Through: 0})
	f := cancel(false, sA.ID)
	f.Jobs[sP1.ID] = factMark{State: "cancelled", At: 5, Node: true}
	got = runStates([]PlanJob{sA, c2, sP1}, nil, f)
	require.Equal(t, blocked(c2.ID, "producer_skipped", "replan"), got.States[1])

	// A linked or decided consumer is never blocked.
	got = runStates(jobs, map[string]trackLink{sC.ID: byFact(9)}, cancel(false, sP1.ID), srow(9, "active", 0))
	require.Equal(t, []TrackJobState{{ID: sG.ID}, linkedState(sC.ID, "running", 9, "fact"), cancelled(sP1.ID), {ID: sP2.ID}},
		got.States)
	f = cancel(false, sP1.ID)
	f.Jobs[sC.ID] = factMark{State: "delivered", At: 6}
	got = runStates(jobs, nil, f)
	require.Equal(t, []TrackJobState{{ID: sG.ID}, {ID: sC.ID, State: "delivered"}, cancelled(sP1.ID), {ID: sP2.ID}},
		got.States)

	// A cancelled linked row blocks like a skip fact does.
	got = runStates(jobs, map[string]trackLink{sP1.ID: byMatch(9)}, noFacts(), srow(9, "reverted", 0))
	require.Equal(t, blocked(sC.ID, "producer_cancelled", "restart"), got.States[1])

	// A need the list does not carry (no such node, or past its jobs) blocks
	// nothing.
	odd := sjob("3101:1:1", 3101, 1, "manufacturing", Need{Node: "9999:1", Through: 0}, Need{Node: "3001:1", Through: 5})
	got = runStates([]PlanJob{odd, sP1}, nil, cancel(false, sP1.ID))
	require.Equal(t, TrackJobState{ID: odd.ID}, got.States[0])
}

// The states and the records follow the job order and nothing else.
func TestTrackStatesDeterministic(t *testing.T) {
	jobs := []PlanJob{sA, sG, sC, sP1, sP2, sPI}
	links := map[string]trackLink{sA.ID: byMatch(9), sP2.ID: byFact(10), sPI.ID: byFact(11)}
	rows := []TrackJob{srow(9, "delivered", 0), srow(10, "delivered", 0), srow(12, "active", 0)}
	f := folded(nil, nil, map[string]factMark{sP1.ID: {State: "cancelled", At: 5}})
	want := runStates(jobs, links, f, rows...)
	require.Len(t, want.Records, 2)
	require.Len(t, want.Warnings, 1)
	rng := rand.New(rand.NewPCG(5, 6))
	for range 20 {
		rs := append([]TrackJob(nil), rows...)
		rng.Shuffle(len(rs), func(i, k int) { rs[i], rs[k] = rs[k], rs[i] })
		require.Equal(t, want, runStates(jobs, links, f, rs...))
	}
}
