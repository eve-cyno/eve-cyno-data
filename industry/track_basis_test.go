package industry

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// revisionOf is the Track call of a revision planned from in on snap with
// frozen input: the basis is the plan's claims, carried units and decisions,
// copied as Plan returned them. The live snapshot keeps snap.
func revisionOf(t *testing.T, d *Data, in PlanInput, snap Snapshots) (*PlanResult, TrackInput) {
	t.Helper()
	in.Frozen = &PlanFrozen{}
	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	raw, err := json.Marshal(TrackBasis{Claims: r.StockTaken, Carried: r.Carried, Frozen: r.Frozen})
	require.NoError(t, err)
	var b TrackBasis
	require.NoError(t, json.Unmarshal(raw, &b))
	stored := in
	stored.Frozen = nil
	live := snap
	live.WIP = nil
	return r, TrackInput{Input: stored, Snapshots: live, Revision: TrackRevision{Rev: 1, Basis: &b}}
}

func codeCount(ws []PlanWarning) map[string]int {
	out := map[string]int{}
	for _, w := range ws {
		out[w.Code]++
	}
	return out
}

func requireSameJobs(t *testing.T, want, got *PlanResult) {
	t.Helper()
	j1, n1 := frozenView(want)
	j2, n2 := frozenView(got)
	require.Equal(t, j1, j2, "the basis jobs are the revision's")
	require.Equal(t, n1, n2, "the basis nodes are the revision's")
}

// The basis plan replays the revision: its claims, its carried units (a
// zero-unit key and an invention key included, so the ordinals hold) and
// its decisions give the revision's jobs.
func TestTrackBasisRoundTrip(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 200})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{
		Stock: map[int64]map[int32]int64{placeA: {3001: 700, 3002: 50, 3003: 50, 3004: 50, 3005: 50, 3006: 50}},
		WIP:   map[string]WIPEntry{"1003:1:1": {Done: 0}, "2003:8:1": {Done: 3}},
	}
	r, tin := revisionOf(t, d, in, snap)
	require.Contains(t, r.Carried, "1003:1:1")
	require.Equal(t, int64(0), r.Carried["1003:1:1"])
	require.Contains(t, r.Carried, "2003:8:1")
	require.NotEmpty(t, r.StockTaken)

	got, info, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.False(t, info.Missing)
	requireSameJobs(t, r, got)
	require.Equal(t, r.StockTaken, got.StockTaken)
	require.Equal(t, r.Carried, got.Carried)
	require.Equal(t, r.Frozen, got.Frozen)
	for _, j := range got.Jobs {
		if j.TypeID == 1003 && j.Activity == 1 {
			require.NotEqual(t, "1003:1:1", j.ID, "a carried key's ordinal is not reused")
		}
	}
	require.Empty(t, codeCount(info.Warnings), "a clean basis warns nothing")

	tr, err := Track(d, tin)
	require.NoError(t, err)
	requireSameJobs(t, r, &tr.Plan)
}

// The live skills (here the revision input's own, refreshed by the plugin)
// and the live stock do not move the basis: the frozen decisions hold.
func TestTrackBasisLiveSkills(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 5000})
	in.Split = SplitPolicy{ThirtyDays: true}
	in.StockPlaces = []int64{placeA}
	r, tin := revisionOf(t, d, in, Snapshots{Stock: stockAt(placeA, 3001, 1000)})
	require.Len(t, jobsOf(r, 1001), 2)

	tin.Input.Skills.Industry, tin.Input.Skills.AdvancedIndustry = 5, 5
	tin.Snapshots.Stock = stockAt(placeA, 3001, 900_000)
	got, _, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	requireSameJobs(t, r, got)

	// Not vacuous: without the frozen decisions the same change moves it.
	tin.Revision.Basis.Frozen = nil
	moved, _, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.Len(t, jobsOf(moved, 1001), 1)
}

// An owned copy the revision used and that is gone now leaves the job ids
// and runs where they were.
func TestTrackBasisCopyRemoved(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 100})
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{Blueprints: []BlueprintSnap{{Type: 2001, ME: 4, TE: 6, Runs: 30, IsCopy: true, Place: placeA}}}
	r, tin := revisionOf(t, d, in, snap)
	require.Contains(t, r.Frozen.Blueprints, int32(2001))

	tin.Snapshots.Blueprints = nil
	got, _, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	requireSameJobs(t, r, got)
	tr, err := Track(d, tin)
	require.NoError(t, err)
	requireSameJobs(t, r, &tr.Plan)

	// Not vacuous: without the frozen decisions the removed copy moves it.
	tin.Revision.Basis.Frozen = nil
	moved, _, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	j1, n1 := frozenView(r)
	jm, nm := frozenView(moved)
	require.False(t, equalViews(j1, n1, jm, nm), "the removed copy moves the basis without frozen")
	tr, err = Track(d, tin)
	require.NoError(t, err)
	jt, nt := frozenView(&tr.Plan)
	require.False(t, equalViews(j1, n1, jt, nt), "the removed copy moves the Track plan without frozen")
}

