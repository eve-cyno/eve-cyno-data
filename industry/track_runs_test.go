package industry

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The run netting of the live schedule (netRuns): 80 x 1001 on mini-track.json
// is two 40-run jobs 1001:1:1 and 1001:1:2, each taking 1002 x80, and sixteen
// 10-run 1002 jobs, all on character 90 with one manufacturing slot (and one
// reaction slot), so the jobs run one after the other and the makespan counts
// every open run.

const runsNow = 100_000 // ms

// runsPack is mini-track.json; with chain set, 1002 also takes 1101 x20 a run,
// so the reaction node 1101:11 (200 a run) feeds the 1002 jobs.
func runsPack(t *testing.T, chain bool) *Data {
	t.Helper()
	raw, err := os.ReadFile("testdata/mini-track.json")
	require.NoError(t, err)
	if chain {
		var tree map[string]any
		require.NoError(t, json.Unmarshal(raw, &tree))
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": float64(1101), "N": float64(20)})
		raw, err = json.Marshal(tree)
		require.NoError(t, err)
	}
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	return d
}

func runsInput(n int64) PlanInput {
	in := c1Input(n)
	in.AssignmentUnit = map[string]AssignmentUnit{
		"1001:1": {Member: "m1", CharacterID: 90}, "1002:1": {Member: "m1", CharacterID: 90},
		"1101:11": {Member: "m1", CharacterID: 90},
	}
	return in
}

func runsSnap() Snapshots {
	return Snapshots{
		Stock: map[int64]map[int32]int64{placeA: {3001: 1_000_000, 3002: 1_000_000, 3003: 1_000_000}},
		Slots: map[int64]SlotCount{90: {Manufacturing: 1, Reactions: 1}},
	}
}

// runsLink links job key to an ESI row of runs in status started at
// runsNow-50_000: an active row ends at runsNow+1_000, any other at
// runsNow-1_000.
func runsLink(in *TrackInput, esi int64, key string, typ, bp int32, runs int64, status string) {
	end := int64(runsNow + 1_000)
	if status != "active" {
		end = runsNow - 1_000
	}
	runsLinkAt(in, esi, key, typ, bp, runs, status, runsNow-50_000, end)
}

// runsLinkAt is runsLink with the row's start and end (and, delivered, its
// completedAt) at start and end; start 0 sends no startAt.
func runsLinkAt(in *TrackInput, esi int64, key string, typ, bp int32, runs int64, status string, start, end int64) {
	fac := int64(placeA)
	r := TrackJob{
		JobID: esi, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &typ, Runs: &runs, Status: status,
		EndAt: &end, FacilityID: &fac, PlaceID: &fac,
		Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true,
	}
	if start != 0 {
		r.StartAt = &start
	}
	if status == "delivered" {
		r.CompletedAt = &end
	}
	in.Jobs = append(in.Jobs, r)
	in.Facts = append(in.Facts, TrackFact{ID: "f" + key, At: max(start, 1_000), Kind: "job_linked", JobKey: key, ESIJobID: esi})
}

// runsNetted is the runs netRuns gives each job of runsTrackOn's revision, by
// job id.
func runsNetted(t *testing.T, d *Data, snap Snapshots, set func(in *TrackInput)) map[string]int64 {
	t.Helper()
	_, in := revisionOf(t, d, runsInput(80), snap)
	in.Revision.CreatedAt = 1000
	in.Now, in.StockAsOf = runsNow, runsNow
	set(&in)
	r, err := trackCore(d, in)
	require.NoError(t, err)
	out := map[string]int64{}
	for _, j := range netRuns(d, r.plan.Nodes, &r.nc, r.states.Skipped) {
		out[j.ID] = j.Runs
	}
	return out
}

// requireRuns: the 1002 jobs 1..len(want) have want runs after the netting.
func requireRuns(t *testing.T, got map[string]int64, want []int64, msg string) {
	t.Helper()
	for k, w := range want {
		require.Equal(t, w, got["1002:1:"+strconv.Itoa(k+1)], msg+" 1002:1:"+strconv.Itoa(k+1))
	}
}

