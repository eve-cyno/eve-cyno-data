package industry

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// The basis list of the fold tests: two jobs of node 1001:1 at a facility
// (jobs ESI tracks), one manual job of 2001:1 (no facility), one buy step and
// one haul step.
var (
	foldJobs = []PlanJob{
		{ID: "1001:1:1", TypeID: 1001, Activity: 1, Facility: "manufacturing", Outputs: []PlanQty{{TypeID: 1001, Quantity: 40}}},
		{ID: "1001:1:2", TypeID: 1001, Activity: 1, Facility: "manufacturing", Outputs: []PlanQty{{TypeID: 1001, Quantity: 7}}},
		{ID: "2001:1:1", TypeID: 2001, Activity: 1, Outputs: []PlanQty{{TypeID: 2001, Quantity: 3}}},
	}
	foldBuy      = []BuyItem{{TypeID: 3001, Quantity: 100}}
	foldHaul     = []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 50}}
	foldHaulStep = fmt.Sprintf("haul:3001:%d:%d", placeB, placeA)
)

const (
	j1 = "1001:1:1"
	j2 = "1001:1:2"
	j3 = "2001:1:1"
)

func linked(id string, at int64, key string, esi int64) TrackFact {
	return TrackFact{ID: id, At: at, Kind: "job_linked", JobKey: key, ESIJobID: esi}
}

func corr(id string, at int64, ref string) TrackFact {
	return TrackFact{ID: id, At: at, Kind: "correction", Ref: ref}
}

// folded builds an expected fold; nil maps read as empty.
func folded(links map[string]int64, steps, jobs map[string]factMark, ignored ...int) foldedFacts {
	f := foldedFacts{Links: links, Steps: steps, Jobs: jobs, Ignored: ignored}
	if f.Links == nil {
		f.Links = map[string]int64{}
	}
	if f.Steps == nil {
		f.Steps = map[string]factMark{}
	}
	if f.Jobs == nil {
		f.Jobs = map[string]factMark{}
	}
	if f.Ignored == nil {
		f.Ignored = []int{}
	}
	f.Counted = []string{}
	return f
}

// counted sets an expected fold's Counted ids.
func counted(f foldedFacts, ids ...string) foldedFacts {
	f.Counted = ids
	return f
}

type foldCase struct {
	name  string
	facts []TrackFact
	want  foldedFacts
}

func runFold(t *testing.T, cases []foldCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := foldFacts(c.facts, nil, foldJobs, nil, foldBuy, foldHaul)
			require.Equal(t, c.want, got)
		})
	}
}

// Rule 1: the facts fold in (at, id) order, whatever the input order; the
// fact_ignored index counts in that order.
func TestTrackFactsRule1Order(t *testing.T) {
	runFold(t, []foldCase{
		{"later at wins over input order", []TrackFact{linked("b", 2, j1, 7), linked("a", 1, j1, 8)},
			folded(map[string]int64{j1: 7}, nil, nil)},
		{"same at: id order", []TrackFact{linked("x", 5, j1, 1), linked("w", 5, j1, 2)},
			folded(map[string]int64{j1: 1}, nil, nil)},
		{"ignored index in sorted order", []TrackFact{linked("b", 9, j1, 7), linked("a", 1, "9999:1:1", 8)},
			folded(map[string]int64{j1: 7}, nil, nil, 0)},
	})
}

