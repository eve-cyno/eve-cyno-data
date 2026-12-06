package industry

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The match tests run on a synthetic job list: placeA is the manufacturing
// facility (a known structure id), the reactions profile is known only by
// system and structure type, and placeC is a structure of that system and
// type in Places.
const (
	matchSystem = int64(30000142)
	matchNow    = int64(9_000)
	matchFloor  = int64(1_000)
)

func mjob(id string, typ int32, act int8, bp int32, runs int64, fac string) PlanJob {
	return PlanJob{ID: id, TypeID: typ, Activity: act, BlueprintTypeID: bp, Runs: runs, Facility: fac,
		Outputs: []PlanQty{{TypeID: typ, Quantity: runs}}}
}

// mrow is a running character row with every field set.
func mrow(id int64, act int32, bp, prod int32, runs, start, fac int64) TrackJob {
	return TrackJob{JobID: id, Activity: act, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs,
		Status: "active", StartAt: &start, FacilityID: &fac, Holder: "character"}
}

// mfg is a manufacturing row for node 1001:1 (blueprint 2001) at placeA.
func mfg(id, runs int64) TrackJob { return mrow(id, 1, 2001, 1001, runs, 2_000, placeA) }

func matchIn(rows ...TrackJob) TrackInput {
	return TrackInput{
		Input: PlanInput{
			Manufacturing: Facility{PlaceID: placeA},
			Reactions:     Facility{SystemID: matchSystem},
			Facilities: map[string]Facility{
				"other": {PlaceID: placeB},
				"sys":   {SystemID: matchSystem},
				"blind": {},
			},
		},
		Revision: TrackRevision{CreatedAt: matchFloor},
		Jobs:     rows,
		Now:      matchNow,
		Places:   map[int64]TrackPlace{placeC: {SystemID: matchSystem}},
	}
}

var (
	mA = mjob("1001:1:1", 1001, 1, 2001, 40, "manufacturing")
	mB = mjob("1001:1:2", 1001, 1, 2001, 40, "manufacturing")
	mC = mjob("1001:1:3", 1001, 1, 2001, 40, "manufacturing")
	mR = mjob("1101:11:1", 1101, 11, 2101, 2, "reactions")
)

func noFacts() foldedFacts { return folded(nil, nil, nil) }

func runMatch(jobs []PlanJob, f foldedFacts, in TrackInput) trackMatch {
	return matchJobs(jobs, f, in)
}

func rec(key string, esi int64) TrackRecord {
	return TrackRecord{Kind: "job_linked", JobKey: key, ESIJobID: esi, At: matchNow}
}

func byMatch(esi int64) trackLink { return trackLink{ESIJobID: esi, By: "match"} }
func byFact(esi int64) trackLink  { return trackLink{ESIJobID: esi, By: "fact"} }

func TestTrackMatchOneCandidate(t *testing.T) {
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(mfg(501, 40)))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links)
	require.Equal(t, []TrackRecord{rec(mA.ID, 501)}, m.Records)
	require.Empty(t, m.Asks)
	require.Empty(t, m.Unmatched)
	require.Empty(t, m.Warnings)
}

func TestTrackMatchSeveral(t *testing.T) {
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(mfg(502, 40), mfg(501, 40)))
	require.Empty(t, m.Links)
	require.Empty(t, m.Records)
	require.Equal(t, []TrackAsk{{JobKey: mA.ID, Reason: "several", Candidates: []int64{501, 502}}}, m.Asks)
}

// One row that fits two jobs of different facilities: the row is shared, so
// neither job matches it by itself.
func TestTrackMatchSharedRow(t *testing.T) {
	a := mjob("1001:1:1", 1001, 1, 2001, 40, "manufacturing")
	b := mjob("1001:1:2", 1001, 1, 2001, 40, "sys")
	in := matchIn(mfg(501, 40))
	in.Places[placeA] = TrackPlace{SystemID: matchSystem}
	m := runMatch([]PlanJob{b, a}, noFacts(), in)
	require.Empty(t, m.Links)
	require.Equal(t, []TrackAsk{
		{JobKey: a.ID, Reason: "several", Candidates: []int64{501}},
		{JobKey: b.ID, Reason: "several", Candidates: []int64{501}},
	}, m.Asks)
}

