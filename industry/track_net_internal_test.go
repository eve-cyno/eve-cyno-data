package industry

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

// netFixture is a random netting context: jobs at the manufacturing place
// 100 (stock places 100 and 200) or with no place, in every state, linked to
// rows or decided by facts, a buy and a haul step, and basis WIP, with every
// time in 1..last.
func netFixture(rng *rand.Rand, last int64) (netCtx, map[netPT]int64) {
	in := &TrackInput{
		Input: PlanInput{
			Manufacturing: Facility{PlaceID: 100},
			StockPlaces:   []int64{100, 200},
		},
		Snapshots: Snapshots{Stock: map[int64]map[int32]int64{
			100: {3001: 500, 3002: 40},
			200: {3001: 70},
		}},
		Revision: TrackRevision{Basis: &TrackBasis{Carried: map[string]int64{}}},
		Now:      last + 1,
	}
	tm := func() int64 { return 1 + rng.Int64N(last) }
	c := netCtx{
		in:    in,
		links: map[string]trackLink{},
		facts: foldedFacts{Links: map[string]int64{}, Steps: map[string]factMark{}, Jobs: map[string]factMark{}},
		rows:  map[int64]*TrackJob{},
		buy:   []BuyItem{{TypeID: 3002, Quantity: 30}},
		haul:  []HaulItem{{TypeID: 3001, From: 100, To: 200, Quantity: 50}},
	}
	states := []string{"", "running", "ready", "delivered", "cancelled"}
	n := 1 + rng.IntN(8)
	for i := range n {
		id := fmt.Sprintf("1002:1:%d", i+1)
		fac := "manufacturing"
		if rng.IntN(3) == 0 {
			fac = ""
		}
		j := PlanJob{
			ID: id, TypeID: 1002, Activity: 1, BlueprintTypeID: 2002, Runs: 10, Facility: fac,
			Inputs:  []PlanQty{{TypeID: 3001, Quantity: 20 + rng.Int64N(30)}, {TypeID: 2002, Quantity: 1}},
			Outputs: []PlanQty{{TypeID: 1002, Quantity: 10}},
		}
		c.jobs = append(c.jobs, j)
		st := states[rng.IntN(len(states))]
		s := TrackJobState{ID: id, State: st}
		switch {
		case st == "" || st == "cancelled":
		case st == "delivered" && rng.IntN(2) == 0:
			// a PI or manual job: delivered by a fact, no link
			c.facts.Jobs[id] = factMark{State: "delivered", At: tm()}
		default:
			esi := int64(900 + i)
			c.links[id] = trackLink{ESIJobID: esi, By: "fact"}
			r := &TrackJob{JobID: esi, Status: "active", StartAt: ptr(tm()), Runs: ptr(int64(5 + rng.IntN(10)))}
			if rng.IntN(2) == 0 {
				r.FacilityID = ptr(int64(100))
			}
			if st == "delivered" {
				r.Status, r.CompletedAt = "delivered", ptr(*r.StartAt+rng.Int64N(last-*r.StartAt+1))
				if rng.IntN(2) == 0 {
					r.PlaceID = ptr(int64(200))
				}
			}
			c.rows[esi] = r
		}
		c.states = append(c.states, s)
	}
	if rng.IntN(2) == 0 {
		c.facts.Steps[haulStepKey(3001, 100, 200)] = factMark{State: "done", Quantity: rng.Int64N(51), At: tm()}
	}
	if rng.IntN(2) == 0 {
		c.facts.Steps[buyStepKey(3002)] = factMark{State: "done", Quantity: rng.Int64N(31), At: tm()}
	}
	k := "1003:1:1"
	in.Revision.Basis.Carried[k] = 7
	if rng.IntN(2) == 0 {
		c.links[k] = trackLink{ESIJobID: 99, By: "fact"}
		c.rows[99] = &TrackJob{JobID: 99, Status: "delivered", StartAt: ptr(int64(1)), CompletedAt: ptr(tm()), PlaceID: ptr(int64(200))}
	}
	live := map[netPT]int64{}
	for pl, m := range in.Snapshots.Stock {
		for t, q := range m {
			live[netPT{pl, t}] = q
		}
	}
	return c, live
}

func nonZero(m map[netPT]int64) map[netPT]int64 {
	out := map[netPT]int64{}
	for k, v := range m {
		if v != 0 {
			out[k] = v
		}
	}
	return out
}

// TestNetGapsZeroAtStockAsOf is the gap property (brief ruling): with the
// stock read at or after every start, delivery and fact, neither gap nor a
// done haul moves the pool, which is the stock read.
func TestNetGapsZeroAtStockAsOf(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	const last = 1000
	moved := 0
	for range 500 {
		c, live := netFixture(rng, last)
		c.in.StockAsOf = last
		p, _ := c.pool()
		require.Equal(t, live, nonZero(p.stock))

		// Sanity: the same context read with no stock time counts the gaps.
		c.in.StockAsOf = 0
		p, _ = c.pool()
		if !maps.Equal(live, nonZero(p.stock)) {
			moved++
		}
	}
	require.Positive(t, moved, "no fixture had a gap: the property tests nothing")
}

