package industry

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// Drift and "looks done" (plan 3.5, ruling C1). The drift plan is Plan on
// the revision's input with the frozen decisions and the defaults' decisions
// dropped, on the live stock corrected by the gaps (the netting's pool, at
// every place it holds units: driftStock) and the project's own WIP: the
// linked jobs and the basis WIP, plus the unmatched running rows when
// Options.OtherWIP is set. Track only detects
// drift: it compares the drift plan's runs per node with the runs the basis
// still has open and never applies the drift plan.

// trackRun is everything one Track call derives before the result is built:
// the basis plan and what came with it, the fold, the matching, the states,
// the netting and the drift plan.
type trackRun struct {
	plan   *PlanResult
	info   basisInfo
	folded foldedFacts
	match  trackMatch
	states jobStateOut
	nc     netCtx
	net    netOut
	snap   Snapshots // the drift plan's snapshots
	places []int64   // the drift plan's stock places (driftStock)
	live   *PlanResult
}

// trackCore runs a validated Track call up to the drift plan. info.Live is
// the drift plan too.
func trackCore(d *Data, in TrackInput) (*trackRun, error) {
	plan, info, folded, match, err := trackFold(d, in)
	if err != nil {
		return nil, err
	}
	states := jobStates(info.Jobs, match.Links, folded, in.Jobs, in.Now)
	rows := make(map[int64]*TrackJob, len(in.Jobs))
	for i := range in.Jobs {
		rows[in.Jobs[i].JobID] = &in.Jobs[i]
	}
	// The netting fills the open states (rows 5-7). In the fallback the buy
	// and haul lists are the re-planned ones, as the fold read them.
	nc := netCtx{
		in: &in, jobs: info.Jobs, states: states.States, buy: plan.BuyList, haul: plan.HaulList,
		warns: plan.Warnings, links: match.Links, facts: folded, rows: rows,
	}
	net := netJobs(nc)
	snap := liveSnapshots(in, nc.driftWIP(match))
	places, stock := nc.driftStock()
	snap.Stock = stock
	live, err := livePlanOn(d, in, snap, places, info.Jobs)
	if err != nil {
		return nil, err
	}
	info.Live = live
	return &trackRun{plan: plan, info: info, folded: folded, match: match, states: states, nc: nc, net: net, snap: snap, places: places, live: live}, nil
}

// livePlanOn is the drift plan on snap: the revision's input with no frozen
// decisions and without the decisions the defaults took, so a node the user
// never chose follows the live data. Each manufacturing or reaction node
// with basis jobs is cut as the basis cut it (driftSplits). Its stock
// places are places (driftStock); only the blueprints at the input's own
// stock places count, as in the basis, so a blueprint at a place the stock
// read never covered changes no choice (snap is not changed).
func livePlanOn(d *Data, in TrackInput, snap Snapshots, places []int64, basisJobs []PlanJob) (*PlanResult, error) {
	lin := copyPlanInput(in.Input)
	lin.Frozen = nil
	lin.StockPlaces = slices.Clone(places)
	snap.Blueprints = blueprintsAt(snap.Blueprints, stockPlaces(in.Input))
	for k, dc := range lin.Decisions {
		if dc.DecidedBy == "default" {
			delete(lin.Decisions, k)
		}
	}
	lin.Splits = driftSplits(lin, basisJobs)
	return Plan(d, lin, snap)
}

