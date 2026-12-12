package industry

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// c1Event is one step of a project that consumes only its own claims: a
// job of the revision starts (it takes its inputs) or is delivered (it adds
// its outputs at placeA).
type c1Event struct {
	job     int
	deliver bool
}

// c1Events starts every job of a producer depth, then delivers them, depth
// by depth, so each start finds its inputs in the claims and the outputs
// before it.
func c1Events(jobs []PlanJob) []c1Event {
	depth := netDepth(jobs)
	top := 0
	for _, d := range depth {
		top = max(top, d)
	}
	var out []c1Event
	for lvl := 0; lvl <= top; lvl++ {
		for _, deliver := range []bool{false, true} {
			for i := range jobs {
				if depth[i] == lvl {
					out = append(out, c1Event{job: i, deliver: deliver})
				}
			}
		}
	}
	return out
}

func c1At(i int) int64 { return 2000 + 1000*int64(i) }

// c1Track is the Track call after the first p events, with the stock read
// after the first c (c <= p): each started job linked by a fact to its row,
// the row active or delivered, the stock the claims less the inputs of the
// jobs started before the read plus the outputs of those delivered before
// it. bps, when set, is the blueprint read for a cut: the live blueprints
// less one copy per started job of its blueprint.
func c1Track(base TrackInput, jobs []PlanJob, evs []c1Event, p, c int, bps []BlueprintSnap) TrackInput {
	in := base
	in.Now = 100_000
	in.StockAsOf = 1500
	if c > 0 {
		in.StockAsOf = c1At(c-1) + 500
	}
	stock := copyNested(base.Snapshots.Stock)
	if stock == nil {
		stock = map[int64]map[int32]int64{}
	}
	if stock[placeA] == nil {
		stock[placeA] = map[int32]int64{}
	}
	rows := map[int]*TrackJob{}
	var facts []TrackFact
	started := map[int32]int{}
	for i, e := range evs[:p] {
		j := &jobs[e.job]
		at := c1At(i)
		if !e.deliver {
			bp, prod, runs := j.BlueprintTypeID, j.TypeID, j.Runs
			end, fac := int64(200_000), int64(placeA)
			start := at
			rows[e.job] = &TrackJob{
				JobID: 500 + int64(e.job), Activity: int32(j.Activity), BlueprintTypeID: &bp, ProductTypeID: &prod,
				Runs: &runs, Status: "active", StartAt: &start, EndAt: &end, FacilityID: &fac, PlaceID: &fac,
				Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true,
			}
			facts = append(facts, TrackFact{ID: "f" + strconv.Itoa(i), At: at, Kind: "job_linked", JobKey: j.ID, ESIJobID: 500 + int64(e.job)})
			if i < c {
				for _, q := range inputs(j, nil) {
					stock[placeA][q.TypeID] -= q.Quantity
				}
				started[j.BlueprintTypeID]++
			}
			continue
		}
		r := rows[e.job]
		r.Status = "delivered"
		done := at
		r.CompletedAt, r.EndAt = &done, &done
		if i < c {
			for _, q := range j.Outputs {
				stock[placeA][q.TypeID] += q.Quantity
			}
		}
	}
	in.Snapshots.Stock = stock
	in.Jobs = nil
	for k := range jobs {
		if r, ok := rows[k]; ok {
			in.Jobs = append(in.Jobs, *r)
		}
	}
	in.Facts = facts
	if bps != nil {
		var live []BlueprintSnap
		for _, b := range bps {
			if started[b.Type] > 0 {
				started[b.Type]--
				continue
			}
			live = append(live, b)
		}
		in.Snapshots.Blueprints = live
	}
	return in
}

func c1Input(n int64) PlanInput {
	in := miniInput(Target{1001, n})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	in.Manufacturing.PlaceID = placeA
	in.StockPlaces = []int64{placeA}
	return in
}

func requireNoDrift(t *testing.T, r *TrackResult, msg string) {
	t.Helper()
	require.Empty(t, r.Drift, msg)
	cc := codeCount(r.Warnings)
	require.Zero(t, cc["replan_suggested"], msg)
	require.Zero(t, cc["drift_deferred"], msg)
}