// TestNetGapEdges pins the edges of the two gaps: a start or a delivery at
// the stock read is in it; one a millisecond later is not.
func TestNetGapEdges(t *testing.T) {
	mk := func(state string, start, done int64) netCtx {
		in := &TrackInput{
			Input:     PlanInput{Manufacturing: Facility{PlaceID: 100}, StockPlaces: []int64{100}},
			Snapshots: Snapshots{Stock: map[int64]map[int32]int64{100: {3001: 100}}},
			StockAsOf: 50, Now: 100,
		}
		r := &TrackJob{JobID: 9, Status: "active", StartAt: ptr(start)}
		if state == "delivered" {
			r.Status, r.CompletedAt = "delivered", ptr(done)
		}
		return netCtx{
			in: in, rows: map[int64]*TrackJob{9: r},
			links:  map[string]trackLink{"1002:1:1": {ESIJobID: 9, By: "fact"}},
			facts:  foldedFacts{Steps: map[string]factMark{}, Jobs: map[string]factMark{}},
			states: []TrackJobState{{ID: "1002:1:1", State: state}},
			jobs: []PlanJob{{ID: "1002:1:1", TypeID: 1002, Activity: 1, BlueprintTypeID: 2002, Runs: 10, Facility: "manufacturing",
				Inputs: []PlanQty{{TypeID: 3001, Quantity: 30}, {TypeID: 2002, Quantity: 1}}, Outputs: []PlanQty{{TypeID: 1002, Quantity: 10}}}},
		}
	}
	for _, tc := range []struct {
		name        string
		state       string
		start, done int64
		mat, prod   int64
		pending     int64
	}{
		{"started at the read", "running", 50, 0, 100, 0, 10},
		{"started after the read", "running", 51, 0, 70, 0, 10},
		{"delivered at the read", "delivered", 51, 50, 70, 0, 0},
		{"delivered after the read", "delivered", 51, 51, 70, 10, 0},
		{"delivered after a start before", "delivered", 40, 60, 100, 10, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := mk(tc.state, tc.start, tc.done)
			p, _ := c.pool()
			require.Equal(t, tc.mat, p.stock[netPT{100, 3001}])
			require.Equal(t, tc.prod, p.stock[netPT{100, 1002}])
			require.Zero(t, p.stock[netPT{100, 2002}], "the blueprint input is not stock")
			require.Equal(t, tc.pending, p.pending[1002])
		})
	}
}

// TestNetScale pins the runs scaling: inputs per run rounded up, outputs per
// run rounded down, the plan's figure for the plan's runs or no row runs.
func TestNetScale(t *testing.T) {
	require.Equal(t, int64(25), scaleIn(41, 10, ptr(int64(5)))) // ceil(4.1)*5
	require.Equal(t, int64(41), scaleIn(41, 10, ptr(int64(10))))
	require.Equal(t, int64(41), scaleIn(41, 10, nil))
	require.Equal(t, int64(20), scaleOut(41, 10, ptr(int64(5)))) // floor(4.1)*5
	require.Equal(t, int64(41), scaleOut(41, 10, nil))
}

// TestNetOverride pins the blocked reasons the plan's warnings give.
func TestNetOverride(t *testing.T) {
	j := &PlanJob{ID: "1002:5:1", TypeID: 1002, Activity: 5, BlueprintTypeID: 2002}
	for _, tc := range []struct {
		name string
		w    PlanWarning
		want string
	}{
		{"invention probability zero", PlanWarning{Code: "invention_probability_zero", Node: "1002:5", Severity: SeverityBlocking}, reasonNodeBlocked},
		{"cost only", PlanWarning{Code: "price_missing", Node: "1002:5", Severity: SeverityBlocking}, ""},
		{"other node", PlanWarning{Code: "invention_probability_zero", Node: "1003:5", Severity: SeverityBlocking}, ""},
		{"blueprint assumed", PlanWarning{Code: "blueprint_assumed", Node: "1002:5", TypeID: 2002, Severity: SeverityWarn}, reasonNoBlueprint},
		{"blueprint assumed, other type", PlanWarning{Code: "blueprint_assumed", Node: "1002:5", TypeID: 2003, Severity: SeverityWarn}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := netCtx{warns: []PlanWarning{tc.w}}
			require.Equal(t, tc.want, c.override(j))
		})
	}
	for r, a := range map[string]string{reasonNodeBlocked: "replan", reasonNoBlueprint: "buy_instead", reasonInputShort: "buy", reasonReservedElsewhere: "change_priority"} {
		require.Equal(t, a, blockedAction[r], r)
	}
}

// TestNetCarriedOverlay pins the basis WIP overlay (spec 1.2C): a linked key
// takes its row's place and end; delivered after the read it adds its units
// there; running, or not linked, it is pending; cancelled it gives nothing.
func TestNetCarriedOverlay(t *testing.T) {
	mk := func(r *TrackJob, mark string) (netCtx, *netPool) {
		c := netCtx{
			in: &TrackInput{
				Input:     PlanInput{StockPlaces: []int64{200, 300}},
				StockAsOf: 50, Now: 100, Revision: TrackRevision{Basis: &TrackBasis{Carried: map[string]int64{"1003:1:1": 7, "1004:1:1": 0}}},
			},
			links: map[string]trackLink{}, rows: map[int64]*TrackJob{},
			facts: foldedFacts{Jobs: map[string]factMark{}},
		}
		if r != nil {
			c.links["1003:1:1"] = trackLink{ESIJobID: r.JobID, By: "fact"}
			c.rows[r.JobID] = r
		}
		if mark != "" {
			c.facts.Jobs["1003:1:1"] = factMark{State: mark, At: 60}
		}
		return c, &netPool{stock: map[netPT]int64{}, pending: map[int32]int64{}}
	}
	c, p := mk(&TrackJob{JobID: 5, Status: "active", PlaceID: ptr(int64(200)), FacilityID: ptr(int64(300)), EndAt: ptr(int64(80))}, "")
	require.Equal(t, []carriedLive{{Key: "1003:1:1", TypeID: 1003, Units: 7, Place: 200, ReadyAt: 80}}, c.carried(p))
	require.Equal(t, int64(7), p.pending[1003])
	require.Empty(t, nonZero(p.stock))

	c, p = mk(&TrackJob{JobID: 5, Status: "delivered", FacilityID: ptr(int64(300)), CompletedAt: ptr(int64(51))}, "")
	require.Equal(t, int64(300), c.carried(p)[0].Place)
	require.Equal(t, map[netPT]int64{{300, 1003}: 7}, nonZero(p.stock))
	require.Zero(t, p.pending[1003])

	c, p = mk(&TrackJob{JobID: 5, Status: "delivered", PlaceID: ptr(int64(200)), CompletedAt: ptr(int64(50))}, "")
	c.carried(p)
	require.Empty(t, nonZero(p.stock), "delivered at the read: in the stock read")

	// E2: at a place nobody read, the stock read cannot show it.
	c, p = mk(&TrackJob{JobID: 5, Status: "delivered", PlaceID: ptr(int64(400)), CompletedAt: ptr(int64(50))}, "")
	c.carried(p)
	require.Equal(t, map[netPT]int64{{400, 1003}: 7}, nonZero(p.stock), "delivered before the read at an unread place")

	// E2: with no stock read, every delivery counts.
	c, p = mk(&TrackJob{JobID: 5, Status: "delivered", PlaceID: ptr(int64(200)), CompletedAt: ptr(int64(0))}, "")
	c.in.StockAsOf = 0
	c.carried(p)
	require.Equal(t, map[netPT]int64{{200, 1003}: 7}, nonZero(p.stock), "no stock read")

	c, p = mk(nil, "")
	require.Empty(t, c.carried(p), "no row: no overlay")
	require.Equal(t, int64(7), p.pending[1003])

	c, p = mk(nil, "cancelled")
	c.carried(p)
	require.Zero(t, p.pending[1003])
	require.Empty(t, nonZero(p.stock))

	c, p = mk(nil, "delivered")
	c.carried(p)
	require.Equal(t, map[netPT]int64{{0, 1003}: 7}, nonZero(p.stock), "a fact after the read, no row: place unknown")
}

