package industry

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Snapshots is what the plugin knows of the user's assets when it asks for a
// plan (spec 10.3). Plan nets the demand against Stock, Blueprints and WIP;
// the cost pass (plan_cost.go) reads Prices, AdjustedPrices and Indices.
// Skills is carried and gets input_not_used until a task reads it.
//
// All ISK amounts are in hundredths (100.00 ISK is 10000). Prices maps a
// type to its market price for buying; AdjustedPrices maps a type to its
// adjusted price, the base of a job's estimated item value; Indices maps a
// solar system id to the cost index (times 10000) of each activity there.
//
// Stock maps a place (a station or structure id) to the quantity of each type
// there. Only the places PlanInput.StockPlaces lists count, in that order.
// WIP maps a job key "<typeId>:<activity>:<ordinal>" (a job id) to the units
// that job of this project has made (Done) and already delivered to stock
// (Delivered, at most Done). Skills maps a character id, an opaque number, to
// that character's skills.
type Snapshots struct {
	Stock      map[int64]map[int32]int64 `json:"stock,omitempty"`
	Blueprints []BlueprintSnap           `json:"blueprints,omitempty"`
	WIP        map[string]WIPEntry       `json:"wip,omitempty"`
	Prices     map[int32]PriceEntry      `json:"prices,omitempty"`
	// AdjustedPrices and Indices are read only by the fee pass, which runs
	// when either is set or PlanInput.Alpha is.
	AdjustedPrices map[int32]int64          `json:"adjustedPrices,omitempty"`
	Indices        map[int64]map[int8]int64 `json:"indices,omitempty"`
	Skills         map[int64]Skills         `json:"skills,omitempty"`
	// Slots maps a character id to its job slots. The schedule pass sums
	// them per family and compares the sum with the plan's peak load
	// (slots_short); a job with a character runs in that character's pool
	// of its family (plan_slots.go).
	Slots map[int64]SlotCount `json:"slots,omitempty"`
	// BusyUntil maps a character id to the times (seconds from the plan's
	// start) its busy slots of each family free; only the pools of jobs with
	// a character read it.
	BusyUntil map[int64]SlotBusy `json:"busyUntil,omitempty"`
}

// SlotBusy is one character's busy slots per family: each entry the time one
// slot frees.
type SlotBusy struct {
	Manufacturing []int64 `json:"manufacturing,omitempty"`
	Science       []int64 `json:"science,omitempty"`
	Reactions     []int64 `json:"reactions,omitempty"`
}

// PriceEntry is the market price of one type: Unit is the best sell price
// (hundredths of ISK), Ladder the sell orders the plugin saw, in any order,
// and Source where the numbers come from: "depth" (an order book), "top" (the
// best order only) or "own" (the user's own price); empty is unknown and is
// read like "top". The engine walks the ladder cheapest first; with no
// ladder it prices every unit at Unit and warns price_top_of_book.
type PriceEntry struct {
	Unit   int64       `json:"unit"`
	Ladder []PriceStep `json:"ladder,omitempty"`
	Source string      `json:"source,omitempty"`
	// Rest prices what the Ladder lacks: when the ladder holds fewer units
	// than are bought, the shortfall is priced by Rest (a second market, say
	// the hub) instead of at the dearest order, and the plan warns
	// price_rest_used. Allowed only with a non-empty Ladder and not nested;
	// absent, the pricing is unchanged (new in 2.4.0).
	Rest *PriceEntry `json:"rest,omitempty"`
}

// PriceStep is one sell order: Qty units at Price (hundredths of ISK).
// OrderID breaks a tie of price, so the walk is the same whatever order the
// ladder came in.
type PriceStep struct {
	Price   int64 `json:"price"`
	Qty     int64 `json:"qty"`
	OrderID int64 `json:"orderId,omitempty"`
}

// maxLadderSteps bounds the sell orders of one price entry, and maxISK one
// price (1e15 hundredths is ten trillion ISK).
const (
	maxLadderSteps = 100_000
	maxISK         = 1_000_000_000_000_000
)