// C1: a project that consumes only its own claims, every job linked, never
// drifts, whatever the order of its stock read and its job rows: the live
// plan's WIP (the linked jobs) and its stock (the read, corrected by the
// gaps) give back the runs of the jobs still open. A copy its own linked
// job used up is no drift either, read before or after the start. It holds
// for every split policy and ME: the drift plan cuts each node's open runs
// as the basis did, so per-job ME rounding cannot move a producer's runs.
func TestTrackDriftOwnClaimsNoDrift(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	type c1Case struct {
		name  string
		in    PlanInput
		stock int64
		bps   []BlueprintSnap
	}
	base := []c1Case{
		{"one job per node", c1Input(10), 200, nil},
		{"several jobs, stock beyond the claims", c1Input(50), 1200, nil},
		{"one-run copies", c1Input(10), 200, oneRunCopies(2001, 10)},
	}
	splits := []struct {
		name string
		s    SplitPolicy
	}{
		{"maxProductionLimit", SplitPolicy{MaxProductionLimit: true}},
		{"jobs2", SplitPolicy{Jobs: 2}},
		{"jobs3", SplitPolicy{Jobs: 3}},
		{"maxRuns7", SplitPolicy{MaxRuns: 7}},
	}
	var cases []c1Case
	for _, b := range base {
		for _, sp := range splits {
			for _, me := range []int64{0, 10} {
				c := b
				c.in = copyPlanInput(b.in)
				c.in.Split, c.in.ME = sp.s, me
				c.name = b.name + "/" + sp.name + "/me" + strconv.FormatInt(me, 10)
				cases = append(cases, c)
			}
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := Snapshots{Stock: stockAt(placeA, 3001, tc.stock), Blueprints: tc.bps}
			r, base := revisionOf(t, d, tc.in, snap)
			base.Revision.CreatedAt = 1000
			evs := c1Events(r.Jobs)
			require.NotEmpty(t, evs)
			for p := 0; p <= len(evs); p++ {
				for c := 0; c <= p; c++ {
					for _, bpCut := range []string{"stock", "rows"} {
						var bps []BlueprintSnap
						if tc.bps != nil {
							cut := c
							if bpCut == "rows" {
								cut = p
							}
							bps = c1Track(base, r.Jobs, evs, p, cut, tc.bps).Snapshots.Blueprints
							if bps == nil {
								bps = []BlueprintSnap{}
							}
						}
						in := c1Track(base, r.Jobs, evs, p, c, nil)
						if bps != nil {
							in.Snapshots.Blueprints = bps
						}
						got, err := Track(d, in)
						require.NoError(t, err)
						msg := tc.name + " p=" + strconv.Itoa(p) + " c=" + strconv.Itoa(c) + " blueprints=" + bpCut
						for _, s := range got.Jobs {
							require.NotEqual(t, "blocked", s.State, msg+" "+s.ID)
						}
						requireNoDrift(t, got, msg)
						require.NotNil(t, got.Drift)
					}
				}
			}
		})
	}
}

// c1Cut is the Track call of TestTrackDriftOwnClaimsNoDrift's "several jobs"
// case right after the first delivery of a job of typ, read just after it.
func c1Cut(t *testing.T, d *Data, typ int32, last bool, goal TargetGoal) TrackInput {
	t.Helper()
	in := c1Input(50)
	in.Targets[0].Goal = goal
	return c1CutIn(t, d, in, typ, last)
}

// c1CutIn is c1Cut on any plan input.
func c1CutIn(t *testing.T, d *Data, in PlanInput, typ int32, last bool) TrackInput {
	t.Helper()
	return c1CutOn(t, d, in, stockAt(placeA, 3001, 1200), typ, last)
}

// c1CutOn is c1CutIn on any stock read at revision time.
func c1CutOn(t *testing.T, d *Data, in PlanInput, stock map[int64]map[int32]int64, typ int32, last bool) TrackInput {
	t.Helper()
	r, base := revisionOf(t, d, in, Snapshots{Stock: stock})
	base.Revision.CreatedAt = 1000
	evs := c1Events(r.Jobs)
	p := -1
	for i, e := range evs {
		if e.deliver && r.Jobs[e.job].TypeID == typ && (p < 0 || last) {
			p = i + 1
		}
	}
	require.Positive(t, p)
	return c1Track(base, r.Jobs, evs, p, p, nil)
}