// driftSplits keeps the drift plan from re-splitting the open runs (C1). A
// policy that divides the node's runs (Jobs N) gives other job sizes for the
// runs still open than it gave for the whole node, and ME rounds per job, so
// a consumer re-split moves its producers' runs. Each manufacturing or
// reaction node with basis jobs gets its policy with MaxRuns set to its
// largest basis job's runs and Jobs dropped: Plan cuts greedily (whole caps,
// then the rest), so any open subset of the basis jobs is cut back into the
// same sizes. The other caps (thirty days, maxProductionLimit) only tighten
// and are kept. Splits is a PlanInput field, so Plan is unchanged; the drift
// plan's input_not_used for a node it no longer builds is never shown.
func driftSplits(in PlanInput, jobs []PlanJob) map[NodeKey]SplitPolicy {
	caps := map[NodeKey]int64{}
	for i := range jobs {
		j := &jobs[i]
		if j.Activity != 1 && j.Activity != 11 {
			continue
		}
		k := NodeKey{Type: j.TypeID, Activity: ActivityID(j.Activity)}
		caps[k] = max(caps[k], j.Runs)
	}
	out := maps.Clone(in.Splits)
	if out == nil {
		out = map[NodeKey]SplitPolicy{}
	}
	for k, c := range caps {
		if c <= 0 {
			continue
		}
		pol, ok := out[k]
		if !ok {
			pol = in.Split
		}
		pol.MaxRuns, pol.Jobs = c, 0
		out[k] = pol
	}
	return out
}

// blueprintsAt is the blueprints of bs at one of places, in bs order.
func blueprintsAt(bs []BlueprintSnap, places []int64) []BlueprintSnap {
	var out []BlueprintSnap
	for _, b := range bs {
		if slices.Contains(places, b.Place) {
			out = append(out, b)
		}
	}
	return out
}

// driftStock is the drift plan's stock places and stock (E1 review, since
// 2.3.0): the drift's pool (poolOf wide: the stock read corrected by the
// gaps, and the buys done after the read at place 0), positive entries
// only, at every place where it holds units. The places are the input's
// stockPlaces in their order, then each other place other than 0 with
// units in ascending id order (a haul or a delivery into a place nobody
// read), then 0 when units with no place are left (a done buy after the
// read or with no read, an output delivered with no place after the read).
// A place below zero (a gap took more than the read showed, or a haul's
// source nobody read) reads as empty; one above maxDemand (a read at the
// bound plus a done haul or a delivery after it) reads as maxDemand, the
// most Plan accepts. Plan takes place 0 like any listed place and never
// hauls from it.
func (c *netCtx) driftStock() ([]int64, map[int64]map[int32]int64) {
	p, _ := c.poolOf(true)
	out := map[int64]map[int32]int64{}
	for k, q := range p.stock {
		if q <= 0 {
			continue
		}
		if out[k.place] == nil {
			out[k.place] = map[int32]int64{}
		}
		out[k.place][k.typ] = min(q, maxDemand)
	}
	places := slices.Clone(p.places)
	if places == nil {
		places = []int64{}
	}
	for _, pl := range sortedMapKeys(out) {
		if pl != 0 && !slices.Contains(places, pl) {
			places = append(places, pl)
		}
	}
	if _, ok := out[0]; ok && !slices.Contains(places, 0) {
		places = append(places, 0)
	}
	return places, out
}

// readyIn is the seconds from now to a row's end, rounded up (a row is never
// ready before it ends), 0 for an ended row or one with no end, at most
// maxReadyAt.
func (c *netCtx) readyIn(r *TrackJob) int64 {
	if r == nil || r.EndAt == nil || *r.EndAt <= c.in.Now {
		return 0
	}
	return min(ceilDiv64(*r.EndAt-c.in.Now, 1000), maxReadyAt)
}

// rowPlace is a row's output place: placeId, else the facility id, else def.
func rowPlace(r *TrackJob, def int64) int64 {
	switch {
	case r == nil:
		return def
	case r.PlaceID != nil:
		return *r.PlaceID
	case r.FacilityID != nil:
		return *r.FacilityID
	}
	return def
}