func TestTrackMatchOtherRuns(t *testing.T) {
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(mfg(501, 30)))
	require.Empty(t, m.Links)
	require.Equal(t, []TrackAsk{{JobKey: mA.ID, Reason: "other_runs", Candidates: []int64{501}}}, m.Asks)

	// An exact candidate wins over one with other runs.
	m = runMatch([]PlanJob{mA}, noFacts(), matchIn(mfg(501, 30), mfg(502, 40)))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(502)}, m.Links)
	require.Empty(t, m.Asks)

	// Invention: the job's runs are the attempts per job, the row's runs too.
	inv := mjob("2003:8:1", 2003, 8, 2001, 3, "manufacturing")
	m = runMatch([]PlanJob{inv}, noFacts(), matchIn(mrow(503, 8, 2001, 2003, 3, 2_000, placeA)))
	require.Equal(t, map[string]trackLink{inv.ID: byMatch(503)}, m.Links)
}

// Rule 4: a row started before the revision is no candidate; a running one
// of a plan node is an unmatched running job. The floor itself counts.
func TestTrackMatchStartedBefore(t *testing.T) {
	early := mrow(501, 1, 2001, 1001, 40, matchFloor-1, placeA)
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(early))
	require.Empty(t, m.Links)
	require.Empty(t, m.Asks)
	require.Equal(t, []int64{501}, m.Unmatched)

	edge := mrow(501, 1, 2001, 1001, 40, matchFloor, placeA)
	m = runMatch([]PlanJob{mA}, noFacts(), matchIn(edge))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links)
}

// E5: a job's match floor is revision.jobFloors[key] when present, else
// revision.createdAt. Rule 4 compares a row's start with the job's own floor,
// and jobs with different floors decide in separate groups.
func TestTrackMatchPerJobFloor(t *testing.T) {
	floors := func(in TrackInput, fl map[string]int64) TrackInput {
		in.Revision.JobFloors = fl
		return in
	}
	late := map[string]int64{mB.ID: 3_000} // mB came with a later revision
	done := mfg(501, 40)
	done.Status = "delivered"

	// The row started at 2000: before mB's floor, after mA's (createdAt).
	m := runMatch([]PlanJob{mA, mB}, noFacts(), floors(matchIn(done), late))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links)
	require.Equal(t, []TrackRecord{rec(mA.ID, 501)}, m.Records)
	require.Empty(t, m.Asks)

	// mA already linked elsewhere by a fact: the row is no candidate of mB.
	f := folded(map[string]int64{mA.ID: 999}, nil, nil)
	m = runMatch([]PlanJob{mA, mB}, f, floors(matchIn(done), late))
	require.Equal(t, map[string]trackLink{mA.ID: byFact(999)}, m.Links)
	require.Empty(t, m.Records)
	require.Empty(t, m.Asks)

	// The same with the row still running (a row of an earlier revision
	// under a re-used key): no link, no ask, an unmatched running row.
	m = runMatch([]PlanJob{mA, mB}, f, floors(matchIn(mfg(501, 40)), late))
	require.Equal(t, map[string]trackLink{mA.ID: byFact(999)}, m.Links)
	require.Empty(t, m.Records)
	require.Empty(t, m.Asks)
	require.Equal(t, []int64{501}, m.Unmatched)

	// The floor itself counts.
	m = runMatch([]PlanJob{mB}, noFacts(), floors(matchIn(mrow(501, 1, 2001, 1001, 40, 3_000, placeA)), late))
	require.Equal(t, map[string]trackLink{mB.ID: byMatch(501)}, m.Links)

	// A floor may be earlier than createdAt.
	early := mrow(501, 1, 2001, 1001, 40, 500, placeA)
	m = runMatch([]PlanJob{mA}, noFacts(), floors(matchIn(early), map[string]int64{mA.ID: 400}))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links)

	// Different floors, one row exact for both: the row is shared, so both
	// jobs ask instead of the identical group linking it to mA.
	m = runMatch([]PlanJob{mA, mB}, noFacts(), floors(matchIn(done), map[string]int64{mB.ID: 1_500}))
	require.Empty(t, m.Links)
	require.Equal(t, []TrackAsk{
		{JobKey: mA.ID, Reason: "several", Candidates: []int64{501}},
		{JobKey: mB.ID, Reason: "several", Candidates: []int64{501}},
	}, m.Asks)

	// A floor for a key not in the plan is ignored.
	m = runMatch([]PlanJob{mA}, noFacts(), floors(matchIn(done), map[string]int64{"1001:1:9": 9_000}))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links)
}