// A Frozen in the stored input is never replayed: with a basis without
// frozen and in the basis_missing fallback the basis plan is the one with no
// frozen input (no frozen output, the live ownership read).
func TestTrackBasisIgnoresInputFrozen(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 100})
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{Blueprints: []BlueprintSnap{{Type: 2001, ME: 4, TE: 6, Runs: 30, IsCopy: true, Place: placeA}}}
	_, tin := revisionOf(t, d, in, snap)
	tin.Revision.Basis.Frozen = nil
	clean, _, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.Nil(t, clean.Frozen)

	// A stray frozen that owns nothing would drop the live copy if replayed.
	tin.Input.Frozen = &PlanFrozen{Blueprints: map[int32]FrozenOwned{}, RunCaps: map[NodeKey][]int64{{Type: 1001, Activity: 1}: {1}}}
	got, _, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.Nil(t, got.Frozen, "the stored input's frozen is not replayed")
	requireSameJobs(t, clean, got)

	tin.Revision.Basis = nil
	want, info, err := trackBasis(d, TrackInput{Input: in, Snapshots: tin.Snapshots, Revision: tin.Revision}, nil)
	require.NoError(t, err)
	require.True(t, info.Missing)
	got, _, err = trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.Nil(t, got.Frozen, "the fallback does not replay the stored input's frozen")
	requireSameJobs(t, want, got)
}

// More copies than maxJobsPerNode are owned, the plan uses one: Plan's
// frozen output holds that one and passes the Track basis validation, so a
// large blueprint snapshot round-trips into a revision.
func TestTrackBasisManyOwnedCopies(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 10})
	in.StockPlaces = []int64{placeA}
	bps := make([]BlueprintSnap, 0, maxJobsPerNode+1)
	for range maxJobsPerNode + 1 {
		bps = append(bps, BlueprintSnap{Type: 2001, ME: 10, TE: 20, Runs: 300, IsCopy: true, Place: placeA})
	}
	r, tin := revisionOf(t, d, in, Snapshots{Blueprints: bps})
	require.Equal(t, map[int32]FrozenOwned{2001: {Copies: []FrozenCopy{{Runs: 10, ME: 10, TE: 20}}}}, r.Frozen.Blueprints)
	require.NoError(t, validateTrack(tin))
	tr, err := Track(d, tin)
	require.NoError(t, err)
	requireSameJobs(t, r, &tr.Plan)
}

// A revision written before 2.1.0 (basis null on the wire) falls back to the
// live stock and the linked WIP, and warns basis_missing.
func TestTrackBasisMissing(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := netInput("")
	in.StockPlaces = []int64{placeA}
	var rev TrackRevision
	require.NoError(t, json.Unmarshal([]byte(`{"rev":1,"createdAt":0,"basis":null}`), &rev))
	require.Nil(t, rev.Basis)
	tin := TrackInput{Input: in, Snapshots: Snapshots{Stock: stockAt(placeA, 3001, 2000)}, Revision: rev}

	got, info, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.True(t, info.Missing)
	require.Equal(t, 1, codeCount(info.Warnings)["basis_missing"])
	require.Equal(t, SeverityWarn, warningSeverity["basis_missing"])
	want := planSnap(t, in, Snapshots{Stock: stockAt(placeA, 3001, 2000)})
	requireSameJobs(t, want, got)

	linked := map[string]WIPEntry{"1001:1:1": {Done: 100}}
	got, _, err = trackBasis(d, tin, linked)
	require.NoError(t, err)
	want = planSnap(t, in, Snapshots{Stock: stockAt(placeA, 3001, 2000), WIP: linked})
	requireSameJobs(t, want, got)
	require.Equal(t, int64(100), got.Carried["1001:1:1"], "the linked WIP is read")

	tr, err := Track(d, tin)
	require.NoError(t, err)
	require.Contains(t, codeCount(tr.Warnings), "basis_missing")
}

