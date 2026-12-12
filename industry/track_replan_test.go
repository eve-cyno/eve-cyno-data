package industry

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
	"next-order": "mini-track.json", "slots": "mini-track.json",
	"slots-busy": "mini-track.json",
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

// replanOn is the plugin's re-plan as the TrackReplanBase doc says: Plan
// on the revision's input with no frozen decisions and stockPlaces set to
// replanBase.stockPlaces, on the live snapshots with replanBase's stock
// and WIP and the blueprints at the input's own stock places.
func replanOn(t *testing.T, d *Data, in TrackInput, rb TrackReplanBase) *PlanResult {
	t.Helper()
	lin := copyPlanInput(in.Input)
	lin.Frozen = nil
	lin.StockPlaces = rb.StockPlaces
	snap := liveSnapshots(in, nil)
	snap.Stock, snap.WIP = rb.Stock, rb.WIP
	snap.Blueprints = blueprintsAt(snap.Blueprints, in.Input.StockPlaces)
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
			require.Equal(t, r.places, rb.StockPlaces)
			require.NotNil(t, rb.StockPlaces)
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
			again, err := livePlanOn(d, in, snap, r.places, r.info.Jobs)
			require.NoError(t, err)
			require.Equal(t, runsByNode(r.live.Jobs), runsByNode(again.Jobs))
			// The plugin's call (the input with no frozen decisions, its own
			// splits and defaults) gives the same runs on every fixture.
			plain := replanOn(t, d, in, rb)
			require.Equal(t, runsByNode(r.live.Jobs), runsByNode(plain.Jobs), "the plugin's re-plan")

			// Copies: changing the result changes neither the drift plan's
			// snapshot nor the caller's input.
			got := replanBase(&r.nc, r.snap, r.places, r.match)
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
// wire, never null; stockPlaces is the input's, and [] with none; facts is
// [] with no fact.
func TestTrackReplanBaseEmptyOnWire(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	for _, places := range [][]int64{{placeA}, nil} {
		pin := c1Input(10)
		pin.StockPlaces = places
		_, in := revisionOf(t, d, pin, Snapshots{})
		in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 10_000, 600
		res, err := Track(d, in)
		require.NoError(t, err)
		raw, err := json.Marshal(res)
		require.NoError(t, err)
		want := `"stockPlaces":[]`
		if places != nil {
			want = `"stockPlaces":[60003760]`
		}
		require.True(t, strings.Contains(string(raw), `"replanBase":{"stock":{},`+want+`,"wip":{},"rows":{},"facts":[]}`), string(raw))
	}
}

// (g) E1 review (a): a buy done after the stock read is not in the read,
// so the netting keeps it pending (no place); replanBase carries its units
// at place 0 (arrived, place unknown), so the re-plan buys none of them.
func TestTrackReplanBaseDoneBuyAfterRead(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	rev, in := revisionOf(t, d, c1Input(10), Snapshots{})
	require.Equal(t, int64(200), buyOf(rev.BuyList, 3001))
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Facts = []TrackFact{{ID: "b", At: 2000, Kind: "step_done_manual", Step: buyStepKey(3001)}}
	res, err := Track(d, in)
	require.NoError(t, err)
	rb := res.ReplanBase
	require.Equal(t, map[int64]map[int32]int64{0: {3001: 200}}, rb.Stock)
	require.Equal(t, []int64{placeA, 0}, rb.StockPlaces)
	re := replanOn(t, d, in, rb)
	require.Equal(t, int64(-1), buyOf(re.BuyList, 3001), "the done buy is not bought again")
	requireNoDrift(t, res, "the done buy is stock to the drift plan")
}

// (h) E1 review (b): a haul from the stock place B into the factory A,
// which nobody reads, done after the read: Track counts it at A
// (materials_ready), and replanBase carries it there, so the re-plan buys
// none of it and the drift plan builds what the basis does.
func TestTrackReplanBaseHaulIntoUnreadPlace(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.StockPlaces = []int64{placeB}
	rev, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeB, 3001, 200)})
	require.Equal(t, int64(-1), buyOf(rev.BuyList, 3001), "nothing bought")
	require.NotEmpty(t, rev.HaulList)
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Facts = []TrackFact{{ID: "h", At: 2000, Kind: "step_done_manual", Step: haulStepKey(3001, placeB, placeA)}}
	res, err := Track(d, in)
	require.NoError(t, err)
	for _, s := range res.Jobs {
		if s.ID == "1002:1:1" {
			require.Equal(t, "materials_ready", s.State)
		}
	}
	rb := res.ReplanBase
	require.Equal(t, map[int64]map[int32]int64{placeA: {3001: 200}}, rb.Stock)
	require.Equal(t, []int64{placeB, placeA}, rb.StockPlaces)
	re := replanOn(t, d, in, rb)
	require.Equal(t, int64(-1), buyOf(re.BuyList, 3001), "the hauled units are not bought again")
	require.Empty(t, re.HaulList, "the units are where the jobs run")
	requireNoDrift(t, res, "the hauled units are stock to the drift plan")
}