// driftWIP is the WIP of the drift plan, keyed by the basis job keys so the
// drift plan's ordinals continue after them (C10):
//
//   - each linked job, not cancelled: its product's units (runs scaled), at
//     the row's place; ready in the row's time left while it runs;
//   - each basis WIP key (basis.Carried, units > 0), not cancelled, the
//     same way, linked or not;
//   - with Options.OtherWIP, each unmatched running row as a new key of its
//     node, after every ordinal of the node: its runs times the node's
//     units per run, at the row's place.
//
// A delivered job's or key's units are delivered (in the drift plan's
// stock, so Plan does not count them twice) only as far as the drift's
// pool (driftStock) still holds them: at their place, or with no place,
// when delivered before the stock read of its row's owner (asOfRow), at
// the stock places in order, else (after the read, or with no read) at
// place 0, where the pool put them. What a later job of the project took
// from the stock is gone, so it is no WIP; the same cap makes an
// intermediate used outside the project drift. A build target is the
// exception up to its quantity: Plan never takes one from the stock, so
// that many of its missing units stay done, and only those the stock still
// holds are delivered. Since the E1 review (2.3.0) the drift plan reads
// every place the pool holds units, so no delivered unit is coming.
func (c *netCtx) driftWIP(m trackMatch) map[string]WIPEntry {
	p, _ := c.poolOf(true)
	// The stock the basis still claims (claimsLeft, the 2.2.0 claims: a
	// start the read lacks is already out of the pool) is not a delivered
	// unit: it meets the inner demand as free stock. Counted as delivered
	// beside a build target's allowance, it would be taken twice.
	claimed := c.claimsLeft().stock
	// held takes up to q of t at place from the live stock above the open
	// claims and returns what it took. A unit with no place delivered by
	// the read of its row's owner (afterRead false) is in the read, so it
	// comes from the stock places in order; one delivered after it, or with
	// no read, from place 0.
	held := func(place int64, at int64, r *TrackJob, t int32, q int64) int64 {
		from := []int64{place}
		if place == 0 && !c.afterRead(at, 0, r) {
			from = slices.DeleteFunc(slices.Clone(p.places), func(pl int64) bool { return pl == 0 })
		}
		var n int64
		for _, pl := range from {
			k := netPT{pl, t}
			got := min(q-n, max(0, sadd(p.stock[k], -claimed[k])))
			p.stock[k] -= got
			n += got
		}
		return n
	}
	// allow is each type's build-target quantity not yet counted done beyond
	// the stock (keep targets give none: they are met from the stock).
	allow := map[int32]int64{}
	for _, tg := range c.in.Input.Targets {
		if tg.Goal == "" || tg.Goal == GoalBuild {
			allow[tg.TypeID] = satAdd(allow[tg.TypeID], tg.Quantity)
		}
	}
	out := map[string]WIPEntry{}
	put := func(key string, t int32, units int64, r *TrackJob, place int64, delivered bool, at int64) {
		e := WIPEntry{Done: min(max(0, units), maxDemand), Place: place}
		switch {
		case delivered:
			// The units count as far as the stock still holds them: what is
			// gone was used by a later job of the project (its own WIP) or
			// outside the project, which the drift plan must build again.
			// A build target is the exception up to its quantity: Plan never
			// takes one from the stock, so a delivered target sold or moved
			// out of the stock places is still made. The type's allowance
			// (its build-target quantity, shared by its delivered entries)
			// counts the missing units done; beyond it they drift, as when
			// the same type is also an input of other jobs (one node for both
			// uses). Delivered is what the stock still shows above the open
			// claims, so free stock is not counted twice.
			e.Delivered = held(place, at, r, t, e.Done)
			extra := min(e.Done-e.Delivered, allow[t])
			allow[t] -= extra
			e.Done = e.Delivered + extra
		default:
			e.ReadyAt = c.readyIn(r)
		}
		out[key] = e
	}
	for i := range c.jobs {
		j := &c.jobs[i]
		if _, ok := c.links[j.ID]; !ok || c.states[i].State == "cancelled" {
			continue
		}
		r := c.row(j.ID)
		var units int64
		for _, q := range j.Outputs {
			if q.TypeID == j.TypeID {
				units = satAdd(units, scaleOut(q.Quantity, j.Runs, rowRuns(r)))
			}
		}
		delivered := c.states[i].State == "delivered"
		place := rowPlace(r, c.placeOf(j))
		if delivered {
			// As the pool put it: the row's placeId, else the job's place.
			place = c.placeOf(j)
			if r != nil && r.PlaceID != nil {
				place = *r.PlaceID
			}
		}
		put(j.ID, j.TypeID, units, r, place, delivered, c.deliveredAt(j.ID))
	}
	if b := c.in.Revision.Basis; b != nil {
		for _, k := range sortedMapKeys(b.Carried) {
			t, _, _, ok := wipKey(k)
			if !ok || b.Carried[k] <= 0 {
				continue
			}
			r := c.row(k)
			status := ""
			if r != nil {
				status = r.Status
			}
			mark := c.facts.Jobs[k].State
			if mark == "cancelled" || status == "cancelled" || status == "reverted" {
				continue
			}
			delivered := mark == "delivered" || status == "delivered"
			put(k, t, b.Carried[k], r, rowPlace(r, 0), delivered, c.deliveredAt(k))
		}
	}
	if c.in.Options.OtherWIP {
		c.otherWIP(m, out)
	}
	return out
}

