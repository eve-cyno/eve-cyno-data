package industry

import (
	"cmp"
	"fmt"
	"math"
	"slices"
)

// The netting (plan 3.3 rows 5-7, 3.4): the live stock, corrected by the two
// gaps between the stock read (StockAsOf) and the job rows, is handed out to
// the jobs no link or fact decided, in schedule order; each becomes
// materials_ready, planned or blocked. It also gives the open claims and the
// live overlay of the basis WIP.
//
// The stock pool is keyed by (place, type) and signed: a gap may take out
// more than a place shows, and a consumer sees max(0, units). Plan meets
// demand per type from every stock place; Track binds a job to its
// facility's place, since materials_ready means the inputs are where the job
// runs. A job with no place (PI, or a facility profile with no placeId) draws
// from place 0 first, then from each stock place's surplus over what the
// open placed jobs still need there, then from those held units, both in
// StockPlaces order (netPool.take; since 2.2.0). The open claims draw the
// same way, in job order, the held units being what the started placed jobs
// take (claimsLess). The drift reads the claims less every started job
// (claimsLeft); the output claimsOpen keeps a started job's inputs while
// its start is after the stock read of its row's owner, which still shows
// them (ruling E4, since 2.3.0).
//
// An event corrects the pool only when the read cannot already show it
// (afterRead, since 2.3.0): it came after the read time of its row's owner
// (asOfRow: StockAsOfByOwner, else StockAsOf), or its place is known and
// not a stock place. With no stock read (read time 0, or no stock place)
// every event counts, and a done buy's units go to place 0 (a buy has no
// place and no owner). Units at place 0 are a wildcard: a placed consumer
// draws its own place first, then place 0 (netPool.take).
//
// What is still to come is pending, per type only (a buy not done has no
// place, and a haul in flight is not at either end): the outputs of the
// linked running and ready jobs, the buy and haul steps not done (or done
// for part of their quantity), the basis WIP not delivered, and the
// outputs of each consumer the netting judged materials_ready or planned.
// A blocked job's outputs are never pending, so its consumers are blocked
// too.

// netPT is a stock pool key.
type netPT struct {
	place int64
	typ   int32
}

// netCtx is what the netting reads. states is the jobStates result for jobs
// (same order); the netting fills the states left "" and never touches the
// others.
type netCtx struct {
	in     *TrackInput
	jobs   []PlanJob
	states []TrackJobState
	buy    []BuyItem
	haul   []HaulItem
	warns  []PlanWarning
	links  map[string]trackLink
	facts  foldedFacts
	rows   map[int64]*TrackJob
	// read is the set of stock places (readPlaces), built on first use.
	read map[int64]bool
}

// carriedLive is the live overlay of one basis WIP key (spec 1.2C: the basis
// carries units only): its linked row's output place (placeId, else the
// facility id, else 0) and end time. Kept for the schedule (carriedReady)
// and the drift.
type carriedLive struct {
	Key     string
	TypeID  int32
	Units   int64
	Place   int64
	ReadyAt int64
}

// netOut is what the netting adds to a Track result.
type netOut struct {
	ClaimsOpen []StockClaim
	Carried    []carriedLive
	Warnings   []PlanWarning
	// MaterialsAt is what each materials_ready job took from the pool, in
	// draw order (nextSteps merges it by place and type). Place 0 means no
	// place (a done buy with no stock read, an output with no place), also
	// in the draws of a placed job.
	MaterialsAt map[string][]StockClaim
}

// netPool is the stock pool and the pending units.
type netPool struct {
	stock   map[netPT]int64
	places  []int64
	pending map[int32]int64
	// held is, per place and type, what the open jobs at that place still to
	// be netted need there; a job with no place draws it last (take).
	held map[netPT]int64
}

// sadd adds two signed quantities, stopping at the int64 bounds.
func sadd(a, b int64) int64 {
	if s, ok := addChecked(a, b); ok {
		return s
	}
	if b > 0 {
		return math.MaxInt64
	}
	return math.MinInt64
}

func (p *netPool) add(place int64, t int32, q int64) {
	k := netPT{place, t}
	p.stock[k] = sadd(p.stock[k], q)
}