// (i) E1 review (c): an unlinked PI job a fact delivers after the read puts
// its output at place 0 (a PI job has no place). The drift plan and the
// re-plan read it as stock, so neither builds it again and nothing drifts.
func TestTrackReplanBasePlacelessDelivery(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		s := tree["Schematics"].([]any)[0].(map[string]any)
		s["Out"].(map[string]any)["Type"] = float64(3001)
	})
	pin := miniInput(Target{1001, 10})
	pin.Manufacturing.PlaceID = placeA
	pin.StockPlaces = []int64{placeA}
	pin.Decisions = map[NodeKey]NodeDecision{{Type: 3001, Activity: 0}: {Choice: ChoiceBuild}}
	rev, in := revisionOf(t, d, pin, Snapshots{})
	pi := jobsOf(rev, 3001)
	require.Len(t, pi, 1)
	require.Empty(t, pi[0].Facility)
	made := pi[0].Outputs[0].Quantity
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Facts = []TrackFact{{ID: "p", At: 2000, Kind: "step_done_manual", JobKey: pi[0].ID}}
	res, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, "delivered", jobStateOf(res, pi[0].ID))
	rb := res.ReplanBase
	require.Equal(t, map[int64]map[int32]int64{0: {3001: made}}, rb.Stock)
	require.Equal(t, []int64{placeA, 0}, rb.StockPlaces)
	re := replanOn(t, d, in, rb)
	require.Empty(t, jobsOf(re, 3001), "the delivered PI output is not built again")
	requireNoDrift(t, res, "the delivered PI output is stock to the drift plan")
}

func jobStateOf(r *TrackResult, id string) string {
	for _, s := range r.Jobs {
		if s.ID == id {
			return s.State
		}
	}
	return ""
}

// (j) The round trip (Review Focus 2): Plan on replanBase as the plugin
// does gives revision 2; Track on it with the same rows and read has no
// drift and no ask, and no new job reuses an ordinal of replanBase.
func TestTrackReplanBaseRoundTrip(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.Splits = map[NodeKey]SplitPolicy{{Type: 1001, Activity: 1}: {MaxRuns: 5}}
	rev, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeA, 3001, 200)})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 4500
	c1, h1 := replanJob(t, rev.Jobs, "1002:1:1"), replanJob(t, rev.Jobs, "1001:1:1")
	in.Jobs = []TrackJob{replanRow(501, c1, 10, "delivered", 2000, 3000), replanRow(503, h1, 5, "active", 4000, 200_000)}
	in.Facts = []TrackFact{
		{ID: "f1", At: 2000, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 501},
		{ID: "f2", At: 4000, Kind: "job_linked", JobKey: "1001:1:1", ESIJobID: 503},
	}
	in.Snapshots.Stock = stockAt(placeA, 3001, 100)
	res, err := Track(d, in)
	require.NoError(t, err)
	rb := res.ReplanBase

	_, in2 := nextRevision(t, d, in, rb)
	re := replanOn(t, d, in, rb)
	for _, j := range re.Jobs {
		require.NotContains(t, rb.WIP, j.ID, "ordinal reused")
	}
	res2, err := Track(d, in2)
	require.NoError(t, err)
	requireNoDrift(t, res2, "revision 2 on replanBase")
	require.Empty(t, res2.Ask)
	for _, j := range res2.Plan.Jobs {
		require.NotContains(t, rb.WIP, j.ID, "revision 2 reuses an ordinal")
	}
}