// TestNetStepPending pins what the buy and haul steps leave pending.
func TestNetStepPending(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mark    *factMark
		pending int64
		from    int64
		to      int64
	}{
		{"not done", nil, 50, 0, 0},
		{"skipped", &factMark{State: "skipped", At: 60}, 0, 0, 0},
		{"done, nothing moved", &factMark{State: "done", Quantity: 0, At: 60}, 50, 0, 0},
		{"done in part after the read", &factMark{State: "done", Quantity: 20, At: 60}, 30, -20, 20},
		{"done in full at the read", &factMark{State: "done", Quantity: 50, At: 50}, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := netCtx{
				in:    &TrackInput{Input: PlanInput{StockPlaces: []int64{100, 200}}, StockAsOf: 50},
				buy:   []BuyItem{{TypeID: 3002, Quantity: 30}, {TypeID: 3002, Quantity: 20}},
				haul:  []HaulItem{{TypeID: 3001, From: 100, To: 200, Quantity: 50}},
				facts: foldedFacts{Steps: map[string]factMark{}, Jobs: map[string]factMark{}},
			}
			if tc.mark != nil {
				c.facts.Steps[buyStepKey(3002)] = *tc.mark
				c.facts.Steps[haulStepKey(3001, 100, 200)] = *tc.mark
			}
			p, _ := c.pool()
			require.Equal(t, tc.pending, p.pending[3001], "haul")
			require.Equal(t, tc.from, p.stock[netPT{100, 3001}])
			require.Equal(t, tc.to, p.stock[netPT{200, 3001}])
			buy := tc.pending
			if tc.mark != nil && tc.mark.State == "done" && tc.mark.At > 50 {
				buy = 50 // bought after the read: the whole step is still to come
			}
			require.Equal(t, buy, p.pending[3002], "buy")
		})
	}
}

// TestNetStepUnreadAndNoRead (E2): each side of a done haul counts on its
// own, so a haul done before the read into a place nobody read adds there
// while its read source is unchanged; with no stock read a done buy's units
// are at place 0 and only the rest is pending.
func TestNetStepUnreadAndNoRead(t *testing.T) {
	mk := func(asOf int64) netCtx {
		return netCtx{
			in:    &TrackInput{Input: PlanInput{StockPlaces: []int64{100}}, StockAsOf: asOf},
			buy:   []BuyItem{{TypeID: 3002, Quantity: 50}},
			haul:  []HaulItem{{TypeID: 3001, From: 100, To: 300, Quantity: 50}},
			facts: foldedFacts{Steps: map[string]factMark{}, Jobs: map[string]factMark{}},
		}
	}
	c := mk(50)
	c.facts.Steps[haulStepKey(3001, 100, 300)] = factMark{State: "done", Quantity: 40, At: 40}
	c.facts.Steps[buyStepKey(3002)] = factMark{State: "done", Quantity: 30, At: 40}
	p, _ := c.pool()
	require.Equal(t, map[netPT]int64{{300, 3001}: 40}, nonZero(p.stock))
	require.Equal(t, map[int32]int64{3001: 10, 3002: 20}, p.pending)

	c.in.StockAsOf = 0
	p, _ = c.pool()
	require.Equal(t, map[netPT]int64{{100, 3001}: -40, {300, 3001}: 40, {0, 3002}: 30}, nonZero(p.stock))
	require.Equal(t, map[int32]int64{3001: 10, 3002: 20}, p.pending)
}

// TestFoldDoneQuantityClamp pins the done quantity ruling: clamped to
// 0..the step's quantity; 0 is done with nothing moved.
func TestFoldDoneQuantityClamp(t *testing.T) {
	buy := []BuyItem{{TypeID: 3002, Quantity: 30}}
	for _, tc := range []struct {
		q    *int64
		want int64
	}{{nil, 30}, {ptr(int64(0)), 0}, {ptr(int64(12)), 12}, {ptr(int64(30)), 30}, {ptr(int64(31)), 30}} {
		f := foldFacts([]TrackFact{{ID: "a", At: 1, Kind: "step_done_manual", Step: buyStepKey(3002), Quantity: tc.q}}, nil, nil, nil, buy, nil)
		require.Equal(t, factMark{State: "done", Quantity: tc.want, At: 1}, f.Steps[buyStepKey(3002)])
	}
}