// runsTrack is the revision of 80 x 1001 with set applied to its Track input.
func runsTrack(t *testing.T, d *Data, set func(in *TrackInput)) (*PlanResult, *TrackResult) {
	t.Helper()
	return runsTrackOn(t, d, runsSnap(), set)
}

// runsTrackOn is runsTrack with the basis planned on snap.
func runsTrackOn(t *testing.T, d *Data, snap Snapshots, set func(in *TrackInput)) (*PlanResult, *TrackResult) {
	t.Helper()
	basis, in := revisionOf(t, d, runsInput(80), snap)
	in.Revision.CreatedAt = 1000
	in.Now, in.StockAsOf = runsNow, runsNow
	set(&in)
	r, err := Track(d, in)
	require.NoError(t, err)
	return basis, r
}

// freshMakespan is a fresh Plan's makespan for n x 1001 on the same input.
func freshMakespan(t *testing.T, d *Data, n int64) int64 {
	t.Helper()
	p, err := Plan(d, runsInput(n), runsSnap())
	require.NoError(t, err)
	return p.Makespan
}

// requireScheduleSane: the critical path has only jobs of the list, and no
// job has negative slack.
func requireScheduleSane(t *testing.T, r *TrackResult, msg string) {
	t.Helper()
	ids := map[string]bool{}
	for _, s := range r.Jobs {
		ids[s.ID] = true
		require.GreaterOrEqual(t, s.Slack, int64(0), msg+" "+s.ID)
	}
	for _, id := range r.Schedule.CriticalPath {
		require.True(t, ids[id], msg+" "+id)
	}
}

// TestTrackNetRunsHeldConsumer: one of the two 1001 jobs is running, ready or
// delivered (it took its 1002 x80 from a purchase), the other is planned and
// every 1002 job is still open. The schedule gives the 1002 node only the 8
// runs the planned consumer needs, so the makespan is a fresh Plan's for the
// 40 units left (the held job ends within a second). Before the netting it
// kept all 16 jobs.
func TestTrackNetRunsHeldConsumer(t *testing.T) {
	d := runsPack(t, false)
	want := freshMakespan(t, d, 40)
	for _, key := range []string{"1001:1:1", "1001:1:2"} {
		for _, status := range []string{"active", "ready", "delivered"} {
			msg := key + " " + status
			basis, r := runsTrack(t, d, func(in *TrackInput) {
				runsLink(in, 501, key, 1001, 2001, 40, status)
			})
			require.Len(t, jobsOf(basis, 1002), 16, msg)
			require.Equal(t, want, r.Schedule.Makespan, msg)
			require.Less(t, r.Schedule.Makespan, basis.Makespan, msg)
			requireScheduleSane(t, r, msg)
			// The basis list is the fixed list: the netting only reshapes the schedule.
			require.Len(t, r.Plan.Jobs, len(basis.Jobs), msg)
			require.Len(t, jobsOf(&r.Plan, 1002), 16, msg)
		}
	}
}

// TestTrackNetRunsPartialRow: the held 1001 job ran 20 of its 40 runs, so it
// took 1002 x40 and the planned 1001 job still needs 80: 120 units, 12 open
// 1002 runs. The 20 runs nobody made are drift, not this schedule's.
func TestTrackNetRunsPartialRow(t *testing.T) {
	d := runsPack(t, false)
	basis, r := runsTrack(t, d, func(in *TrackInput) {
		runsLink(in, 501, "1001:1:1", 1001, 2001, 20, "active")
	})
	j1002, j1001 := jobsOf(basis, 1002)[0], jobsOf(basis, 1001)[1]
	require.Equal(t, 12*j1002.Seconds+j1001.Seconds, r.Schedule.Makespan)
	requireScheduleSane(t, r, "partial")
}