// (k) The round trip through place 0: a buy done after the read is stock at
// place 0, so revision 2 buys none of it and claims it at place 0. Track on
// revision 2 with the same read and facts has no drift and no ask, but no
// read shows place 0, so the units are missing until a stock read places
// them (the documented limit); once a fresh read shows them at a stock
// place, revision 2 has them ready and its replanBase carries them there.
func TestTrackReplanBaseRoundTripPlaceZero(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	_, in := revisionOf(t, d, c1Input(10), Snapshots{})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Facts = []TrackFact{{ID: "b", At: 2000, Kind: "step_done_manual", Step: buyStepKey(3001)}}
	res, err := Track(d, in)
	require.NoError(t, err)
	rb := res.ReplanBase

	require.Equal(t, []string{"b"}, rb.Facts)
	rev2, in2 := nextRevision(t, d, in, rb)
	require.Equal(t, int64(-1), buyOf(rev2.BuyList, 3001), "revision 2 buys none again")
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 0, Quantity: 200}}, in2.Revision.Basis.Claims)
	for _, fresh := range []bool{false, true} {
		x := in2
		x.StockAsOf, x.Snapshots.Stock = in.StockAsOf, in.Snapshots.Stock
		if fresh {
			x.StockAsOf, x.Snapshots.Stock = 6000, stockAt(placeA, 3001, 200)
		}
		res2, err := Track(d, x)
		require.NoError(t, err)
		requireNoDrift(t, res2, "revision 2 on replanBase")
		require.Empty(t, res2.Ask)
		for _, j := range res2.Plan.Jobs {
			require.NotContains(t, rb.WIP, j.ID, "revision 2 reuses an ordinal")
		}
		if fresh {
			require.Equal(t, "materials_ready", jobStateOf(res2, "1002:1:1"))
			require.Equal(t, map[int64]map[int32]int64{placeA: {3001: 200}}, res2.ReplanBase.Stock)
		} else {
			require.Equal(t, "blocked", jobStateOf(res2, "1002:1:1"), "the limit: no read shows place 0")
			require.Equal(t, map[int64]map[int32]int64{}, res2.ReplanBase.Stock)
		}
	}
}

// nextRevision is the plugin's next revision on replanBase: the input with
// stockPlaces set to replanBase.stockPlaces, planned on its stock and WIP
// (revisionOf), rev and createdAt 5000 on, replanBase.facts copied into
// revision.takenFacts, and the call's read, rows and facts kept.
func nextRevision(t *testing.T, d *Data, in TrackInput, rb TrackReplanBase) (*PlanResult, TrackInput) {
	t.Helper()
	pin := copyPlanInput(in.Input)
	pin.StockPlaces = rb.StockPlaces
	rev, next := revisionOf(t, d, pin, Snapshots{Stock: rb.Stock, WIP: rb.WIP})
	next.Revision.Rev, next.Revision.CreatedAt = in.Revision.Rev+1, 5000
	next.Revision.TakenFacts = rb.Facts
	next.Now, next.StockAsOf, next.Snapshots.Stock = in.Now, in.StockAsOf, in.Snapshots.Stock
	next.Jobs, next.Facts = in.Jobs, in.Facts
	return rev, next
}

func stepOf(t *testing.T, r *TrackResult, key string) TrackStep {
	t.Helper()
	for _, s := range r.Steps {
		if s.Step == key {
			return s
		}
	}
	t.Fatalf("no step %s", key)
	return TrackStep{}
}

// partBuy is revision 1 of c1Input(10) (it buys 200 of 3001, no stock) with
// 120 of the buy done at 2000, after the empty read at 500.
func partBuy(t *testing.T, d *Data) (TrackInput, *TrackResult) {
	t.Helper()
	rev, in := revisionOf(t, d, c1Input(10), Snapshots{})
	require.Equal(t, int64(200), buyOf(rev.BuyList, 3001))
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Facts = []TrackFact{{ID: "b", At: 2000, Kind: "step_done_manual", Step: buyStepKey(3001), Quantity: ptr(int64(120))}}
	res, err := Track(d, in)
	require.NoError(t, err)
	return in, res
}