// A delivered build target the user sold or moved out of the stock places is
// no drift: Plan never takes a build target from the stock, so the drift plan
// counts the delivered job's units in full whatever the stock holds. The
// goal "build" spelled out is the same as the default.
func TestTrackDriftDeliveredTargetGone(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	for _, goal := range []TargetGoal{"", GoalBuild} {
		in := c1Cut(t, d, 1001, false, goal)
		got, err := Track(d, in)
		require.NoError(t, err)
		requireNoDrift(t, got, "target in stock, goal "+string(goal))

		require.Positive(t, in.Snapshots.Stock[placeA][1001])
		delete(in.Snapshots.Stock[placeA], 1001)
		got, err = Track(d, in)
		require.NoError(t, err)
		requireNoDrift(t, got, "target sold, goal "+string(goal))
	}
}

// A keep target is met from the stock, so a delivered one that left the
// stock is drift, as for an intermediate.
func TestTrackDriftDeliveredKeepTargetGone(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Cut(t, d, 1001, false, GoalKeep)
	got, err := Track(d, in)
	require.NoError(t, err)
	requireNoDrift(t, got, "keep target in stock")

	delete(in.Snapshots.Stock[placeA], 1001)
	got, err = Track(d, in)
	require.NoError(t, err)
	require.NotEmpty(t, got.Drift)
	require.Equal(t, "1001:1", got.Drift[0].Node)
}

// A type that is a build target and also an input of other jobs is one node
// for both uses: its delivered units count in full only up to the build
// target's quantity, the rest only as far as the stock holds them. Removing
// the target quantity from the stock is no drift; removing more leaves the
// consumers short, which is drift (C1: never silently applied).
func TestTrackDriftDeliveredTargetAlsoInput(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Input(37)
	in.Targets = append(in.Targets, TargetInput{TypeID: 1002, Quantity: 15})
	cut := c1CutIn(t, d, in, 1002, true)
	held := cut.Snapshots.Stock[placeA][1002]
	require.Equal(t, int64(89), held)
	for _, gone := range []int64{0, 15} {
		in := cut
		in.Snapshots.Stock = copyNested(cut.Snapshots.Stock)
		in.Snapshots.Stock[placeA][1002] = held - gone
		got, err := Track(d, in)
		require.NoError(t, err)
		requireNoDrift(t, got, "removed "+strconv.FormatInt(gone, 10))
	}
	for _, gone := range []int64{16, 30, 89} {
		in := cut
		in.Snapshots.Stock = copyNested(cut.Snapshots.Stock)
		in.Snapshots.Stock[placeA][1002] = held - gone
		got, err := Track(d, in)
		require.NoError(t, err)
		msg := "removed " + strconv.FormatInt(gone, 10)
		require.Len(t, got.Drift, 1, msg)
		require.Equal(t, "1002:1", got.Drift[0].Node, msg)
		require.Zero(t, got.Drift[0].BasisRuns, msg)
		require.Equal(t, gone-15, got.Drift[0].LiveRuns, msg)
		require.Equal(t, 1, codeCount(got.Warnings)["replan_suggested"], msg)
	}
}

// A build target whose type the revision also claims from the stock for its
// consumers: 1002 x15 is a build target and 1001 x37 needs 74 of 1002, of
// which the stock read at revision time held 10 (claimed; Plan never takes a
// build target from the stock). After the last 1002 delivery the stock holds
// the 10 claimed and the 79 made. Selling the 15 target units is no drift:
// the delivered entries must not count the claimed 10 as their own units.
// Selling more is drift for exactly the units beyond the target.
func TestTrackDriftTargetWithClaimedStock(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Input(37)
	in.Targets = append(in.Targets, TargetInput{TypeID: 1002, Quantity: 15})
	cut := c1CutOn(t, d, in, map[int64]map[int32]int64{placeA: {3001: 1200, 1002: 10}}, 1002, true)
	require.Contains(t, cut.Revision.Basis.Claims, StockClaim{TypeID: 1002, Place: placeA, Quantity: 10})
	held := cut.Snapshots.Stock[placeA][1002]
	require.Equal(t, int64(89), held)
	for _, gone := range []int64{0, 5, 15} {
		in := cut
		in.Snapshots.Stock = copyNested(cut.Snapshots.Stock)
		in.Snapshots.Stock[placeA][1002] = held - gone
		got, err := Track(d, in)
		require.NoError(t, err)
		requireNoDrift(t, got, "removed "+strconv.FormatInt(gone, 10))
	}
	for _, gone := range []int64{16, 25} {
		in := cut
		in.Snapshots.Stock = copyNested(cut.Snapshots.Stock)
		in.Snapshots.Stock[placeA][1002] = held - gone
		got, err := Track(d, in)
		require.NoError(t, err)
		msg := "removed " + strconv.FormatInt(gone, 10)
		require.Len(t, got.Drift, 1, msg)
		require.Equal(t, "1002:1", got.Drift[0].Node, msg)
		require.Equal(t, gone-15, got.Drift[0].LiveRuns, msg)
		require.Equal(t, 1, codeCount(got.Warnings)["replan_suggested"], msg)
	}
}

