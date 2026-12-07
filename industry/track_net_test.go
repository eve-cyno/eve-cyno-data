package industry_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// The netting fixtures (plan 4.1) run on mini-track.json: 10 x 1001 from two
// 10-run component jobs 1002:1:1 and 1002:1:2 (3001 x50 each) and one parent
// job 1001:1:1 (3001 x100, 1002 x20), all at place 60003760, whose basis
// claims 3001 x200 there.
const netPlace = 60003760

var netFixtures = []string{
	"started-gap", "started-gap-newer", "delivered-gap", "delivered-gap-newer",
	"reservation-short", "reservation-short-none", "other-runs-feeds-stock",
	"drift", "other-wip", "next-ready-later", "next-partial", "next-buy-unused",
}

func readNetInput(t *testing.T, name string) industry.TrackInput {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "track", name+".json"))
	require.NoError(t, err)
	var in industry.TrackInput
	require.NoError(t, json.Unmarshal(raw, &in))
	return in
}

func runNet(t *testing.T, in industry.TrackInput) *industry.TrackResult {
	t.Helper()
	r, err := industry.Track(miniPack(t, "mini-track.json"), in)
	require.NoError(t, err)
	return r
}

func netState(t *testing.T, r *industry.TrackResult, id string) industry.TrackJobState {
	t.Helper()
	for _, s := range r.Jobs {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no job %s", id)
	return industry.TrackJobState{}
}

// TestTrackNetGolden pins the whole result of every netting fixture. Rewrite
// with -update -run TestTrackNetGolden.
func TestTrackNetGolden(t *testing.T) {
	for _, name := range netFixtures {
		t.Run(name, func(t *testing.T) {
			r := runNet(t, readNetInput(t, name))
			got, err := json.MarshalIndent(r, "", "  ")
			require.NoError(t, err)
			got = append(got, '\n')
			path := filepath.Join("testdata", "track", name+".golden.json")
			if *update {
				require.NoError(t, os.WriteFile(path, got, 0o644))
				return
			}
			want, err := os.ReadFile(path)
			require.NoError(t, err, "missing %s: run with -update -run TestTrackNetGolden", path)
			require.Equal(t, string(want), string(got))
		})
	}
}

// TestTrackGapStarted: 1002:1:1 started at 5000 after the stock read at 4000,
// so the 150 units read still hold its 50; the gap takes them out. 1002:1:2
// takes 50 of the 100 left and the parent is short 3001 x50 with nothing
// pending (1002 x20 is pending from the two component jobs). Read at 6000,
// the stock already lacks them: the parent is planned on the pending 1002.
func TestTrackGapStarted(t *testing.T) {
	r := runNet(t, readNetInput(t, "started-gap"))
	require.Equal(t, "running", netState(t, r, "1002:1:1").State)
	require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
	p := netState(t, r, "1001:1:1")
	require.Equal(t, "blocked", p.State)
	require.Equal(t, "input_short", p.Reason)
	require.Equal(t, "buy", p.Action)
	require.Equal(t, []industry.PlanQty{{TypeID: 1002, Quantity: 20}, {TypeID: 3001, Quantity: 50}}, p.Short)
	// E4 (ruling 7, since 2.3.0): the read at 4000 still holds the 50 units
	// 1002:1:1 took at 5000, so the claim keeps them: 200, not 150.
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: netPlace, Quantity: 200}}, r.ClaimsOpen)
	// The live schedule (T10): the running 1002:1:1 is off the path.
	require.Equal(t, []string{"1002:1:2", "1001:1:1"}, r.Schedule.CriticalPath)

	r = runNet(t, readNetInput(t, "started-gap-newer"))
	p = netState(t, r, "1001:1:1")
	require.Equal(t, "planned", p.State)
	require.Empty(t, p.Reason)
	require.Equal(t, []industry.PlanQty{{TypeID: 1002, Quantity: 20}}, p.Short)
	require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
}