// (l) E1 review 2: replanBase lists the facts whose done work it counted,
// and the next revision skips them (takenFacts), so its own buy step of the
// 80 left stays open. With the same read its replanBase has no phantom units
// (the limit: no read shows place 0), and it does not inherit the fact:
// place 0 is one of its stock places and the read at 500 does not show the
// buy at 2000, so the revision after it folds the fact again on its own buy
// step (E1 review 3). A fresh read that shows the 120 gives 120, not 120
// plus a re-folded 80.
func TestTrackReplanBaseTakenFactsBuy(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partBuy(t, d)
	rb := res.ReplanBase
	require.Equal(t, map[int64]map[int32]int64{0: {3001: 120}}, rb.Stock)
	require.Equal(t, []string{"b"}, rb.Facts)

	rev2, in2 := nextRevision(t, d, in, rb)
	require.Equal(t, int64(80), buyOf(rev2.BuyList, 3001))
	require.Equal(t, []string{"b"}, in2.Revision.TakenFacts)
	res2, err := Track(d, in2)
	require.NoError(t, err)
	s := stepOf(t, res2, buyStepKey(3001))
	require.Equal(t, "planned", s.State, "the taken fact does not close the 80 left")
	require.Equal(t, int64(80), s.Quantity)
	require.Zero(t, codeCount(res2.Warnings)["fact_ignored"], "a taken fact is skipped silently")
	require.Equal(t, map[int64]map[int32]int64{}, res2.ReplanBase.Stock)
	require.Equal(t, []string{}, res2.ReplanBase.Facts, "the stale read does not show the taken fact's work")

	fresh := in2
	fresh.StockAsOf, fresh.Snapshots.Stock = 6000, stockAt(placeA, 3001, 120)
	res3, err := Track(d, fresh)
	require.NoError(t, err)
	require.Equal(t, "planned", stepOf(t, res3, buyStepKey(3001)).State)
	require.Equal(t, map[int64]map[int32]int64{placeA: {3001: 120}}, res3.ReplanBase.Stock)
}

// (m) Without takenFacts (a 2.2.0 revision, or one not planned on
// replanBase) the fact folds on the next revision's step as before: it
// closes the 80 left (clamped to the step) and the drift pool counts 80
// more at place 0.
func TestTrackReplanBaseNoTakenFactsKeepsFold(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partBuy(t, d)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	in2.Revision.TakenFacts = nil
	res2, err := Track(d, in2)
	require.NoError(t, err)
	s := stepOf(t, res2, buyStepKey(3001))
	require.Equal(t, "done", s.State)
	require.Equal(t, map[int64]map[int32]int64{0: {3001: 80}}, res2.ReplanBase.Stock)
	require.Equal(t, []string{"b"}, res2.ReplanBase.Facts)
}

// (n) The same for a haul: 120 of the 200 hauled B -> A at 2000, after the
// read at 500 (A nobody reads). Revision 2 hauls the 80 left; its haul
// step stays open. With the same read the 200 are where the read put them
// (B; the read is stale); a fresh read gives B 80 and A 120.
func TestTrackReplanBaseTakenFactsHaul(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.StockPlaces = []int64{placeB}
	_, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeB, 3001, 200)})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	key := haulStepKey(3001, placeB, placeA)
	in.Facts = []TrackFact{{ID: "h", At: 2000, Kind: "step_done_manual", Step: key, Quantity: ptr(int64(120))}}
	res, err := Track(d, in)
	require.NoError(t, err)
	rb := res.ReplanBase
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 80}, placeA: {3001: 120}}, rb.Stock)
	require.Equal(t, []string{"h"}, rb.Facts)

	rev2, in2 := nextRevision(t, d, in, rb)
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 80}}, rev2.HaulList)
	res2, err := Track(d, in2)
	require.NoError(t, err)
	s := stepOf(t, res2, key)
	require.Equal(t, "planned", s.State)
	require.Equal(t, int64(80), s.Quantity)
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 200}}, res2.ReplanBase.Stock)

	fresh := in2
	fresh.StockAsOf, fresh.Snapshots.Stock = 6000, map[int64]map[int32]int64{placeB: {3001: 80}, placeA: {3001: 120}}
	res3, err := Track(d, fresh)
	require.NoError(t, err)
	require.Equal(t, "planned", stepOf(t, res3, key).State)
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 80}, placeA: {3001: 120}}, res3.ReplanBase.Stock)

	// Without takenFacts the fact closes revision 2's haul (clamped to 80).
	in2.Revision.TakenFacts = nil
	res4, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, "done", stepOf(t, res4, key).State)
}

// (o) replanBase.facts inherits a taken fact whose work the read shows
// (a fresh read at 6000 after the buy at 2000; place 0 is a stock place of
// revision 2), drops an id no fact has, so the list stays a subset of the
// input's facts, and lists a repeated id once.
func TestTrackReplanBaseFactsInherit(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partBuy(t, d)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	require.Contains(t, in2.Input.StockPlaces, int64(0))
	in2.StockAsOf, in2.Snapshots.Stock = 6000, stockAt(placeA, 3001, 120)
	in2.Revision.TakenFacts = []string{"gone", "b", "b"}
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{"b"}, res2.ReplanBase.Facts)
}