// TestFoldCarriedKeys: a fact may name a basis WIP key (the overlay's link);
// a key in neither list is still ignored.
func TestFoldCarriedKeys(t *testing.T) {
	fs := []TrackFact{
		{ID: "a", At: 1, Kind: "job_linked", JobKey: "1003:1:1", ESIJobID: 5},
		{ID: "b", At: 2, Kind: "job_linked", JobKey: "1003:1:2", ESIJobID: 6},
	}
	f := foldFacts(fs, nil, nil, map[string]int64{"1003:1:1": 7}, nil, nil)
	require.Equal(t, map[string]int64{"1003:1:1": 5}, f.Links)
	require.Equal(t, []int{1}, f.Ignored)

	// A basis WIP key is no PI or manual job of the list: step_done_manual
	// on it is ignored; delivered_seen still delivers it.
	fs = []TrackFact{
		{ID: "a", At: 1, Kind: "step_done_manual", JobKey: "1003:1:1"},
		{ID: "b", At: 2, Kind: "delivered_seen", JobKey: "1003:1:1"},
	}
	f = foldFacts(fs, nil, nil, map[string]int64{"1003:1:1": 7}, nil, nil)
	require.Equal(t, map[string]factMark{"1003:1:1": {State: "delivered", At: 2}}, f.Jobs)
	require.Equal(t, []int{0}, f.Ignored)
}

// netJob is a manufacturing job of 1002 at facility fac needing need of 3001.
func netJob(ord int, fac string, need int64) PlanJob {
	return PlanJob{
		ID: fmt.Sprintf("1002:1:%d", ord), TypeID: 1002, Activity: 1, BlueprintTypeID: 2002, Runs: 10, Facility: fac, Start: int64(ord),
		Inputs: []PlanQty{{TypeID: 3001, Quantity: need}}, Outputs: []PlanQty{{TypeID: 1002, Quantity: 10}},
	}
}

func netBase(stock map[int64]map[int32]int64, jobs ...PlanJob) netCtx {
	c := netCtx{
		in: &TrackInput{
			Input:     PlanInput{Manufacturing: Facility{PlaceID: 100}, StockPlaces: []int64{100, 200}},
			Snapshots: Snapshots{Stock: stock},
			StockAsOf: 50, Now: 100,
			Revision: TrackRevision{Basis: &TrackBasis{}},
		},
		jobs: jobs, links: map[string]trackLink{}, rows: map[int64]*TrackJob{},
		facts: foldedFacts{Steps: map[string]factMark{}, Jobs: map[string]factMark{}},
	}
	for _, j := range jobs {
		c.states = append(c.states, TrackJobState{ID: j.ID})
	}
	return c
}

// TestNetPendingShared: a planned job takes its short from pending, so a
// second job finds less of it.
func TestNetPendingShared(t *testing.T) {
	c := netBase(nil, netJob(1, "manufacturing", 20), netJob(2, "manufacturing", 20))
	c.buy = []BuyItem{{TypeID: 3001, Quantity: 30}}
	netJobs(c)
	require.Equal(t, "planned", c.states[0].State)
	require.Equal(t, "blocked", c.states[1].State)
	require.Equal(t, reasonInputShort, c.states[1].Reason)
	require.Equal(t, []PlanQty{{TypeID: 3001, Quantity: 20}}, c.states[1].Short)
}

// TestNetNoPlaceDraws: a job with no place sees the stock of every stock
// place.
func TestNetNoPlaceDraws(t *testing.T) {
	c := netBase(map[int64]map[int32]int64{100: {3001: 5}, 200: {3001: 15}}, netJob(1, "", 20))
	netJobs(c)
	require.Equal(t, "materials_ready", c.states[0].State)
}

// TestNetGapPlaces: the started gap of a job with no place lands on its
// row's facility; the delivered gap on the row's placeId; an unlinked job a
// fact delivered after the read counts its start at the fact's time.
func TestNetGapPlaces(t *testing.T) {
	c := netBase(map[int64]map[int32]int64{100: {3001: 100}}, netJob(1, "", 30), netJob(2, "manufacturing", 30), netJob(3, "manufacturing", 30))
	c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
	c.rows[7] = &TrackJob{JobID: 7, Status: "active", StartAt: ptr(int64(60)), FacilityID: ptr(int64(300))}
	c.links["1002:1:2"] = trackLink{ESIJobID: 8, By: "fact"}
	c.rows[8] = &TrackJob{JobID: 8, Status: "delivered", StartAt: ptr(int64(10)), CompletedAt: ptr(int64(60)), PlaceID: ptr(int64(200))}
	c.facts.Jobs["1002:1:3"] = factMark{State: "delivered", At: 60}
	c.states[0].State, c.states[1].State, c.states[2].State = "running", "delivered", "delivered"
	p, _ := c.pool()
	require.Equal(t, map[netPT]int64{{300, 3001}: -30, {100, 3001}: 70, {200, 1002}: 10, {100, 1002}: 10}, nonZero(p.stock))
}

// TestNetClaimsOpenEdges: a done haul moves at most what is open at its
// source, and a claim taken past zero at one place is not drawn on again by
// a job with no place.
func TestNetClaimsOpenEdges(t *testing.T) {
	c := netBase(nil)
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 80}}
	c.haul = []HaulItem{{TypeID: 3001, From: 100, To: 200, Quantity: 200}}
	c.facts.Steps[haulStepKey(3001, 100, 200)] = factMark{State: "done", Quantity: 120, At: 60}
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 200, Quantity: 80}}, c.claimsOpen())

	c = netBase(nil, netJob(1, "manufacturing", 50), netJob(2, "", 10))
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 30}, {TypeID: 3001, Place: 200, Quantity: 50}}
	c.states[0].State, c.states[1].State = "delivered", "delivered"
	c.facts.Jobs["1002:1:1"] = factMark{State: "delivered", At: 10}
	c.facts.Jobs["1002:1:2"] = factMark{State: "delivered", At: 10}
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 200, Quantity: 40}}, c.claimsOpen())
}