// Rule 2: a correction voids the fact its ref names; a correction of a
// correction restores the original; a ref to no earlier fact (unknown, self,
// later, empty, or so a cycle) is fact_ignored.
func TestTrackFactsRule2Correction(t *testing.T) {
	runFold(t, []foldCase{
		{"voids a link", []TrackFact{linked("f1", 1, j1, 7), corr("c1", 2, "f1")},
			folded(nil, nil, nil)},
		{"correction of a correction", []TrackFact{linked("f1", 1, j1, 7), corr("c1", 2, "f1"), corr("c2", 3, "c1")},
			folded(map[string]int64{j1: 7}, nil, nil)},
		{"three deep", []TrackFact{linked("f1", 1, j1, 7), corr("c1", 2, "f1"), corr("c2", 3, "c1"), corr("c3", 4, "c2")},
			folded(nil, nil, nil)},
		{"voided move restores the older link", []TrackFact{linked("f1", 1, j1, 7), linked("f2", 2, j2, 7), corr("c1", 3, "f2")},
			folded(map[string]int64{j1: 7}, nil, nil)},
		{"unknown ref", []TrackFact{linked("f1", 1, j1, 7), corr("c1", 2, "nope")},
			folded(map[string]int64{j1: 7}, nil, nil, 1)},
		{"empty ref", []TrackFact{linked("f1", 1, j1, 7), corr("c1", 2, "")},
			folded(map[string]int64{j1: 7}, nil, nil, 1)},
		{"self ref", []TrackFact{linked("f1", 1, j1, 7), corr("c1", 2, "c1")},
			folded(map[string]int64{j1: 7}, nil, nil, 1)},
		{"ref to a later fact", []TrackFact{corr("c1", 1, "f1"), linked("f1", 2, j1, 7)},
			folded(map[string]int64{j1: 7}, nil, nil, 0)},
		{"cycle", []TrackFact{linked("f1", 1, j1, 7), corr("c1", 2, "c2"), corr("c2", 3, "c1")},
			folded(map[string]int64{j1: 7}, nil, nil, 1)},
		{"a voided fact is not checked", []TrackFact{linked("f1", 1, "9999:1:1", 7), corr("c1", 2, "f1")},
			folded(nil, nil, nil)},
		{"voids a step mark", []TrackFact{
			{ID: "s", At: 1, Kind: "step_skipped", Step: "buy:3001"}, corr("c1", 2, "s")},
			folded(nil, nil, nil)},
	})
}

// Rule 3: job_linked links; a later link of the same key replaces it; a link
// of an ESI job id linked to another key moves it.
func TestTrackFactsRule3Linked(t *testing.T) {
	runFold(t, []foldCase{
		{"links", []TrackFact{linked("f1", 1, j1, 7)}, folded(map[string]int64{j1: 7}, nil, nil)},
		{"replaces", []TrackFact{linked("f1", 1, j1, 7), linked("f2", 2, j1, 8)},
			folded(map[string]int64{j1: 8}, nil, nil)},
		{"replaced id is free", []TrackFact{linked("f1", 1, j1, 7), linked("f2", 2, j1, 8), linked("f3", 3, j2, 7)},
			folded(map[string]int64{j1: 8, j2: 7}, nil, nil)},
		{"moves", []TrackFact{linked("f1", 1, j1, 7), linked("f2", 2, j2, 7)},
			folded(map[string]int64{j2: 7}, nil, nil)},
		{"two links", []TrackFact{linked("f1", 1, j1, 7), linked("f2", 2, j2, 8)},
			folded(map[string]int64{j1: 7, j2: 8}, nil, nil)},
		{"no esi job id", []TrackFact{linked("f1", 1, j1, 0)}, folded(nil, nil, nil, 0)},
		{"no job key", []TrackFact{{ID: "f1", At: 1, Kind: "job_linked", ESIJobID: 7}}, folded(nil, nil, nil, 0)},
	})
}