// (p) A step that ends done lists every fact folded on it: a skip it
// overrode and an earlier done it replaced too, else the next revision
// would fold them on its own step. A voided fact and a step that ends
// skipped are not listed (the base counted none of their units).
func TestTrackReplanBaseFactsPerStep(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, _ := partBuy(t, d)
	in.Facts = []TrackFact{
		{ID: "s1", At: 1500, Kind: "step_skipped", Step: buyStepKey(3001)},
		{ID: "d1", At: 1600, Kind: "step_done_manual", Step: buyStepKey(3001), Quantity: ptr(int64(50))},
		{ID: "d2", At: 1700, Kind: "step_done_manual", Step: buyStepKey(3001), Quantity: ptr(int64(30))},
		{ID: "c1", At: 1800, Kind: "correction", Ref: "d2"},
		{ID: "d3", At: 2000, Kind: "step_done_manual", Step: buyStepKey(3001), Quantity: ptr(int64(120))},
	}
	res, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, []string{"d1", "d3", "s1"}, res.ReplanBase.Facts)

	in.Facts = append(in.Facts, TrackFact{ID: "s2", At: 3000, Kind: "step_skipped", Step: buyStepKey(3001)})
	res, err = Track(d, in)
	require.NoError(t, err)
	require.Equal(t, []string{}, res.ReplanBase.Facts)
}

// (q) Job-level facts are not listed: a manual or PI job a fact delivers
// is a WIP key of replanBase (a 0-unit guard when unlinked), so the next
// revision has no such job; its basis carries the key, on which a
// step_done_manual is ignored (fact_ignored), so nothing counts twice.
func TestTrackReplanBaseJobFactNotListed(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		s := tree["Schematics"].([]any)[0].(map[string]any)
		s["Out"].(map[string]any)["Type"] = float64(3001)
	})
	pin := miniInput(Target{1001, 10})
	pin.Manufacturing.PlaceID = placeA
	pin.StockPlaces = []int64{placeA}
	pin.Decisions = map[NodeKey]NodeDecision{{Type: 3001, Activity: 0}: {Choice: ChoiceBuild}}
	rev, in := revisionOf(t, d, pin, Snapshots{})
	pi := jobsOf(rev, 3001)
	require.Len(t, pi, 1)
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Facts = []TrackFact{{ID: "p", At: 2000, Kind: "step_done_manual", JobKey: pi[0].ID}}
	res, err := Track(d, in)
	require.NoError(t, err)
	rb := res.ReplanBase
	require.Equal(t, []string{}, rb.Facts)
	require.Contains(t, rb.WIP, pi[0].ID)

	rev2, in2 := nextRevision(t, d, in, rb)
	require.Empty(t, jobsOf(rev2, 3001), "revision 2 builds none of it again")
	require.Contains(t, in2.Revision.Basis.Carried, pi[0].ID)
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, 1, codeCount(res2.Warnings)["fact_ignored"], "the job fact names a carried key")
	require.Equal(t, map[int64]map[int32]int64{}, res2.ReplanBase.Stock,
		"nothing counted twice (the stale read shows no place 0: the Limit)")

	// A fresh read that shows the 1730 delivered units at A: counted once,
	// and the plan without the job holds.
	in2.StockAsOf = 6000
	in2.Snapshots.Stock = stockAt(placeA, 3001, 1730)
	res2, err = Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, map[int64]map[int32]int64{placeA: {3001: 1730}}, res2.ReplanBase.Stock)
	requireNoDrift(t, res2, "revision 2 on a fresh read")
}

// (r) E1 review 2, concern 2: the read at B is 0, the buy of
// 100 is done at 2000 and the haul of 100 B -> A at 3000. The drift pool
// draws the haul's source from place 0 (where the bought units are) before
// it clamps, so replanBase holds the 100 real units once, at A.
func TestTrackReplanBaseHaulSourceFromPlaceZero(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.StockPlaces = []int64{placeB}
	rev, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeB, 3001, 100)})
	require.Equal(t, int64(100), buyOf(rev.BuyList, 3001))
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 100}}, rev.HaulList)
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Snapshots.Stock = stockAt(placeB, 3001, 0)
	in.Facts = []TrackFact{
		{ID: "b", At: 2000, Kind: "step_done_manual", Step: buyStepKey(3001)},
		{ID: "h", At: 3000, Kind: "step_done_manual", Step: haulStepKey(3001, placeB, placeA)},
	}
	res, err := Track(d, in)
	require.NoError(t, err)
	total := int64(0)
	for _, ts := range res.ReplanBase.Stock {
		total += ts[3001]
	}
	require.Equal(t, int64(100), total, "%v", res.ReplanBase.Stock)
	require.Equal(t, map[int64]map[int32]int64{placeA: {3001: 100}}, res.ReplanBase.Stock)
	require.Equal(t, []string{"b", "h"}, res.ReplanBase.Facts)
}