// avail is what a job at place can take of t: the place's units plus the
// units at place 0, which have no place (since 2.3.0), or for place 0 the
// units at 0 and at every stock place.
func (p *netPool) avail(place int64, t int32) int64 {
	n := max(0, p.stock[netPT{0, t}])
	if place != 0 {
		return satAdd(max(0, p.stock[netPT{place, t}]), n)
	}
	for _, pl := range p.places {
		if pl != 0 {
			n = satAdd(n, max(0, p.stock[netPT{pl, t}]))
		}
	}
	return n
}

// take removes q of t for a job at place and returns what it drew, by
// place in draw order. A place other than 0 draws its own units, then the
// units at place 0 (they have no place; since 2.3.0), and takes the rest at
// the place. Place 0 draws from 0, then from each stock place's surplus
// over what the open jobs at that place still need (held), then from what
// the stock places hold, both in StockPlaces order; what none of them holds
// is taken from 0. Either way a gap may leave a place below zero. With held
// empty (the started-job draws of pool) the order is 0, then the stock
// places.
func (p *netPool) take(place int64, t int32, q int64) []StockClaim {
	var out []StockClaim
	if q <= 0 {
		return out
	}
	draw := func(pl int64, n int64) {
		if n <= 0 {
			return
		}
		p.add(pl, t, -n)
		q -= n
		out = append(out, StockClaim{TypeID: t, Place: pl, Quantity: n})
	}
	if place != 0 {
		draw(place, min(q, max(0, p.stock[netPT{place, t}])))
		draw(0, min(q, max(0, p.stock[netPT{0, t}])))
		draw(place, q)
		return out
	}
	draw(0, min(q, max(0, p.stock[netPT{0, t}])))
	for _, pl := range p.places {
		if pl != 0 {
			draw(pl, min(q, max(0, p.stock[netPT{pl, t}]-p.held[netPT{pl, t}])))
		}
	}
	for _, pl := range p.places {
		if pl != 0 {
			draw(pl, min(q, max(0, p.stock[netPT{pl, t}])))
		}
	}
	draw(0, q)
	return out
}

// scaleIn is an input quantity of a job planned for planRuns run for
// rowRuns: per run rounded up, so it never undercounts (the material
// rounding is per job, so the exact figure for other runs is not known).
func scaleIn(q, planRuns int64, rowRuns *int64) int64 {
	if rowRuns == nil || *rowRuns == planRuns || planRuns <= 0 {
		return q
	}
	n, ok := mulChecked(ceilDiv64(q, planRuns), max(0, *rowRuns))
	if !ok {
		return math.MaxInt64
	}
	return n
}

// scaleOut is an output quantity scaled the same way, rounded down.
func scaleOut(q, planRuns int64, rowRuns *int64) int64 {
	if rowRuns == nil || *rowRuns == planRuns || planRuns <= 0 {
		return q
	}
	n, ok := mulChecked(q/planRuns, max(0, *rowRuns))
	if !ok {
		return math.MaxInt64
	}
	return n
}

// row is the linked row of a job, nil with no link or a row ESI no longer
// lists.
func (c *netCtx) row(id string) *TrackJob {
	l, ok := c.links[id]
	if !ok {
		return nil
	}
	return c.rows[l.ESIJobID]
}

func (c *netCtx) placeOf(j *PlanJob) int64 {
	return profileOf(&c.in.Input, j.Facility).PlaceID
}

// inputs are a job's inputs the stock pool holds, runs scaled: a blueprint
// input (the job's own blueprint type, a copy or an invented BPC) is a
// blueprint, read from the blueprint snapshots, not the stock (UNVERIFIED
// that the sync never lists a BPC as stock).
func inputs(j *PlanJob, rowRuns *int64) []PlanQty {
	var out []PlanQty
	for _, q := range j.Inputs {
		if q.TypeID == j.BlueprintTypeID {
			continue
		}
		out = append(out, PlanQty{q.TypeID, scaleIn(q.Quantity, j.Runs, rowRuns)})
	}
	return out
}

func rowRuns(r *TrackJob) *int64 {
	if r == nil {
		return nil
	}
	return r.Runs
}

// started is a job whose inputs left the stock: a linked job running, ready
// or delivered, or a job no link holds that a fact marked delivered (jobStates
// gives an unlinked job no other of these states). A cancelled job is not:
// whether a cancelled job's materials come back is UNVERIFIED, so none are
// counted either way.
func (c *netCtx) started(i int) bool {
	switch c.states[i].State {
	case "running", "ready", "delivered":
		return true
	}
	return false
}