// TestTrackClaimsHeldUntilReadPassesStart (E4, ruling 7): a started job's
// inputs stay in claimsOpen while its start is after the stock read of its
// row's owner, since the read still shows them and another project must not
// see them free. An unknown start (a row with no startAt) releases the
// claim. The drift keeps the 2.2.0 claims (claimsLeft): it is the same in
// every case.
func TestTrackClaimsHeldUntilReadPassesStart(t *testing.T) {
	claim := func(q int64) []industry.StockClaim {
		return []industry.StockClaim{{TypeID: 3001, Place: netPlace, Quantity: q}}
	}
	noStart := readNetInput(t, "started-gap")
	noStart.Jobs[0].StartAt = nil
	perOwner := readNetInput(t, "started-gap")
	perOwner.StockAsOfByOwner = map[string]int64{"c1": 6000}
	noRead := readNetInput(t, "started-gap")
	noRead.StockAsOf = 0
	for _, tc := range []struct {
		name string
		in   industry.TrackInput
		want int64
	}{
		{"start after the read", readNetInput(t, "started-gap"), 200},
		{"read after the start", readNetInput(t, "started-gap-newer"), 150},
		{"owner read after the start", perOwner, 150},
		{"row with no startAt", noStart, 150},
		// Ruling (E4, no read): read time 0 is a missing read, so any
		// start > 0 is after it and the claim holds (ruling 5).
		{"no stock read", noRead, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runNet(t, tc.in)
			require.Equal(t, "running", netState(t, r, "1002:1:1").State)
			require.Equal(t, claim(tc.want), r.ClaimsOpen)
			require.Equal(t, []industry.TrackDrift{}, r.Drift)
		})
	}
}

// TestTrackGapDelivered: both component jobs delivered at 6000 after the
// stock read at 4000, so their 20 units are not in it; the gap adds them at
// the row's place and the parent is ready. Read at 7000 the stock shows the
// 10 it holds and nothing is added: the parent is short 1002 x10.
func TestTrackGapDelivered(t *testing.T) {
	r := runNet(t, readNetInput(t, "delivered-gap"))
	require.Equal(t, "delivered", netState(t, r, "1002:1:1").State)
	p := netState(t, r, "1001:1:1")
	require.Equal(t, "materials_ready", p.State)
	require.Empty(t, p.Short)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: netPlace, Quantity: 100}}, r.ClaimsOpen)

	r = runNet(t, readNetInput(t, "delivered-gap-newer"))
	p = netState(t, r, "1001:1:1")
	require.Equal(t, "blocked", p.State)
	require.Equal(t, "input_short", p.Reason)
	require.Equal(t, []industry.PlanQty{{TypeID: 1002, Quantity: 10}}, p.Short)
}

// TestTrackNetReservation: 160 units, the components take 100, the parent is
// short 40 of 3001 that another project reserved at the place: the reason is
// reserved_elsewhere (change_priority); with no reservation, input_short.
func TestTrackNetReservation(t *testing.T) {
	r := runNet(t, readNetInput(t, "reservation-short"))
	require.Equal(t, "materials_ready", netState(t, r, "1002:1:1").State)
	require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
	p := netState(t, r, "1001:1:1")
	require.Equal(t, "blocked", p.State)
	require.Equal(t, "reserved_elsewhere", p.Reason)
	require.Equal(t, "change_priority", p.Action)
	require.Equal(t, []industry.PlanQty{{TypeID: 1002, Quantity: 20}, {TypeID: 3001, Quantity: 40}}, p.Short)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: netPlace, Quantity: 200}}, r.ClaimsOpen)

	in := readNetInput(t, "reservation-short")
	in.ReservedElsewhere[netPlace][3001] = 39
	p = netState(t, runNet(t, in), "1001:1:1")
	require.Equal(t, "input_short", p.Reason, "a reservation below the uncovered short is not the reason")

	p = netState(t, runNet(t, readNetInput(t, "reservation-short-none")), "1001:1:1")
	require.Equal(t, "blocked", p.State)
	require.Equal(t, "input_short", p.Reason)
	require.Equal(t, "buy", p.Action)
}

