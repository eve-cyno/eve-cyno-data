package industry

import (
	"math/big"
	"slices"
)

// The node cost pass gives every node what buying it and what building it
// costs (PlanNode.BuyCost and BuildCost), in hundredths of ISK. It reports the
// two values; it decides nothing (the cheapest policy still compares one run,
// cheapestBuys). It runs inside the cost pass, after the job fees and the buy
// list are priced, so it reads both.
//
// BuyCost is the node's net need (its demand less the stock and WIP that meet
// it) priced on the market ladder (pricedCost, with the buy list's
// price_top_of_book and price_depth_short).
//
// BuildCost is computed bottom-up (the graph puts a consumer before its
// inputs): the fees of the node's jobs, plus, for every node it pushed demand
// onto (its job inputs, and the invented and copied blueprints of a Tech II
// chain), the cost that node chose (its BuildCost when built, its BuyCost
// when bought) times the share of that node's demand this node takes:
//
//	HalfUp(chosen x take / demand)
//
// rounded once per (consumer, input) pair. A job input the graph has no node
// for is neither bought nor built by the plan and costs nothing here. A
// research node's materials are bought directly, so they are priced at their
// quantity. Every product and sum is checked: past int64 the value is nil
// with the blocking int64_overflow.

// nodeCosts sets BuyCost and BuildCost on every node (see above).
func (p *planner) nodeCosts() {
	jobAt := make(map[string]int, len(p.res.Jobs))
	for i, j := range p.res.Jobs {
		jobAt[j.ID] = i
	}
	ng := len(p.g.Nodes)
	for i := range ng {
		p.res.Nodes[i].BuyCost = p.nodeBuyCost(i)
	}
	for i := ng - 1; i >= 0; i-- {
		p.res.Nodes[i].BuildCost = p.nodeBuildCost(i, jobAt)
	}
	for i := ng; i < len(p.res.Nodes); i++ {
		p.res.Nodes[i].BuildCost = p.researchBuildCost(i, jobAt)
	}
}

// nodeBuyCost is the BuyCost of graph node i: nil for a blocked node, an
// invention or copy node (blueprint copies are not market goods) and a type
// without a price.
func (p *planner) nodeBuyCost(i int) *int64 {
	n := &p.res.Nodes[i]
	if p.blocked[i] || n.Kind == KindInvention || n.Kind == KindCopy {
		return nil
	}
	e, has := p.snap.Prices[n.TypeID]
	if !has || !hasPrice(e) {
		return nil
	}
	v, short, ok := pricedCost(e, p.left[i])
	if !ok {
		p.nodeOverflow(*n, "buying the node's need")
		return nil
	}
	p.priceWarns(n.TypeID, e, short)
	return &v
}

// chosenCost is the cost node i chose: its BuyCost when it is a leaf, else
// its BuildCost; nil for a blocked node.
func (p *planner) chosenCost(i int) *int64 {
	if p.blocked[i] {
		return nil
	}
	if p.res.Nodes[i].Kind == KindLeaf {
		return p.res.Nodes[i].BuyCost
	}
	return p.res.Nodes[i].BuildCost
}

// jobFeesOf sums the fees of a node's jobs; false when a job that pays a fee
// has none (no fee pass, or a missing part).
func (p *planner) jobFeesOf(n PlanNode, jobAt map[string]int) (int64, bool) {
	var sum int64
	for _, id := range n.JobIDs {
		j := p.res.Jobs[jobAt[id]]
		if j.Activity == 0 {
			continue // a planetary job has no fee
		}
		if j.Fee == nil {
			return 0, false
		}
		s, ok := addChecked(sum, j.Fee.Total)
		if !ok {
			p.nodeOverflow(n, "the node's job fees")
			return 0, false
		}
		sum = s
	}
	return sum, true
}

// nodeBuildCost is the BuildCost of graph node i: nil for a leaf or a blocked
// node, and when a fee or an input's chosen cost is missing.
func (p *planner) nodeBuildCost(i int, jobAt map[string]int) *int64 {
	n := p.res.Nodes[i]
	if p.blocked[i] || n.Kind == KindLeaf {
		return nil
	}
	sum, ok := p.jobFeesOf(n, jobAt)
	if !ok {
		return nil
	}
	// One share per input node: the takes of the node summed by input, in
	// node order.
	by := map[int]int64{}
	for _, tk := range p.takes[i] {
		s, ok := addChecked(by[tk.node], tk.qty)
		if !ok {
			p.nodeOverflow(n, "the quantity the node takes of one input")
			return nil
		}
		by[tk.node] = s
	}
	inputs := make([]int, 0, len(by))
	for c := range by {
		inputs = append(inputs, c)
	}
	slices.Sort(inputs)
	for _, c := range inputs {
		chosen := p.chosenCost(c)
		dem := p.res.Nodes[c].Demand
		if chosen == nil || dem <= 0 {
			return nil
		}
		share, ok := halfUpDiv(new(big.Int).Mul(bi(*chosen), bi(by[c])), bi(dem))
		if ok {
			sum, ok = addChecked(sum, share)
		}
		if !ok {
			p.nodeOverflow(n, "building the node")
			return nil
		}
	}
	return &sum
}

// researchBuildCost is the BuildCost of research node i: its job's fee plus
// its materials at their market price (research buys them directly).
func (p *planner) researchBuildCost(i int, jobAt map[string]int) *int64 {
	n := p.res.Nodes[i]
	sum, ok := p.jobFeesOf(n, jobAt)
	if !ok {
		return nil
	}
	for _, id := range n.JobIDs {
		for _, q := range p.res.Jobs[jobAt[id]].Inputs {
			e, has := p.snap.Prices[q.TypeID]
			if !has || !hasPrice(e) {
				return nil
			}
			v, short, ok := pricedCost(e, q.Quantity)
			if ok {
				sum, ok = addChecked(sum, v)
			}
			if !ok {
				p.nodeOverflow(n, "the research node's materials")
				return nil
			}
			p.priceWarns(q.TypeID, e, short)
		}
	}
	return &sum
}

// nodeOverflow adds the blocking int64_overflow of a node cost that leaves
// int64; the value is nil and the totals are incomplete.
func (p *planner) nodeOverflow(n PlanNode, what string) {
	p.warns.addNode("int64_overflow", n.TypeID, n.Key, "", "the cost of "+what+" does not fit int64; the node has no cost value")
	p.res.Totals.Incomplete = true
}