// startedAt is when job i's inputs left the stock: the row's startAt, or for
// a job with no row the delivering fact's time. ok false is no known start
// (a linked row with no startAt, UNVERIFIED that ESI always sends one): no
// gap is counted.
func (c *netCtx) startedAt(i int) (int64, bool) {
	j := &c.jobs[i]
	if r := c.row(j.ID); r != nil {
		if r.StartAt == nil {
			return 0, false
		}
		return *r.StartAt, true
	}
	if _, linked := c.links[j.ID]; !linked {
		if m := c.facts.Jobs[j.ID]; m.State == "delivered" {
			return m.At, true
		}
	}
	return 0, false
}

// deliveredAt is when a delivered job's outputs reached the stock: the
// row's completedAt, else the delivering fact's time, else now (a row seen
// delivered with no time).
func (c *netCtx) deliveredAt(id string) int64 {
	if at, ok := c.deliveredTime(id); ok {
		return at
	}
	return c.in.Now
}

// deliveredTime is deliveredAt with ok false instead of now when no time is
// known.
func (c *netCtx) deliveredTime(id string) (int64, bool) {
	if r := c.row(id); r != nil && r.CompletedAt != nil {
		return *r.CompletedAt, true
	}
	if m := c.facts.Jobs[id]; m.State == "delivered" {
		return m.At, true
	}
	return 0, false
}

// stepDone is a step's mark when a fact marked it done.
func (c *netCtx) stepDone(key string) (factMark, bool) {
	m, ok := c.facts.Steps[key]
	return m, ok && m.State == "done"
}

// netStep is one buy or haul step: its key, type, places and quantity (the
// list's items of one key summed, as the fold does).
type netStep struct {
	key      string
	typ      int32
	from, to int64
	qty      int64
}

func netSteps(buy []BuyItem, haul []HaulItem) (buys, hauls []netStep) {
	at := map[string]int{}
	put := func(l *[]netStep, s netStep) {
		if i, ok := at[s.key]; ok {
			(*l)[i].qty = satAdd((*l)[i].qty, s.qty)
			return
		}
		at[s.key] = len(*l)
		*l = append(*l, s)
	}
	for _, b := range buy {
		put(&buys, netStep{key: buyStepKey(b.TypeID), typ: b.TypeID, qty: b.Quantity})
	}
	for _, h := range haul {
		put(&hauls, netStep{key: haulStepKey(h.TypeID, h.From, h.To), typ: h.TypeID, from: h.From, to: h.To, qty: h.Quantity})
	}
	return buys, hauls
}

// asOfRow is the stock read time that applies to the events of row r: its
// owner's entry in StockAsOfByOwner, else StockAsOf (ruling E3, since
// 2.3.0). nil (an event with no row, a buy, a haul or a job with no row)
// is StockAsOf. 0 is no stock read, for that owner only when it comes from
// the map.
func (c *netCtx) asOfRow(r *TrackJob) int64 {
	if r != nil {
		if at, ok := c.in.StockAsOfByOwner[r.OwnerKey]; ok {
			return at
		}
	}
	return c.in.StockAsOf
}

// readPlaces is the set of stock places, built once per netCtx: afterRead
// runs on every event.
func (c *netCtx) readPlaces() map[int64]bool {
	if c.read == nil {
		c.read = map[int64]bool{}
		for _, pl := range stockPlaces(c.in.Input) {
			c.read[pl] = true
		}
	}
	return c.read
}

// noRead is whether nothing of row r's (nil for none) stock was read:
// its read time (asOfRow) is 0, or there is no stock place, so the read
// whatever its time holds nothing (ruling D of the E2 review).
func (c *netCtx) noRead(r *TrackJob) bool {
	return c.asOfRow(r) == 0 || len(c.readPlaces()) == 0
}

// afterRead is whether an event at time at, at place, of row r (nil for
// none) is missing from the stock read, so the pool counts it (ruling E2,
// since 2.3.0): with no stock read (noRead) every event; else one after
// the read, or one at a place other than 0 outside StockPlaces, which
// nobody read, so the read cannot already show it.
func (c *netCtx) afterRead(at int64, place int64, r *TrackJob) bool {
	if c.noRead(r) || at > c.asOfRow(r) {
		return true
	}
	return place != 0 && !c.readPlaces()[place]
}

