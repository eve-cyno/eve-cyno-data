package industry

import (
	"math/big"
	"slices"
)

// The node cost pass gives every node what buying it and what building it
// costs (PlanNode.BuyCost and BuildCost), in hundredths of ISK. It reports the
// two values, and pass 1 of a two-pass plan reads them to decide the cheapest
// nodes (plan_decide.go). It runs inside the cost pass, after the job fees and
// the buy list are priced, so it reads both.
//
// BuyCost is the node's net need (its demand less the stock and WIP that meet
// it) priced on the market ladder (pricedCost). It adds no warning:
// price_top_of_book and price_depth_short come from the buy list, so only a
// node the plan buys warns (as in 1.0), not a built node or a target.
//
// BuildCost is computed bottom-up (the graph puts a consumer before its
// inputs): the fees of the node's jobs, plus, for every node it pushed demand
// onto (its job inputs, and the invented and copied blueprints of a Tech II
// chain), the cost that node chose (its BuildCost when built, its BuyCost
// when bought) times the share of that node's demand this node takes:
//
//	HalfUp(chosen x take / demand)
//
// rounded once per (consumer, input) pair. In pass 1 every node is built, and
// a node chooses its BuyCost when its decision, the policy or the cheapest
// rule buys it (decider.pass1Buys). A leaf pass 2 bought instead of building
// keeps its pass-1 BuildCost a unit times its pass-2 need:
//
//	HalfUp(pass-1 BuildCost x pass-2 need / pass-1 need)
//
// A job input the graph has no node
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
	if p.dc != nil && p.dc.pass == 2 {
		for i, gn := range p.g.Nodes {
			if gn.Kind == KindLeaf && gn.Rebuild != nil && !p.blocked[i] {
				p.res.Nodes[i].BuildCost = p.leafBuildCost(i, *gn.Rebuild)
			}
		}
		p.unstable()
	}
}

// leafBuildCost is the BuildCost of leaf i, which pass 1 built under key k:
// its pass-1 BuildCost scaled from the pass-1 need to the pass-2 one, nil
// when pass 1 had none.
func (p *planner) leafBuildCost(i int, k NodeKey) *int64 {
	pc, ok := p.dc.prior[k]
	if !ok || pc.build == nil {
		return nil
	}
	left := p.left[i]
	if pc.left <= 0 {
		if left == 0 {
			v := *pc.build
			return &v
		}
		return nil
	}
	v, ok := halfUpDiv(new(big.Int).Mul(bi(*pc.build), bi(left)), bi(pc.left))
	if !ok {
		p.nodeOverflow(p.res.Nodes[i], "building the node's need")
		return nil
	}
	return &v
}

// unstable adds cheapest_unstable for every node the cheapest rule decided in
// pass 1 whose pass-2 values would choose the other way. The plan keeps the
// pass-1 choice: there is no third pass.
func (p *planner) unstable() {
	for i, gn := range p.g.Nodes {
		k := gn.Key()
		switch {
		case gn.Kind == KindManufacturing || gn.Kind == KindReaction:
		case gn.Kind == KindLeaf && gn.Rebuild != nil:
			k = *gn.Rebuild
		default:
			continue
		}
		f, ok := p.dc.fixed[k]
		n := p.res.Nodes[i]
		if !ok || f.fallback || p.blocked[i] || n.BuildCost == nil || n.BuyCost == nil {
			continue
		}
		now := cheapestBuy(n.BuildCost, n.BuyCost)
		if pc := p.dc.prior[k]; gn.Kind == KindLeaf && pc.build != nil && pc.left > 0 {
			// A bought leaf compares exactly, not on its rounded BuildCost:
			// buy2 / left2 < B1 / left1, that is buy2 x left1 < B1 x left2.
			lhs := new(big.Int).Mul(bi(*n.BuyCost), bi(pc.left))
			now = lhs.Cmp(new(big.Int).Mul(bi(*pc.build), bi(p.left[i]))) < 0
		}
		if now != f.buy {
			kept, other := "build", "buy"
			if f.buy {
				kept, other = "buy", "build"
			}
			p.warns.addNode("cheapest_unstable", gn.TypeID, k, "",
				"at the pass-2 demand cheapest would "+other+" this node; the plan keeps the pass-1 choice to "+kept)
		}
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
	v, _, ok := pricedCost(e, p.left[i])
	if !ok {
		p.nodeOverflow(*n, "buying the node's need")
		return nil
	}
	return &v
}

// chosenCost is the cost node i chose: its BuyCost when it is bought, else its
// BuildCost; nil for a blocked node.
func (p *planner) chosenCost(i int) *int64 {
	if p.blocked[i] {
		return nil
	}
	if p.bought(i) {
		return p.res.Nodes[i].BuyCost
	}
	return p.res.Nodes[i].BuildCost
}

// bought reports whether node i is bought: a leaf or, in pass 1, a node that
// would be bought.
func (p *planner) bought(i int) bool {
	n := p.res.Nodes[i]
	return n.Kind == KindLeaf || (p.dc != nil && p.dc.pass == 1 && (n.Kind == KindManufacturing || n.Kind == KindReaction) && p.dc.pass1Buys(n, p.under[i]))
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
// node, and when a fee or an input's chosen cost is missing (p.under says
// whether the cause is below the node).
func (p *planner) nodeBuildCost(i int, jobAt map[string]int) *int64 {
	n := p.res.Nodes[i]
	if p.blocked[i] || n.Kind == KindLeaf {
		return nil
	}
	sum, ok := p.jobFeesOf(n, jobAt)
	if !ok {
		return nil
	}
	if n.Bought > 0 {
		// A split node's build cost is comparable to its BuyCost: the units
		// it buys at their market price plus the build of the rest.
		e, has := p.snap.Prices[n.TypeID]
		if !has || !hasPrice(e) {
			return nil
		}
		v, _, ok := pricedCost(e, n.Bought)
		if ok {
			sum, ok = addChecked(sum, v)
		}
		if !ok {
			p.nodeOverflow(n, "the units a split node buys")
			return nil
		}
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
			// A blocked input, or one built without a BuildCost, is a cause
			// below the node; a bought input without a price is its own.
			p.under[i] = p.blocked[c] || (chosen == nil && !p.bought(c))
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
			// The materials are on the buy list, which warns their prices.
			v, _, ok := pricedCost(e, q.Quantity)
			if ok {
				sum, ok = addChecked(sum, v)
			}
			if !ok {
				p.nodeOverflow(n, "the research node's materials")
				return nil
			}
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