// Rule 5: a cancelled or reverted row is no candidate; a finished one is,
// and only a running one is an unmatched running job.
func TestTrackMatchStatus(t *testing.T) {
	for _, st := range []string{"cancelled", "reverted"} {
		r := mfg(501, 40)
		r.Status = st
		m := runMatch([]PlanJob{mA}, noFacts(), matchIn(r))
		require.Empty(t, m.Links, st)
		require.Empty(t, m.Unmatched, st)
	}
	for _, st := range []string{"paused", "ready", "delivered"} {
		r := mfg(501, 40)
		r.Status = st
		m := runMatch([]PlanJob{mA}, noFacts(), matchIn(r))
		require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links, st)
	}
	paused := mrow(501, 1, 2001, 1001, 40, 0, placeA)
	paused.Status = "paused"
	ready := mrow(502, 1, 2001, 1001, 40, 0, placeA)
	ready.Status = "ready"
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(paused, ready))
	require.Equal(t, []int64{501}, m.Unmatched)
}

// Rule 6: a row linked by a fact, to this job or another, or linked by
// another project, is no candidate.
func TestTrackMatchAlreadyMatched(t *testing.T) {
	f := folded(map[string]int64{mA.ID: 501}, nil, nil)
	m := runMatch([]PlanJob{mA, mB}, f, matchIn(mfg(501, 40), mfg(502, 40)))
	require.Equal(t, map[string]trackLink{mA.ID: byFact(501), mB.ID: byMatch(502)}, m.Links)
	require.Equal(t, []TrackRecord{rec(mB.ID, 502)}, m.Records)

	in := matchIn(mfg(501, 40), mfg(502, 40))
	in.LinkedElsewhere = []int64{502}
	m = runMatch([]PlanJob{mA, mB}, f, in)
	require.Equal(t, map[string]trackLink{mA.ID: byFact(501)}, m.Links)
	require.Empty(t, m.Asks)
	require.Empty(t, m.Unmatched, "a row of another project is not this project's to estimate")

	// A fact link to a row that is not there stays a link.
	m = runMatch([]PlanJob{mA}, folded(map[string]int64{mA.ID: 999}, nil, nil), matchIn())
	require.Equal(t, map[string]trackLink{mA.ID: byFact(999)}, m.Links)
}

// Rule 7: a corporation row counts only when a counted character installed
// it; otherwise it is ignored entirely.
func TestTrackMatchCorporation(t *testing.T) {
	r := mfg(501, 40)
	r.Holder = "corporation"
	r.InstalledByCountedCharacter = true
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(r))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links)

	r.InstalledByCountedCharacter = false
	other := mfg(502, 30)
	other.Holder, other.InstalledByCountedCharacter = "corporation", false
	early := mrow(503, 1, 2001, 1001, 40, 0, placeA)
	early.Holder = "corporation"
	odd := mfg(504, 40)
	odd.Activity, odd.Holder = 99, "corporation"
	m = runMatch([]PlanJob{mA}, noFacts(), matchIn(r, other, early, odd))
	require.Empty(t, m.Links)
	require.Empty(t, m.Asks)
	require.Empty(t, m.Unmatched)
	require.Empty(t, m.Warnings)
}

// Rule 1: ESI 9 and 11 are a reaction (11); an unknown activity is info.
func TestTrackMatchActivity(t *testing.T) {
	r := mrow(501, 9, 2101, 1101, 2, 2_000, placeC)
	m := runMatch([]PlanJob{mR}, noFacts(), matchIn(r))
	require.Equal(t, map[string]trackLink{mR.ID: byMatch(501)}, m.Links)

	r11 := mrow(502, 11, 2101, 1101, 2, 2_000, placeC)
	m = runMatch([]PlanJob{mR}, noFacts(), matchIn(r11))
	require.Equal(t, map[string]trackLink{mR.ID: byMatch(502)}, m.Links, "11 is accepted like 9")

	rBad := mrow(504, 10, 2101, 1101, 2, 2_000, placeC)
	m = runMatch([]PlanJob{mR}, noFacts(), matchIn(rBad))
	require.Empty(t, m.Links)
	require.Equal(t, []PlanWarning{{Code: "job_activity_unknown", Severity: SeverityInfo, Detail: "job 504"}}, m.Warnings)

	// A manufacturing row never fits the reaction job.
	m = runMatch([]PlanJob{mR}, noFacts(), matchIn(mrow(503, 1, 2101, 1101, 2, 2_000, placeC)))
	require.Empty(t, m.Links)
}

// E6: an ESI row with activity 11 for a reaction job links and raises no
// job_activity_unknown.
func TestTrackMatchReactionActivity11(t *testing.T) {
	m := runMatch([]PlanJob{mR}, noFacts(), matchIn(mrow(502, 11, 2101, 1101, 2, 2_000, placeC)))
	require.Equal(t, []TrackRecord{rec(mR.ID, 502)}, m.Records)
	require.Empty(t, m.Warnings)
}