// Rule 4: job_unlinked voids the link.
func TestTrackFactsRule4Unlinked(t *testing.T) {
	un := func(id string, at int64, key string) TrackFact {
		return TrackFact{ID: id, At: at, Kind: "job_unlinked", JobKey: key}
	}
	runFold(t, []foldCase{
		{"voids", []TrackFact{linked("f1", 1, j1, 7), un("u", 2, j1)}, folded(nil, nil, nil)},
		{"other key stays", []TrackFact{linked("f1", 1, j1, 7), linked("f2", 1, j2, 8), un("u", 2, j1)},
			folded(map[string]int64{j2: 8}, nil, nil)},
		{"relink after", []TrackFact{linked("f1", 1, j1, 7), un("u", 2, j1), linked("f3", 3, j1, 9)},
			folded(map[string]int64{j1: 9}, nil, nil)},
		{"no link is a no-op", []TrackFact{un("u", 2, j1)}, folded(nil, nil, nil)},
		{"no job key", []TrackFact{linked("f1", 1, j1, 7), {ID: "u", At: 2, Kind: "job_unlinked"}},
			folded(map[string]int64{j1: 7}, nil, nil, 1)},
	})
}

// Rule 5: step_done_manual with step marks the step done (the quantity
// given, else the step's), with jobKey a PI or manual job (no facility)
// delivered; on a job ESI tracks it is fact_ignored (delivered_seen, rule 7,
// covers a row ESI no longer lists).
func TestTrackFactsRule5DoneManual(t *testing.T) {
	done := func(id string, at int64, step, key string, q *int64) TrackFact {
		return TrackFact{ID: id, At: at, Kind: "step_done_manual", Step: step, JobKey: key, Quantity: q}
	}
	runFold(t, []foldCase{
		{"buy, full", []TrackFact{done("d", 4, "buy:3001", "", nil)},
			counted(folded(nil, map[string]factMark{"buy:3001": {State: "done", Quantity: 100, At: 4}}, nil), "d")},
		{"buy, partial", []TrackFact{done("d", 4, "buy:3001", "", ptr(int64(30)))},
			counted(folded(nil, map[string]factMark{"buy:3001": {State: "done", Quantity: 30, At: 4}}, nil), "d")},
		{"haul", []TrackFact{done("d", 4, foldHaulStep, "", nil)},
			counted(folded(nil, map[string]factMark{foldHaulStep: {State: "done", Quantity: 50, At: 4}}, nil), "d")},
		{"later fact wins", []TrackFact{done("d1", 4, "buy:3001", "", ptr(int64(30))), done("d2", 5, "buy:3001", "", ptr(int64(60)))},
			counted(folded(nil, map[string]factMark{"buy:3001": {State: "done", Quantity: 60, At: 5}}, nil), "d1", "d2")},
		{"manual job delivered", []TrackFact{done("d", 4, "", j3, nil)},
			folded(nil, nil, map[string]factMark{j3: {State: "delivered", At: 4}})},
		{"job at a facility", []TrackFact{done("d", 4, "", j1, nil)}, folded(nil, nil, nil, 0)},
		{"job at a facility, linked", []TrackFact{linked("f1", 1, j1, 7), done("d", 4, "", j1, nil)},
			folded(map[string]int64{j1: 7}, nil, nil, 1)},
		{"step and job key", []TrackFact{done("d", 4, "buy:3001", j3, nil)}, folded(nil, nil, nil, 0)},
		{"neither", []TrackFact{done("d", 4, "", "", nil)}, folded(nil, nil, nil, 0)},
	})
}