// pool is the live stock corrected by the gaps (plan 3.4), and the pending
// units of everything but the consumers. An event counts when afterRead
// says the stock read lacks it:
//
//   - the stock read, at the stock places;
//   - a done haul moves its done units from -> to, each side as afterRead
//     judges it at that place (a haul into a place nobody read always
//     adds there);
//   - started gap: a started job takes its inputs (runs scaled) at its
//     place; a job with no place takes them at its row's facility id
//     (UNVERIFIED that a facility id is the stock place the sync reports),
//     else draws them like a consumer;
//   - delivered gap: a delivered job adds its outputs (runs scaled) at its
//     row's placeId, else at its place, so a producer delivered at a place
//     nobody read feeds its consumer there (spec 10.1);
//   - a basis WIP key linked to a delivered row adds its units at the
//     overlay place;
//   - with no stock read (StockAsOf 0 or no stock place), a done buy has
//     arrived: its done units go to place 0, which has no place (a buy
//     names none), and any job may draw them (avail, take). With a read,
//     a done buy is in the read or, done after it, pending.
//
// The order is: the stock read, then every plain add (done buys, both
// sides of the done hauls, the delivered gap, the basis WIP keys), then
// the started takes in job order. A take draws place 0 from what is there
// (netPool.take), so it runs after every add whatever the job order; a
// done haul's source side is a take after every add and before the
// started takes, so its place shows what is left when a take there comes
// (E2 review, since 2.3.0; a take since E1 review 3).
//
// With at least one stock place, every read time (asOfRow) at or after
// every start, delivery and fact it judges, and every event at a stock
// place or place 0, the pool is the stock read.
func (c *netCtx) pool() (*netPool, []carriedLive) {
	return c.poolOf(false)
}

// poolOf is pool, and with wide the drift's pool (driftStock, driftWIP):
// a buy done after the stock read has arrived, at place 0 (no place), so
// the drift plan and replanBase read it as stock and the started takes
// draw it like any unit at place 0. The netting keeps it pending: it is
// not where a job runs until a stock read places it (E1 review, since
// 2.3.0). A done haul's source side is then a take, after every add and
// before the started takes: the place's own units, then place 0 (a bought
// unit hauled before any read shows it), then the rest at the place, which
// driftStock clamps (E1 review 2, since 2.3.0). The narrow pool takes a
// done haul's source the same way (E1 review 3), so it differs from the
// wide pool only for a buy done after the stock read: pending there,
// place 0 here.
func (c *netCtx) poolOf(wide bool) (*netPool, []carriedLive) {
	p := &netPool{stock: map[netPT]int64{}, places: stockPlaces(c.in.Input), pending: map[int32]int64{}}
	asOf := c.asOfRow(nil)
	for _, pl := range p.places {
		for t, q := range c.in.Snapshots.Stock[pl] {
			p.add(pl, t, q)
		}
	}
	pend := func(t int32, q int64) { p.pending[t] = satAdd(p.pending[t], max(0, q)) }
	buys, hauls := netSteps(c.buy, c.haul)
	for _, s := range buys {
		m, done := c.stepDone(s.key)
		switch {
		case c.facts.Steps[s.key].State == "skipped":
		case done && c.noRead(nil):
			p.add(0, s.typ, m.Quantity) // no stock read: arrived, place unknown
			pend(s.typ, s.qty-m.Quantity)
		case done && m.At > asOf && wide:
			p.add(0, s.typ, m.Quantity) // the drift's pool: arrived, place unknown
			pend(s.typ, s.qty-m.Quantity)
		case done && m.At > asOf:
			pend(s.typ, s.qty) // bought, not in the stock read, place unknown
		case done:
			pend(s.typ, s.qty-m.Quantity)
		default:
			pend(s.typ, s.qty)
		}
	}
	type haulSource struct {
		from int64
		typ  int32
		q    int64
	}
	var sources []haulSource
	for _, s := range hauls {
		m, done := c.stepDone(s.key)
		switch {
		case c.facts.Steps[s.key].State == "skipped":
		case done:
			switch {
			case !c.afterRead(m.At, s.from, nil):
			case s.from != 0:
				sources = append(sources, haulSource{s.from, s.typ, m.Quantity})
			default:
				p.add(s.from, s.typ, -m.Quantity)
			}
			if c.afterRead(m.At, s.to, nil) {
				p.add(s.to, s.typ, m.Quantity)
			}
			pend(s.typ, s.qty-m.Quantity)
		default:
			pend(s.typ, s.qty)
		}
	}
	// Every add (and each done haul's source take) comes before the
	// started takes: take draws place 0 from what is there, so
	// a take that ran before the add of a producer later in job order would
	// leave the units both below zero at the place and at place 0, where
	// every placed consumer sees them.
	var takes []int
	for i := range c.jobs {
		j := &c.jobs[i]
		if !c.started(i) {
			continue
		}
		takes = append(takes, i)
		r := c.row(j.ID)
		if c.states[i].State != "delivered" {
			for _, q := range j.Outputs {
				pend(q.TypeID, scaleOut(q.Quantity, j.Runs, rowRuns(r)))
			}
			continue
		}
		place := c.placeOf(j)
		if r != nil && r.PlaceID != nil {
			place = *r.PlaceID
		}
		if c.afterRead(c.deliveredAt(j.ID), place, r) {
			for _, q := range j.Outputs {
				p.add(place, q.TypeID, scaleOut(q.Quantity, j.Runs, rowRuns(r)))
			}
		}
	}
	carried := c.carried(p)
	for _, h := range sources {
		p.take(h.from, h.typ, h.q)
	}
	for _, i := range takes {
		j := &c.jobs[i]
		r := c.row(j.ID)
		place := c.placeOf(j)
		if place == 0 && r != nil && r.FacilityID != nil {
			place = *r.FacilityID
		}
		if at, ok := c.startedAt(i); ok && c.afterRead(at, place, r) {
			for _, q := range inputs(j, rowRuns(r)) {
				p.take(place, q.TypeID, q.Quantity)
			}
		}
	}
	return p, carried
}