// A type with a keep target beside its build target: only the build
// quantity counts in full; the keep quantity is met from the stock, so a
// missing keep unit drifts as an intermediate's does.
func TestTrackDriftDeliveredKeepAndBuildTarget(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Input(37)
	in.Targets = append(in.Targets,
		TargetInput{TypeID: 1002, Quantity: 15},
		TargetInput{TypeID: 1002, Quantity: 10, Goal: GoalKeep})
	cut := c1CutIn(t, d, in, 1002, true)
	held := cut.Snapshots.Stock[placeA][1002]
	require.Equal(t, int64(99), held)
	for _, gone := range []int64{0, 15} {
		in := cut
		in.Snapshots.Stock = copyNested(cut.Snapshots.Stock)
		in.Snapshots.Stock[placeA][1002] = held - gone
		got, err := Track(d, in)
		require.NoError(t, err)
		requireNoDrift(t, got, "removed "+strconv.FormatInt(gone, 10))
	}
	in2 := cut
	in2.Snapshots.Stock = copyNested(cut.Snapshots.Stock)
	in2.Snapshots.Stock[placeA][1002] = held - 25
	got, err := Track(d, in2)
	require.NoError(t, err)
	require.Len(t, got.Drift, 1)
	require.Equal(t, "1002:1", got.Drift[0].Node)
	require.Equal(t, int64(10), got.Drift[0].LiveRuns)
	require.Equal(t, 1, codeCount(got.Warnings)["replan_suggested"])
}

// A delivered intermediate that something outside the project took from the
// stock is drift: its job's units count only as far as the stock still holds
// them, so the drift plan builds them again.
func TestTrackDriftDeliveredIntermediateGone(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Cut(t, d, 1002, true, "")
	got, err := Track(d, in)
	require.NoError(t, err)
	requireNoDrift(t, got, "intermediate in stock")

	held := in.Snapshots.Stock[placeA][1002]
	require.Positive(t, held)
	in.Snapshots.Stock[placeA][1002] = held - 10
	got, err = Track(d, in)
	require.NoError(t, err)
	require.Len(t, got.Drift, 1)
	require.Equal(t, "1002:1", got.Drift[0].Node)
	require.Zero(t, got.Drift[0].BasisRuns)
	require.Equal(t, int64(10), got.Drift[0].LiveRuns)
}

// A claim of 1002 in the stock read plus a linked 1002 job delivered after
// the read is no drift: the drift plan's stock is the read corrected by the
// gaps (the delivery adds its units), so the delivered units the WIP entry
// marks as in stock are there beside the claim.
func TestTrackDriftClaimAndLateDelivery(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	r, tin := revisionOf(t, d, c1Input(30), Snapshots{Stock: map[int64]map[int32]int64{placeA: {3001: 1000, 1002: 10}}})
	require.Contains(t, r.StockTaken, StockClaim{TypeID: 1002, Place: placeA, Quantity: 10})
	var j *PlanJob
	for i := range r.Jobs {
		if r.Jobs[i].TypeID == 1002 {
			j = &r.Jobs[i]
			break
		}
	}
	require.NotNil(t, j)
	tin.Revision.CreatedAt, tin.Now, tin.StockAsOf = 1000, 10_000, 3000
	bp, prod, runs, start, done, fac := j.BlueprintTypeID, j.TypeID, j.Runs, int64(2000), int64(4000), int64(placeA)
	tin.Jobs = []TrackJob{{JobID: 601, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs, Status: "delivered",
		StartAt: &start, EndAt: &done, CompletedAt: &done, FacilityID: &fac, PlaceID: &fac,
		Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true}}
	tin.Facts = []TrackFact{{ID: "f1", At: 1500, Kind: "job_linked", JobKey: j.ID, ESIJobID: 601}}
	stock := copyNested(tin.Snapshots.Stock)
	for _, q := range inputs(j, nil) {
		stock[placeA][q.TypeID] -= q.Quantity
	}
	tin.Snapshots.Stock = stock
	got, err := Track(d, tin)
	require.NoError(t, err)
	requireNoDrift(t, got, "claim and a delivery after the read")
}