// TestTrackNetOtherRuns: 1002:1:1 is linked to a 20-run row (the plan has 10
// runs): job_runs_differ (info), and its delivered 20 units feed the parent,
// which is ready; its inputs, scaled to 20 runs, leave the open claims.
func TestTrackNetOtherRuns(t *testing.T) {
	r := runNet(t, readNetInput(t, "other-runs-feeds-stock"))
	var w *industry.PlanWarning
	for i := range r.Warnings {
		if r.Warnings[i].Code == "job_runs_differ" {
			w = &r.Warnings[i]
		}
	}
	require.NotNil(t, w)
	require.Equal(t, "1002:1:1", w.JobID)
	require.Equal(t, "row 20 runs, plan 10", w.Detail)
	require.Equal(t, industry.SeverityInfo, w.Severity)
	require.Equal(t, "materials_ready", netState(t, r, "1001:1:1").State)
	require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: netPlace, Quantity: 100}}, r.ClaimsOpen)

	// The same row with the plan's runs warns nothing.
	in := readNetInput(t, "other-runs-feeds-stock")
	ten := int64(10)
	in.Jobs[0].Runs = &ten
	for _, w := range runNet(t, in).Warnings {
		require.NotEqual(t, "job_runs_differ", w.Code)
	}
}

// netRow is a manufacturing row of 1002 at the fixture place.
func netRow(id, start int64, status string) industry.TrackJob {
	bp, prod, runs, fac, end := int32(2002), int32(1002), int64(10), int64(netPlace), int64(20_000)
	return industry.TrackJob{
		JobID: id, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod, Runs: &runs,
		Status: status, StartAt: &start, EndAt: &end, FacilityID: &fac,
		Holder: "character", OwnerKey: "c1", InstalledByCountedCharacter: true,
	}
}

// TestTrackNetClaimsInvariant is the T7 property: as project A's jobs start
// and the stock is read again after each start, A's live stock minus its open
// claims at the place stays the same (here 0: the claims are the whole stock).
func TestTrackNetClaimsInvariant(t *testing.T) {
	base := readNetInput(t, "reservation-short-none")
	base.Input.Targets[0].Quantity = 10
	for started := 0; started <= 2; started++ {
		in := base
		in.Facts = nil
		in.Jobs = nil
		stock := int64(200 - 50*started)
		in.Snapshots.Stock = map[int64]map[int32]int64{netPlace: {3001: stock}}
		in.StockAsOf = 9_000
		for k := 0; k < started; k++ {
			key := []string{"1002:1:1", "1002:1:2"}[k]
			id := int64(301 + k)
			in.Facts = append(in.Facts, industry.TrackFact{ID: key, At: 3000, Kind: "job_linked", JobKey: key, ESIJobID: id})
			in.Jobs = append(in.Jobs, netRow(id, 5000, "active"))
		}
		r := runNet(t, in)
		var open int64
		for _, c := range r.ClaimsOpen {
			if c.Place == netPlace && c.TypeID == 3001 {
				open += c.Quantity
			}
		}
		require.Equal(t, int64(0), stock-open, "%d started", started)
	}
}

// TestTrackNetClaimsInvariantTwoPlaces is the same property with two stock
// places and claims for part of the stock: the jobs run at A, so at A the
// live stock minus the open claim stays the free 110 as they start, and B,
// untouched, keeps its 15.
func TestTrackNetClaimsInvariantTwoPlaces(t *testing.T) {
	const a, b = int64(netPlace), int64(60008494)
	base := readNetInput(t, "reservation-short-none")
	base.Input.Targets[0].Quantity = 10
	base.Input.StockPlaces = []int64{a, b}
	base.Revision.Basis.Claims = []industry.StockClaim{{TypeID: 3001, Place: a, Quantity: 150}, {TypeID: 3001, Place: b, Quantity: 25}}
	for started := 0; started <= 2; started++ {
		in := base
		in.Facts = nil
		in.Jobs = nil
		stockA := int64(260 - 50*started)
		in.Snapshots.Stock = map[int64]map[int32]int64{a: {3001: stockA}, b: {3001: 40}}
		in.StockAsOf = 9_000
		for k := 0; k < started; k++ {
			key := []string{"1002:1:1", "1002:1:2"}[k]
			id := int64(301 + k)
			in.Facts = append(in.Facts, industry.TrackFact{ID: key, At: 3000, Kind: "job_linked", JobKey: key, ESIJobID: id})
			in.Jobs = append(in.Jobs, netRow(id, 5000, "active"))
		}
		r := runNet(t, in)
		open := map[int64]int64{}
		for _, c := range r.ClaimsOpen {
			if c.TypeID == 3001 {
				open[c.Place] += c.Quantity
			}
		}
		require.Equal(t, int64(110), stockA-open[a], "%d started, place A", started)
		require.Equal(t, int64(15), 40-open[b], "%d started, place B", started)
	}
}