// partHaul is revision 1 of TestTrackReplanBaseTakenFactsHaul: the read at
// 500 holds 200 of 3001 at B (its only stock place), and 120 of the 200
// hauled B -> A are done at 2000.
func partHaul(t *testing.T, d *Data) (TrackInput, *TrackResult) {
	t.Helper()
	pin := c1Input(10)
	pin.StockPlaces = []int64{placeB}
	_, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeB, 3001, 200)})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	in.Facts = []TrackFact{{ID: "h", At: 2000, Kind: "step_done_manual", Step: haulStepKey(3001, placeB, placeA), Quantity: ptr(int64(120))}}
	res, err := Track(d, in)
	require.NoError(t, err)
	return in, res
}

// E1 review 3, Important 1: three revisions on the stale read of partHaul.
// Revision 2 reads A (a place of its replanBase), but the read at 500 does
// not show the haul at 2000, so revision 2 does not inherit the fact and
// revision 3 folds it on its own haul step: its base holds the 120 at A and
// the 80 left at B, and the component job at A has its inputs. Inheriting
// always would lose the 120 at A with no drift.
func TestTrackReplanBaseTakenFactsStaleHaul3(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partHaul(t, d)
	key := haulStepKey(3001, placeB, placeA)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	require.Contains(t, in2.Input.StockPlaces, int64(placeA))
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 200}}, res2.ReplanBase.Stock)
	require.Equal(t, []string{}, res2.ReplanBase.Facts)

	rev3, in3 := nextRevision(t, d, in2, res2.ReplanBase)
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 200}}, rev3.HaulList)
	require.Empty(t, in3.Revision.TakenFacts)
	res3, err := Track(d, in3)
	require.NoError(t, err)
	require.Equal(t, "done", stepOf(t, res3, key).State)
	require.Equal(t, map[int64]map[int32]int64{placeA: {3001: 120}, placeB: {3001: 80}}, res3.ReplanBase.Stock)
	require.Equal(t, []string{"h"}, res3.ReplanBase.Facts)
	require.Equal(t, "materials_ready", jobStateOf(res3, "1002:1:1"))
}

// E1 review 3: the buy of partBuy over three revisions on the stale read.
// Revision 2 does not inherit the fact (place 0 is its stock place, the read
// at 500 is before the buy at 2000), so revision 3 buys all 200, folds the
// fact on its own buy step and carries the 120 at place 0.
func TestTrackReplanBaseTakenFactsStaleBuy3(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partBuy(t, d)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{}, res2.ReplanBase.Facts)

	rev3, in3 := nextRevision(t, d, in2, res2.ReplanBase)
	require.Equal(t, int64(200), buyOf(rev3.BuyList, 3001))
	res3, err := Track(d, in3)
	require.NoError(t, err)
	require.Equal(t, "done", stepOf(t, res3, buyStepKey(3001)).State)
	require.Equal(t, map[int64]map[int32]int64{0: {3001: 120}}, res3.ReplanBase.Stock)
	require.Equal(t, []string{"b"}, res3.ReplanBase.Facts)
}

// E1 review 3: a fresh read that shows the haul (read exactly at the fact's
// time, 2000) inherits it, so revision 3 hauls only the 80 left and its haul
// step stays open: the fact does not close it again.
func TestTrackReplanBaseTakenFactsFreshInherit(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partHaul(t, d)
	key := haulStepKey(3001, placeB, placeA)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	in2.StockAsOf = 2000
	in2.Snapshots.Stock = map[int64]map[int32]int64{placeB: {3001: 80}, placeA: {3001: 120}}
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{"h"}, res2.ReplanBase.Facts)

	rev3, in3 := nextRevision(t, d, in2, res2.ReplanBase)
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 80}}, rev3.HaulList)
	require.Equal(t, []string{"h"}, in3.Revision.TakenFacts)
	res3, err := Track(d, in3)
	require.NoError(t, err)
	s := stepOf(t, res3, key)
	require.Equal(t, "planned", s.State)
	require.Equal(t, int64(80), s.Quantity)
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 80}, placeA: {3001: 120}}, res3.ReplanBase.Stock)
	require.Equal(t, []string{"h"}, res3.ReplanBase.Facts)
}