// Units of a claim that another project, or the market, took give drift:
// the live stock lacks the 1002 x10 the revision claimed, so the live plan
// builds 20 runs of 1002 where the basis open jobs build 10.
func TestTrackDriftOutsideConsumption(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Input(10)
	_, tin := revisionOf(t, d, in, Snapshots{Stock: map[int64]map[int32]int64{placeA: {3001: 200, 1002: 10}}})
	tin.Revision.CreatedAt, tin.Now = 1000, 10_000
	tin.Snapshots.Stock = map[int64]map[int32]int64{placeA: {3001: 150}}

	got, err := Track(d, tin)
	require.NoError(t, err)
	require.Equal(t, []TrackDrift{{Node: "1002:1", BasisRuns: 10, LiveRuns: 20}}, got.Drift)
	cc := codeCount(got.Warnings)
	require.Equal(t, 1, cc["replan_suggested"])
	require.Zero(t, cc["drift_deferred"])
	for _, w := range got.Warnings {
		if w.Code == "replan_suggested" {
			require.Equal(t, SeverityWarn, w.Severity)
			require.Equal(t, "replan", w.Action)
			require.Equal(t, "1 nodes differ from the live plan", w.Detail)
		} else {
			require.Empty(t, w.Action, w.Code)
		}
	}

	// An open ask on the node defers it: two rows fit 1002:1:1.
	for _, id := range []int64{901, 902} {
		bp, prod, runs, start, end, fac := int32(2002), int32(1002), int64(10), int64(2000), int64(50_000), int64(placeA)
		tin.Jobs = append(tin.Jobs, TrackJob{
			JobID: id, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs, Status: "active",
			StartAt: &start, EndAt: &end, FacilityID: &fac, Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true,
		})
	}
	got, err = Track(d, tin)
	require.NoError(t, err)
	require.NotEmpty(t, got.Ask)
	require.Empty(t, got.Drift)
	cc = codeCount(got.Warnings)
	require.Zero(t, cc["replan_suggested"])
	require.Equal(t, 1, cc["drift_deferred"])
}

// A price flip on a node the engine chose: the default bought 1001, the live
// plan (the default's decision dropped) builds it. A user's choice is kept,
// so there is no drift.
func TestTrackDriftEngineChoice(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := netInput("")
	in.StockPlaces = []int64{placeA}
	k := NodeKey{Type: 1001, Activity: 1}
	in.Decisions = map[NodeKey]NodeDecision{k: {Choice: ChoiceBuy, DecidedBy: "default"}}
	_, tin := revisionOf(t, d, in, Snapshots{Stock: stockAt(placeA, 3001, 1000)})

	got, err := Track(d, tin)
	require.NoError(t, err)
	require.Len(t, got.Drift, 1)
	require.Equal(t, TrackDrift{Node: "1001:1", BasisRuns: 0, LiveRuns: got.Drift[0].LiveRuns, Choice: "build"}, got.Drift[0])
	require.Positive(t, got.Drift[0].LiveRuns)
	require.Equal(t, 1, codeCount(got.Warnings)["replan_suggested"])

	tin.Input.Decisions = map[NodeKey]NodeDecision{k: {Choice: ChoiceBuy, DecidedBy: "user"}}
	got, err = Track(d, tin)
	require.NoError(t, err)
	requireNoDrift(t, got, "a user's buy is kept")
}