// carried lays the live rows over the basis WIP (basis.Carried, units > 0):
// a key linked to a row takes the row's output place and end time. A key
// cancelled (by a fact or its row) gives nothing; a delivered one adds its
// units at its place when afterRead says the stock read lacks them (after
// the read, no read, or a place nobody read), else it is in the stock read;
// any other, linked or not, is pending (the basis counted on it).
func (c *netCtx) carried(p *netPool) []carriedLive {
	b := c.in.Revision.Basis
	if b == nil {
		return []carriedLive{}
	}
	out := []carriedLive{}
	for _, k := range sortedMapKeys(b.Carried) {
		units := b.Carried[k]
		t, _, _, ok := wipKey(k)
		if !ok || units <= 0 {
			continue
		}
		cl := carriedLive{Key: k, TypeID: t, Units: units}
		r := c.row(k)
		if r != nil {
			switch {
			case r.PlaceID != nil:
				cl.Place = *r.PlaceID
			case r.FacilityID != nil:
				cl.Place = *r.FacilityID
			}
			if r.EndAt != nil {
				cl.ReadyAt = *r.EndAt
			}
			out = append(out, cl)
		}
		status := ""
		if r != nil {
			status = r.Status
		}
		mark := c.facts.Jobs[k].State
		switch {
		case mark == "cancelled" || status == "cancelled" || status == "reverted":
		case mark == "delivered" || status == "delivered":
			if c.afterRead(c.deliveredAt(k), cl.Place, r) {
				p.add(cl.Place, t, units)
			}
		default:
			p.pending[t] = satAdd(p.pending[t], units)
		}
	}
	return out
}

// The blocking codes that keep a node's jobs but block nothing a job needs:
// a cost or fee left out of the totals (rig_factor_nonpositive on a cost rig
// stops the fee only; on a material or time rig the node has no job, so no
// state reads it).
var netCostOnly = map[string]bool{
	"price_missing": true, "adjusted_price_missing": true, "index_missing": true,
	"fee_incomplete": true, "rig_factor_nonpositive": true,
}