// E1 review 3: 100 of the 200 hauled B -> A at 2000, and the two component
// jobs start at A at 2500 and consume them, so revision 1's base holds no A
// and revision 2 has only B as a stock place. Its fresh read (6000) shows
// B, never A. Revision 2 inherits the fact here because that read is after
// it (StockAsOf 6000 >= At 2000), and revision 3's base is the read. The
// fact's destination A is also a place nobody read, which alone inherits
// it on a stale read (TestTrackReplanBaseTakenFactsStaleUnreadDest).
// Dropping it would fold the haul again on revision 3's step and add a
// phantom 100 at A that no read ever heals (judging each haul side with
// afterRead does that).
func TestTrackReplanBaseTakenFactsConsumedUnread(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.StockPlaces = []int64{placeB}
	rev, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeB, 3001, 200)})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	c1, c2 := replanJob(t, rev.Jobs, "1002:1:1"), replanJob(t, rev.Jobs, "1002:1:2")
	in.Jobs = []TrackJob{replanRow(701, c1, c1.Runs, "active", 2500, 200_000), replanRow(702, c2, c2.Runs, "active", 2500, 200_000)}
	in.Facts = []TrackFact{
		{ID: "h", At: 2000, Kind: "step_done_manual", Step: haulStepKey(3001, placeB, placeA), Quantity: ptr(int64(100))},
		{ID: "l1", At: 2500, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 701},
		{ID: "l2", At: 2500, Kind: "job_linked", JobKey: "1002:1:2", ESIJobID: 702},
	}
	res, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 100}}, res.ReplanBase.Stock)
	require.Equal(t, []int64{placeB}, res.ReplanBase.StockPlaces)
	require.Equal(t, []string{"h"}, res.ReplanBase.Facts)

	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	in2.StockAsOf, in2.Snapshots.Stock = 6000, stockAt(placeB, 3001, 100)
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{"h"}, res2.ReplanBase.Facts)

	_, in3 := nextRevision(t, d, in2, res2.ReplanBase)
	res3, err := Track(d, in3)
	require.NoError(t, err)
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 100}}, res3.ReplanBase.Stock)
	require.Equal(t, []string{"h"}, res3.ReplanBase.Facts)
}

// E1 review 4: TestTrackReplanBaseTakenFactsConsumedUnread on the stale read
// (StockAsOf 500, before the haul at 2000), so only the unread-destination
// clause can inherit the fact: its destination A is not a stock place of
// revision 2. Revision 2 inherits it, and revision 3's base is the stale
// read of B with no A. Judging the haul by its source B (read, and the read
// is before the fact) or ignoring the destination would drop it, and
// revision 3 would fold the haul again on its own step: a phantom 100 at A
// that the jobs consumed. Until a fresh read of B, the base still shows the
// 100 hauled away at B (the Limit on TrackReplanBase).
func TestTrackReplanBaseTakenFactsStaleUnreadDest(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.StockPlaces = []int64{placeB}
	rev, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeB, 3001, 200)})
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 500
	c1, c2 := replanJob(t, rev.Jobs, "1002:1:1"), replanJob(t, rev.Jobs, "1002:1:2")
	in.Jobs = []TrackJob{replanRow(701, c1, c1.Runs, "active", 2500, 200_000), replanRow(702, c2, c2.Runs, "active", 2500, 200_000)}
	in.Facts = []TrackFact{
		{ID: "h", At: 2000, Kind: "step_done_manual", Step: haulStepKey(3001, placeB, placeA), Quantity: ptr(int64(100))},
		{ID: "l1", At: 2500, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 701},
		{ID: "l2", At: 2500, Kind: "job_linked", JobKey: "1002:1:2", ESIJobID: 702},
	}
	res, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, []string{"h"}, res.ReplanBase.Facts)

	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	require.Equal(t, int64(500), in2.StockAsOf)
	require.Equal(t, []int64{placeB}, in2.Input.StockPlaces)
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{"h"}, res2.ReplanBase.Facts)

	_, in3 := nextRevision(t, d, in2, res2.ReplanBase)
	res3, err := Track(d, in3)
	require.NoError(t, err)
	require.Equal(t, map[int64]map[int32]int64{placeB: {3001: 200}}, res3.ReplanBase.Stock)
	require.NotContains(t, res3.ReplanBase.Stock, placeA)
	require.Equal(t, []string{"h"}, res3.ReplanBase.Facts)
}