// The deferral rules on drift itself: a node with an open ask, with an
// unmatched running row, or an invention, copy or research node with a
// linked job gives drift_deferred and no entry; a manufacturing node with a
// linked job still drifts.
func TestTrackDriftDeferred(t *testing.T) {
	job := func(id string, typ int32, act int8, runs int64) PlanJob {
		return PlanJob{ID: id, TypeID: typ, Activity: act, Runs: runs}
	}
	node := func(typ int32, act int8, kind NodeKind) PlanNode {
		return PlanNode{Key: NodeKey{Type: typ, Activity: ActivityID(act)}, TypeID: typ, Activity: act, Kind: kind}
	}
	jobs := []PlanJob{
		job("1001:1:1", 1001, 1, 10), job("1001:1:2", 1001, 1, 10),
		job("1002:1:1", 1002, 1, 10),
		job("2003:8:1", 2003, 8, 5),
		job("2001:5:1", 2001, 5, 3),
	}
	basis := &PlanResult{Jobs: jobs, Nodes: []PlanNode{
		node(1001, 1, KindManufacturing), node(1002, 1, KindManufacturing), node(2003, 8, KindInvention), node(2001, 5, KindCopy),
	}}
	live := &PlanResult{Jobs: []PlanJob{
		job("1001:1:3", 1001, 1, 4), job("1002:1:2", 1002, 1, 20), job("2003:8:2", 2003, 8, 9), job("2001:5:2", 2001, 5, 6),
	}, Nodes: basis.Nodes}
	states := make([]TrackJobState, len(jobs))
	for i, j := range jobs {
		states[i].ID = j.ID
	}

	// No link, no ask, no row: every node drifts.
	got, ws := drift(jobs, states, nil, basis, live, nil, nil)
	require.Equal(t, []TrackDrift{
		{Node: "1001:1", BasisRuns: 20, LiveRuns: 4},
		{Node: "1002:1", BasisRuns: 10, LiveRuns: 20},
		{Node: "2001:5", BasisRuns: 3, LiveRuns: 6},
		{Node: "2003:8", BasisRuns: 5, LiveRuns: 9},
	}, got)
	require.Equal(t, map[string]int{"replan_suggested": 1}, codeCount(ws))

	// The linked jobs leave the basis runs; invention and copy with a link
	// defer, manufacturing with a link drifts.
	links := map[string]trackLink{"1001:1:1": {ESIJobID: 1}, "2003:8:1": {ESIJobID: 2}, "2001:5:1": {ESIJobID: 3}}
	states[0].State, states[3].State, states[4].State = "running", "running", "delivered"
	got, ws = drift(jobs, states, links, basis, live, []TrackAsk{{JobKey: "1002:1:1", Reason: "several", Candidates: []int64{7, 8}}}, nil)
	require.Equal(t, []TrackDrift{{Node: "1001:1", BasisRuns: 10, LiveRuns: 4}}, got)
	cc := codeCount(ws)
	require.Equal(t, 1, cc["replan_suggested"])
	require.Equal(t, 3, cc["drift_deferred"])

	// An unmatched running row on a node defers it.
	states = make([]TrackJobState, len(jobs))
	for i, j := range jobs {
		states[i].ID = j.ID
	}
	got, ws = drift(jobs, states, nil, basis, live, nil, []string{"1001:1", "1002:1", "2003:8", "2001:5"})
	require.Empty(t, got)
	require.NotNil(t, got)
	require.Equal(t, map[string]int{"drift_deferred": 4}, codeCount(ws))

	// Equal runs are no drift; a delivered or cancelled job leaves the basis.
	states[2].State = "cancelled"
	live2 := &PlanResult{Jobs: []PlanJob{job("1001:1:3", 1001, 1, 20), job("2003:8:2", 2003, 8, 5), job("2001:5:2", 2001, 5, 3)}, Nodes: basis.Nodes}
	got, ws = drift(jobs, states, nil, basis, live2, nil, nil)
	require.Empty(t, got)
	require.Empty(t, ws)
	states[1].State = "delivered"
	live2.Jobs[0].Runs = 10
	got, ws = drift(jobs, states, nil, basis, live2, nil, nil)
	require.Empty(t, got)
	require.Empty(t, ws)
}