// Rule 6: step_skipped with step skips the step, with jobKey cancels the job,
// with only nodeKey cancels every job of the node.
func TestTrackFactsRule6Skipped(t *testing.T) {
	skip := func(id string, at int64, step, key, node string) TrackFact {
		return TrackFact{ID: id, At: at, Kind: "step_skipped", Step: step, JobKey: key, NodeKey: node}
	}
	cancelled := func(at int64) factMark { return factMark{State: "cancelled", At: at} }
	runFold(t, []foldCase{
		{"step", []TrackFact{skip("s", 3, foldHaulStep, "", "")},
			folded(nil, map[string]factMark{foldHaulStep: {State: "skipped", At: 3}}, nil)},
		{"job", []TrackFact{skip("s", 3, "", j2, "")},
			folded(nil, nil, map[string]factMark{j2: cancelled(3)})},
		{"node", []TrackFact{skip("s", 3, "", "", "1001:1")},
			folded(nil, nil, map[string]factMark{j1: {State: "cancelled", At: 3, Node: true}, j2: {State: "cancelled", At: 3, Node: true}})},
		{"job key wins over node key", []TrackFact{skip("s", 3, "", j2, "2001:1")},
			folded(nil, nil, map[string]factMark{j2: cancelled(3)})},
		{"node with no job", []TrackFact{skip("s", 3, "", "", "1001:11")}, folded(nil, nil, nil, 0)},
		{"bad node key", []TrackFact{skip("s", 3, "", "", "x")}, folded(nil, nil, nil, 0)},
		{"nothing named", []TrackFact{skip("s", 3, "", "", "")}, folded(nil, nil, nil, 0)},
		{"step and job key", []TrackFact{skip("s", 3, "buy:3001", j2, "")}, folded(nil, nil, nil, 0)},
		{"done then skipped", []TrackFact{
			{ID: "d", At: 1, Kind: "step_done_manual", Step: "buy:3001"}, skip("s", 3, "buy:3001", "", "")},
			folded(nil, map[string]factMark{"buy:3001": {State: "skipped", At: 3}}, nil)},
		{"skipped then done", []TrackFact{
			skip("s", 1, "buy:3001", "", ""), {ID: "d", At: 3, Kind: "step_done_manual", Step: "buy:3001"}},
			counted(folded(nil, map[string]factMark{"buy:3001": {State: "done", Quantity: 100, At: 3}}, nil), "d", "s")},
		{"a link stays on a cancelled job", []TrackFact{linked("f1", 1, j2, 7), skip("s", 3, "", j2, "")},
			folded(map[string]int64{j2: 7}, nil, map[string]factMark{j2: cancelled(3)})},
	})
}

// Rule 7: delivered_seen marks the job delivered at the fact's time.
func TestTrackFactsRule7DeliveredSeen(t *testing.T) {
	seen := func(id string, at int64, key string) TrackFact {
		return TrackFact{ID: id, At: at, Kind: "delivered_seen", JobKey: key}
	}
	runFold(t, []foldCase{
		{"delivered", []TrackFact{seen("d", 8, j1)},
			folded(nil, nil, map[string]factMark{j1: {State: "delivered", At: 8}})},
		{"after a cancel", []TrackFact{{ID: "s", At: 1, Kind: "step_skipped", JobKey: j1}, seen("d", 8, j1)},
			folded(nil, nil, map[string]factMark{j1: {State: "delivered", At: 8}})},
		{"no job key", []TrackFact{seen("d", 8, "")}, folded(nil, nil, nil, 0)},
	})
}

// Rule 8: a jobKey not in the basis list, or a step not in buyList or
// haulList, is fact_ignored, whatever the kind.
func TestTrackFactsRule8NotInList(t *testing.T) {
	const gone = "1001:1:3"
	runFold(t, []foldCase{
		{"linked", []TrackFact{linked("f", 1, gone, 7)}, folded(nil, nil, nil, 0)},
		{"unlinked", []TrackFact{{ID: "f", At: 1, Kind: "job_unlinked", JobKey: gone}}, folded(nil, nil, nil, 0)},
		{"done job", []TrackFact{{ID: "f", At: 1, Kind: "step_done_manual", JobKey: gone}}, folded(nil, nil, nil, 0)},
		{"skipped job", []TrackFact{{ID: "f", At: 1, Kind: "step_skipped", JobKey: gone}}, folded(nil, nil, nil, 0)},
		{"delivered_seen", []TrackFact{{ID: "f", At: 1, Kind: "delivered_seen", JobKey: gone}}, folded(nil, nil, nil, 0)},
		{"buy of another type", []TrackFact{{ID: "f", At: 1, Kind: "step_done_manual", Step: "buy:3002"}}, folded(nil, nil, nil, 0)},
		{"haul on another route", []TrackFact{{ID: "f", At: 1, Kind: "step_skipped", Step: fmt.Sprintf("haul:3001:%d:%d", placeA, placeB)}},
			folded(nil, nil, nil, 0)},
		{"step not canonical", []TrackFact{{ID: "f", At: 1, Kind: "step_done_manual", Step: "buy:03001"}}, folded(nil, nil, nil, 0)},
		{"others fold", []TrackFact{linked("f", 1, gone, 7), linked("g", 2, j1, 7)},
			folded(map[string]int64{j1: 7}, nil, nil, 0)},
	})
}