// TestTrackNetRunsChain: the cut of the 1002 node lowers its demand on the
// reaction node 1101:11 (16 runs of 200 for 3200 units), which is cut to the
// 8 runs the 8 open 1002 runs need: the makespan is a fresh Plan's again.
func TestTrackNetRunsChain(t *testing.T) {
	d := runsPack(t, true)
	want := freshMakespan(t, d, 40)
	basis, r := runsTrack(t, d, func(in *TrackInput) {
		runsLink(in, 501, "1001:1:1", 1001, 2001, 40, "delivered")
	})
	require.Len(t, jobsOf(basis, 1101), 1)
	require.EqualValues(t, 16, jobsOf(basis, 1101)[0].Runs)
	require.Equal(t, want, r.Schedule.Makespan)
	requireScheduleSane(t, r, "chain")
}

// TestTrackNetRunsProducerRunning: a running 1002 job is never cut. Its 10
// units are not in the stock yet, so the held consumer, which started on a
// purchase, did not take them: they go to the open consumer, which needs 70
// more, so the open 1002 jobs keep 70 runs (jobs 2..8 of 10 runs) and the
// running one ends within a second.
func TestTrackNetRunsProducerRunning(t *testing.T) {
	d := runsPack(t, false)
	set := func(in *TrackInput) {
		runsLink(in, 501, "1001:1:1", 1001, 2001, 40, "active")
		runsLink(in, 502, "1002:1:1", 1002, 2002, 10, "active")
	}
	basis, r := runsTrack(t, d, set)
	require.Equal(t, "running", netState(t, r, "1002:1:1").State)
	requireRuns(t, runsNetted(t, d, runsSnap(), set), []int64{10, 10, 10, 10, 10, 10, 10, 10, 0, 0, 0, 0, 0, 0, 0, 0}, "running")
	j1002, j1001 := jobsOf(basis, 1002)[0], jobsOf(basis, 1001)[1]
	require.Equal(t, 7*j1002.Seconds+j1001.Seconds, r.Schedule.Makespan)
	requireScheduleSane(t, r, "producer running")
}

// TestTrackNetRunsTimeOrder: the held 1001 job started on a purchase at
// -90 s and delivered at -60 s; 1002 jobs 1..8 started after it (at -50 s)
// and delivered. Their 80 units reached the stock after the held job took
// its inputs, so they are the open 1001 job's: the open 1002 jobs 9..16 are
// cut to 0 and only 1001:1:2 is left. When the 1002 jobs delivered before
// the held job started, it took them (8 more runs to make); when the held
// row has no startAt, the conservative order counts them for it too.
func TestTrackNetRunsTimeOrder(t *testing.T) {
	d := runsPack(t, false)
	link := func(consumerStart, prodStart, prodEnd int64) func(in *TrackInput) {
		return func(in *TrackInput) {
			runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 40, "delivered", consumerStart, runsNow-60_000)
			for k := int64(1); k <= 8; k++ {
				runsLinkAt(in, 510+k, "1002:1:"+strconv.FormatInt(k, 10), 1002, 2002, 10, "delivered", prodStart, prodEnd)
			}
		}
	}
	cut := []int64{10, 10, 10, 10, 10, 10, 10, 10, 0, 0, 0, 0, 0, 0, 0, 0}
	kept := []int64{10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10}

	after := link(runsNow-90_000, runsNow-50_000, runsNow-1_000)
	basis, r := runsTrack(t, d, after)
	requireRuns(t, runsNetted(t, d, runsSnap(), after), cut, "after")
	j1002, j1001 := jobsOf(basis, 1002)[0], jobsOf(basis, 1001)[1]
	require.Equal(t, j1001.Seconds, r.Schedule.Makespan)
	require.Equal(t, "1001:1:2", r.Schedule.CriticalPath[len(r.Schedule.CriticalPath)-1])
	require.NotContains(t, r.Schedule.CriticalPath, "1002:1:9")
	requireScheduleSane(t, r, "after")
	// A job cut to 0 runs has nothing to do: no urgency (the makespan as slack).
	for k := 9; k <= 16; k++ {
		s := netState(t, r, "1002:1:"+strconv.Itoa(k))
		require.Equal(t, r.Schedule.Makespan, s.Slack, s.ID)
		require.False(t, s.Critical, s.ID)
	}

	before := link(runsNow-90_000, runsNow-99_000, runsNow-95_000)
	_, r = runsTrack(t, d, before)
	requireRuns(t, runsNetted(t, d, runsSnap(), before), kept, "before")
	require.Equal(t, 8*j1002.Seconds+j1001.Seconds, r.Schedule.Makespan)

	// Delivered at the very second the consumer started: it could draw it.
	same := link(runsNow-90_000, runsNow-99_000, runsNow-90_000)
	requireRuns(t, runsNetted(t, d, runsSnap(), same), kept, "same second")

	unknown := link(0, runsNow-50_000, runsNow-1_000)
	requireRuns(t, runsNetted(t, d, runsSnap(), unknown), kept, "no start")
}