// TestNetClaimsOpenNoPlaceSurplusFirst: a started job with no place draws the
// claims the started jobs placed there do not take first, as netPool.take
// does. Here the job with no place comes first in job order and takes 10:
// drawing place 100 first left the job at 100 nothing and a false open
// claim of 10 at 200.
func TestNetClaimsOpenNoPlaceSurplusFirst(t *testing.T) {
	c := netBase(nil, netJob(1, "", 10), netJob(2, "manufacturing", 10))
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 10}, {TypeID: 3001, Place: 200, Quantity: 10}}
	c.states[0].State, c.states[1].State = "running", "running"
	require.Empty(t, c.claimsOpen())
}

// TestNetClaimsOpenFacilityFallback: a started job with no place takes its
// inputs at its row's facility id, as the started gap of pool does.
func TestNetClaimsOpenFacilityFallback(t *testing.T) {
	c := netBase(nil, netJob(1, "", 10))
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 10}, {TypeID: 3001, Place: 200, Quantity: 10}}
	c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
	c.rows[7] = &TrackJob{JobID: 7, Status: "active", StartAt: ptr(int64(10)), FacilityID: ptr(int64(200))}
	c.states[0].State = "running"
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 10}}, c.claimsOpen())
}

// TestNetClaimsOpenHeldKeptJob (E4 review): a placed job claimsOpen keeps
// (started at 60, after the read at 50) still holds its claim at its place,
// so a released job with no place draws the other place first. Job 1 at 100
// needs 50; job 2 with no place, delivered at 40, takes 50. The read at 100
// still shows job 1's 50 units, so the claim left open is at 100, not 200.
func TestNetClaimsOpenHeldKeptJob(t *testing.T) {
	c := netBase(nil, netJob(1, "manufacturing", 50), netJob(2, "", 50))
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 50}, {TypeID: 3001, Place: 200, Quantity: 50}}
	c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
	c.rows[7] = &TrackJob{JobID: 7, Status: "active", StartAt: ptr(int64(60))}
	c.states[0].State, c.states[1].State = "running", "delivered"
	c.facts.Jobs["1002:1:2"] = factMark{State: "delivered", At: 40}
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 50}}, c.claimsOpen())
}

// TestNetRunsDifferSkipsCancelled: a cancelled job's row runs warn nothing.
func TestNetRunsDifferSkipsCancelled(t *testing.T) {
	c := netBase(nil, netJob(1, "manufacturing", 10))
	c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
	c.rows[7] = &TrackJob{JobID: 7, Status: "cancelled", Runs: ptr(int64(3))}
	c.states[0].State = "cancelled"
	require.Empty(t, c.runsDiffer())
	c.states[0].State = "running"
	require.Len(t, c.runsDiffer(), 1)
}

// TestNetReservedAtFloor: a negative reservation counts as 0 at a stock
// place, as it does summed for place 0.
func TestNetReservedAtFloor(t *testing.T) {
	c := netBase(nil)
	c.in.ReservedElsewhere = map[int64]map[int32]int64{100: {3001: -5}, 200: {3001: 4}}
	require.Zero(t, c.reservedAt(100, 3001))
	require.Equal(t, int64(4), c.reservedAt(200, 3001))
	require.Equal(t, int64(4), c.reservedAt(0, 3001))
}

// TestNetProducerBeforeConsumerOnTie: a producer and its consumer with the
// same Start (a zero-second producer, or a need the plan covered from stock)
// are netted producer first, whatever their job keys: the consumer then sees
// the producer's outputs pending and is planned, not input_short. Here the
// consumer's key (1002) sorts before the producer's (2001).
func TestNetProducerBeforeConsumerOnTie(t *testing.T) {
	prod := PlanJob{
		ID: "2001:1:1", TypeID: 2001, Activity: 1, BlueprintTypeID: 2201, Runs: 1, Facility: "manufacturing",
		Inputs: []PlanQty{{TypeID: 3001, Quantity: 10}}, Outputs: []PlanQty{{TypeID: 2001, Quantity: 5}},
	}
	cons := PlanJob{
		ID: "1002:1:1", TypeID: 1002, Activity: 1, BlueprintTypeID: 2002, Runs: 1, Facility: "manufacturing",
		Inputs: []PlanQty{{TypeID: 2001, Quantity: 5}}, Outputs: []PlanQty{{TypeID: 1002, Quantity: 1}},
		Needs: []Need{{Node: "2001:1", Through: 1}},
	}
	for _, jobs := range [][]PlanJob{{cons, prod}, {prod, cons}} {
		c := netBase(map[int64]map[int32]int64{100: {3001: 10}}, jobs...)
		netJobs(c)
		got := map[string]string{}
		for _, s := range c.states {
			got[s.ID] = s.State
		}
		require.Equal(t, map[string]string{"2001:1:1": "materials_ready", "1002:1:1": "planned"}, got)
	}
}

// TestNetPoolTake: a job with no place draws from place 0 first, then the
// stock places in order; what none holds goes below zero at place 0.
func TestNetPoolTake(t *testing.T) {
	p := &netPool{stock: map[netPT]int64{{0, 3001}: 5, {100, 3001}: 10, {200, 3001}: 4}, places: []int64{100, 200}}
	p.take(0, 3001, 8)
	require.Equal(t, map[netPT]int64{{100, 3001}: 7, {200, 3001}: 4}, nonZero(p.stock))
	p.take(0, 3001, 20)
	require.Equal(t, map[netPT]int64{{0, 3001}: -9}, nonZero(p.stock))
}

// TestNetNoPlaceLeavesPlacedStock: a job with no place draws first what the
// open jobs at a place do not need there. Here it starts first and needs 15:
// it takes them from 200, so the later job at 100 still finds its 5 (drawing
// 100 first left it short, input_short with nothing to buy).
func TestNetNoPlaceLeavesPlacedStock(t *testing.T) {
	c := netBase(map[int64]map[int32]int64{100: {3001: 5}, 200: {3001: 20}}, netJob(1, "", 15), netJob(2, "manufacturing", 5))
	out := netJobs(c)
	require.Equal(t, "materials_ready", c.states[0].State)
	require.Equal(t, "materials_ready", c.states[1].State)
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 200, Quantity: 15}}, out.MaterialsAt["1002:1:1"])
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 5}}, out.MaterialsAt["1002:1:2"])
}