// foldFacts never writes to the caller's facts.
func TestTrackFactsInputUntouched(t *testing.T) {
	fs := []TrackFact{linked("b", 2, j1, 7), linked("a", 1, j2, 8)}
	foldFacts(fs, nil, foldJobs, nil, foldBuy, foldHaul)
	require.Equal(t, "b", fs[0].ID)
}

// Track raises one fact_ignored per ignored fact, its detail the index in the
// sorted list; nothing else of the fact reaches the warning.
func TestTrackFactsWarnings(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Facts = append(in.Facts,
		TrackFact{ID: "zz-secret", At: 1, Kind: "job_linked", JobKey: "1001:1:99", ESIJobID: 5},
		TrackFact{ID: "c", At: 9_000, Kind: "correction", Ref: "missing"},
	)
	r, err := Track(d, in)
	require.NoError(t, err)
	var got []PlanWarning
	for _, w := range r.Warnings {
		if w.Code == "fact_ignored" {
			got = append(got, w)
		}
	}
	require.Equal(t, []PlanWarning{
		{Code: "fact_ignored", Severity: SeverityWarn, Detail: "fact 0"},
		{Code: "fact_ignored", Severity: SeverityWarn, Detail: "fact 3"},
	}, got)
}

// A step_done_manual on a job at a facility (one ESI tracks, so the match
// decides it) is ignored and warned: the job is not delivered by it.
func TestTrackFactsDoneManualFacilityJob(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Facts = []TrackFact{{ID: "d", At: 2_000, Kind: "step_done_manual", JobKey: "1001:1:1"}}
	r, err := Track(d, in)
	require.NoError(t, err)
	require.Contains(t, r.Warnings, PlanWarning{Code: "fact_ignored", Severity: SeverityWarn, Detail: "fact 0"})
	for _, s := range r.Jobs {
		if s.ID == "1001:1:1" {
			require.NotEqual(t, "delivered", s.State)
		}
	}
}

// The linked WIP: a fact link feeds the drift plan (and, with no basis, the
// fallback basis plan) the linked job's product as done WIP; a cancelled job
// feeds nothing; a delivered one is in stock already.
func TestTrackFactsLinkedWIP(t *testing.T) {
	jobs := []PlanJob{
		{ID: j1, TypeID: 1001, Activity: 1, Outputs: []PlanQty{{TypeID: 1001, Quantity: 40}}},
		{ID: j2, TypeID: 1001, Activity: 1, Outputs: []PlanQty{{TypeID: 1001, Quantity: 7}}},
		{ID: j3, TypeID: 2001, Activity: 1, Outputs: []PlanQty{{TypeID: 2001, Quantity: 3}}},
	}
	f := folded(map[string]int64{j1: 7, j2: 8, j3: 9}, nil, map[string]factMark{
		j2: {State: "cancelled", At: 1}, j3: {State: "delivered", At: 2}})
	require.Equal(t, map[string]WIPEntry{
		j1: {Done: 40},
		j3: {Done: 3, Delivered: 3},
	}, linkedWIP(jobs, f))
	require.Nil(t, linkedWIP(jobs, folded(nil, nil, nil)))
}