// The drift plan's WIP and stock at the edges: a linked job whose row was
// cancelled feeds nothing; a delivered job with no place is in the stock
// read only when delivered before it (else it is coming, not delivered); a
// pool entry below zero reads as no stock.
func TestTrackDriftWIPEdges(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Input(10)
	in.Manufacturing.PlaceID = 0
	_, tin := revisionOf(t, d, in, Snapshots{Stock: stockAt(placeA, 3001, 200)})
	tin.Revision.CreatedAt, tin.Now, tin.StockAsOf = 1000, 10_000, 600
	mk := func(id int64, status string, done int64) TrackJob {
		bp, prod, runs, start := int32(2002), int32(1002), int64(10), int64(500)
		return TrackJob{JobID: id, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs, Status: status,
			StartAt: &start, EndAt: &done, CompletedAt: &done, Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true}
	}
	link := []TrackFact{{ID: "f1", At: 400, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 301}}
	core := func(row TrackJob, stock map[int64]map[int32]int64) *trackRun {
		t.Helper()
		tin.Jobs, tin.Facts, tin.Snapshots.Stock = []TrackJob{row}, link, stock
		r, err := trackCore(d, tin)
		require.NoError(t, err)
		return r
	}

	r := core(mk(301, "cancelled", 550), stockAt(placeA, 3001, 200))
	require.NotContains(t, r.nc.driftWIP(r.match), "1002:1:1")

	// Delivered after the read at no place: the drift's pool holds it at
	// place 0 (arrived, place unknown), so it is delivered, all of it (E1
	// review; it was coming before 2.3.0).
	r = core(mk(301, "delivered", 2000), stockAt(placeA, 3001, 200))
	require.Equal(t, WIPEntry{Done: 10, Delivered: 10}, r.nc.driftWIP(r.match)["1002:1:1"])
	places, stock := r.nc.driftStock()
	require.Equal(t, []int64{placeA, 0}, places)
	require.Equal(t, map[int64]map[int32]int64{placeA: {3001: 200}, 0: {1002: 10}}, stock)
	// Delivered before the read at no place: as far as the stock holds it.
	r = core(mk(301, "delivered", 550), map[int64]map[int32]int64{placeA: {3001: 200, 1002: 6}})
	require.Equal(t, WIPEntry{Done: 6, Delivered: 6}, r.nc.driftWIP(r.match)["1002:1:1"])

	// Started after the read with less stock than it takes: no entry below 0.
	r = core(func() TrackJob { j := mk(301, "active", 50_000); s := int64(700); j.StartAt = &s; return j }(), stockAt(placeA, 3001, 1))
	places, stock = r.nc.driftStock()
	require.Equal(t, []int64{placeA}, places)
	require.Equal(t, map[int64]map[int32]int64{}, stock)
}

// A choice: a node built in the basis and bought live carries the live
// choice; a node with no choice on either side carries none.
func TestTrackDriftChoice(t *testing.T) {
	k := NodeKey{Type: 1002, Activity: 1}
	built := &PlanResult{Jobs: []PlanJob{{ID: "1002:1:1", TypeID: 1002, Activity: 1, Runs: 10}},
		Nodes: []PlanNode{{Key: k, TypeID: 1002, Activity: 1, Kind: KindManufacturing}}}
	bought := &PlanResult{Jobs: []PlanJob{}, Nodes: []PlanNode{{Key: NodeKey{Type: 1002}, TypeID: 1002, Kind: KindLeaf, RebuildKey: &k}}}
	states := []TrackJobState{{ID: "1002:1:1"}}
	got, _ := drift(built.Jobs, states, nil, built, bought, nil, nil)
	require.Equal(t, []TrackDrift{{Node: "1002:1", BasisRuns: 10, LiveRuns: 0, Choice: "buy"}}, got)
	require.Equal(t, "build", choiceOf(built, k))
	require.Equal(t, "buy", choiceOf(bought, k))
	require.Empty(t, choiceOf(&PlanResult{}, k))
}

// Other WIP: an unmatched running row of 1002 started before the revision.
// Off, the live plan ignores it and matches the basis; on, it counts as WIP,
// so 1002 drifts, and the node, which has an unmatched row, is deferred.
func TestTrackDriftOtherWIP(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	_, tin := revisionOf(t, d, c1Input(10), Snapshots{Stock: stockAt(placeA, 3001, 200)})
	tin.Revision.CreatedAt, tin.Now, tin.StockAsOf = 1000, 10_000, 600
	bp, prod, runs, start, end, fac := int32(2002), int32(1002), int64(10), int64(500), int64(20_000), int64(placeA)
	tin.Jobs = []TrackJob{{JobID: 401, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs, Status: "active",
		StartAt: &start, EndAt: &end, FacilityID: &fac, Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true}}

	got, err := Track(d, tin)
	require.NoError(t, err)
	requireNoDrift(t, got, "other WIP off")

	tin.Options.OtherWIP = true
	got, err = Track(d, tin)
	require.NoError(t, err)
	require.Empty(t, got.Drift)
	cc := codeCount(got.Warnings)
	require.Equal(t, 1, cc["drift_deferred"])
	require.Zero(t, cc["replan_suggested"])
	for _, w := range got.Warnings {
		if w.Code == "drift_deferred" {
			require.Equal(t, "1002:1", w.Node)
		}
	}
}