// BlueprintSnap is one blueprint the user owns: an original (IsCopy false,
// Runs ignored) or a copy with Runs runs left, at the place Place. Only
// blueprints at a listed stock place are used, and they are used where they
// are: a blueprint is never hauled. The copies of one blueprint are used in
// the order of this slice, not in the order of PlanInput.StockPlaces.
type BlueprintSnap struct {
	Type   int32 `json:"type"`
	ME     int64 `json:"me"`
	TE     int64 `json:"te"`
	Runs   int64 `json:"runs"`
	IsCopy bool  `json:"isCopy"`
	Place  int64 `json:"place"`
}

// WIPEntry is the progress of one job of the project: units made (or being
// made, when ReadyAt is set) and units already delivered to stock, and the
// place (a station or structure id) where the made units are. Place is
// optional: WIP with no place (0) still meets demand but is never hauled,
// since the engine does not guess where a job's output sits. ReadyAt is the
// time, in seconds from the plan's start, when the units are there (0: now);
// a job that takes them starts no earlier.
type WIPEntry struct {
	Done      int64 `json:"done"`
	Delivered int64 `json:"delivered"`
	Place     int64 `json:"place,omitempty"`
	ReadyAt   int64 `json:"readyAt,omitempty"`
}

// maxSnapBlueprints bounds the blueprints of one snapshot. maxReadyAt bounds
// WIPEntry.ReadyAt (about 31 700 years) and maxWIPOrdinal the ordinal of a
// WIP key, so the ordinals after it and the schedule never overflow.
const (
	maxSnapBlueprints = 1_000_000
	maxReadyAt        = 1_000_000_000_000
	maxWIPOrdinal     = 1_000_000_000_000
)

// HaulItem is one move of stock the plan uses: Quantity of TypeID from the
// place From to the place To of the job that consumes it. The lines are merged
// by (type, from, to) and sorted that way.
type HaulItem struct {
	TypeID   int32 `json:"typeId"`
	From     int64 `json:"from"`
	To       int64 `json:"to"`
	Quantity int64 `json:"quantity"`
	// VolumeE4 is Quantity times the packaged volume of the type, in m3 times
	// 10000 (0 for a type with no volume in the pack).
	VolumeE4 int64 `json:"volumeE4"`
}

// wipKey reads a WIP job key "<typeId>:<activity>:<ordinal>". Each part must
// be the canonical decimal of its number (no "+" sign, no leading zero, no
// "-0"), so one job has one key: "1001:1:01" or "+1001:1:1" would count a job
// twice. A plain negative such as "-5" round-trips here; validateSnap
// rejects an ordinal outside 1..maxWIPOrdinal.
func wipKey(s string) (typ int32, act int8, ord int64, ok bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	var v [3]int64
	for i, bits := range [3]int{32, 8, 64} {
		n, err := strconv.ParseInt(parts[i], 10, bits)
		if err != nil || strconv.FormatInt(n, 10) != parts[i] {
			return 0, 0, 0, false
		}
		v[i] = n
	}
	return int32(v[0]), int8(v[1]), v[2], true
}

// validateStock checks each snapshots.stock entry is in 0..maxDemand. Plan
// and Track both call it: Track's basis Plan replaces the live stock with the
// claims, so Plan's check never sees the live entries.
func validateStock(stock map[int64]map[int32]int64) error {
	for _, place := range sortedMapKeys(stock) {
		for _, typ := range sortedMapKeys(stock[place]) {
			if n := stock[place][typ]; n < 0 || n > maxDemand {
				return badf("snapshots.stock[%d][%d] out of range 0..%d", place, typ, int64(maxDemand))
			}
		}
	}
	return nil
}