// Rule 2 per activity: the row's product is the plan job's type (for copy,
// research and invention the blueprint the job makes, UNVERIFIED) and its
// blueprint the job's blueprint.
func TestTrackMatchProduct(t *testing.T) {
	cp := mjob("2001:5:1", 2001, 5, 2001, 1, "manufacturing")
	me := mjob("2001:4:1", 2001, 4, 2001, 1, "manufacturing")
	te := mjob("2001:3:1", 2001, 3, 2001, 1, "manufacturing")
	for _, j := range []PlanJob{cp, me, te} {
		m := runMatch([]PlanJob{j}, noFacts(), matchIn(mrow(501, int32(j.Activity), 2001, 2001, 1, 2_000, placeA)))
		require.Equal(t, map[string]trackLink{j.ID: byMatch(501)}, m.Links, j.ID)
	}
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(mrow(501, 1, 2001, 1002, 40, 2_000, placeA)))
	require.Empty(t, m.Links, "another product")
	m = runMatch([]PlanJob{mA}, noFacts(), matchIn(mrow(501, 1, 2002, 1001, 40, 2_000, placeA)))
	require.Empty(t, m.Links, "another blueprint")

	// A PI job (activity 0, no facility) is never matched.
	pi := mjob("2393:0:1", 2393, 0, 0, 1, "")
	_, ok := trackProduct(0)
	require.False(t, ok)
	m = runMatch([]PlanJob{pi}, noFacts(), matchIn(mrow(501, 1, 0, 2393, 1, 2_000, placeA)))
	require.Empty(t, m.Links)
}

// Rule 3: the facility (C2).
func TestTrackMatchFacility(t *testing.T) {
	// A profile with a structure id: the row's facility must be it.
	m := runMatch([]PlanJob{mA}, noFacts(), matchIn(mrow(501, 1, 2001, 1001, 40, 2_000, placeB)))
	require.Empty(t, m.Links)
	require.Empty(t, m.Asks)

	// A profile by system and structure type: Places decides.
	inSys := func(fac int64) trackMatch {
		return runMatch([]PlanJob{mR}, noFacts(), matchIn(mrow(501, 9, 2101, 1101, 2, 2_000, fac)))
	}
	require.Equal(t, map[string]trackLink{mR.ID: byMatch(501)}, inSys(placeC).Links)
	in := matchIn(mrow(501, 9, 2101, 1101, 2, 2_000, placeB))
	in.Places[placeB] = TrackPlace{SystemID: matchSystem + 1}
	require.Empty(t, runMatch([]PlanJob{mR}, noFacts(), in).Links, "another system")
	in.Places[placeB] = TrackPlace{SystemID: matchSystem, StructureTypeID: 35825}
	require.Empty(t, runMatch([]PlanJob{mR}, noFacts(), in).Links, "another structure type")

	// A facility Places lacks: ask, never automatic.
	m = inSys(placeB)
	require.Empty(t, m.Links)
	require.Equal(t, []TrackAsk{{JobKey: mR.ID, Reason: "facility_unknown", Candidates: []int64{501}}}, m.Asks)

	// A profile with neither a structure nor a system cannot be judged.
	blind := mjob("1001:1:1", 1001, 1, 2001, 40, "blind")
	for _, known := range []bool{false, true} {
		in := matchIn(mfg(501, 40))
		if known {
			in.Places[placeA] = TrackPlace{SystemID: matchSystem}
		}
		m = runMatch([]PlanJob{blind}, noFacts(), in)
		require.Empty(t, m.Links, known)
		require.Equal(t, []TrackAsk{{JobKey: blind.ID, Reason: "facility_unknown", Candidates: []int64{501}}}, m.Asks, known)
	}
}

// Rule 8: a nil field makes the row never a candidate.
func TestTrackMatchNilField(t *testing.T) {
	clear := []func(*TrackJob){
		func(r *TrackJob) { r.BlueprintTypeID = nil },
		func(r *TrackJob) { r.ProductTypeID = nil },
		func(r *TrackJob) { r.Runs = nil },
		func(r *TrackJob) { r.StartAt = nil },
		func(r *TrackJob) { r.FacilityID = nil },
	}
	for i, c := range clear {
		r := mfg(501, 40)
		c(&r)
		m := runMatch([]PlanJob{mA}, noFacts(), matchIn(r))
		require.Empty(t, m.Links, "field %d", i)
		require.Empty(t, m.Asks, "field %d", i)
	}
	// It can still be linked by a fact.
	r := mfg(501, 40)
	r.Runs = nil
	m := runMatch([]PlanJob{mA}, folded(map[string]int64{mA.ID: 501}, nil, nil), matchIn(r))
	require.Equal(t, map[string]trackLink{mA.ID: byFact(501)}, m.Links)
}