// TestNetNoPlaceAfterPlacedJob: a placed job's hold ends at its turn, while a
// placed job still to come keeps its hold. Job 1 at 100 takes 5 of 10; job 2
// with no place then draws 100's surplus over job 3's hold (2), then 6 at
// 200; job 3 at 100 still finds its 3. With no hold (the old order) job 2
// drained 100 and left job 3 input_short; with job 1's hold never released,
// job 2 drew 200 first and 2 of job 3's units at 100.
func TestNetNoPlaceAfterPlacedJob(t *testing.T) {
	c := netBase(map[int64]map[int32]int64{100: {3001: 10}, 200: {3001: 6}},
		netJob(1, "manufacturing", 5), netJob(2, "", 8), netJob(3, "manufacturing", 3))
	out := netJobs(c)
	for i := range c.states {
		require.Equal(t, "materials_ready", c.states[i].State, c.states[i].ID)
	}
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 5}}, out.MaterialsAt["1002:1:1"])
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 2}, {TypeID: 3001, Place: 200, Quantity: 6}}, out.MaterialsAt["1002:1:2"])
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 3}}, out.MaterialsAt["1002:1:3"])
}

// TestNetPoolTakeHeld: take at place 0 draws the units no placed job holds
// first (place 0, then each stock place above what is held there), then the
// held units in stock-place order, then below zero at place 0.
func TestNetPoolTakeHeld(t *testing.T) {
	p := &netPool{stock: map[netPT]int64{{0, 3001}: 2, {100, 3001}: 10, {200, 3001}: 4}, places: []int64{100, 200},
		held: map[netPT]int64{{100, 3001}: 8}}
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 0, Quantity: 2}, {TypeID: 3001, Place: 100, Quantity: 2}, {TypeID: 3001, Place: 200, Quantity: 1}}, p.take(0, 3001, 5))
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 200, Quantity: 3}, {TypeID: 3001, Place: 100, Quantity: 5}}, p.take(0, 3001, 8))
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 3}, {TypeID: 3001, Place: 0, Quantity: 2}}, p.take(0, 3001, 5))
	require.Equal(t, map[netPT]int64{{0, 3001}: -2}, nonZero(p.stock))
}

// TestNetPoolPlaceZeroWildcard (E2, ruling 5): units at place 0 have no
// place (a buy with no stock read, an output with no place), so a placed
// job sees them too. A placed job draws its place, then place 0, then
// records the rest at its place (below zero there); a job with no place
// keeps its 2.2.0 order (place 0, then the stock places).
func TestNetPoolPlaceZeroWildcard(t *testing.T) {
	type draw struct {
		place int64
		q     int64
		want  []StockClaim
	}
	for _, tc := range []struct {
		name  string
		stock map[netPT]int64
		avail map[int64]int64
		draws []draw
		after map[netPT]int64
	}{
		{
			name:  "place first, then place 0",
			stock: map[netPT]int64{{0, 3001}: 5, {100, 3001}: 3},
			avail: map[int64]int64{0: 8, 100: 8, 200: 5, 300: 5},
			draws: []draw{{100, 6, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 3}, {TypeID: 3001, Place: 0, Quantity: 3}}}},
			after: map[netPT]int64{{0, 3001}: 2},
		},
		{
			name:  "the rest below zero at the place",
			stock: map[netPT]int64{{0, 3001}: 2},
			avail: map[int64]int64{0: 2, 100: 2},
			draws: []draw{{100, 5, []StockClaim{{TypeID: 3001, Place: 0, Quantity: 2}, {TypeID: 3001, Place: 100, Quantity: 3}}}},
			after: map[netPT]int64{{100, 3001}: -3},
		},
		{
			name:  "place 0 below zero adds nothing",
			stock: map[netPT]int64{{0, 3001}: -4, {100, 3001}: 3},
			avail: map[int64]int64{0: 3, 100: 3, 300: 0},
			draws: []draw{{300, 2, []StockClaim{{TypeID: 3001, Place: 300, Quantity: 2}}}},
			after: map[netPT]int64{{0, 3001}: -4, {100, 3001}: 3, {300, 3001}: -2},
		},
		{
			name:  "place 0 units are drawn once",
			stock: map[netPT]int64{{0, 3001}: 4},
			avail: map[int64]int64{100: 4, 300: 4},
			draws: []draw{
				{100, 3, []StockClaim{{TypeID: 3001, Place: 0, Quantity: 3}}},
				{300, 3, []StockClaim{{TypeID: 3001, Place: 0, Quantity: 1}, {TypeID: 3001, Place: 300, Quantity: 2}}},
				{0, 1, []StockClaim{{TypeID: 3001, Place: 0, Quantity: 1}}},
			},
			after: map[netPT]int64{{0, 3001}: -1, {300, 3001}: -2},
		},
		{
			name:  "no place keeps place 0 then the stock places",
			stock: map[netPT]int64{{0, 3001}: 2, {100, 3001}: 3, {200, 3001}: 4},
			avail: map[int64]int64{0: 9, 100: 5, 200: 6},
			draws: []draw{{0, 4, []StockClaim{{TypeID: 3001, Place: 0, Quantity: 2}, {TypeID: 3001, Place: 100, Quantity: 2}}}},
			after: map[netPT]int64{{100, 3001}: 1, {200, 3001}: 4},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &netPool{stock: maps.Clone(tc.stock), places: []int64{100, 200}}
			for pl, n := range tc.avail {
				require.Equal(t, n, p.avail(pl, 3001), "avail at %d", pl)
			}
			for _, d := range tc.draws {
				require.Equal(t, d.want, p.take(d.place, 3001, d.q), "take %d at %d", d.q, d.place)
			}
			require.Equal(t, tc.after, nonZero(p.stock))
		})
	}
}