// validateSnap checks the shape of the snapshots. Like validate, an error
// never echoes a string the caller sent.
func validateSnap(snap Snapshots) error {
	if err := validateStock(snap.Stock); err != nil {
		return err
	}
	if len(snap.Blueprints) > maxSnapBlueprints {
		return badf("snapshots.blueprints: %d blueprints, at most %d", len(snap.Blueprints), maxSnapBlueprints)
	}
	for i, b := range snap.Blueprints {
		if b.ME < 0 || b.ME > 10 || b.TE < 0 || b.TE > 20 {
			return badf("snapshots.blueprints[%d] me or te out of range 0..10, 0..20", i)
		}
		if b.Runs < 0 || b.Runs > maxDemand {
			return badf("snapshots.blueprints[%d].runs out of range 0..%d", i, int64(maxDemand))
		}
	}
	for _, id := range sortedMapKeys(snap.Slots) {
		sc := snap.Slots[id]
		for _, v := range []int64{sc.Manufacturing, sc.Science, sc.Reactions} {
			if v < 0 || v > maxSlotCount {
				return badf("snapshots.slots[%d] out of range 0..%d", id, int64(maxSlotCount))
			}
		}
	}
	for _, id := range sortedMapKeys(snap.BusyUntil) {
		if id <= 0 {
			return badf("snapshots.busyUntil: a character id <= 0")
		}
		b := snap.BusyUntil[id]
		for _, fam := range []string{SlotManufacturing, SlotScience, SlotReactions} {
			l := b.of(fam)
			if len(l) > maxSlotCount {
				return badf("snapshots.busyUntil[%d].%s: %d entries, at most %d", id, fam, len(l), int64(maxSlotCount))
			}
			for i, v := range l {
				if v < 0 || v > maxReadyAt {
					return badf("snapshots.busyUntil[%d].%s[%d] out of range 0..%d", id, fam, i, int64(maxReadyAt))
				}
			}
		}
	}
	for _, k := range sortedMapKeys(snap.WIP) {
		_, _, ord, ok := wipKey(k)
		if !ok {
			return badf("snapshots.wip: a key is not <typeId>:<activity>:<ordinal>")
		}
		if ord < 1 || ord > maxWIPOrdinal {
			return badf("snapshots.wip: a key's ordinal is out of range 1..%d", int64(maxWIPOrdinal))
		}
		w := snap.WIP[k]
		if w.Done < 0 || w.Done > maxDemand || w.Delivered < 0 || w.Delivered > w.Done {
			return badf("snapshots.wip: done out of range 0..%d or delivered not in 0..done", int64(maxDemand))
		}
		if w.ReadyAt < 0 || w.ReadyAt > maxReadyAt {
			return badf("snapshots.wip: readyAt out of range 0..%d", int64(maxReadyAt))
		}
	}
	return validatePrices(snap)
}

// validatePriceEntry checks the unit, source and ladder of one price entry
// (not its Rest).
func validatePriceEntry(path string, e PriceEntry) error {
	if e.Unit < 0 || e.Unit > maxISK {
		return badf("%s.unit out of range 0..%d", path, int64(maxISK))
	}
	switch e.Source {
	case "", "depth", "top", "own":
	default:
		return badf("%s.source is none of depth, top, own", path)
	}
	if len(e.Ladder) > maxLadderSteps {
		return badf("%s.ladder: %d steps, at most %d", path, len(e.Ladder), maxLadderSteps)
	}
	for i, s := range e.Ladder {
		if s.Price < 1 || s.Price > maxISK || s.Qty < 1 || s.Qty > maxDemand {
			return badf("%s.ladder[%d] price or qty out of range 1..%d, 1..%d",
				path, i, int64(maxISK), int64(maxDemand))
		}
	}
	return nil
}

// validatePrices checks the shape of the price, adjusted price and index
// snapshots.
func validatePrices(snap Snapshots) error {
	for _, typ := range sortedMapKeys(snap.Prices) {
		e := snap.Prices[typ]
		if err := validatePriceEntry(fmt.Sprintf("snapshots.prices[%d]", typ), e); err != nil {
			return err
		}
		if e.Rest != nil {
			if len(e.Ladder) == 0 {
				return badf("snapshots.prices[%d].rest needs a ladder to be short of", typ)
			}
			if !hasPrice(*e.Rest) {
				return badf("snapshots.prices[%d].rest prices nothing: it needs a unit above 0 or a ladder", typ)
			}
			if e.Rest.Rest != nil {
				return badf("snapshots.prices[%d].rest.rest: a rest does not nest", typ)
			}
			if err := validatePriceEntry(fmt.Sprintf("snapshots.prices[%d].rest", typ), *e.Rest); err != nil {
				return err
			}
		}
	}
	for _, typ := range sortedMapKeys(snap.AdjustedPrices) {
		if v := snap.AdjustedPrices[typ]; v < 0 || v > maxISK {
			return badf("snapshots.adjustedPrices[%d] out of range 0..%d", typ, int64(maxISK))
		}
	}
	for _, sys := range sortedMapKeys(snap.Indices) {
		for _, act := range sortedMapKeys(snap.Indices[sys]) {
			if v := snap.Indices[sys][act]; v < 0 || v > 10000 {
				return badf("snapshots.indices[%d][%d] out of range 0..10000", sys, act)
			}
		}
	}
	return nil
}