// otherWIP adds the unmatched running rows to w (driftWIP) and returns each
// added key's ESI job id. A row's key is its node with the next ordinal
// after the node's jobs, basis WIP keys and the rows before it (ascending
// job id); the units per run are the node's first job's product units over
// its runs (UNVERIFIED for a node whose output per run is not a whole
// number: rounded down).
func (c *netCtx) otherWIP(m trackMatch, w map[string]WIPEntry) map[string]int64 {
	rows := map[string]int64{}
	next := map[string]int64{}
	perRun := map[string]int64{}
	for i := range c.jobs {
		j := &c.jobs[i]
		n := nodeOfJob(j.ID)
		next[n] = max(next[n], ordinalOf(j.ID))
		if _, ok := perRun[n]; !ok && j.Runs > 0 {
			var units int64
			for _, q := range j.Outputs {
				if q.TypeID == j.TypeID {
					units = satAdd(units, q.Quantity)
				}
			}
			perRun[n] = units / j.Runs
		}
	}
	if b := c.in.Revision.Basis; b != nil {
		for _, k := range sortedMapKeys(b.Carried) {
			n := nodeOfJob(k)
			next[n] = max(next[n], ordinalOf(k))
		}
	}
	for i, id := range m.Unmatched {
		n, r := m.UnmatchedNodes[i], c.rows[id]
		if r == nil || next[n] >= maxWIPOrdinal {
			continue
		}
		next[n]++
		units, ok := mulChecked(perRun[n], max(0, derefOr(r.Runs, 0)))
		if !ok {
			units = maxDemand
		}
		key := n + ":" + strconv.FormatInt(next[n], 10)
		w[key] = WIPEntry{
			Done: min(units, maxDemand), Place: rowPlace(r, 0), ReadyAt: c.readyIn(r),
		}
		rows[key] = id
	}
	return rows
}

func derefOr(p *int64, def int64) int64 {
	if p == nil {
		return def
	}
	return *p
}

// driftDeferActs are the activities whose linked jobs defer a node's drift:
// research, copy and invention WIP is not in Plan's coveredJobs (M1c), so
// the drift plan cannot net it.
var driftDeferActs = map[int8]bool{
	int8(ActResearchTE): true, int8(ActResearchME): true, int8(ActCopy): true, int8(ActInvention): true,
}