// TestTrackNetRunsUnknownStartLast: two started 1001 jobs of 20 runs, each
// taking 1002 x40. 1001:1:1 started after 1002 jobs 1..4 were delivered and
// before 5..8 were; 1001:1:2 has no known start. In start order 1001:1:1
// draws the 40 delivered before it and 1001:1:2 (last, it sees all) the
// other 40: all 80 delivered units were drawn, nothing is left in the pool,
// and the 1002 node keeps its 8 open runs. Taken the other way round,
// 1001:1:2 would draw 40 of what 1001:1:1 could have drawn, leaving 40 in
// the pool and cutting 4 open runs.
func TestTrackNetRunsUnknownStartLast(t *testing.T) {
	d := runsPack(t, false)
	set := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 20, "delivered", runsNow-90_000, runsNow-60_000)
		runsLinkAt(in, 502, "1001:1:2", 1001, 2001, 20, "delivered", 0, runsNow-30_000)
		for k := int64(1); k <= 8; k++ {
			start, end := int64(runsNow-99_000), int64(runsNow-95_000)
			if k > 4 {
				start, end = runsNow-80_000, runsNow-70_000
			}
			runsLinkAt(in, 510+k, "1002:1:"+strconv.FormatInt(k, 10), 1002, 2002, 10, "delivered", start, end)
		}
	}
	requireRuns(t, runsNetted(t, d, runsSnap(), set), []int64{10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10}, "unknown last")
}

// TestTrackNetRunsKeptStarted is the walk's shape: the held 1001 job took a
// purchase, so the netting kept 1002 jobs 1..8 (and 8 of the 16 reaction
// runs). The player then starts those 8 jobs: their output is the open 1001
// job's, so jobs 9..16 stay cut, and the reaction node, whose open consumers
// are all cut, keeps no run. The makespan stays the running jobs' second
// plus the last 1001 job.
func TestTrackNetRunsKeptStarted(t *testing.T) {
	d := runsPack(t, true)
	cut := []int64{10, 10, 10, 10, 10, 10, 10, 10, 0, 0, 0, 0, 0, 0, 0, 0}
	held := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 40, "delivered", runsNow-90_000, runsNow-60_000)
	}
	got := runsNetted(t, d, runsSnap(), held)
	requireRuns(t, got, cut, "held")
	require.EqualValues(t, 8, got["1101:11:1"])

	started := func(in *TrackInput) {
		held(in)
		for k := int64(1); k <= 8; k++ {
			runsLinkAt(in, 510+k, "1002:1:"+strconv.FormatInt(k, 10), 1002, 2002, 10, "active", runsNow-50_000, runsNow+1_000)
		}
	}
	got = runsNetted(t, d, runsSnap(), started)
	requireRuns(t, got, cut, "started")
	require.EqualValues(t, 0, got["1101:11:1"])
	basis, r := runsTrack(t, d, started)
	require.Equal(t, 1+jobsOf(basis, 1001)[1].Seconds, r.Schedule.Makespan)
	requireScheduleSane(t, r, "started")
}