// validateBlueprintInputs checks the assumed levels of PlanInput.Blueprints.
func validateBlueprintInputs(in PlanInput) error {
	for _, bp := range sortedMapKeys(in.Blueprints) {
		b := in.Blueprints[bp]
		if b.ME < 0 || b.ME > 10 || b.TE < 0 || b.TE > 20 {
			return badf("blueprints[%d] me or te out of range 0..10, 0..20", bp)
		}
	}
	return nil
}

// snapCarried names the carried parts of the snapshots and the input that the
// plan sets, in a fixed order. snapshots.skills is carried only when no node
// read a character's skills (skillsRead, D4).
func snapCarried(in PlanInput, snap Snapshots, skillsRead bool) []string {
	var out []string
	runs := false
	for _, b := range in.Blueprints {
		runs = runs || b.Runs != 0
	}
	if runs {
		out = append(out, "blueprints[].runs")
	}
	if len(snap.Skills) > 0 && !skillsRead {
		out = append(out, "snapshots.skills")
	}
	return out
}

type ordered interface {
	~int8 | ~int32 | ~int64 | ~string
}

// sortedMapKeys lists the keys of a map in order.
func sortedMapKeys[K ordered, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// ownedBP is what the user owns of one blueprint at the listed places: the
// best original (highest ME, then TE, then first listed) and the copies with
// runs left, in snapshot order.
type ownedBP struct {
	bpo    *BlueprintSnap
	copies []BlueprintSnap
}

// haulSrc is one place stock of a type is taken from, with what is left there
// for the consumers, and when it is there (WIPEntry.ReadyAt; 0 for stock and
// delivered WIP). entry indexes the WIP entry it comes from (net).
type haulSrc struct {
	place int64
	left  int64
	ready int64
	entry int
}

// stockPlaces is the listed stock places in order, each once.
func stockPlaces(in PlanInput) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, pl := range in.StockPlaces {
		if !seen[pl] {
			seen[pl] = true
			out = append(out, pl)
		}
	}
	return out
}

// initSnap reads the snapshots into the planner: the owned blueprints, the
// target goals and the highest WIP ordinal of each (type, activity).
func (p *planner) initSnap(snap Snapshots) {
	p.snap = snap
	p.places = stockPlaces(p.in)
	listed := map[int64]bool{}
	for _, pl := range p.places {
		listed[pl] = true
	}
	p.owned = map[int32]*ownedBP{}
	bps := snap.Blueprints
	if p.in.Frozen != nil && p.in.Frozen.Blueprints != nil {
		// The frozen ownership stands in for the blueprint snapshots.
		p.owned, bps = ownedFrozen(p.in.Frozen.Blueprints), nil
	}
	for _, b := range bps {
		if !listed[b.Place] {
			continue
		}
		o := p.owned[b.Type]
		if o == nil {
			o = &ownedBP{}
			p.owned[b.Type] = o
		}
		switch {
		case b.IsCopy:
			if b.Runs > 0 {
				o.copies = append(o.copies, b)
			}
		case o.bpo == nil || b.ME > o.bpo.ME || (b.ME == o.bpo.ME && b.TE > o.bpo.TE):
			bc := b
			o.bpo = &bc
		}
	}
	p.keep, p.build = map[int32]int64{}, map[int32]int64{}
	for _, t := range p.in.Targets {
		// mergeTargets has bounded every type's sum.
		if t.Goal == GoalKeep {
			p.keep[t.TypeID] += t.Quantity
		} else {
			p.build[t.TypeID] += t.Quantity
		}
	}
	p.src = map[int32][]haulSrc{}
	p.wipOrd = map[NodeKey]int64{}
	p.covered, p.coveredOrd = map[string]PlanCoveredJob{}, map[string]int64{}
	for k := range snap.WIP {
		// validateSnap has checked every key.
		t, act, ord, _ := wipKey(k)
		nk := NodeKey{Type: t, Activity: ActivityID(act)}
		p.wipOrd[nk] = max64(p.wipOrd[nk], ord)
	}
}