// The other-WIP key never reuses an ordinal of the node's jobs or carried
// keys, and the WIP of the drift plan carries each row's done units, place
// and time left.
func TestTrackDriftWIPEntries(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	_, tin := revisionOf(t, d, c1Input(10), Snapshots{Stock: stockAt(placeA, 3001, 200)})
	tin.Revision.CreatedAt, tin.Now, tin.StockAsOf = 1000, 10_000, 600
	tin.Options.OtherWIP = true
	mk := func(id int64, status string, start, end int64) TrackJob {
		bp, prod, runs, fac, place := int32(2002), int32(1002), int64(4), int64(placeA), int64(placeB)
		return TrackJob{JobID: id, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs, Status: status,
			StartAt: &start, EndAt: &end, FacilityID: &fac, PlaceID: &place, Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true}
	}
	tin.Jobs = []TrackJob{mk(401, "active", 500, 20_000), mk(402, "active", 600, 5_000), mk(403, "delivered", 400, 900)}
	r, err := trackCore(d, tin)
	require.NoError(t, err)
	require.Equal(t, []int64{401, 402}, r.match.Unmatched)
	require.Equal(t, []string{"1002:1", "1002:1"}, r.match.UnmatchedNodes)
	w := r.nc.driftWIP(r.match)
	require.Equal(t, map[string]WIPEntry{
		"1002:1:3": {Done: 4, Place: placeB, ReadyAt: 10},
		"1002:1:4": {Done: 4, Place: placeB},
	}, w)
}

// The buy hints: a buy the live list no longer has looks done, one it buys
// less of is partly done, one marked done gets no hint.
func TestTrackDriftStepHints(t *testing.T) {
	basis := []BuyItem{{TypeID: 3001, Quantity: 100}, {TypeID: 3002, Quantity: 50}, {TypeID: 3003, Quantity: 10}, {TypeID: 3004, Quantity: 5}}
	live := []BuyItem{{TypeID: 3002, Quantity: 20}, {TypeID: 3003, Quantity: 10}, {TypeID: 3004, Quantity: 1}}
	f := foldedFacts{Steps: map[string]factMark{buyStepKey(3004): {State: "done", Quantity: 5}}}
	require.Equal(t, map[string]string{
		buyStepKey(3001): "looks_done",
		buyStepKey(3002): "partly",
	}, stepHints(basis, live, f))
}

// Plan reads input.assignmentUnit since 2.2.0, so Track's warnings carry no
// input_not_used for it; other carried fields keep theirs.
func TestTrackAssignmentUnitNotWarned(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := c1Cut(t, d, 1001, false, "")
	in.Input.AssignmentUnit = map[string]AssignmentUnit{"1001:1": {Member: "m"}}
	in.Input.Reserve = &ReserveInput{Priority: 1}
	got, err := Track(d, in)
	require.NoError(t, err)
	var details []string
	for _, w := range got.Warnings {
		if w.Code == "input_not_used" {
			details = append(details, w.Detail)
		}
	}
	require.Equal(t, []string{"reserve is accepted but not used yet"}, details)
}

// The seconds left of a running row round up: a row that ends 1500 ms from
// now is ready in 2 s, never 1 s (the job is not done at 1 s).
func TestTrackDriftReadyAtRoundsUp(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	_, tin := revisionOf(t, d, c1Input(10), Snapshots{Stock: stockAt(placeA, 3001, 200)})
	tin.Revision.CreatedAt, tin.Now, tin.StockAsOf = 1000, 10_000, 600
	bp, prod, runs, start, end := int32(2002), int32(1002), int64(10), int64(500), int64(11_500)
	tin.Jobs = []TrackJob{{JobID: 301, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs, Status: "active",
		StartAt: &start, EndAt: &end, Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true}}
	tin.Facts = []TrackFact{{ID: "f1", At: 400, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 301}}
	r, err := Track(d, tin)
	require.NoError(t, err)
	require.Equal(t, int64(2), r.ReplanBase.WIP["1002:1:1"].ReadyAt)
}