// TestTrackNetRunsOverrun: the held 1001 job ran 50 runs, not 40, on a
// purchase. Its 10 extra units cut the open 1001 job to 30 runs, which need
// 60 x 1002: 6 open 1002 jobs of 10 runs. The extra 1002 x20 it took is not
// counted a second time.
func TestTrackNetRunsOverrun(t *testing.T) {
	d := runsPack(t, false)
	set := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 50, "delivered", runsNow-90_000, runsNow-60_000)
	}
	got := runsNetted(t, d, runsSnap(), set)
	require.EqualValues(t, 30, got["1001:1:2"])
	requireRuns(t, got, []int64{10, 10, 10, 10, 10, 10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, "overrun")
	basis, r := runsTrack(t, d, set)
	j30, ok := rerun(d, jobsOf(basis, 1001)[1], 30)
	require.True(t, ok)
	require.Equal(t, 6*jobsOf(basis, 1002)[0].Seconds+j30.Seconds, r.Schedule.Makespan)
	requireScheduleSane(t, r, "overrun")
}

// TestTrackNetRunsSurplusCeil: 150 x 1101 in stock leave the reaction node
// its 16 runs (3200 units) with a surplus of 150. The held 1001 job took a
// purchase; 1002:1:1 runs 3 of its 10 runs (its 3 units go to the open 1001
// job), so the 1002 node keeps 77 open runs (jobs 2..8, and 7 of job 9).
// The reaction node: demand 3200, less the 1460 the cut 1002 jobs no longer
// take, less the 200 of the running 1002 job (60 it took from the stock,
// 140 for the 7 runs it did not make, which the kept 1002 runs took on),
// less the 90 the stock still holds, is 1450: ceil(1450/200) = 8 runs.
func TestTrackNetRunsSurplusCeil(t *testing.T) {
	d := runsPack(t, true)
	snap := runsSnap()
	snap.Stock[placeA][1101] = 150
	set := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 40, "delivered", runsNow-90_000, runsNow-60_000)
		runsLinkAt(in, 502, "1002:1:1", 1002, 2002, 3, "active", runsNow-50_000, runsNow+1_000)
	}
	basis, _ := revisionOf(t, d, runsInput(80), snap)
	for _, n := range basis.Nodes {
		if n.Key == (NodeKey{1101, 11}) {
			require.EqualValues(t, 150, n.Surplus)
			require.EqualValues(t, 16, n.Runs)
		}
	}
	got := runsNetted(t, d, snap, set)
	requireRuns(t, got, []int64{10, 10, 10, 10, 10, 10, 10, 10, 7, 0, 0, 0, 0, 0, 0, 0}, "surplus")
	require.EqualValues(t, 8, got["1101:11:1"])
}

// TestTrackNetRunsUnderrunAbsorbed: 1002:1:1 runs 1 of its 10 runs (from
// the 150 x 1101 in stock), so the 1002 node's open jobs take on the 9 runs
// it did not make: they keep 79 runs (jobs 2..8, and 9 of job 9) for the
// open 1001 job's 80, less the 1 unit 1002:1:1 makes. Those 79 runs need
// 1580 x 1101, less the 130 the stock still holds: 1450, 8 reaction runs.
// The 180 x 1101 that 1002:1:1's missing runs would have taken are already
// in the open jobs' inputs and are not counted a second time (9 runs).
func TestTrackNetRunsUnderrunAbsorbed(t *testing.T) {
	d := runsPack(t, true)
	snap := runsSnap()
	snap.Stock[placeA][1101] = 150
	set := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 40, "delivered", runsNow-90_000, runsNow-60_000)
		runsLinkAt(in, 502, "1002:1:1", 1002, 2002, 1, "active", runsNow-50_000, runsNow+1_000)
	}
	got := runsNetted(t, d, snap, set)
	requireRuns(t, got, []int64{10, 10, 10, 10, 10, 10, 10, 10, 9, 0, 0, 0, 0, 0, 0, 0}, "underrun")
	require.EqualValues(t, 8, got["1101:11:1"])
}

