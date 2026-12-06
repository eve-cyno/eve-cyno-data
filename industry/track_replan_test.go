package industry

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// replanFixtures maps every testdata/track fixture to the pack it runs on.
var replanFixtures = map[string]string{
	"facts": "mini.json", "match-rules": "mini.json", "ambiguous": "mini.json",
	"batch": "mini.json", "states": "mini.json",
	"started-gap": "mini-track.json", "started-gap-newer": "mini-track.json",
	"delivered-gap": "mini-track.json", "delivered-gap-newer": "mini-track.json",
	"reservation-short": "mini-track.json", "reservation-short-none": "mini-track.json",
	"other-runs-feeds-stock": "mini-track.json", "drift": "mini-track.json",
	"other-wip": "mini-track.json", "next-ready-later": "mini-track.json",
	"next-partial": "mini-track.json", "next-buy-unused": "mini-track.json",
	"next-order": "mini-track.json",
}

func runsByNode(jobs []PlanJob) map[string]int64 {
	out := map[string]int64{}
	for _, j := range jobs {
		out[nodeOfJob(j.ID)] += j.Runs
	}
	return out
}

// replanRow is an ESI row of a plan job at placeA, linked or not.
func replanRow(id int64, j PlanJob, runs int64, status string, start, end int64) TrackJob {
	bp, prod, fac := j.BlueprintTypeID, j.TypeID, int64(placeA)
	return TrackJob{JobID: id, Activity: int32(j.Activity), BlueprintTypeID: &bp, ProductTypeID: &prod,
		Runs: &runs, Status: status, StartAt: &start, EndAt: &end, CompletedAt: &end, FacilityID: &fac,
		PlaceID: &fac, Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true}
}

func replanJob(t *testing.T, jobs []PlanJob, id string) PlanJob {
	t.Helper()
	for _, j := range jobs {
		if j.ID == id {
			return j
		}
	}
	t.Fatalf("no job %s", id)
	return PlanJob{}
}

// replanOn is the plugin's re-plan: Plan on the revision's input with no
// frozen decisions, on the live snapshots with replanBase's stock and WIP.
func replanOn(t *testing.T, d *Data, in TrackInput, rb TrackReplanBase) *PlanResult {
	t.Helper()
	lin := copyPlanInput(in.Input)
	lin.Frozen = nil
	snap := liveSnapshots(in, nil)
	snap.Stock, snap.WIP = rb.Stock, rb.WIP
	r, err := Plan(d, lin, snap)
	require.NoError(t, err)
	return r
}

// (a) replanBase is the drift plan's stock and WIP, plus 0-unit guards only:
// the drift plan's transform of the input on replanBase, and the plugin's
// plain re-plan on it, give the drift plan's runs per node for every
// fixture. The maps are copies.
func TestTrackReplanBaseMatchesDriftPlan(t *testing.T) {
	for name, pack := range replanFixtures {
		t.Run(name, func(t *testing.T) {
			d := loadTestPack(t, pack)
			raw, err := os.ReadFile(filepath.Join("testdata", "track", name+".json"))
			require.NoError(t, err)
			var in TrackInput
			require.NoError(t, json.Unmarshal(raw, &in))
			res, err := Track(d, in)
			require.NoError(t, err)
			rb := res.ReplanBase
			r, err := trackCore(d, in)
			require.NoError(t, err)

			wantStock := r.snap.Stock
			if wantStock == nil {
				wantStock = map[int64]map[int32]int64{}
			}
			require.Equal(t, wantStock, rb.Stock)
			for k, e := range r.snap.WIP {
				require.Equal(t, e, rb.WIP[k], "drift WIP key %s", k)
			}
			for k, e := range rb.WIP {
				if _, ok := r.snap.WIP[k]; !ok {
					require.Equal(t, WIPEntry{}, e, "guard %s has 0 units", k)
				}
			}

			snap := liveSnapshots(in, nil)
			snap.Stock, snap.WIP = rb.Stock, rb.WIP
			again, err := livePlanOn(d, in, snap, r.info.Jobs)
			require.NoError(t, err)
			require.Equal(t, runsByNode(r.live.Jobs), runsByNode(again.Jobs))
			// The plugin's call (the input with no frozen decisions, its own
			// splits and defaults) gives the same runs on every fixture.
			plain := replanOn(t, d, in, rb)
			require.Equal(t, runsByNode(r.live.Jobs), runsByNode(plain.Jobs), "the plugin's re-plan")

			// Copies: changing the result changes neither the drift plan's
			// snapshot nor the caller's input.
			got := replanBase(&r.nc, r.snap, r.match)
			before := copyNested(r.snap.Stock)
			beforeWIP := maps.Clone(r.snap.WIP)
			for p := range got.Stock {
				for typ := range got.Stock[p] {
					got.Stock[p][typ]++
				}
			}
			for k := range got.WIP {
				got.WIP[k] = WIPEntry{Done: 99}
			}
			require.Equal(t, before, r.snap.Stock)
			require.Equal(t, beforeWIP, r.snap.WIP)
		})
	}
}