// TestNetAsOfRowPerOwner (E3, ruling 6): a row's read time is its owner's
// entry in StockAsOfByOwner, else StockAsOf; an owner entry of 0 is no read
// for that owner; nil (a buy, a haul, no row) is StockAsOf.
func TestNetAsOfRowPerOwner(t *testing.T) {
	c := netBase(nil)
	c.in.StockAsOfByOwner = map[string]int64{"c1": 70, "c0": 0}
	require.Equal(t, int64(50), c.asOfRow(nil))
	require.Equal(t, int64(70), c.asOfRow(&TrackJob{OwnerKey: "c1"}))
	require.Equal(t, int64(0), c.asOfRow(&TrackJob{OwnerKey: "c0"}))
	require.Equal(t, int64(50), c.asOfRow(&TrackJob{OwnerKey: "c2"}))
	require.Equal(t, int64(50), c.asOfRow(&TrackJob{}))
	require.True(t, c.afterRead(60, 100, &TrackJob{OwnerKey: "c0"}), "owner with no read: every event counts")
	require.False(t, c.afterRead(60, 100, &TrackJob{OwnerKey: "c1"}))
	require.True(t, c.afterRead(60, 100, &TrackJob{OwnerKey: "c2"}))
}

// TestNetPoolPerOwner (E3, Review Focus 1): two owners deliver 10 each at 60
// at place 100; c1 read at 50, c2 at 70, so the read shows c2's 10 only.
// The pool adds c1's 10 and not c2's: 20, no unit counted twice.
func TestNetPoolPerOwner(t *testing.T) {
	c := netBase(map[int64]map[int32]int64{100: {1002: 10}}, netJob(1, "manufacturing", 0), netJob(2, "manufacturing", 0))
	c.in.StockAsOfByOwner = map[string]int64{"c1": 50, "c2": 70}
	for i, owner := range []string{"c1", "c2"} {
		id := int64(7 + i)
		c.links[c.jobs[i].ID] = trackLink{ESIJobID: id, By: "fact"}
		c.rows[id] = &TrackJob{JobID: id, Status: "delivered", StartAt: ptr(int64(10)), CompletedAt: ptr(int64(60)), PlaceID: ptr(int64(100)), OwnerKey: owner}
		c.states[i].State = "delivered"
	}
	p, _ := c.pool()
	require.Equal(t, int64(20), p.stock[netPT{100, 1002}])
}

// TestNetClaimsLeftVersusOpen (E4, ruling 7): a job started after the read
// (60 > 50) leaves claimsLeft, which the drift reads (the 2.2.0 claims),
// but stays in claimsOpen until the read passes its start; a read of its
// owner at 60 releases it there too.
func TestNetClaimsLeftVersusOpen(t *testing.T) {
	c := netBase(nil, netJob(1, "manufacturing", 30))
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 80}}
	c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
	c.rows[7] = &TrackJob{JobID: 7, Status: "active", StartAt: ptr(int64(60)), OwnerKey: "c1"}
	c.states[0].State = "running"
	require.Equal(t, map[netPT]int64{{100, 3001}: 50}, c.claimsLeft().stock)
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 80}}, c.claimsOpen())
	c.in.StockAsOfByOwner = map[string]int64{"c1": 60}
	require.Equal(t, []StockClaim{{TypeID: 3001, Place: 100, Quantity: 50}}, c.claimsOpen())

	// A claim taken to 0 is not a key of claimsLeft (driftWIP reads a
	// missing key as 0, never a negative claim).
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 20}}
	require.Empty(t, c.claimsLeft().stock)
}

// TestNetDriftReadsClaimsLeft (E4, ruling 7): driftWIP caps a delivered
// key by the live stock above claimsLeft, not above claimsOpen. The job
// started at 60, after the read at 50, is out of the pool (100 - 30 = 70)
// and out of claimsLeft (80 - 30 = 50), so 20 of the delivered key are in
// stock; read against claimsOpen (80) none would be.
func TestNetDriftReadsClaimsLeft(t *testing.T) {
	c := netBase(map[int64]map[int32]int64{100: {3001: 100}}, netJob(1, "manufacturing", 30))
	c.in.Revision.Basis.Claims = []StockClaim{{TypeID: 3001, Place: 100, Quantity: 80}}
	c.in.Revision.Basis.Carried = map[string]int64{"3001:1:1": 40}
	c.facts.Jobs["3001:1:1"] = factMark{State: "delivered", At: 40}
	c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
	c.rows[7] = &TrackJob{JobID: 7, Status: "active", StartAt: ptr(int64(60))}
	c.states[0].State = "running"
	require.Equal(t, WIPEntry{Done: 20, Delivered: 20}, c.driftWIP(trackMatch{})["3001:1:1"])
}

// TestNetAddsBeforeTakes (E2 review): the pool applies every add before the
// started takes, whatever the job order. C, placed at 100, started at 60
// and takes 100 of 2001; its producer P, with no place, delivered 100 of
// 2001 by a fact at 55, comes after it in job order. Taking first left
// {100}: -100 and {0}: +100, and the place-0 wildcard showed P's units to
// C2 a second time; added first, C draws them from place 0 and C2 is short.
func TestNetAddsBeforeTakes(t *testing.T) {
	mk := func(ord int, fac string, in, out []PlanQty) PlanJob {
		return PlanJob{ID: fmt.Sprintf("1002:1:%d", ord), TypeID: 1002, Activity: 1, BlueprintTypeID: 2002, Runs: 1, Facility: fac,
			Start: int64(ord), Inputs: in, Outputs: out}
	}
	need := []PlanQty{{TypeID: 2001, Quantity: 100}}
	for _, asOf := range []int64{50, 0} {
		c := netBase(nil,
			mk(1, "manufacturing", need, []PlanQty{{TypeID: 1002, Quantity: 1}}),
			mk(2, "manufacturing", need, []PlanQty{{TypeID: 1002, Quantity: 1}}),
			mk(3, "", nil, []PlanQty{{TypeID: 2001, Quantity: 100}}))
		c.in.StockAsOf = asOf
		c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
		c.rows[7] = &TrackJob{JobID: 7, Status: "active", StartAt: ptr(int64(60))}
		c.facts.Jobs["1002:1:3"] = factMark{State: "delivered", At: 55}
		c.states[0].State, c.states[2].State = "running", "delivered"
		p, _ := c.pool()
		require.Empty(t, nonZero(p.stock), "asOf %d", asOf)
		netJobs(c)
		require.Equal(t, "blocked", c.states[1].State, "asOf %d", asOf)
		require.Equal(t, reasonInputShort, c.states[1].Reason, "asOf %d", asOf)
		require.Equal(t, []PlanQty{{TypeID: 2001, Quantity: 100}}, c.states[1].Short, "asOf %d", asOf)
	}
}