// override is a blocked reason the plan's warnings give a job before any
// stock is read:
//
//   - node_blocked (replan): a blocking warning on the job's node that is
//     not cost-only; in practice invention_probability_zero (the frozen
//     attempts are kept, but the node cannot succeed), since the other
//     blocking codes leave the node with no job;
//   - no_blueprint (buy_instead): a blueprint_assumed warning on the job's
//     node naming the job's blueprint type. Plan emits it on a copy node
//     whose Tech I original is assumed (the copy job's blueprint), so only
//     copy jobs get it; a manufacturing node with no blueprint plans none.
func (c *netCtx) override(j *PlanJob) string {
	node := nodeOfJob(j.ID)
	reason := ""
	for _, w := range c.warns {
		if w.Node != node {
			continue
		}
		if w.Severity == SeverityBlocking && !netCostOnly[w.Code] {
			return reasonNodeBlocked
		}
		if w.Code == "blueprint_assumed" && w.TypeID == j.BlueprintTypeID {
			reason = reasonNoBlueprint
		}
	}
	return reason
}

// reservedAt is what other projects reserved of t at place (all stock
// places for place 0), a negative value read as 0 (Track rejects one; the
// floor keeps the netting sound on its own).
func (c *netCtx) reservedAt(place int64, t int32) int64 {
	if place != 0 {
		return max(0, c.in.ReservedElsewhere[place][t])
	}
	var n int64
	for _, pl := range stockPlaces(c.in.Input) {
		n = satAdd(n, max(0, c.in.ReservedElsewhere[pl][t]))
	}
	return n
}

// netDepth is each job's producer depth: 0 for a job whose Needs name no
// node, else one more than the deepest node it needs (a node with no job of
// the list counts 0). A Need with Through 0 counts too: the plan covered it
// otherwise, but the netting may still feed it from the producer.
func netDepth(jobs []PlanJob) []int {
	needs := map[string][]string{}
	for i := range jobs {
		n := nodeOfJob(jobs[i].ID)
		for _, nd := range jobs[i].Needs {
			needs[n] = append(needs[n], nd.Node)
		}
	}
	memo := map[string]int{}
	var depth func(n string, seen map[string]bool) int
	depth = func(n string, seen map[string]bool) int {
		if d, ok := memo[n]; ok {
			return d
		}
		if seen[n] { // a cycle; plan graphs have none
			return 0
		}
		seen[n] = true
		d := 0
		for _, m := range needs[n] {
			d = max(d, 1+depth(m, seen))
		}
		delete(seen, n)
		memo[n] = d
		return d
	}
	out := make([]int, len(jobs))
	for i := range jobs {
		out[i] = depth(nodeOfJob(jobs[i].ID), map[string]bool{})
	}
	return out
}