// (b) C1: two hull jobs of 10 C each. C:1:1 is delivered and H:1:1 started
// and took its 10 C, both before the read. The re-plan on replanBase keeps
// C:1:2 (10 runs) and H:1:2, and buys no C.
func TestTrackReplanBaseC1(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.Splits = map[NodeKey]SplitPolicy{{Type: 1001, Activity: 1}: {MaxRuns: 5}}
	rev, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeA, 3001, 200)})
	require.Equal(t, map[string]int64{"1001:1": 10, "1002:1": 20}, runsByNode(rev.Jobs))
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 4500
	c1, h1 := replanJob(t, rev.Jobs, "1002:1:1"), replanJob(t, rev.Jobs, "1001:1:1")
	in.Jobs = []TrackJob{replanRow(501, c1, 10, "delivered", 2000, 3000), replanRow(503, h1, 5, "active", 4000, 200_000)}
	in.Facts = []TrackFact{
		{ID: "f1", At: 2000, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 501},
		{ID: "f2", At: 4000, Kind: "job_linked", JobKey: "1001:1:1", ESIJobID: 503},
	}
	// The read: C:1:1 took 50 A, H:1:1 took 50 A and the 10 C C:1:1 made.
	in.Snapshots.Stock = stockAt(placeA, 3001, 100)
	res, err := Track(d, in)
	require.NoError(t, err)
	re := replanOn(t, d, in, res.ReplanBase)
	require.Equal(t, map[string]int64{"1001:1": 5, "1002:1": 10}, runsByNode(re.Jobs))
	var ids []string
	for _, j := range re.Jobs {
		ids = append(ids, j.ID)
	}
	require.ElementsMatch(t, []string{"1001:1:2", "1002:1:2"}, ids)
	for _, b := range re.BuyList {
		require.NotEqual(t, int32(1002), b.TypeID, "no C bought")
	}
}

// (c) I1: a 40-run job linked to a 27-run row carries 27 runs of output.
func TestTrackReplanBaseRowRuns(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	rev, in := revisionOf(t, d, c1Input(40), Snapshots{Stock: stockAt(placeA, 3001, 1000)})
	j := replanJob(t, rev.Jobs, "1001:1:1")
	require.Equal(t, int64(40), j.Runs)
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Jobs = []TrackJob{replanRow(601, j, 27, "active", 2000, 200_000)}
	in.Facts = []TrackFact{{ID: "f1", At: 2000, Kind: "job_linked", JobKey: "1001:1:1", ESIJobID: 601}}
	res, err := Track(d, in)
	require.NoError(t, err)
	runs := int64(27)
	require.Equal(t, scaleOut(40, 40, &runs), res.ReplanBase.WIP["1001:1:1"].Done)
	require.Equal(t, int64(27), res.ReplanBase.WIP["1001:1:1"].Done)
	require.Equal(t, int64(601), res.ReplanBase.Rows["1001:1:1"])
}

