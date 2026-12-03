package industry

import "sort"

// Plan runs the demand pass over the recipe graph of the targets.
func Plan(d *Data, in PlanInput) (*PlanResult, error) {
	if err := validate(in); err != nil {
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
	g, err := Expand(d, targets, ExpandOptions{PI: in.PI, PINodes: piNodes, Leaf: dcd.leaf,
		Invention: in.Invention.Enabled,
		Decryptor: in.Invention.DecryptorTypeID, Products: in.Invention.Products})
	if err != nil {
		return nil, err
	}
	p := newPlanner(d, in, g, targets)
	dcd.notes(p)
	for _, f := range carriedFields(in) {
		p.warns.add("input_not_used", 0, "", f+" is accepted but not used yet")
	}
	if err := p.decideNodes(); err != nil {
		return nil, err
	}
	p.suggestResearch()
	p.planResearch()
	p.linkJobs()
	p.finish()
	return p.res, nil
}

// finish builds the surplus list, the totals, the pad and the warnings.
func (p *planner) finish() {
	res := p.res
	for _, n := range res.Nodes {
		if n.Surplus > 0 {
			res.Surplus = append(res.Surplus, PlanQty{n.TypeID, n.Surplus})
		}
	}
	sort.Slice(res.Surplus, func(i, j int) bool { return res.Surplus[i].TypeID < res.Surplus[j].TypeID })
	sort.Slice(res.BuyList, func(i, j int) bool { return res.BuyList[i].TypeID < res.BuyList[j].TypeID })
	res.Totals.Jobs = len(res.Jobs)

	if p.in.Pad {
		for i := range res.Jobs {
			res.Jobs[i].Pad = &PlanPad{
				Fee:         PlanFee{1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123},
				CharacterID: 1234567890, EarliestStart: 1234567890123, PlannedStart: 1234567890123,
				PlannedEnd: 1234567890123, Slack: 1234567890123,
			}
		}
	}

	p.rules["rig_applicability"] = "rig applicability follows EVE Ref's reading of the SDE target filters"
	names := make([]string, 0, len(p.rules))
	for n := range p.rules {
		names = append(names, n)
	}
	for _, n := range names {
		p.warns.add("rule_unverified", 0, "", n+": "+p.rules[n])
	}
	res.Warnings = p.warns.sorted()
}