// drift compares the drift plan with the basis per node (plan 3.5). The
// basis runs of a node are the runs of its jobs not linked, not delivered and
// not cancelled; the live runs are the drift plan's. A node whose runs
// differ is an entry, with the drift plan's choice when it differs from the
// basis (build or buy), unless it is deferred: an open ask on the node, an
// unmatched running row of it, or a linked research, copy or invention job
// gives info drift_deferred instead. Any entry gives one warn
// replan_suggested with Action "replan". Sorted by node; never nil.
func drift(jobs []PlanJob, states []TrackJobState, links map[string]trackLink, basis, live *PlanResult, asks []TrackAsk, unmatched []string) ([]TrackDrift, []PlanWarning) {
	type agg struct{ basis, live int64 }
	nodes := map[string]*agg{}
	at := func(n string) *agg {
		if nodes[n] == nil {
			nodes[n] = &agg{}
		}
		return nodes[n]
	}
	defer_ := map[string]string{}
	deferBy := func(n, why string) {
		if _, ok := defer_[n]; !ok {
			defer_[n] = why
		}
	}
	for _, a := range asks {
		deferBy(nodeOfJob(a.JobKey), "an open ask on the node")
	}
	for _, n := range unmatched {
		deferBy(n, "an unmatched running row of the node")
	}
	for i := range jobs {
		j := &jobs[i]
		a := at(nodeOfJob(j.ID))
		if _, ok := links[j.ID]; ok {
			if driftDeferActs[j.Activity] {
				deferBy(nodeOfJob(j.ID), "linked research, copy or invention jobs: their WIP is not netted")
			}
			continue
		}
		if s := states[i].State; s == "delivered" || s == "cancelled" {
			continue
		}
		a.basis = satAdd(a.basis, j.Runs)
	}
	for i := range live.Jobs {
		a := at(nodeOfJob(live.Jobs[i].ID))
		a.live = satAdd(a.live, live.Jobs[i].Runs)
	}
	keys := make([]NodeKey, 0, len(nodes))
	for n := range nodes {
		var k NodeKey
		if k.UnmarshalText([]byte(n)) == nil {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b NodeKey) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Activity, b.Activity))
	})
	out := []TrackDrift{}
	ws := warnSet{}
	for _, k := range keys {
		n := nodeText(k)
		a := nodes[n]
		if a.basis == a.live {
			continue
		}
		if why, ok := defer_[n]; ok {
			ws.addNode("drift_deferred", k.Type, k, "", why)
			continue
		}
		e := TrackDrift{Node: n, BasisRuns: a.basis, LiveRuns: a.live}
		if bc, lc := choiceOf(basis, k), choiceOf(live, k); bc != "" && lc != "" && bc != lc {
			e.Choice = lc
		}
		out = append(out, e)
	}
	if len(out) > 0 {
		detail := fmt.Sprintf("%d nodes differ from the live plan", len(out))
		ws.add("replan_suggested", 0, "", detail)
		k := warnKey{"replan_suggested", 0, "", "", detail}
		w := ws[k]
		w.Action = "replan"
		ws[k] = w
	}
	return out, ws.sorted()
}

// choiceOf is how plan makes node k: "build" when it has the node, "buy"
// when it buys the node's product as a leaf that could be built by k, ""
// when it has neither.
func choiceOf(plan *PlanResult, k NodeKey) string {
	choice := ""
	for i := range plan.Nodes {
		n := &plan.Nodes[i]
		switch {
		case n.Key == k:
			return "build"
		case n.Kind == KindLeaf && n.RebuildKey != nil && *n.RebuildKey == k:
			choice = "buy"
		}
	}
	return choice
}

// stepHints are the "looks done" hints of the buy steps (plan 3.5): a buy
// the live plan no longer buys looks_done, one it buys less of partly. A buy
// step a fact marked done or skipped gets none. Keyed by step key.
func stepHints(basisBuy, liveBuy []BuyItem, f foldedFacts) map[string]string {
	sum := func(l []BuyItem) map[int32]int64 {
		out := map[int32]int64{}
		for _, b := range l {
			out[b.TypeID] = satAdd(out[b.TypeID], b.Quantity)
		}
		return out
	}
	basis, live := sum(basisBuy), sum(liveBuy)
	out := map[string]string{}
	for t, q := range basis {
		key := buyStepKey(t)
		if s := f.Steps[key].State; s == "done" || s == "skipped" {
			continue
		}
		switch l := live[t]; {
		case l <= 0:
			out[key] = "looks_done"
		case l < q:
			out[key] = "partly"
		}
	}
	return out
}