// A correction of the link and a job_unlinked both open the job again, and
// the row matches it.
func TestTrackMatchFactUndone(t *testing.T) {
	jobs := []PlanJob{mA}
	for name, facts := range map[string][]TrackFact{
		"correction": {linked("f1", 1_500, mA.ID, 501), corr("c1", 1_600, "f1")},
		"unlinked":   {linked("f1", 1_500, mA.ID, 501), {ID: "u1", At: 1_600, Kind: "job_unlinked", JobKey: mA.ID}},
	} {
		f := foldFacts(facts, nil, jobs, nil, nil, nil)
		m := runMatch(jobs, f, matchIn(mfg(501, 40)))
		require.Equal(t, map[string]trackLink{mA.ID: byMatch(501)}, m.Links, name)
		require.Equal(t, []TrackRecord{rec(mA.ID, 501)}, m.Records, name)
	}
}

// A job a fact cancelled or delivered is not matched; a running row of its
// node is then in no candidate set, so it is an unmatched running job.
func TestTrackMatchMarkedJob(t *testing.T) {
	for _, st := range []string{"cancelled", "delivered"} {
		f := folded(nil, nil, map[string]factMark{mA.ID: {State: st, At: 1}})
		m := runMatch([]PlanJob{mA}, f, matchIn(mfg(501, 40)))
		require.Empty(t, m.Links, st)
		require.Empty(t, m.Asks, st)
		require.Equal(t, []int64{501}, m.Unmatched, st)
	}
}

// Identical jobs (Q8): N exact rows for at least N unlinked identical jobs
// go by ascending jobId to ascending ordinal; more rows than jobs ask.
func TestTrackMatchIdentical(t *testing.T) {
	jobs := []PlanJob{mC, mA, mB}
	m := runMatch(jobs, noFacts(), matchIn(mfg(602, 40), mfg(601, 40)))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(601), mB.ID: byMatch(602)}, m.Links)
	require.Equal(t, []TrackRecord{rec(mA.ID, 601), rec(mB.ID, 602)}, m.Records)
	require.Empty(t, m.Asks)

	// A left-over job asks about the row with other runs.
	m = runMatch(jobs, noFacts(), matchIn(mfg(602, 40), mfg(601, 40), mfg(603, 30)))
	require.Equal(t, map[string]trackLink{mA.ID: byMatch(601), mB.ID: byMatch(602)}, m.Links)
	require.Equal(t, []TrackAsk{{JobKey: mC.ID, Reason: "other_runs", Candidates: []int64{603}}}, m.Asks)

	// N > the unlinked identical jobs: ask.
	m = runMatch([]PlanJob{mA, mB}, noFacts(), matchIn(mfg(601, 40), mfg(602, 40), mfg(603, 40)))
	require.Empty(t, m.Links)
	all := []int64{601, 602, 603}
	require.Equal(t, []TrackAsk{
		{JobKey: mA.ID, Reason: "several", Candidates: all},
		{JobKey: mB.ID, Reason: "several", Candidates: all},
	}, m.Asks)

	// A fact-linked job is not an unlinked one: 2 left, 3 rows.
	f := folded(map[string]int64{mA.ID: 600}, nil, nil)
	m = runMatch(jobs, f, matchIn(mfg(600, 40), mfg(601, 40), mfg(602, 40), mfg(603, 40)))
	require.Equal(t, map[string]trackLink{mA.ID: byFact(600)}, m.Links)
	require.Len(t, m.Asks, 2)

	// Jobs that differ in runs are not identical.
	short := mjob("1001:1:2", 1001, 1, 2001, 27, "manufacturing")
	m = runMatch([]PlanJob{mA, short}, noFacts(), matchIn(mfg(601, 40), mfg(602, 40)))
	require.Empty(t, m.Links)
	require.Equal(t, []TrackAsk{
		{JobKey: mA.ID, Reason: "several", Candidates: []int64{601, 602}},
		{JobKey: short.ID, Reason: "other_runs", Candidates: []int64{601, 602}},
	}, m.Asks)

	// An exact row of the group that another job also has: ask.
	sys := mjob("1001:1:4", 1001, 1, 2001, 40, "sys")
	in := matchIn(mfg(601, 40))
	in.Places[placeA] = TrackPlace{SystemID: matchSystem}
	m = runMatch([]PlanJob{mA, mB, sys}, noFacts(), in)
	require.Empty(t, m.Links)
	require.Len(t, m.Asks, 3)
}