// A claim at a place outside StockPlaces warns claims_not_ticked; a claim of
// a type the plan does not need, or above the need, warns
// claim_beyond_demand. A claim the plan takes in full warns nothing.
func TestTrackBasisClaimsBound(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := netInput("")
	in.StockPlaces = []int64{placeA}
	r, tin := revisionOf(t, d, in, Snapshots{Stock: stockAt(placeA, 3001, 1000)})
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: placeA, Quantity: 1000}}, r.StockTaken)
	_, info, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.Empty(t, codeCount(info.Warnings))

	need := int64(0)
	for _, n := range r.Nodes {
		if n.TypeID == 3001 {
			need = n.Demand
		}
	}
	require.Positive(t, need)
	cases := []struct {
		name   string
		claims []StockClaim
		want   map[string]int
	}{
		{"unticked place", []StockClaim{{TypeID: 3001, Place: placeA, Quantity: 1000}, {TypeID: 3001, Place: placeB, Quantity: 5}},
			map[string]int{"claims_not_ticked": 1}},
		{"type outside the plan", []StockClaim{{TypeID: 3001, Place: placeA, Quantity: 1000}, {TypeID: 3006, Place: placeA, Quantity: 5}},
			map[string]int{"claim_beyond_demand": 1}},
		{"above the need", []StockClaim{{TypeID: 3001, Place: placeA, Quantity: need + 1}},
			map[string]int{"claim_beyond_demand": 1}},
		{"exactly the need", []StockClaim{{TypeID: 3001, Place: placeA, Quantity: need}}, map[string]int{}},
		{"a zero claim", []StockClaim{{TypeID: 3001, Place: placeA, Quantity: 1000}, {TypeID: 3006, Place: placeA, Quantity: 0}},
			map[string]int{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tc := tin
			b := *tin.Revision.Basis
			b.Claims = c.claims
			tc.Revision.Basis = &b
			_, info, err := trackBasis(d, tc, nil)
			require.NoError(t, err)
			require.Equal(t, c.want, codeCount(info.Warnings))
			for code := range c.want {
				require.Equal(t, SeverityWarn, warningSeverity[code])
			}
			tr, err := Track(d, tc)
			require.NoError(t, err)
			for code := range c.want {
				require.Contains(t, codeCount(tr.Warnings), code, "Track carries the claim warnings")
			}
		})
	}
}

// The drift plan is the live one: live stock, the linked WIP, no frozen
// decisions, and the decisions the defaults took dropped (a user's kept).
func TestTrackBasisDriftPlan(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := netInput("")
	in.StockPlaces = []int64{placeA}
	k := NodeKey{Type: 1001, Activity: 1}
	in.Decisions = map[NodeKey]NodeDecision{k: {Choice: ChoiceBuy, DecidedBy: "default"}}
	_, tin := revisionOf(t, d, in, Snapshots{Stock: stockAt(placeA, 3001, 1000)})
	tin.Snapshots.Stock = stockAt(placeA, 3001, 3000)

	_, info, err := trackBasis(d, tin, nil)
	require.NoError(t, err)
	require.Nil(t, info.Live, "trackFold plans the drift once, after the links")
	_, info, err = trackPlans(d, tin)
	require.NoError(t, err)
	require.NotNil(t, info.Live)
	require.Nil(t, info.Live.Frozen, "the drift plan holds no frozen decisions")
	liveIn := in
	liveIn.Decisions = nil
	want := planSnap(t, liveIn, Snapshots{Stock: stockAt(placeA, 3001, 3000)})
	requireSameJobs(t, want, info.Live)

	tin.Input.Decisions = map[NodeKey]NodeDecision{k: {Choice: ChoiceBuy, DecidedBy: "user"}}
	_, info, err = trackPlans(d, tin)
	require.NoError(t, err)
	liveIn.Decisions = tin.Input.Decisions
	want = planSnap(t, liveIn, Snapshots{Stock: stockAt(placeA, 3001, 3000)})
	requireSameJobs(t, want, info.Live)
}

func oneRunCopies(typ int32, n int) []BlueprintSnap {
	bps := make([]BlueprintSnap, 0, n)
	for range n {
		bps = append(bps, BlueprintSnap{Type: typ, ME: 10, TE: 20, Runs: 1, IsCopy: true, Place: placeA})
	}
	return bps
}