// TestNetCarriedPerOwner (E3 review): a carried delivered key is judged
// against its row owner's read. Both keys deliver at 5000 at the stock
// place 100; c1 read at 4000 (the read lacks its 7), c2 at 7000 (the read
// shows its 5). Whatever stockAsOf says, the pool adds exactly c1's 7.
func TestNetCarriedPerOwner(t *testing.T) {
	for _, global := range []int64{4000, 7000} {
		c := netBase(nil)
		c.in.StockAsOf = global
		c.in.StockAsOfByOwner = map[string]int64{"c1": 4000, "c2": 7000}
		c.in.Revision.Basis.Carried = map[string]int64{"1003:1:1": 7, "1003:1:2": 5}
		for i, owner := range []string{"c1", "c2"} {
			id := int64(7 + i)
			c.links[fmt.Sprintf("1003:1:%d", i+1)] = trackLink{ESIJobID: id, By: "fact"}
			c.rows[id] = &TrackJob{JobID: id, Status: "delivered", StartAt: ptr(int64(10)), CompletedAt: ptr(int64(5000)),
				PlaceID: ptr(int64(100)), OwnerKey: owner}
		}
		p, _ := c.pool()
		require.Equal(t, map[netPT]int64{{100, 1003}: 7}, nonZero(p.stock), "global %d", global)
	}
}

// TestNetDriftPlaceZeroPerOwner (E3 review): driftWIP's place-0 inStock
// reads the row owner's read. The job has no place and delivered 10 of
// 1002 at 60, after stockAsOf (50) but before its owner c1's read (70), so
// the stock read shows them at the stock place 100: they are delivered.
func TestNetDriftPlaceZeroPerOwner(t *testing.T) {
	c := netBase(map[int64]map[int32]int64{100: {1002: 10}}, netJob(1, "", 0))
	c.in.StockAsOfByOwner = map[string]int64{"c1": 70}
	c.links["1002:1:1"] = trackLink{ESIJobID: 7, By: "fact"}
	c.rows[7] = &TrackJob{JobID: 7, Status: "delivered", StartAt: ptr(int64(10)), CompletedAt: ptr(int64(60)), OwnerKey: "c1"}
	c.states[0].State = "delivered"
	require.Equal(t, WIPEntry{Done: 10, Delivered: 10}, c.driftWIP(trackMatch{})["1002:1:1"])
}

// TestNetNoStockPlaces (E2 review, ruling D): with no stock places nothing
// was read, whatever stockAsOf says, so every event counts: a buy done
// before stockAsOf has arrived at place 0 (only the rest is pending), and
// a placeless job delivered before it adds its outputs at place 0.
func TestNetNoStockPlaces(t *testing.T) {
	c := netBase(nil, netJob(1, "", 0))
	c.in.Input.StockPlaces = nil
	c.buy = []BuyItem{{TypeID: 3002, Quantity: 50}}
	c.facts.Steps[buyStepKey(3002)] = factMark{State: "done", Quantity: 30, At: 40}
	c.facts.Jobs["1002:1:1"] = factMark{State: "delivered", At: 40}
	c.states[0].State = "delivered"
	p, _ := c.pool()
	require.Equal(t, map[netPT]int64{{0, 3002}: 30, {0, 1002}: 10}, nonZero(p.stock))
	require.Equal(t, map[int32]int64{3002: 20}, p.pending)
}

// TestTrackNarrowPoolHaulSourceTake (E1 review 3): with no stock read, the
// read holds 0 at B, the plan buys 100 and hauls 100 B -> A, and both are
// done: the 100 bought units are the 100 hauled. The narrow pool takes the
// haul's source (B's own units, then place 0) as the wide pool does, so
// the 100 count once, at A: the parent job is short of the other 100 of
// 3001 it needs there (and of the 20 of 1002 its unstarted producers
// owe), the same Short as 2.2.0. The buy is done in full, so nothing is
// pending for 3001 and the job is blocked. A plain subtraction at B would
// leave the 100 at place 0 too and count them twice: planned, with only
// 1002 short.
func TestTrackNarrowPoolHaulSourceTake(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	pin := c1Input(10)
	pin.StockPlaces = []int64{placeB}
	rev, in := revisionOf(t, d, pin, Snapshots{Stock: stockAt(placeB, 3001, 100)})
	require.Equal(t, int64(100), buyOf(rev.BuyList, 3001))
	require.Equal(t, []HaulItem{{TypeID: 3001, From: placeB, To: placeA, Quantity: 100}}, rev.HaulList)
	in.Revision.CreatedAt, in.Now, in.StockAsOf = 1000, 100_000, 0
	in.Snapshots.Stock = stockAt(placeB, 3001, 0)
	in.Facts = []TrackFact{
		{ID: "b", At: 2000, Kind: "step_done_manual", Step: buyStepKey(3001)},
		{ID: "h", At: 3000, Kind: "step_done_manual", Step: haulStepKey(3001, placeB, placeA)},
	}
	res, err := Track(d, in)
	require.NoError(t, err)
	var p TrackJobState
	for _, s := range res.Jobs {
		if s.ID == "1001:1:1" {
			p = s
		}
	}
	require.Equal(t, "blocked", p.State, "%+v", res.Jobs)
	require.Equal(t, []PlanQty{{TypeID: 1002, Quantity: 20}, {TypeID: 3001, Quantity: 100}}, p.Short)
}