// TestTrackNetRunsUnderrunPartial: 1002 jobs 1..14 run 3 of their 10 runs
// each (42 units), so the open 1001 job's 80 leave 38 for the 1002 node,
// whose open jobs 15 and 16 make only 20: they keep their runs and 18 units
// stay drift, of the 98 the 14 jobs did not make. The reaction node keeps
// 1101 for the open 1002 jobs (20 runs, 400) and for the 18 units of drift
// (360 of the 1960 the 14 jobs' missing runs would have taken): 760, 4 runs.
// Counting all 1960 kept 12.
func TestTrackNetRunsUnderrunPartial(t *testing.T) {
	d := runsPack(t, true)
	set := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 40, "delivered", runsNow-90_000, runsNow-60_000)
		for k := int64(1); k <= 14; k++ {
			runsLinkAt(in, 510+k, "1002:1:"+strconv.FormatInt(k, 10), 1002, 2002, 3, "active", runsNow-50_000, runsNow+1_000)
		}
	}
	got := runsNetted(t, d, runsSnap(), set)
	requireRuns(t, got, []int64{10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10}, "partial")
	require.EqualValues(t, 4, got["1101:11:1"])
}

// TestTrackNetRunsUnderrunNoOpen: every 1002 job started, 1..8 with all 10
// runs and 9..16 with 1: their 88 units cover the open 1001 job's 80, so
// nobody needs the runs 9..16 did not make, and the reaction node, whose
// consumers all started on bought 1101, keeps no run. Keeping their missing
// runs' 1101 as drift kept 8.
func TestTrackNetRunsUnderrunNoOpen(t *testing.T) {
	d := runsPack(t, true)
	set := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 40, "delivered", runsNow-90_000, runsNow-60_000)
		for k := int64(1); k <= 16; k++ {
			runs := int64(10)
			if k > 8 {
				runs = 1
			}
			runsLinkAt(in, 510+k, "1002:1:"+strconv.FormatInt(k, 10), 1002, 2002, runs, "active", runsNow-50_000, runsNow+1_000)
		}
	}
	require.EqualValues(t, 0, runsNetted(t, d, runsSnap(), set)["1101:11:1"])
}

// TestTrackNetRunsUnderrunBesideOverrun: 1002 jobs 1..14 run 1 of their 10
// runs and job 15 runs 30 on a purchase, so the 44 units leave the open 1001
// job 36 to make and the open job 16 makes 10: 26 units stay drift, of the
// 126 the 14 jobs did not make (job 15's 20 extra units do not lower that).
// The reaction node keeps 200 x 1101 for job 16 and 520 for the drift (of
// the 2520 the 14 jobs' missing runs would have taken): 720, 4 runs.
// Netting job 15's extra units against the 126 kept 5.
func TestTrackNetRunsUnderrunBesideOverrun(t *testing.T) {
	d := runsPack(t, true)
	set := func(in *TrackInput) {
		runsLinkAt(in, 501, "1001:1:1", 1001, 2001, 40, "delivered", runsNow-90_000, runsNow-60_000)
		for k := int64(1); k <= 15; k++ {
			runs := int64(1)
			if k == 15 {
				runs = 30
			}
			runsLinkAt(in, 510+k, "1002:1:"+strconv.FormatInt(k, 10), 1002, 2002, runs, "active", runsNow-50_000, runsNow+1_000)
		}
	}
	got := runsNetted(t, d, runsSnap(), set)
	require.EqualValues(t, 10, got["1002:1:16"])
	require.EqualValues(t, 4, got["1101:11:1"])
}