// A node blocked with job_limit keeps the copies its segments recorded: 100,001
// one-run owned copies of 2001 for 100,001 runs of 1001 give more frozen
// copies than maxJobsPerNode, yet Plan's frozen passes validateFrozen and the
// Track basis validation (the bound is the snapshot's, maxSnapBlueprints).
func TestTrackBasisBlockedNodeManyCopies(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, maxJobsPerNode + 1})
	in.StockPlaces = []int64{placeA}
	in.Split = SplitPolicy{MaxProductionLimit: true}
	r, tin := revisionOf(t, d, in, Snapshots{Blueprints: oneRunCopies(2001, maxJobsPerNode+1)})
	requireBlocked(t, r, "job_limit", 1001)
	require.Greater(t, len(r.Frozen.Blueprints[2001].Copies), maxJobsPerNode)
	require.NoError(t, validateFrozen(r.Frozen))
	require.NoError(t, validateTrack(tin))
}

// Two nodes that each use 60,000 owned copies exceed maxJobsPerNode in total
// with no node blocked; the frozen still validates.
func TestTrackBasisTwoNodesManyCopies(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 60_000}, Target{1002, 60_000})
	in.StockPlaces = []int64{placeA}
	in.Split = SplitPolicy{MaxProductionLimit: true}
	bps := append(oneRunCopies(2001, 60_000), oneRunCopies(2002, 60_000)...)
	r, tin := revisionOf(t, d, in, Snapshots{Blueprints: bps})
	require.Empty(t, blockingCodes(r, "job_limit"))
	require.Greater(t, len(r.Frozen.Blueprints[2001].Copies)+len(r.Frozen.Blueprints[2002].Copies), maxJobsPerNode)
	require.NoError(t, validateFrozen(r.Frozen))
	require.NoError(t, validateTrack(tin))
}

// A fresh revision (no fact, no row, the live stock the planning stock)
// leaves no job blocked when a node runs at a facility with no place and
// the stock sits at two places: the jobs with no place start first and must
// not draw the stock Plan kept for the jobs at the manufacturing place
// (found by the Phase 5.1 sweep, case random/552).
func TestTrackPlaceZeroNoFalseShort(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in := miniInput(Target{1001, 42})
	in.Split, in.ME = SplitPolicy{Jobs: 4}, 10
	in.Manufacturing.PlaceID = placeA
	in.StockPlaces = []int64{placeA, placeB}
	in.Facilities = map[string]Facility{"fb": {Security: "high"}}
	in.Assign = map[string]string{"node:1002:1": "fb"}
	snap := Snapshots{Stock: map[int64]map[int32]int64{placeA: {3001: 95}, placeB: {3001: 1003, 1002: 13}}}
	_, tin := revisionOf(t, d, in, snap)
	tin.Revision.CreatedAt, tin.Now, tin.StockAsOf = 1000, 1000, 1500
	got, err := Track(d, tin)
	require.NoError(t, err)
	for _, s := range got.Jobs {
		require.NotEqual(t, "blocked", s.State, s.ID)
	}
}

// The basis plan and the drift plan keep the live busyUntil (E8): a slot
// busy until 5000 starts the job at 5000, as Plan does, and the caller's
// snapshot stays the caller's (3.9).
func TestTrackBasisKeepsBusyUntil(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	snap := Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}},
		BusyUntil: map[int64]SlotBusy{90: {Manufacturing: []int64{5000}}}}
	plan := slotsPlan(t, snap)
	in := PlanInput{Targets: TargetInputs(Target{1001, 10}), PI: PIPlanned,
		Manufacturing: Facility{Security: "high"}, Reactions: Facility{Security: "null"},
		AssignmentUnit: map[string]AssignmentUnit{"1001:1": {Member: "m1", CharacterID: 90}}}
	_, tin := revisionOf(t, d, in, snap)
	tin.Now = 0
	tr, err := Track(d, tin)
	require.NoError(t, err)
	require.NotEmpty(t, tr.Plan.Jobs)
	require.Equal(t, int64(5000), tr.Plan.Jobs[0].Start, "the busy slot delays the first job")
	require.Len(t, tr.Plan.Jobs, len(plan.Jobs))
	for i, j := range plan.Jobs {
		got := tr.Plan.Jobs[i]
		require.Equal(t, j.ID, got.ID)
		require.Equal(t, j.Start, got.Start, "job %s start", j.ID)
		require.Equal(t, j.End, got.End, "job %s end", j.ID)
	}
	tr.Plan.Jobs[0].Start = -1
	require.Equal(t, []int64{5000}, snap.BusyUntil[90].Manufacturing, "the caller's busyUntil is not touched")
	require.Equal(t, []int64{5000}, tin.Snapshots.BusyUntil[90].Manufacturing, "the Track input's busyUntil is not touched")
}