// TestTrackNetHaulMovesClaim: the job runs at place B, the stock and the
// claim are at A, the plan hauls 3001 A->B. A done haul moves the open claim
// by its done quantity (bounded by what is open at A); a job started at B
// then takes its inputs out of the moved claim once the stock read passes
// its start.
func TestTrackNetHaulMovesClaim(t *testing.T) {
	const a, b = int64(netPlace), int64(60008494)
	in := readNetInput(t, "reservation-short-none")
	in.Input.Manufacturing.PlaceID = b
	in.Snapshots.Stock = map[int64]map[int32]int64{a: {3001: 200}}
	r := runNet(t, in)
	require.Equal(t, []industry.HaulItem{{TypeID: 3001, From: a, To: b, Quantity: 200, VolumeE4: r.Plan.HaulList[0].VolumeE4}}, r.Plan.HaulList)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: a, Quantity: 200}}, r.ClaimsOpen)

	step := "haul:3001:60003760:60008494"
	q := int64(120)
	in.Facts = []industry.TrackFact{{ID: "h", At: 3500, Kind: "step_done_manual", Step: step, Quantity: &q}}
	r = runNet(t, in)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: a, Quantity: 80}, {TypeID: 3001, Place: b, Quantity: 120}}, r.ClaimsOpen)

	in.Facts = []industry.TrackFact{
		{ID: "h", At: 3500, Kind: "step_done_manual", Step: step},
		{ID: "l", At: 3600, Kind: "job_linked", JobKey: "1002:1:1", ESIJobID: 301},
	}
	// Started at 3800, before the read at 4000: the job's inputs leave the
	// claim, though B is not a stock place (the claim follows the owner's
	// read time, which other projects net against, so it does not wait for
	// a read of B).
	row := netRow(301, 3800, "active")
	row.FacilityID = ptrI64(b)
	in.Jobs = []industry.TrackJob{row}
	r = runNet(t, in)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: b, Quantity: 150}}, r.ClaimsOpen)

	// Started at 5000, after the read (E4): the claim holds them.
	in.Jobs[0].StartAt = ptrI64(5000)
	r = runNet(t, in)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: b, Quantity: 200}}, r.ClaimsOpen)
}

func ptrI64(v int64) *int64 { return &v }

// TestTrackNetDoneQuantityClamp: a done quantity above the step's is read as
// the step's (the whole step done); 0 is done with nothing moved, so the
// whole haul is still to come and the claim stays at A.
func TestTrackNetDoneQuantityClamp(t *testing.T) {
	const a, b = int64(netPlace), int64(60008494)
	in := readNetInput(t, "reservation-short-none")
	in.Input.Manufacturing.PlaceID = b
	in.Snapshots.Stock = map[int64]map[int32]int64{a: {3001: 200}}
	step := "haul:3001:60003760:60008494"
	big := int64(5000)
	in.Facts = []industry.TrackFact{{ID: "h", At: 3500, Kind: "step_done_manual", Step: step, Quantity: &big}}
	r := runNet(t, in)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: b, Quantity: 200}}, r.ClaimsOpen)

	zero := int64(0)
	in.Facts[0].Quantity = &zero
	r = runNet(t, in)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: a, Quantity: 200}}, r.ClaimsOpen)
}

