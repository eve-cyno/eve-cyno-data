package industry

import (
	"math"
	"sort"
)

func ceilDiv64(n, d int64) int64 {
	if d <= 0 {
		return 0
	}
	q := n / d
	if n%d != 0 {
		q++
	}
	return q
}

func mergeQty(in []PlanQty) []PlanQty {
	m := map[int32]int64{}
	for _, q := range in {
		m[q.TypeID] += q.Quantity
	}
	out := make([]PlanQty, 0, len(m))
	for t, n := range m {
		out = append(out, PlanQty{t, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeID < out[j].TypeID })
	return out
}

// demandAdd adds a job input to the demand of its non-invention node. Types
// outside the graph cannot occur: Expand gives every input a node.
// It refuses a sum that leaves int64.
func demandAdd(demand []int64, byType map[int32]int, q PlanQty) error {
	if k, ok := byType[q.TypeID]; ok {
		if demand[k] > math.MaxInt64-q.Quantity {
			return badf("demand for type %d leaves int64", q.TypeID)
		}
		demand[k] += q.Quantity
	}
	return nil
}

// depRec records the inputs of one job so the dependency pass can name the
// jobs that make them.
type depRec struct {
	job    int
	inputs []int32 // type ids of producing input nodes
	inv    int32   // invention node blueprint id, 0 when none
	after  string  // id of the one job this job waits for, "" when none
}

// planner holds the state the passes of Plan share.
type planner struct {
	d     *Data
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
	nodeJobs  [][]string
	deps      []depRec
}

func newPlanner(d *Data, in PlanInput, g *Graph, targets []Target) *planner {
	p := &planner{
		d: d, in: in, g: g,
		res: &PlanResult{
			EngineVersion: EngineVersion, SDEBuild: d.SDEBuild(), PackSHA256: d.SHA256(),
			Rules:   PlanRules{Tie: string(RuleTie), TimeRounding: RuleTimeRounding, ThirtyDay: RuleThirtyDay},
			Targets: targets,
			Nodes:   make([]PlanNode, 0, len(g.Nodes)),
			Jobs:    []PlanJob{}, BuyList: []BuyItem{}, Surplus: []PlanQty{},
		},
		warns:     warnSet{},
		byType:    map[int32]int{},
		copyByBP:  map[int32]int{},
		invByBP:   map[int32]int{},
		copySizes: map[int32][]int64{},
		nodeJobs:  make([][]string, len(g.Nodes)),
		rules:     map[string]string{"material_tie": "round(x, 2) in the material rule uses " + string(RuleTie)},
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
	for _, t := range targets {
		if i, ok := p.byType[t.TypeID]; ok {
			p.demand[i] += t.Quantity
		}
	}
	return p
}

// addInputs merges the inputs of a job, adds them to the demand of their
// nodes and records the dependency row of the job just appended to res.Jobs.
func (p *planner) addInputs(job *PlanJob, ins []PlanQty, inv int32) error {
	job.Inputs = append([]PlanQty{}, mergeQty(ins)...)
	rec := depRec{job: len(p.res.Jobs), inv: inv}
	for _, q := range job.Inputs {
		if err := demandAdd(p.demand, p.byType, q); err != nil {
			return err
		}
		rec.inputs = append(rec.inputs, q.TypeID)
	}
	p.deps = append(p.deps, rec)
	return nil
}