// netJobs runs the netting: it fills the open states (rows 5-7) in
// schedule order (Start, then producer depth so a producer is netted before
// a consumer that starts with it, then job key), the open claims and the
// overlay.
// For each open job, first match wins:
//
//   - blocked by an override (row 5: node_blocked, no_blueprint), with no
//     Short; it takes nothing;
//   - materials_ready (row 6): the pool holds every input at its place; it
//     takes them;
//   - planned (row 7): what the pool lacks (Short) is all pending; it takes
//     what the pool has and the short from pending;
//   - blocked (row 5), Short as above: reserved_elsewhere (change_priority)
//     when other projects reserved, at the place, at least the part of each
//     short type pending does not cover, else input_short (buy). It takes
//     nothing.
//
// A job that is materials_ready or planned puts its outputs in pending.
func netJobs(c netCtx) netOut {
	p, carried := c.pool()
	order := make([]int, 0, len(c.jobs))
	for i := range c.jobs {
		if c.states[i].State == "" {
			order = append(order, i)
		}
	}
	depth := netDepth(c.jobs)
	slices.SortStableFunc(order, func(a, b int) int {
		ja, jb := &c.jobs[a], &c.jobs[b]
		if r := cmp.Or(cmp.Compare(ja.Start, jb.Start), cmp.Compare(depth[a], depth[b])); r != 0 {
			return r
		}
		switch {
		case jobKeyLess(ja, jb):
			return -1
		case jobKeyLess(jb, ja):
			return 1
		}
		return 0
	})
	// A job with no place may draw any stock place; it draws the units the
	// open jobs placed there still need last, so it does not leave them short
	// of what Plan fed them from (Plan hands out stock in job order, not in
	// Start order). Each job releases its own hold when its turn comes.
	p.held = map[netPT]int64{}
	hold := func(i int, sign int64) {
		pl := c.placeOf(&c.jobs[i])
		if pl == 0 {
			return
		}
		need, _ := mergeQty(inputs(&c.jobs[i], nil))
		for _, q := range need {
			k := netPT{pl, q.TypeID}
			p.held[k] = sadd(p.held[k], sign*q.Quantity)
		}
	}
	for _, i := range order {
		hold(i, 1)
	}
	mat := map[string][]StockClaim{}
	for _, i := range order {
		j, s := &c.jobs[i], &c.states[i]
		hold(i, -1)
		if r := c.override(j); r != "" {
			s.State, s.Reason, s.Action = "blocked", r, blockedAction[r]
			continue
		}
		place := c.placeOf(j)
		need, _ := mergeQty(inputs(j, nil))
		var short []PlanQty
		covered, reserved := true, true
		for _, q := range need {
			sh := q.Quantity - p.avail(place, q.TypeID)
			if sh <= 0 {
				continue
			}
			short = append(short, PlanQty{q.TypeID, sh})
			if u := sh - p.pending[q.TypeID]; u > 0 {
				covered = false
				reserved = reserved && c.reservedAt(place, q.TypeID) >= u
			}
		}
		switch {
		case len(short) == 0:
			s.State = "materials_ready"
		case covered:
			s.State, s.Short = "planned", short
		default:
			s.State, s.Short, s.Reason = "blocked", short, reasonInputShort
			if reserved {
				s.Reason = reasonReservedElsewhere
			}
			s.Action = blockedAction[s.Reason]
			continue
		}
		var took []StockClaim
		for _, q := range need {
			n := min(q.Quantity, p.avail(place, q.TypeID))
			took = append(took, p.take(place, q.TypeID, n)...)
			p.pending[q.TypeID] -= q.Quantity - n
		}
		if s.State == "materials_ready" {
			mat[j.ID] = took
		}
		for _, q := range j.Outputs {
			p.pending[q.TypeID] = satAdd(p.pending[q.TypeID], q.Quantity)
		}
	}
	return netOut{ClaimsOpen: c.claimsOpen(), Carried: carried, Warnings: c.runsDiffer(), MaterialsAt: mat}
}

// mergeClaims sums the claims of one (place, type) and sorts them by place,
// then type.
func mergeClaims(l []StockClaim) []StockClaim {
	sum := map[netPT]int64{}
	keys := []netPT{}
	for _, c := range l {
		k := netPT{c.Place, c.TypeID}
		if _, ok := sum[k]; !ok {
			keys = append(keys, k)
		}
		sum[k] = satAdd(sum[k], c.Quantity)
	}
	slices.SortFunc(keys, func(a, b netPT) int {
		return cmp.Or(cmp.Compare(a.place, b.place), cmp.Compare(a.typ, b.typ))
	})
	out := make([]StockClaim, len(keys))
	for i, k := range keys {
		out[i] = StockClaim{TypeID: k.typ, Place: k.place, Quantity: sum[k]}
	}
	return out
}

// claimsLeft is the basis claims less the inputs this project's started
// jobs took (ruling C12), each (place, type) above 0 only (the 2.2.0
// claimsOpen): the claims the drift plan reads (driftWIP), which lets
// pool() correct the stock for a start the read lacks. Empty with no basis.
func (c *netCtx) claimsLeft() *netPool {
	return &netPool{stock: c.claimsLess(c.started), places: stockPlaces(c.in.Input)}
}

// claimsOpen is the reservation the project still holds, sorted by (place,
// type): claimsLess with a started job releasing its inputs only once the
// stock read of its row's owner (asOfRow) is at or after its start (ruling
// E4, since 2.3.0). Until then the read still shows the units, and freeing
// them would let another project count them. An unknown start (startedAt
// false) releases them. The unread-place clause of afterRead does not
// apply: the claim follows the read time of its owner, which is what other
// projects net against, and holding it at a place nobody read would never
// end. With no stock read (read time 0) any start after 0 holds.
func (c *netCtx) claimsOpen() []StockClaim {
	release := func(i int) bool {
		if !c.started(i) {
			return false
		}
		at, ok := c.startedAt(i)
		return !ok || at <= c.asOfRow(c.row(c.jobs[i].ID))
	}
	out := []StockClaim{}
	for k, q := range c.claimsLess(release) {
		out = append(out, StockClaim{TypeID: k.typ, Place: k.place, Quantity: q})
	}
	slices.SortFunc(out, func(a, b StockClaim) int {
		return cmp.Or(cmp.Compare(a.Place, b.Place), cmp.Compare(a.TypeID, b.TypeID))
	})
	return out
}