// batchJobs is a 227-unit batch: five 40-run jobs and a 27-run remainder.
func batchJobs() []PlanJob {
	jobs := make([]PlanJob, 0, 6)
	for k := int64(1); k <= 5; k++ {
		jobs = append(jobs, mjob("1001:1:"+itoa(k), 1001, 1, 2001, 40, "manufacturing"))
	}
	return append(jobs, mjob("1001:1:6", 1001, 1, 2001, 27, "manufacturing"))
}

// Only an exact candidate of a job outside the identical group blocks the
// group's auto-link (coordinator ruling on 3.2): a 40-run row is an other_runs
// candidate of the 27-run remainder, which does not block, and the remainder
// asks only about rows left over.
func TestTrackMatchBatchRemainder(t *testing.T) {
	jobs := batchJobs()
	rows := []TrackJob{mfg(606, 27), mfg(603, 40), mfg(601, 40), mfg(605, 40), mfg(602, 40), mfg(604, 40)}
	m := runMatch(jobs, noFacts(), matchIn(rows...))
	want := map[string]trackLink{}
	var recs []TrackRecord
	for k, j := range jobs {
		want[j.ID] = byMatch(601 + int64(k))
		recs = append(recs, rec(j.ID, 601+int64(k)))
	}
	require.Equal(t, want, m.Links)
	require.Equal(t, recs, m.Records)
	require.Empty(t, m.Asks)
	require.Empty(t, m.Unmatched)

	// The same under any order of the rows and the jobs.
	rng := rand.New(rand.NewPCG(3, 4))
	for range 20 {
		js, rs := append([]PlanJob(nil), jobs...), append([]TrackJob(nil), rows...)
		rng.Shuffle(len(js), func(i, k int) { js[i], js[k] = js[k], js[i] })
		rng.Shuffle(len(rs), func(i, k int) { rs[i], rs[k] = rs[k], rs[i] })
		require.Equal(t, m, runMatch(js, noFacts(), matchIn(rs...)))
	}

	// No remainder row: the 40-run rows all went to the 40-run jobs, so the
	// remainder has nothing left to ask about.
	m = runMatch(jobs, noFacts(), matchIn(rows[1:]...))
	require.Len(t, m.Links, 5)
	require.Empty(t, m.Asks)

	// A left-over row of other runs: the remainder asks about it alone.
	m = runMatch(jobs, noFacts(), matchIn(append(rows[1:], mfg(607, 30))...))
	require.Len(t, m.Links, 5)
	require.Equal(t, []TrackAsk{{JobKey: "1001:1:6", Reason: "other_runs", Candidates: []int64{607}}}, m.Asks)

	// The remainder's exact row is an other_runs candidate of the 40-run
	// jobs; it does not block the remainder either.
	m = runMatch(jobs, noFacts(), matchIn(mfg(606, 27), mfg(601, 40)))
	require.Equal(t, map[string]trackLink{"1001:1:1": byMatch(601), "1001:1:6": byMatch(606)}, m.Links)
	require.Empty(t, m.Asks)
}

// Unmatched running jobs: a running row in no candidate set whose activity,
// blueprint and product fit a plan job.
func TestTrackMatchUnmatched(t *testing.T) {
	rows := []TrackJob{
		mrow(701, 1, 2001, 1001, 40, 0, placeA),     // before the floor
		mrow(702, 1, 2001, 1001, 40, 2_000, placeB), // another facility
		mrow(703, 1, 2002, 1002, 40, 0, placeA),     // no plan node
		mrow(704, 99, 2001, 1001, 40, 0, placeA),    // unknown activity
		mfg(705, 30),                                // a candidate (asked)
		mrow(706, 9, 2101, 1101, 2, 0, placeC),      // the reaction node
	}
	m := runMatch([]PlanJob{mA, mR}, noFacts(), matchIn(rows...))
	require.Equal(t, []int64{701, 702, 706}, m.Unmatched)
	require.Equal(t, []PlanWarning{{Code: "job_activity_unknown", Severity: SeverityInfo, Detail: "job 704"}}, m.Warnings)
}

// The result is the same under any order of the rows and the jobs.
func TestTrackMatchDeterministic(t *testing.T) {
	jobs := []PlanJob{mA, mB, mC, mR}
	rows := []TrackJob{mfg(601, 40), mfg(602, 40), mfg(603, 30), mrow(604, 9, 2101, 1101, 2, 2_000, placeB),
		mrow(605, 1, 2001, 1001, 40, 0, placeA), mrow(606, 42, 2001, 1001, 40, 0, placeA)}
	want := runMatch(jobs, noFacts(), matchIn(rows...))
	require.NotEmpty(t, want.Links)
	require.NotEmpty(t, want.Asks)
	require.NotEmpty(t, want.Unmatched)
	rng := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		js, rs := append([]PlanJob(nil), jobs...), append([]TrackJob(nil), rows...)
		rng.Shuffle(len(js), func(i, k int) { js[i], js[k] = js[k], js[i] })
		rng.Shuffle(len(rs), func(i, k int) { rs[i], rs[k] = rs[k], rs[i] })
		require.Equal(t, want, runMatch(js, noFacts(), matchIn(rs...)))
	}
}