// firstOrd is the ordinal of the first new job of a (type, activity): 1, or
// the one after the highest in the WIP snapshot, so a job keeps its id across
// re-plans and no id is used twice (C10).
func (p *planner) firstOrd(typ int32, act ActivityID) int64 {
	return p.wipOrd[NodeKey{Type: typ, Activity: act}] + 1
}

// levels is the ME and TE of an owned blueprint, unless the input overrides
// them.
func (p *planner) levels(bp int32, me, te int64) (int64, int64) {
	if ov, ok := p.in.Blueprints[bp]; ok {
		return ov.ME, ov.TE
	}
	return me, te
}

// satAdd adds two non-negative quantities, stopping at the int64 maximum: a
// sum of stock that large meets any demand the plan allows.
func satAdd(a, b int64) int64 {
	if s, ok := addChecked(a, b); ok {
		return s
	}
	return math.MaxInt64
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// placeOf is the place of the facility profile a job runs at, 0 when
// unknown (and for a PI job, which has no facility).
func (p *planner) placeOf(job PlanJob) int64 {
	return p.profile(job.Facility).PlaceID
}

// net nets the demand dem of a type against stock and WIP (spec 10.3), once
// per plan, and returns what is left to build or buy. The demand has three
// parts: keep (the keep targets of the type), build (its build targets) and
// the inner demand of the plan's own jobs. Free stock is the stock at the
// listed places less what the project's WIP has already delivered there (it
// is counted as WIP, never twice). Stock meets keep, then the inner demand; a
// build target is never taken from stock. WIP, the units the project's jobs
// of the node's type and activity have made (wipNetKey), then meets keep, the
// inner demand and build, in that order, its delivered units first (they are
// in stock and wait for nothing), then the units still coming (ReadyAt), each
// in WIP key text order. The stock and WIP that meet the
// inner demand are handed to the consumer jobs first (see Need) and hauled
// from where they are; what meets keep stays where it is.
func (p *planner) net(gn GraphNode, pn *PlanNode, dem int64) int64 {
	typ := gn.TypeID
	keep := min64(p.keep[typ], dem)
	build := min64(p.build[typ], dem-keep)
	inner := dem - keep - build
	var srcs []haulSrc
	var stock int64
	for _, pl := range p.places {
		if n := p.snap.Stock[pl][typ]; n > 0 {
			srcs = append(srcs, haulSrc{place: pl, left: n})
			stock = satAdd(stock, n)
		}
	}
	var wipDone, delivered int64
	var keys []string
	var inStock, coming []haulSrc
	key, made := wipNetKey(gn)
	for _, k := range sortedMapKeys(p.snap.WIP) {
		t, act, _, ok := wipKey(k)
		if !made || !ok || t != key.Type || ActivityID(act) != key.Activity {
			continue
		}
		w := p.snap.WIP[k]
		wipDone = satAdd(wipDone, w.Done)
		delivered = satAdd(delivered, w.Delivered)
		// The units sit where the entry says; place 0 is unknown and is
		// never hauled (hauler.take). Delivered units are in stock already:
		// they carry no ReadyAt and are taken before any unit still coming.
		e := len(keys)
		keys = append(keys, k)
		if w.Delivered > 0 {
			inStock = append(inStock, haulSrc{place: w.Place, left: w.Delivered, entry: e})
		}
		if w.Done > w.Delivered {
			coming = append(coming, haulSrc{place: w.Place, left: w.Done - w.Delivered, ready: w.ReadyAt, entry: e})
		}
	}
	wipSrcs := append(inStock, coming...)
	free := stock - min64(delivered, stock)
	keepS := min64(free, keep)
	innerS := min64(free-keepS, inner)
	keepW := min64(wipDone, keep-keepS)
	innerW := min64(wipDone-keepW, inner-innerS)
	buildW := min64(wipDone-keepW-innerW, build)
	pn.Stock = keepS + innerS
	pn.WIP = keepW + innerW + buildW
	p.takeStock(typ, cut(srcs, stock-free, pn.Stock))
	p.useWIP(gn, keys, wipSrcs, pn.WIP)
	if innerS+innerW > 0 {
		if p.stock == nil {
			p.stock = map[int32]int64{}
		}
		p.stock[typ] = innerS + innerW
		// The delivered units and the keep claim come off the front of the
		// stock, the keep claim off the front of the WIP.
		p.src[typ] = append(cut(srcs, stock-free+keepS, innerS), cut(wipSrcs, keepW, innerW)...)
	}
	return dem - pn.Stock - pn.WIP
}

// useWIP records the WIP the node takes: the first used units of its sources
// (keep, inner demand and build take them in that order, off the front). An
// entry that gives at least one unit is a covered job, with the units it
// gives; one that gives none (nothing made yet, or surplus) is not listed,
// though its ordinal still moves the new jobs' (initSnap). The latest ReadyAt
// of the units taken is a floor on the makespan (wipReady), whether a job,
// a keep target or a build target takes them.
func (p *planner) useWIP(gn GraphNode, keys []string, srcs []haulSrc, used int64) {
	units := make([]int64, len(keys))
	for _, s := range srcs {
		take := min64(used, s.left)
		if take <= 0 {
			break
		}
		used -= take
		units[s.entry] += take
		p.wipReady = max64(p.wipReady, s.ready)
	}
	for e, k := range keys {
		if units[e] == 0 {
			continue
		}
		t, act, ord, _ := wipKey(k)
		w := p.snap.WIP[k]
		p.covered[k] = PlanCoveredJob{ID: k, TypeID: t, Activity: act, Units: units[e], ReadyAt: w.ReadyAt,
			Place: w.Place, BoughtLeaf: gn.Kind == KindLeaf}
		p.coveredOrd[k] = ord
	}
}

// wipNetKey is the (type, activity) of the jobs whose WIP nets the node
// (C10): its own key for a producer, the rebuild key for a leaf that has a
// recipe (a job of an earlier revision may have made it). A leaf with no
// recipe has no job that makes it, so no WIP nets it.
func wipNetKey(gn GraphNode) (NodeKey, bool) {
	if gn.Kind != KindLeaf {
		return gn.Key(), true
	}
	if gn.Rebuild != nil {
		return *gn.Rebuild, true
	}
	return NodeKey{}, false
}

// cut skips skip units of the sources in order and returns the next n.
func cut(srcs []haulSrc, skip, n int64) []haulSrc {
	var out []haulSrc
	for _, s := range srcs {
		d := min64(skip, s.left)
		skip -= d
		s.left -= d
		if take := min64(n, s.left); take > 0 {
			s.left = take
			out = append(out, s)
			n -= take
		}
	}
	return out
}

// takeStock records the stock a node takes, per place: the sources after the
// delivered WIP units, which come off the front of the stock (net).
func (p *planner) takeStock(typ int32, srcs []haulSrc) {
	for _, s := range srcs {
		if p.taken == nil {
			p.taken = map[int64]map[int32]int64{}
		}
		if p.taken[s.place] == nil {
			p.taken[s.place] = map[int32]int64{}
		}
		p.taken[s.place][typ] = satAdd(p.taken[s.place][typ], s.left)
	}
}

// stockTaken lists the stock the plan takes by place and type id (StockTaken);
// nil with none.
func (p *planner) stockTaken() []StockClaim {
	var out []StockClaim
	for _, pl := range sortedMapKeys(p.taken) {
		for _, typ := range sortedMapKeys(p.taken[pl]) {
			out = append(out, StockClaim{TypeID: typ, Place: pl, Quantity: p.taken[pl][typ]})
		}
	}
	return out
}

// carried maps every key of the WIP snapshot to the units the plan takes
// from it (useWIP), 0 for one that gives none (Carried); nil with no WIP.
func (p *planner) carried() map[string]int64 {
	if len(p.snap.WIP) == 0 {
		return nil
	}
	out := make(map[string]int64, len(p.snap.WIP))
	for _, k := range sortedMapKeys(p.snap.WIP) {
		out[k] = p.covered[k].Units
	}
	return out
}

// coveredJobs lists the WIP jobs the plan takes units from (useWIP), by type,
// activity and ordinal (the ordinal as a number: 2 before 10).
func (p *planner) coveredJobs() []PlanCoveredJob {
	if len(p.covered) == 0 {
		return nil
	}
	out := make([]PlanCoveredJob, 0, len(p.covered))
	for _, c := range p.covered {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.TypeID != b.TypeID {
			return a.TypeID < b.TypeID
		}
		if a.Activity != b.Activity {
			return a.Activity < b.Activity
		}
		return p.coveredOrd[a.ID] < p.coveredOrd[b.ID]
	})
	return out
}

