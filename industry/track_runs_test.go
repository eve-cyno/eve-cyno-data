package industry

import (
	"encoding/json"
	"os"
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

// runsLink links job key to an ESI row of runs in status at runsNow-50_000.
func runsLink(in *TrackInput, esi int64, key string, typ, bp int32, runs int64, status string) {
	start, end, fac := int64(runsNow-50_000), int64(runsNow+1_000), int64(placeA)
	if status != "active" {
		end = runsNow - 1_000
	}
	r := TrackJob{
		JobID: esi, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &typ, Runs: &runs, Status: status,
		StartAt: &start, EndAt: &end, FacilityID: &fac, PlaceID: &fac,
		Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true,
	}
	if status == "delivered" {
		r.CompletedAt = &end
	}
	in.Jobs = append(in.Jobs, r)
	in.Facts = append(in.Facts, TrackFact{ID: "f" + key, At: start, Kind: "job_linked", JobKey: key, ESIJobID: esi})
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
// units count first for the held consumer (the conservative order), so the
// open 1002 jobs keep 8 runs and the running one ends within a second.
func TestTrackNetRunsProducerRunning(t *testing.T) {
	d := runsPack(t, false)
	want := freshMakespan(t, d, 40)
	_, r := runsTrack(t, d, func(in *TrackInput) {
		runsLink(in, 501, "1001:1:1", 1001, 2001, 40, "active")
		runsLink(in, 502, "1002:1:1", 1002, 2002, 10, "active")
	})
	require.Equal(t, "running", netState(t, r, "1002:1:1").State)
	require.Equal(t, want, r.Schedule.Makespan)
	requireScheduleSane(t, r, "producer running")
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