// The fallback's pass-2 jobs map to the pass-1 keys per (type, activity):
// the k-th pass-2 job to the k-th unlinked pass-1 job, in ordinal order.
func TestTrackMatchPassKeys(t *testing.T) {
	pass1 := []PlanJob{
		mjob("1001:1:1", 1001, 1, 2001, 40, "manufacturing"), mjob("1001:1:2", 1001, 1, 2001, 40, "manufacturing"),
		mjob("1001:1:3", 1001, 1, 2001, 40, "manufacturing"), mjob("1001:1:4", 1001, 1, 2001, 7, "manufacturing"),
		mjob("1101:11:1", 1101, 11, 2101, 2, "reactions"),
	}
	pass2 := []PlanJob{
		mjob("1101:11:1", 1101, 11, 2101, 2, "reactions"),
		mjob("1001:1:6", 1001, 1, 2001, 7, "manufacturing"), mjob("1001:1:5", 1001, 1, 2001, 40, "manufacturing"),
		mjob("1001:1:4", 1001, 1, 2001, 40, "manufacturing"),
	}
	linked := map[string]WIPEntry{"1001:1:2": {Done: 40}}
	require.Equal(t, map[string]string{
		"1001:1:4": "1001:1:1", "1001:1:5": "1001:1:3", "1001:1:6": "1001:1:4", "1101:11:1": "1101:11:1",
	}, passKeys(pass1, pass2, linked))
	require.Nil(t, passKeys(pass1, pass1, nil), "no link, no mapping")
}

// The facts golden's case: 1001:1:3 is linked, the fallback plan's jobs are
// 1001:1:4..13, and they map to 1001:1:1, :2 and :4..:11. Track works on the
// pass-1 list.
func TestTrackMatchPassKeysFallback(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Revision.Basis = nil
	in.Facts = []TrackFact{linked("f1", 2_000, "1001:1:3", 77)}
	plan, info, _, _, err := trackFold(d, in)
	require.NoError(t, err)
	require.Equal(t, "1001:1:1", plan.Jobs[0].ID, "the fallback plan carries the pass-1 keys")
	want := map[string]string{"1001:1:4": "1001:1:1", "1001:1:5": "1001:1:2"}
	for k := int64(6); k <= 13; k++ {
		want["1001:1:"+itoa(k)] = "1001:1:" + itoa(k-2)
	}
	require.Equal(t, want, info.KeyOf)
	ids := []string{}
	for _, j := range info.Jobs {
		ids = append(ids, j.ID)
	}
	require.Len(t, ids, 11)
	require.Equal(t, "1001:1:1", ids[0])
	require.Equal(t, "1001:1:11", ids[10])

	// With a basis the job list is the basis plan's and nothing is mapped.
	in = trackInput()
	plan, info, _, _, err = trackFold(d, in)
	require.NoError(t, err)
	require.Equal(t, plan.Jobs, info.Jobs)
	require.Nil(t, info.KeyOf)
}

