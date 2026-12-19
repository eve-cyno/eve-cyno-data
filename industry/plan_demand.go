package industry

import (
	"fmt"
	"sort"
)

// ceilDiv64 is ceil(n/d) for d > 0 and 0 for d <= 0. It rounds toward
// +infinity for a negative n too, and never leaves int64: the quotient of a
// positive d is at most n.
func ceilDiv64(n, d int64) int64 {
	if d <= 0 {
		return 0
	}
	q := n / d
	if n%d > 0 {
		q++
	}
	return q
}

// mergeQty sums the quantities by type, sorted by type id. ok is false when
// a sum leaves int64.
func mergeQty(in []PlanQty) ([]PlanQty, bool) {
	m := map[int32]int64{}
	for _, q := range in {
		s, ok := addChecked(m[q.TypeID], q.Quantity)
		if !ok {
			return nil, false
		}
		m[q.TypeID] = s
	}
	out := make([]PlanQty, 0, len(m))
	for t, n := range m {
		out = append(out, PlanQty{t, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeID < out[j].TypeID })
	return out, true
}

// blockErr is why one node is blocked: the code and detail of its blocking
// warning (ruling 1). The node passes return it instead of an error, because
// well-formed input never makes Plan fail.
type blockErr struct {
	code, detail string
	// keepInputs marks a placement block (F1-E): the node has no job, but the
	// demand its inputs got in produce's dry mode stays.
	keepInputs bool
}

func (b *blockErr) Error() string { return b.code + ": " + b.detail }

func block(code, format string, a ...any) *blockErr {
	return &blockErr{code: code, detail: fmt.Sprintf(format, a...)}
}

// undoRec is one demand change of the node being decided: the node index and
// the demand it had.
type undoRec struct {
	idx int
	old int64
}

// addDemand adds n to the demand of node k and journals the old value, so a
// blocked node can take back what it pushed. A sum that leaves int64 is not
// added. Demand pushed onto an already-decided recipe-cycle node (the edge
// that closes the loop) is added but never read: that node was decided
// blocked with recipe_cycle (see the gn.cycle branch of decideNode in
// plan_decide.go), has no jobs and is not decided again, and the plan is
// incomplete.
func (p *planner) addDemand(k int, n int64, what string) *blockErr {
	s, ok := addChecked(p.demand[k], n)
	if !ok {
		return block("int64_overflow", "the demand for %s leaves int64; the node has no job", what)
	}
	p.undo = append(p.undo, undoRec{k, p.demand[k]})
	p.demand[k] = s
	if p.cur >= 0 && p.cur < len(p.takes) && n > 0 {
		p.takes[p.cur] = append(p.takes[p.cur], take{node: k, qty: n})
	}
	return nil
}

// take is one demand edge: the node whose demand a consumer added to and the
// quantity. The node cost pass (nodeCosts) shares the producer's cost out by
// them.
type take struct {
	node int
	qty  int64
}

// demandAdd adds a job input to the demand of its node. A type outside byType
// (an invention or copy node has none) adds nothing.
func (p *planner) demandAdd(q PlanQty) *blockErr {
	k, ok := p.byType[q.TypeID]
	if !ok {
		return nil
	}
	return p.addDemand(k, q.Quantity, fmt.Sprintf("type %d", q.TypeID))
}

// rollbackDemand restores the demand the journal recorded, newest first, and
// empties the journal.
func (p *planner) rollbackDemand() {
	for i := len(p.undo) - 1; i >= 0; i-- {
		p.demand[p.undo[i].idx] = p.undo[i].old
	}
	p.undo = p.undo[:0]
}

// buyAdd adds a quantity to what the plan buys of a type. A sum that leaves
// int64 gives a blocking int64_overflow warning and is not added: the type
// keeps what it had, and the totals are incomplete.
func (p *planner) buyAdd(q PlanQty) {
	sum, ok := addChecked(p.buy[q.TypeID], q.Quantity)
	if !ok {
		p.warns.add("int64_overflow", q.TypeID, "",
			"the quantity to buy leaves int64; the rest is not added to the buy list")
		p.res.Totals.Incomplete = true
		return
	}
	p.buy[q.TypeID] = sum
}

// buyList makes the buy list: one line per type, sorted by type id. A
// market-only type is flagged and gets one market_only warning.
func (p *planner) buyList() {
	for t, n := range p.buy {
		mo := p.d.IsMarketOnly(t)
		p.res.BuyList = append(p.res.BuyList, BuyItem{TypeID: t, Quantity: n, MarketOnly: mo})
		if mo {
			p.warns.add("market_only", t, "", "no SDE source; buy on the market")
		}
	}
	sort.Slice(p.res.BuyList, func(i, j int) bool { return p.res.BuyList[i].TypeID < p.res.BuyList[j].TypeID })
}

// depRec records one job so the dependency pass can give it its Needs: the
// job's inputs name the producer nodes, inv and after the two chain links.
type depRec struct {
	job   int
	inv   int32     // invention node blueprint id, 0 when none
	after *afterRef // the copy job this job waits for, nil when none
}

// afterRef names one job of a copy node: index idx of the copy node of the
// Tech I blueprint bp, in job order.
type afterRef struct {
	bp  int32
	idx int
}

// planner holds the state the passes of Plan share.
type planner struct {
	d     *Data
	dc    *decider
	in    PlanInput
	g     *Graph
	res   *PlanResult
	warns warnSet
	rules map[string]string

	byType   map[int32]int // node by type id; invention and copy nodes are not in it
	copyByBP map[int32]int // copy node by Tech I blueprint id
	invByBP  map[int32]int
	// copySizes are the copy runs of each Tech I blueprint, in the order the
	// invention jobs that consume them are planned: one entry per copy job.
	copySizes map[int32][]int64
	demand    []int64
	// buy is what the plan buys, by type: the demand of the leaves and the
	// research materials. buyList makes the buy list from it, the one place
	// that writes buy lines and market_only warnings.
	buy      map[int32]int64
	nodeJobs [][]string
	deps     []depRec
	// stock is the stock and WIP that meet the inner demand of a type before
	// any producer job does (see Need); net fills it, and src says where each
	// unit of it is (the hauler reads it).
	stock map[int32]int64
	src   map[int32][]haulSrc
	// taken is the stock net takes, by place and type (keep and inner
	// demand); finish lists it as StockTaken.
	taken map[int64]map[int32]int64
	// wipOrd is the highest WIP ordinal of each (type, activity) (firstOrd),
	// covered the WIP jobs the plan takes units from by key, with their
	// ordinals in coveredOrd, and wipReady the latest ReadyAt of the WIP
	// units taken (useWIP); ready is the earliest start of each job, the
	// latest ReadyAt of the WIP it takes (linkJobs; the schedule reads both).
	wipOrd     map[NodeKey]int64
	covered    map[string]PlanCoveredJob
	coveredOrd map[string]int64
	wipReady   int64
	ready      []int64
	// snap is the snapshots, places the listed stock places in order, owned
	// the blueprints owned there, and keep and build the target quantities of
	// each type by goal (initSnap).
	snap        Snapshots
	places      []int64
	owned       map[int32]*ownedBP
	keep, build map[int32]int64
	// undo journals the demand changes of the node being decided, so a
	// blocked node pushes no demand (decideNodes rolls them back, except a
	// placement block, which keeps the demand of its inputs).
	undo []undoRec
	// dry is set while produce counts the inputs of a placement-blocked node.
	dry bool
	// cur is the graph node decideNodes is deciding, -1 outside it; takes are
	// the demand edges each graph node pushed (addDemand), left the need of
	// each one after stock and WIP, and blocked whether it was blocked. The
	// node cost pass reads them. under is set by the node cost pass when a
	// node's BuildCost is nil for a cause below it (an input blocked, or built
	// without a BuildCost), not its own missing fee or input price.
	cur     int
	takes   [][]take
	left    []int64
	blocked []bool
	under   []bool
	// asg is PlanInput.Assign parsed (validate checked it); facilityFor
	// reads it.
	asg assignment
	// fz is the frozen output being built (PlanFrozen), nil when the input
	// has no Frozen.
	fz *PlanFrozen
	// as is assignmentUnit and assistPins as read (initAssign).
	as assignState
	// inputSkills makes facilityTerms time with input.skills whatever the
	// node's character (refTime, the reference seconds of D6).
	inputSkills bool
}

func newPlanner(d *Data, in PlanInput, g *Graph, targets []Target) *planner {
	p := &planner{
		d: d, in: in, g: g,
		res: &PlanResult{
			EngineVersion: EngineVersion, SDEBuild: d.SDEBuild(), PackSHA256: d.SHA256(),
			Rules:   Rules(),
			Targets: targets,
			Nodes:   make([]PlanNode, 0, len(g.Nodes)),
			Jobs:    []PlanJob{}, BuyList: []BuyItem{}, Surplus: []PlanQty{}, HaulList: []HaulItem{},
		},
		warns:     warnSet{},
		byType:    map[int32]int{},
		copyByBP:  map[int32]int{},
		invByBP:   map[int32]int{},
		copySizes: map[int32][]int64{},
		buy:       map[int32]int64{},
		nodeJobs:  make([][]string, len(g.Nodes)),
		cur:       -1,
		takes:     make([][]take, len(g.Nodes)),
		left:      make([]int64, len(g.Nodes)),
		blocked:   make([]bool, len(g.Nodes)),
		under:     make([]bool, len(g.Nodes)),
		rules:     map[string]string{"material_tie": "round(x, 2) in the material rule uses " + string(RuleTie)},
	}
	// validate has rejected an Assign that does not parse.
	p.asg, _ = parseAssign(in)
	if in.Frozen != nil {
		p.fz = &PlanFrozen{Attempts: map[NodeKey]int64{}, RunCaps: map[NodeKey][]int64{}, Blueprints: map[int32]FrozenOwned{}}
	}
	for i, n := range g.Nodes {
		switch n.Kind {
		case KindInvention:
			p.invByBP[n.TypeID] = i
		case KindCopy:
			p.copyByBP[n.TypeID] = i
		default:
			p.byType[n.TypeID] = i
		}
	}
	p.demand = make([]int64, len(g.Nodes))
	// mergeTargets leaves one target per type, so each demand is set once.
	for _, t := range targets {
		if i, ok := p.byType[t.TypeID]; ok {
			p.demand[i] = t.Quantity
		}
	}
	return p
}

// addInputs merges the inputs of a job, adds them to the demand of their
// nodes and records the dependency row of the job about to be appended to
// res.Jobs. A sum that leaves int64 blocks the node.
func (p *planner) addInputs(job *PlanJob, ins []PlanQty, inv int32) *blockErr {
	merged, ok := mergeQty(ins)
	if !ok {
		return block("int64_overflow", "the inputs of one job leave int64; the node has no job")
	}
	job.Inputs = merged
	if p.dry {
		// A placement block counts the inputs but plans no job: no deps row
		// may point at a job that does not exist.
		for _, q := range merged {
			if be := p.demandAdd(q); be != nil {
				return be
			}
		}
		return nil
	}
	rec := depRec{job: len(p.res.Jobs), inv: inv}
	for _, q := range job.Inputs {
		if be := p.demandAdd(q); be != nil {
			return be
		}
	}
	p.deps = append(p.deps, rec)
	return nil
}