// TestTrackLiveStockClamp: a stock read at the bound plus a done haul into
// the place (after the read) puts the netting's pool past maxDemand. The
// drift plan reads that pool as its stock and must not refuse it: the live
// stock is clamped to the bound, so Track still answers.
func TestTrackLiveStockClamp(t *testing.T) {
	const a, b = int64(netPlace), int64(60008494)
	const bound = int64(1_000_000_000_000_000)
	in := readNetInput(t, "reservation-short-none")
	in.Input.Manufacturing.PlaceID = b
	in.Input.StockPlaces = []int64{a, b}
	in.Snapshots.Stock = map[int64]map[int32]int64{a: {3001: 200}, b: {3001: bound}}
	q := int64(120)
	in.Facts = []industry.TrackFact{{ID: "h", At: 5000, Kind: "step_done_manual", Step: "haul:3001:60003760:60008494", Quantity: &q}}
	r, err := industry.Track(miniPack(t, "mini-track.json"), in)
	require.NoError(t, err)
	require.Equal(t, []industry.HaulItem{{TypeID: 3001, From: a, To: b, Quantity: 200, VolumeE4: r.Plan.HaulList[0].VolumeE4}}, r.Plan.HaulList)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: a, Quantity: 80}, {TypeID: 3001, Place: b, Quantity: 120}}, r.ClaimsOpen)
}

// TestTrackDeliveredProducerUnreadPlace (E2, spec 10.1): the component jobs
// run and deliver at a station that is not a stock place, before the stock
// read. Nobody read that station, so the read cannot show their 20 units:
// the delivered gap adds them there and the parent is not short of 1002.
func TestTrackDeliveredProducerUnreadPlace(t *testing.T) {
	const unread = int64(60008494)
	in := readNetInput(t, "delivered-gap-newer")
	in.Input.Manufacturing.PlaceID = unread
	for i := range in.Jobs {
		in.Jobs[i].FacilityID = ptrI64(unread)
		in.Jobs[i].PlaceID = ptrI64(unread)
	}
	r := runNet(t, in)
	require.Equal(t, "delivered", netState(t, r, "1002:1:1").State)
	require.Equal(t, "delivered", netState(t, r, "1002:1:2").State)
	p := netState(t, r, "1001:1:1")
	for _, q := range p.Short {
		require.NotEqual(t, int32(1002), q.TypeID, "a delivered producer's output at an unread place is short: %v", p.Short)
	}
}

// TestTrackNoStockReadDoneBuy (E2, ruling 5): with stockAsOf 0 there is no
// stock read, so a done buy has arrived; its units have no place (pool place
// 0) and feed the placed component jobs, which are materials_ready. The
// basis has no claims, so the basis plan buys all of 3001.
func TestTrackNoStockReadDoneBuy(t *testing.T) {
	in := readNetInput(t, "reservation-short-none")
	in.Snapshots.Stock = nil
	in.Revision.Basis.Claims = nil // the basis plan buys all of 3001
	in.StockAsOf = 0
	in.Facts = []industry.TrackFact{{ID: "b", At: 3500, Kind: "step_done_manual", Step: "buy:3001"}}
	r := runNet(t, in)
	require.Len(t, r.Plan.BuyList, 1)
	require.Equal(t, int32(3001), r.Plan.BuyList[0].TypeID)
	require.Equal(t, int64(200), r.Plan.BuyList[0].Quantity)
	require.Equal(t, "materials_ready", netState(t, r, "1002:1:1").State)
	require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
	p := netState(t, r, "1001:1:1")
	require.Equal(t, "planned", p.State)
	require.Equal(t, []industry.PlanQty{{TypeID: 1002, Quantity: 20}}, p.Short)
}