// claimsLess is the basis claims less the inputs of each job i with
// took(i), floor 0, with only the (place, type) keys above 0; empty with no
// basis. A done haul first moves its done units of the claim from -> to,
// at most what is open at from (whenever it was done: the claim follows the
// goods, not the stock read). A job takes its inputs (runs scaled) at its
// place; a job with no place takes them at its row's facility id, else
// draws them as netPool.take does: the claim at place 0, then each stock
// place's claim above what the started jobs placed there take or keep, then
// the rest, in StockPlaces order. Jobs go in job order.
func (c *netCtx) claimsLess(took func(i int) bool) map[netPT]int64 {
	b := c.in.Revision.Basis
	if b == nil {
		return map[netPT]int64{}
	}
	open := map[netPT]int64{}
	for _, cl := range b.Claims {
		k := netPT{cl.Place, cl.TypeID}
		open[k] = satAdd(open[k], max(0, cl.Quantity))
	}
	_, hauls := netSteps(c.buy, c.haul)
	for _, s := range hauls {
		m, done := c.stepDone(s.key)
		if !done {
			continue
		}
		from, to := netPT{s.from, s.typ}, netPT{s.to, s.typ}
		n := min(m.Quantity, open[from])
		open[from] -= n
		open[to] = satAdd(open[to], n)
	}
	// placeAt is a started job's place: its facility's, else (no place) its
	// row's facility id, as the started gap of pool reads it.
	placeAt := func(j *PlanJob) int64 {
		place := c.placeOf(j)
		if r := c.row(j.ID); place == 0 && r != nil && r.FacilityID != nil {
			place = *r.FacilityID
		}
		return place
	}
	// A job with no place draws the claims through netPool.take: the units the
	// started jobs placed there still take, or keep (started but not took, as
	// claimsOpen keeps a start after the read), are held and drawn last, so a
	// job with no place that comes first in job order does not drain a place
	// and leave a false open claim at the next one, nor draw the claim a kept
	// job still holds.
	p := &netPool{stock: open, places: stockPlaces(c.in.Input), held: map[netPT]int64{}}
	for i := range c.jobs {
		if j := &c.jobs[i]; c.started(i) {
			if pl := placeAt(j); pl != 0 {
				for _, q := range inputs(j, rowRuns(c.row(j.ID))) {
					k := netPT{pl, q.TypeID}
					p.held[k] = sadd(p.held[k], q.Quantity)
				}
			}
		}
	}
	for i := range c.jobs {
		if !took(i) {
			continue
		}
		j := &c.jobs[i]
		place := placeAt(j)
		for _, q := range inputs(j, rowRuns(c.row(j.ID))) {
			if place != 0 {
				k := netPT{place, q.TypeID}
				p.held[k] = sadd(p.held[k], -q.Quantity)
				open[k] = max(0, sadd(open[k], -q.Quantity))
				continue
			}
			p.take(0, q.TypeID, q.Quantity)
		}
	}
	for k, q := range open {
		if q <= 0 {
			delete(open, k)
		}
	}
	return open
}

// runsDiffer warns job_runs_differ on each linked job, not cancelled, whose
// row runs other than the plan's: the netting scales its inputs and outputs
// to the row's runs.
func (c *netCtx) runsDiffer() []PlanWarning {
	ws := warnSet{}
	for i := range c.jobs {
		j := &c.jobs[i]
		r := c.row(j.ID)
		if r == nil || r.Runs == nil || *r.Runs == j.Runs || c.states[i].State == "cancelled" {
			continue
		}
		ws.add("job_runs_differ", j.TypeID, j.ID, fmt.Sprintf("row %d runs, plan %d", *r.Runs, j.Runs))
	}
	return ws.sorted()
}