// haulKey merges haul lines.
type haulKey struct {
	typ      int32
	from, to int64
}

// hauler hands the netted stock of each type to the consumer jobs in job
// order, as the feeds do, and records a haul line wherever the job runs at a
// known place other than the stock's, and the stock's place is known. Only
// materials are hauled: an owned blueprint is used where it is (at any listed
// stock place) and never gets a haul line.
type hauler struct {
	p     *planner
	at    map[int32]int
	lines map[haulKey]int64
}

// take hands n units of typ to a job at the place to and returns when the
// last of them is there: the latest ReadyAt of the WIP it drew from (0 for
// stock, for delivered WIP and for WIP that is there now).
func (h *hauler) take(typ int32, n, to int64) (ready int64) {
	srcs := h.p.src[typ]
	for n > 0 && h.at[typ] < len(srcs) {
		s := &srcs[h.at[typ]]
		if s.left > 0 {
			ready = max64(ready, s.ready)
		}
		d := min64(n, s.left)
		s.left -= d
		n -= d
		if to != 0 && s.place != 0 && s.place != to && d > 0 {
			h.addLine(typ, s.place, to, d)
		}
		if s.left == 0 {
			h.at[typ]++
		}
	}
	return ready
}

func (h *hauler) addLine(typ int32, from, to, n int64) {
	k := haulKey{typ, from, to}
	if q, ok := addChecked(h.lines[k], n); ok {
		h.lines[k] = q
	} else {
		h.lines[k] = math.MaxInt64
		h.p.warns.add("int64_overflow", typ, "", "the quantity of a haul line leaves int64; it is capped at the int64 maximum")
		h.p.res.Totals.Incomplete = true
	}
}

