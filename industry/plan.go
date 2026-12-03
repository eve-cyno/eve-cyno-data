package industry

import (
	"fmt"
	"sort"
)

// Plan runs the demand pass over the recipe graph of the targets, netted
// against the user's assets in snap.
func Plan(d *Data, in PlanInput, snap Snapshots) (*PlanResult, error) {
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
	dcd := newDecider(d, in, snap, targets)
	g, err := Expand(d, targets, ExpandOptions{PI: in.PI, PINodes: piNodes, Leaf: dcd.leaf,
		Invention: in.Invention.Enabled,
		Decryptor: in.Invention.DecryptorTypeID, Products: in.Invention.Products, CutCycles: true})
	if err != nil {
		return nil, err
	}
	p := newPlanner(d, in, g, targets)
	p.initSnap(snap)
	dcd.notes(p)
	for _, f := range carriedFields(in) {
		p.warns.add("input_not_used", 0, "", f+" is accepted but not used yet")
	}
	for _, f := range snapCarried(in, snap) {
		p.warns.add("input_not_used", 0, "", f+" is accepted but not used yet")
	}
	p.splitKeysUnused()
	p.decideNodes()
	p.suggestResearch()
	p.planResearch()
	p.linkJobs()
	p.finish()
	return p.res, nil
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
// plan_cost.go), the totals, the pad and the warnings.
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

	if p.in.Pad {
		for i := range res.Jobs {
			res.Jobs[i].Pad = &PlanPad{
				Fee:         PlanFee{1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123},
				CharacterID: 1234567890, EarliestStart: 1234567890123, PlannedStart: 1234567890123,
				PlannedEnd: 1234567890123, Slack: 1234567890123,
			}
		}
	}

	names := make([]string, 0, len(p.rules))
	for n := range p.rules {
		names = append(names, n)
	}
	for _, n := range names {
		p.warns.add("rule_unverified", 0, "", n+": "+p.rules[n])
	}
	res.Warnings = p.warns.sorted()
}