// TestTrackNetOwedLeft: the T still owed for a node's missing runs is all of
// it with no record of the node or when its open jobs fall short by at least
// its shortfall, none when they fit, else the share drift/short rounded up.
func TestTrackNetOwedLeft(t *testing.T) {
	for _, c := range []struct {
		name               string
		owed, drift, short int64
		found              bool
		want               int64
		ok                 bool
	}{
		{"no record", 400, 0, 20, false, 400, true},
		{"fits", 400, 0, 20, true, 0, true},
		{"short by all", 400, 20, 20, true, 400, true},
		{"short by more", 400, 30, 20, true, 400, true},
		{"share rounded up", 7, 1, 3, true, 3, true},
		{"overflow", 1 << 62, 2, 3, true, 0, false},
	} {
		got, ok := owedLeft(c.owed, nodeLeft{c.drift, c.short}, c.found)
		require.Equal(t, c.ok, ok, c.name)
		if c.ok {
			require.Equal(t, c.want, got, c.name)
		}
	}
}

// TestTrackNetRunsNoHeld: with no held consumer (nothing started, or the
// started consumer cancelled, which restarts and needs its inputs again) the
// schedule keeps every basis run: the makespan is the basis plan's.
func TestTrackNetRunsNoHeld(t *testing.T) {
	d := runsPack(t, false)
	for _, status := range []string{"", "cancelled"} {
		basis, r := runsTrack(t, d, func(in *TrackInput) {
			if status != "" {
				runsLink(in, 501, "1001:1:1", 1001, 2001, 40, status)
			}
		})
		require.Equal(t, basis.Makespan, r.Schedule.Makespan, status)
	}
}

// TestTrackNetRunsCutsLastJobs: with 16 manufacturing slots the 1002 jobs run
// side by side. The second 1001 job is held, so the first one, which waits on
// the 1002 jobs of its Needs prefix (the first 8), is the open consumer. The
// cut takes the last 8 jobs, so the first 8 keep their runs and the consumer
// still waits on them; cutting the first 8 would let it start at once.
func TestTrackNetRunsCutsLastJobs(t *testing.T) {
	d := runsPack(t, false)
	basis, r := runsTrack(t, d, func(in *TrackInput) {
		in.Snapshots.Slots = map[int64]SlotCount{90: {Manufacturing: 16, Reactions: 1}}
		runsLink(in, 501, "1001:1:2", 1001, 2001, 40, "active")
	})
	j1002, j1001 := jobsOf(basis, 1002)[0], jobsOf(basis, 1001)[0]
	require.Equal(t, j1002.Seconds+j1001.Seconds, r.Schedule.Makespan)
	for _, id := range r.Schedule.CriticalPath {
		require.NotEqual(t, "1002:1:16", id, "a job cut to 0 runs is not a step to watch")
	}
	requireScheduleSane(t, r, "cuts last")
}

// TestTrackNetRunsStockFirst: 30 x 1002 in stock leave 130 basis runs. The held
// 1001 job took 80, the stock counted first (the conservative order), so 50
// came from outside and the open 1001 job still needs 80 runs: a fresh Plan's
// makespan for the 40 units left without that stock.
func TestTrackNetRunsStockFirst(t *testing.T) {
	d := runsPack(t, false)
	want := freshMakespan(t, d, 40)
	snap := runsSnap()
	snap.Stock[placeA][1002] = 30
	basis, r := runsTrackOn(t, d, snap, func(in *TrackInput) {
		runsLink(in, 501, "1001:1:1", 1001, 2001, 40, "active")
	})
	require.EqualValues(t, 130, sumRuns(jobsOf(basis, 1002)))
	require.Equal(t, want, r.Schedule.Makespan)
	requireScheduleSane(t, r, "stock first")
}

func sumRuns(js []PlanJob) int64 {
	var n int64
	for _, j := range js {
		n += j.Runs
	}
	return n
}

func netState(t *testing.T, r *TrackResult, id string) TrackJobState {
	t.Helper()
	for _, s := range r.Jobs {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no job %s in %s", id, strings.Join(r.Schedule.CriticalPath, ","))
	return TrackJobState{}
}