// With a basis, the fact links reach the drift plan only: the basis plan is
// the same with or without them. With no basis, the linked job becomes WIP of
// the fallback plan.
func TestTrackFactsLinkedReachPlans(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Facts = []TrackFact{linked("f1", 2_000, "1001:1:1", 77)}
	noFacts := trackInput()
	noFacts.Facts = nil

	plan, info, err := trackPlans(d, in)
	require.NoError(t, err)
	plan0, info0, err := trackPlans(d, noFacts)
	require.NoError(t, err)
	require.Equal(t, plan0, plan, "the basis plan never reads the links")
	require.Contains(t, planJobIDs(info0.Live), "1001:1:1")
	require.NotContains(t, planJobIDs(info.Live), "1001:1:1", "the linked job is WIP of the drift plan")

	in.Revision.Basis = nil
	noFacts.Revision.Basis = nil
	plan, _, err = trackPlans(d, in)
	require.NoError(t, err)
	plan0, _, err = trackPlans(d, noFacts)
	require.NoError(t, err)
	require.Contains(t, planJobIDs(plan0), "1001:1:1")
	require.NotContains(t, planJobIDs(plan), "1001:1:1", "the linked job is WIP of the fallback plan")
	require.Equal(t, len(plan0.Jobs)-1, len(plan.Jobs))
}

func planJobIDs(r *PlanResult) []string {
	var out []string
	for _, j := range r.Jobs {
		out = append(out, j.ID)
	}
	return out
}

// Track is byte-equal under any order of its facts and its jobs.
func TestTrackFactsDeterministic(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	base := trackInput()
	base.Facts = []TrackFact{
		linked("f1", 2_000, "1001:1:1", 77),
		linked("f2", 2_000, "1001:1:2", 78),
		corr("f3", 2_500, "f2"),
		{ID: "f4", At: 3_000, Kind: "step_done_manual", Step: "buy:3001", Quantity: ptr(int64(10))},
		{ID: "f5", At: 3_000, Kind: "job_linked", JobKey: "1001:1:99", ESIJobID: 5},
		corr("f6", 3_500, "nope"),
		{ID: "f7", At: 4_000, Kind: "step_skipped", NodeKey: "1001:1"},
	}
	enc := func(in TrackInput) []byte {
		r, err := Track(d, in)
		require.NoError(t, err)
		b, err := json.Marshal(r)
		require.NoError(t, err)
		return b
	}
	want := enc(base)
	rng := rand.New(rand.NewPCG(7, 8))
	for range 20 {
		in := base
		in.Facts, in.Jobs = slices.Clone(base.Facts), slices.Clone(base.Jobs)
		rng.Shuffle(len(in.Facts), func(i, k int) { in.Facts[i], in.Facts[k] = in.Facts[k], in.Facts[i] })
		rng.Shuffle(len(in.Jobs), func(i, k int) { in.Jobs[i], in.Jobs[k] = in.Jobs[k], in.Jobs[i] })
		require.Equal(t, string(want), string(enc(in)))
	}
}

// E1 review 2: a listed (taken) fact is skipped silently: a taken done
// fact marks nothing, a taken correction voids nothing, and neither is
// ignored (no fact_ignored).
func TestTrackFactsTakenSkipped(t *testing.T) {
	d := TrackFact{ID: "d", At: 4, Kind: "step_done_manual", Step: "buy:3001", Quantity: ptr(int64(30))}
	c := corr("c", 5, "d")
	require.Equal(t, folded(nil, nil, nil),
		foldFacts([]TrackFact{d}, []string{"d"}, foldJobs, nil, foldBuy, foldHaul), "taken done fact")
	require.Equal(t,
		counted(folded(nil, map[string]factMark{"buy:3001": {State: "done", Quantity: 30, At: 4}}, nil), "d"),
		foldFacts([]TrackFact{d, c}, []string{"c"}, foldJobs, nil, foldBuy, foldHaul), "taken correction")
	require.Equal(t, folded(nil, nil, nil),
		foldFacts([]TrackFact{d, c}, nil, foldJobs, nil, foldBuy, foldHaul), "untaken correction voids")
}