// (d) The guards: a cancelled linked key, a 0-unit carried key, a cancelled
// carried key and an unlinked job a fact skipped are in replanBase.wip with
// 0 units, never in the drift plan's, and a re-plan on replanBase reuses
// none of their ordinals.
func TestTrackReplanBaseGuards(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	_, in := revisionOf(t, d, c1Input(10), Snapshots{Stock: stockAt(placeA, 3001, 200)})
	if in.Revision.Basis.Carried == nil {
		in.Revision.Basis.Carried = map[string]int64{}
	}
	// The basis jobs' ordinals continue after the carried keys.
	in.Revision.Basis.Carried["1002:1:1"] = 0
	in.Revision.Basis.Carried["1001:1:1"] = 3
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	res, err := Track(d, in)
	require.NoError(t, err)
	var comp []PlanJob
	for _, j := range res.Plan.Jobs {
		if j.TypeID == 1002 {
			comp = append(comp, j)
		}
	}
	require.Len(t, comp, 2)
	cancelled, skipped := comp[0].ID, comp[1].ID
	in.Jobs = []TrackJob{replanRow(501, comp[0], comp[0].Runs, "cancelled", 2000, 3000)}
	in.Facts = []TrackFact{
		{ID: "f1", At: 2000, Kind: "job_linked", JobKey: cancelled, ESIJobID: 501},
		{ID: "f2", At: 2100, Kind: "step_skipped", JobKey: "1001:1:1"},
		{ID: "f3", At: 2200, Kind: "step_skipped", JobKey: skipped},
	}
	res, err = Track(d, in)
	require.NoError(t, err)
	r, err := trackCore(d, in)
	require.NoError(t, err)
	rb := res.ReplanBase
	for _, k := range []string{cancelled, "1002:1:1", "1001:1:1", skipped} {
		e, ok := rb.WIP[k]
		require.True(t, ok, "guard %s", k)
		require.Equal(t, WIPEntry{}, e, "guard %s", k)
		require.NotContains(t, r.snap.WIP, k, "guard %s is not in the drift plan", k)
	}
	require.Equal(t, int64(501), rb.Rows[cancelled], "a cancelled linked key keeps its row")

	re := replanOn(t, d, in, rb)
	top := map[string]int64{}
	for k := range rb.WIP {
		top[nodeOfJob(k)] = max(top[nodeOfJob(k)], ordinalOf(k))
	}
	require.NotEmpty(t, re.Jobs)
	for _, j := range re.Jobs {
		require.NotContains(t, rb.WIP, j.ID, "ordinal reused")
		require.Greater(t, ordinalOf(j.ID), top[nodeOfJob(j.ID)], "job %s", j.ID)
	}
}

// (d) A carried key with units is in the drift plan's WIP and keeps its
// entry: the carried guard never overwrites one.
func TestTrackReplanBaseGuardKeepsCarried(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	_, in := revisionOf(t, d, c1Input(10), Snapshots{Stock: stockAt(placeA, 3001, 200)})
	if in.Revision.Basis.Carried == nil {
		in.Revision.Basis.Carried = map[string]int64{}
	}
	in.Revision.Basis.Carried["1002:1:1"] = 4
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	res, err := Track(d, in)
	require.NoError(t, err)
	r, err := trackCore(d, in)
	require.NoError(t, err)
	kept, ok := r.snap.WIP["1002:1:1"]
	require.True(t, ok)
	require.NotEqual(t, WIPEntry{}, kept)
	require.Equal(t, kept, res.ReplanBase.WIP["1002:1:1"])
}

// (e) rows: each linked key and each otherWIP key with its ESI job id.
func TestTrackReplanBaseRows(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	rev, in := revisionOf(t, d, c1Input(10), Snapshots{Stock: stockAt(placeA, 3001, 200)})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 10_000, 600
	in.Options.OtherWIP = true
	other := func(id int64, start, end int64) TrackJob {
		r := replanRow(id, replanJob(t, rev.Jobs, "1002:1:1"), 4, "active", start, end)
		pb := int64(placeB)
		r.PlaceID = &pb
		return r
	}
	in.Jobs = []TrackJob{
		other(401, 500, 20_000), other(402, 600, 5_000),
		replanRow(500, replanJob(t, rev.Jobs, "1001:1:1"), 10, "active", 2000, 50_000),
	}
	in.Facts = []TrackFact{{ID: "f1", At: 2000, Kind: "job_linked", JobKey: "1001:1:1", ESIJobID: 500}}
	res, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"1001:1:1": 500, "1002:1:3": 401, "1002:1:4": 402}, res.ReplanBase.Rows)
	for k := range res.ReplanBase.Rows {
		require.Contains(t, res.ReplanBase.WIP, k)
	}
}

// (f) With no stock, no link and no basis WIP the three maps are {} on the
// wire, never null.
func TestTrackReplanBaseEmptyOnWire(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	_, in := revisionOf(t, d, c1Input(10), Snapshots{})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 10_000, 600
	res, err := Track(d, in)
	require.NoError(t, err)
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	require.True(t, strings.Contains(string(raw), `"replanBase":{"stock":{},"wip":{},"rows":{}}`), string(raw))
}