// TestTrackGapPerOwner (E3, ruling 6): a row's events are judged against
// its owner's stock read time (stockAsOfByOwner[ownerKey]), else against
// stockAsOf. The fixture rows belong to owner c1.
func TestTrackGapPerOwner(t *testing.T) {
	t.Run("a: owner read after the delivery", func(t *testing.T) {
		// delivered-gap-newer's stock (1002 x10 shows) with the global read
		// at 4000: c1 read at 7000, so its deliveries at 6000 are in the read.
		in := readNetInput(t, "delivered-gap-newer")
		in.StockAsOf = 4000
		in.StockAsOfByOwner = map[string]int64{"c1": 7000}
		p := netState(t, runNet(t, in), "1001:1:1")
		require.Equal(t, "blocked", p.State)
		require.Equal(t, "input_short", p.Reason)
		require.Equal(t, []industry.PlanQty{{TypeID: 1002, Quantity: 10}}, p.Short)
	})
	t.Run("b: owner read after the start", func(t *testing.T) {
		in := readNetInput(t, "started-gap")
		in.StockAsOfByOwner = map[string]int64{"c1": 6000}
		r := runNet(t, in)
		p := netState(t, r, "1001:1:1")
		require.Equal(t, "planned", p.State)
		require.Empty(t, p.Reason)
		require.Equal(t, []industry.PlanQty{{TypeID: 1002, Quantity: 20}}, p.Short)
		require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
	})
	t.Run("c: an owner not in the map uses stockAsOf", func(t *testing.T) {
		in := readNetInput(t, "delivered-gap")
		in.StockAsOfByOwner = map[string]int64{"c2": 7000}
		r := runNet(t, in)
		p := netState(t, r, "1001:1:1")
		require.Equal(t, "materials_ready", p.State)
		require.Empty(t, p.Short)
		require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: netPlace, Quantity: 100}}, r.ClaimsOpen)
	})
	t.Run("d: two owners at one station", func(t *testing.T) {
		// c1 read at 4000, c2 at 7000; both deliver 10 at 6000. The read
		// shows c2's 10 only, so only c1's delivery is added: 20, enough.
		// With the global read 7000 alone the parent would be short. (With
		// 4000 alone it would be over-counted, 30, yet still draw 20: the
		// exact count is TestNetPoolPerOwner's.)
		in := readNetInput(t, "delivered-gap-newer")
		in.StockAsOf = 7000
		in.Jobs[1].OwnerKey = "c2"
		in.StockAsOfByOwner = map[string]int64{"c1": 4000, "c2": 7000}
		p := netState(t, runNet(t, in), "1001:1:1")
		require.Equal(t, "materials_ready", p.State)
		require.Empty(t, p.Short)
	})
	t.Run("e: no read, done buy, consumer at an unread place", func(t *testing.T) {
		const unread = int64(60008494)
		in := readNetInput(t, "reservation-short-none")
		in.Input.Manufacturing.PlaceID = unread
		in.Snapshots.Stock = nil
		in.Revision.Basis.Claims = nil
		in.StockAsOf = 0
		in.StockAsOfByOwner = nil
		in.Facts = []industry.TrackFact{{ID: "b", At: 3500, Kind: "step_done_manual", Step: "buy:3001"}}
		r := runNet(t, in)
		require.Equal(t, "materials_ready", netState(t, r, "1002:1:1").State)
		require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
	})
	t.Run("f: no read, started job and a consumer at an unread place", func(t *testing.T) {
		// Review Focus 3 in one Track: stockAsOf 0, a done buy covering the
		// consumer's input, the consumer placed where no stock was read, and a
		// started job (start > 0) whose inputs stay in claimsOpen: the claim
		// of 150 stays 150 (released it would be 100).
		const unread = int64(60008494)
		in := readNetInput(t, "started-gap")
		in.Input.Manufacturing.PlaceID = unread
		in.Snapshots.Stock = nil
		in.Revision.Basis.Claims = []industry.StockClaim{{TypeID: 3001, Place: unread, Quantity: 150}}
		in.StockAsOf = 0
		in.StockAsOfByOwner = nil
		in.Facts = append(in.Facts, industry.TrackFact{ID: "b", At: 3500, Kind: "step_done_manual", Step: "buy:3001"})
		r := runNet(t, in)
		require.Equal(t, "running", netState(t, r, "1002:1:1").State)
		require.Equal(t, "materials_ready", netState(t, r, "1002:1:2").State)
		require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: unread, Quantity: 150}}, r.ClaimsOpen)
	})
}
