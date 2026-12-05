package industry

import (
	"fmt"
	"sort"
)

// Plan runs the demand pass over the recipe graph of the targets, netted
// against the user's assets in snap.
func Plan(d *Data, in PlanInput, snap Snapshots) (*PlanResult, error) {
	p, err := plan(d, in, snap)
	if err != nil {
		return nil, err
	}
	return p.res, nil
}

// plan is Plan, returning the planner of the kept pass.
func plan(d *Data, in PlanInput, snap Snapshots) (*planner, error) {
	if err := validate(in); err != nil {
		return nil, err
	}
	if err := validateBlueprintInputs(in); err != nil {
		return nil, err
	}
	if err := validateSnap(snap); err != nil {
		return nil, err
	}
	targets, err := mergeTargets(in.Targets)
	if err != nil {
		return nil, err
	}
	if err := validateData(d, in); err != nil {
		return nil, err
	}
	var piNodes map[int32]PIPolicy
	for k, dc := range in.Decisions {
		if v := piPolicy(dc); v != "" && k.Activity == 0 {
			if piNodes == nil {
				piNodes = map[int32]PIPolicy{}
			}
			piNodes[k.Type] = v
		}
	}
	dcd := newDecider(in, targets)
	if dcd.twoPass() {
		// Pass 1 prices the plan with every node built; its result is
		// dropped once fix has its choices and costs (ruling 8).
		dcd.pass = 1
		p1, err := runPass(d, in, snap, targets, piNodes, dcd)
		if err != nil {
			return nil, err
		}
		dcd.fix(p1)
		dcd.pass = 2
	}
	return runPass(d, in, snap, targets, piNodes, dcd)
}

// runPass expands the graph under the decider's choices and plans it.
func runPass(d *Data, in PlanInput, snap Snapshots, targets []Target, piNodes map[int32]PIPolicy, dcd *decider) (*planner, error) {
	g, err := Expand(d, targets, ExpandOptions{PI: in.PI, PINodes: piNodes, Leaf: dcd.leaf,
		Invention: in.Invention.Enabled,
		Decryptor: in.Invention.DecryptorTypeID, Products: in.Invention.Products, CutCycles: true})
	if err != nil {
		return nil, err
	}
	p := newPlanner(d, in, g, targets)
	p.dc = dcd
	p.initSnap(snap)
	if dcd.pass != 1 {
		dcd.notes(p)
	}
	for _, f := range carriedFields(in) {
		p.warns.add("input_not_used", 0, "", f+" is accepted but not used yet")
	}
	p.splitKeysUnused()
	p.initAssign()
	p.decideNodes()
	if dcd.pass == 1 {
		// fix reads only the jobs and the node costs, which the fees and the
		// prices give; research, job links and the schedule do not move them.
		p.cost()
		return p, nil
	}
	p.suggestResearch()
	p.planResearch()
	p.linkJobs()
	p.assignWarnings()
	// After decide and research: snapshots.skills is unused only when no
	// node read a character's skills (skillsFor).
	for _, f := range snapCarried(in, snap, p.as.skillsRead) {
		p.warns.add("input_not_used", 0, "", f+" is accepted but not used yet")
	}
	p.finish()
	return p, nil
}

// splitKeysUnused adds input_not_used (non-blocking) for each key of Splits
// that names no manufacturing or reaction node of the graph: only those nodes
// read a split policy.
func (p *planner) splitKeysUnused() {
	for _, k := range sortedNodeKeys(p.in.Splits) {
		used := false
		for _, gn := range p.g.Nodes {
			if gn.Key() == k && (gn.Kind == KindManufacturing || gn.Kind == KindReaction) {
				used = true
				break
			}
		}
		if !used {
			p.warns.add("input_not_used", k.Type, "", fmt.Sprintf("splits[%d:%d] names no manufacturing or reaction node of the plan; it is not used", k.Type, k.Activity))
		}
	}
}

// finish builds the surplus list, the buy list, the cost (fees and prices,
// plan_cost.go), the totals and the warnings.
func (p *planner) finish() {
	res := p.res
	for _, n := range res.Nodes {
		if n.Surplus > 0 {
			res.Surplus = append(res.Surplus, PlanQty{n.TypeID, n.Surplus})
		}
	}
	sort.Slice(res.Surplus, func(i, j int) bool { return res.Surplus[i].TypeID < res.Surplus[j].TypeID })
	p.buyList()
	p.cost()
	p.schedule()
	res.Totals.Jobs = len(res.Jobs)
	res.CoveredJobs = p.coveredJobs()
	res.StockTaken = p.stockTaken()
	res.Carried = p.carried()
	res.Frozen = p.fz

	names := make([]string, 0, len(p.rules))
	for n := range p.rules {
		names = append(names, n)
	}
	for _, n := range names {
		p.warns.add("rule_unverified", 0, "", n+": "+p.rules[n])
	}
	res.Warnings = p.warns.sorted()
}