// relabelPlan renames the pass-2 jobs to their pass-1 keys everywhere the
// plan names a job, and gives a pass-2 job with no pass-1 key a fresh one
// past every pass-1 ordinal of its node, in ordinal order.
func TestTrackRelabelPlan(t *testing.T) {
	pass1 := []PlanJob{mjob("1001:1:1", 1001, 1, 2001, 40, ""), mjob("1001:1:2", 1001, 1, 2001, 40, ""),
		mjob("1001:1:3", 1001, 1, 2001, 40, ""), mjob("2001:1:1", 2001, 1, 2201, 1, "")}
	linked := map[string]WIPEntry{"1001:1:2": {Done: 40}}
	pass2 := []PlanJob{mjob("1001:1:4", 1001, 1, 2001, 40, ""), mjob("1001:1:5", 1001, 1, 2001, 40, ""),
		mjob("1001:1:6", 1001, 1, 2001, 40, ""), mjob("1001:1:7", 1001, 1, 2001, 40, ""),
		mjob("2001:1:1", 2001, 1, 2201, 1, ""), mjob("3001:1:2", 3001, 1, 2301, 1, "")}
	pass2[4].Needs = []Need{{Node: "1001:1", Through: 3}}
	plan := &PlanResult{
		Jobs: pass2,
		Nodes: []PlanNode{{JobIDs: []string{"1001:1:4", "1001:1:5", "1001:1:6", "1001:1:7"}},
			{JobIDs: []string{"2001:1:1"}}, {JobIDs: []string{"3001:1:2"}}},
		CriticalPath: []string{"1001:1:7", "2001:1:1"},
		CoveredJobs:  []PlanCoveredJob{{ID: "1001:1:2"}},
		Warnings: []PlanWarning{
			{Code: "fee_incomplete", JobID: "1001:1:7"}, {Code: "fee_incomplete", JobID: "1001:1:4"},
			{Code: "basis_missing"},
		},
	}
	keyOf := passKeys(pass1, pass2, linked)
	require.Equal(t, map[string]string{"1001:1:4": "1001:1:1", "1001:1:5": "1001:1:3", "2001:1:1": "2001:1:1"}, keyOf)
	relabelPlan(plan, pass1, keyOf)
	require.Equal(t, []string{"1001:1:1", "1001:1:3", "1001:1:4", "1001:1:5", "2001:1:1", "3001:1:1"}, planJobIDs(plan))
	require.Equal(t, []Need{{Node: "1001:1", Through: 3}}, plan.Jobs[4].Needs, "the job order and the prefixes stay")
	require.Equal(t, [][]string{{"1001:1:1", "1001:1:3", "1001:1:4", "1001:1:5"}, {"2001:1:1"}, {"3001:1:1"}},
		[][]string{plan.Nodes[0].JobIDs, plan.Nodes[1].JobIDs, plan.Nodes[2].JobIDs})
	require.Equal(t, []string{"1001:1:5", "2001:1:1"}, plan.CriticalPath)
	require.Equal(t, []PlanWarning{{Code: "basis_missing"}, {Code: "fee_incomplete", JobID: "1001:1:1"},
		{Code: "fee_incomplete", JobID: "1001:1:5"}}, plan.Warnings)
	require.Equal(t, []PlanCoveredJob{{ID: "1001:1:2"}}, plan.CoveredJobs)

	// No mapping (a basis, or no link) leaves the plan as it is.
	before := planJobIDs(plan)
	relabelPlan(plan, pass1, nil)
	require.Equal(t, before, planJobIDs(plan))
}

// In the fallback every key Track hands out (a state, a record, an ask) is a
// job of the returned plan with the same node, or a linked job it covers;
// no plan job reuses a linked key, and every plan job is an unlinked pass-1
// job or a fresh key past the pass-1 ordinals.
func TestTrackFallbackKeysInPlan(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Revision.Basis = nil
	in.Facts = []TrackFact{linked("f1", 2_000, "1001:1:3", 77)}
	in.Jobs = append(in.Jobs, mfg(90, 40), mfg(91, 40))
	in.Input.Manufacturing.PlaceID = placeA
	r, err := Track(d, in)
	require.NoError(t, err)
	_, info, _, _, err := trackFold(d, in)
	require.NoError(t, err)
	require.NotNil(t, info.KeyOf)
	node := func(id string) string { return id[:strings.LastIndexByte(id, ':')] }

	inPlan := map[string]bool{}
	for _, j := range r.Plan.Jobs {
		inPlan[j.ID] = true
	}
	covered := map[string]bool{}
	for _, c := range r.Plan.CoveredJobs {
		covered[c.ID] = true
	}
	pass1 := map[string]bool{}
	maxOrd := map[string]int64{}
	for _, j := range info.Jobs {
		pass1[j.ID] = true
		maxOrd[node(j.ID)] = max(maxOrd[node(j.ID)], ordinalOf(j.ID))
	}
	keys := []string{}
	for _, s := range r.Jobs {
		keys = append(keys, s.ID)
		if s.ESIJobID == 0 {
			require.True(t, inPlan[s.ID], "open job %s is a plan job", s.ID)
		}
	}
	for _, rc := range r.Record {
		keys = append(keys, rc.JobKey)
	}
	for _, a := range r.Ask {
		keys = append(keys, a.JobKey)
	}
	require.NotEmpty(t, r.Record, "the fixture links by match too")
	for _, k := range keys {
		require.True(t, inPlan[k] || covered[k], "key %s is in the plan", k)
	}
	require.True(t, covered["1001:1:3"])
	for _, j := range r.Plan.Jobs {
		require.False(t, covered[j.ID], "plan job %s reuses a linked key", j.ID)
		if !pass1[j.ID] {
			require.Greater(t, ordinalOf(j.ID), maxOrd[node(j.ID)], "fresh key %s", j.ID)
		}
	}
	require.Len(t, r.Jobs, len(info.Jobs), "one state per pass-1 job")
}