// E1 review 3: only a step fact is inherited. A job fact and a correction
// in takenFacts are skipped by the fold but never listed, even on a fresh
// read that shows the buy.
func TestTrackReplanBaseTakenNonStepDropped(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partBuy(t, d)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	in2.StockAsOf, in2.Snapshots.Stock = 6000, stockAt(placeA, 3001, 120)
	in2.Facts = append(slices.Clone(in.Facts),
		TrackFact{ID: "j", At: 1500, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 901},
		TrackFact{ID: "x", At: 2500, Kind: "correction", Ref: "j"},
	)
	in2.Revision.TakenFacts = []string{"b", "j", "x"}
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{"b"}, res2.ReplanBase.Facts)
}

// E1 review 3: with stockAsOf 0 there is no stock read, so no read shows a
// taken fact's work: one at time 0 whose destination (place 0) is a stock
// place is dropped.
func TestTrackReplanBaseTakenNoAsOfDropped(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partBuy(t, d)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	require.Contains(t, in2.Input.StockPlaces, int64(0))
	in2.StockAsOf = 0
	in2.Facts = slices.Clone(in.Facts)
	in2.Facts[0].At = 0
	require.Equal(t, []string{"b"}, in2.Revision.TakenFacts)
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{}, res2.ReplanBase.Facts)
}

// E1 review 3: the rule is per fact. On one buy step a skip at 1500, a done
// at 1600 and the decisive done at 2000, read at 1800 with place 0 a stock
// place of revision 2: the two facts the read shows are inherited, the
// decisive one is not, so revision 3 folds it alone on its own buy step
// (done, 120 at place 0) and inherits the other two again.
func TestTrackReplanBaseFactsGroupRead(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, _ := partBuy(t, d)
	in.StockAsOf = 1800
	in.Facts = []TrackFact{
		{ID: "s1", At: 1500, Kind: "step_skipped", Step: buyStepKey(3001)},
		{ID: "d1", At: 1600, Kind: "step_done_manual", Step: buyStepKey(3001), Quantity: ptr(int64(50))},
		{ID: "d3", At: 2000, Kind: "step_done_manual", Step: buyStepKey(3001), Quantity: ptr(int64(120))},
	}
	res, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, []string{"d1", "d3", "s1"}, res.ReplanBase.Facts)

	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	require.Contains(t, in2.Input.StockPlaces, int64(0))
	res2, err := Track(d, in2)
	require.NoError(t, err)
	require.Equal(t, []string{"d1", "s1"}, res2.ReplanBase.Facts)

	rev3, in3 := nextRevision(t, d, in2, res2.ReplanBase)
	require.Equal(t, int64(200), buyOf(rev3.BuyList, 3001))
	res3, err := Track(d, in3)
	require.NoError(t, err)
	require.Equal(t, "done", stepOf(t, res3, buyStepKey(3001)).State)
	require.Equal(t, map[int64]map[int32]int64{0: {3001: 120}}, res3.ReplanBase.Stock)
	require.Equal(t, []string{"d1", "d3", "s1"}, res3.ReplanBase.Facts)
}

// (o) A correction of a taken fact acts on nothing (the basis already counts
// the work), so since 2.5.0 it raises fact_correction_taken instead of being
// dropped with no word. A correction that a later one voided raises nothing.
func TestTrackCorrectionOfTakenFact(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	in, res := partBuy(t, d)
	_, in2 := nextRevision(t, d, in, res.ReplanBase)
	before, err := Track(d, in2)
	require.NoError(t, err)

	fix := in2
	fix.Facts = append(slices.Clone(in2.Facts), TrackFact{ID: "c1", At: 3000, Kind: "correction", Ref: "b"})
	after, err := Track(d, fix)
	require.NoError(t, err)
	require.Contains(t, after.Warnings, PlanWarning{Code: "fact_correction_taken", Severity: SeverityWarn, Detail: "fact 1"})
	require.Zero(t, codeCount(after.Warnings)["fact_ignored"])
	require.Equal(t, before.Steps, after.Steps, "the fold is unchanged")

	fix.Facts = append(fix.Facts, TrackFact{ID: "c2", At: 4000, Kind: "correction", Ref: "c1"})
	undone, err := Track(d, fix)
	require.NoError(t, err)
	require.Zero(t, codeCount(undone.Warnings)["fact_correction_taken"])
}