// jobOutput records the haul of n units a producer job at the facility
// profile from made for a consumer job at the facility profile to. Different
// profiles at two known places give a line; a place of 0 gives no line and the
// facility_place_unknown warning, once per profile id (the warning key is the
// id), except when both profiles are the reserved defaults and both places
// are 0: a caller who set no place is not asking for hauls, so it is silent.
// A job with no facility (PI) has no profile and no line.
func (h *hauler) jobOutput(typ int32, from, to string, n int64) {
	if n <= 0 || from == "" || to == "" || from == to {
		return
	}
	pf, pt := h.p.profile(from).PlaceID, h.p.profile(to).PlaceID
	if pf == 0 || pt == 0 {
		if pf == 0 && pt == 0 && reservedProfile(from) && reservedProfile(to) {
			return // only the default profiles, no place set: no hauls asked for
		}
		if pf == 0 {
			h.p.warns.add("facility_place_unknown", 0, "", from)
		}
		if pt == 0 {
			h.p.warns.add("facility_place_unknown", 0, "", to)
		}
		return
	}
	if pf != pt {
		h.addLine(typ, pf, pt, n)
	}
}

func reservedProfile(id string) bool {
	return id == profileManufacturing || id == profileReactions
}

func (h *hauler) list() []HaulItem {
	out := make([]HaulItem, 0, len(h.lines))
	for k, q := range h.lines {
		it := HaulItem{TypeID: k.typ, From: k.from, To: k.to, Quantity: q}
		if tr, ok := h.p.d.Type(k.typ); ok && tr.VolumeE4 != 0 {
			v, ok := mulChecked(q, tr.VolumeE4)
			if !ok {
				h.p.warns.add("int64_overflow", k.typ, "", "the volume of a haul line leaves int64; the line is dropped")
				h.p.res.Totals.Incomplete = true
				continue
			}
			it.VolumeE4 = v
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.TypeID != b.TypeID {
			return a.TypeID < b.TypeID
		}
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})
	return out
}
