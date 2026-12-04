package industry

import "math/big"

// resolution is how one node was decided. Fallback is set when the default
// policy was cheapest and the engine had no price to compare, so it built.
type resolution struct {
	Choice   Choice
	Fallback bool
}

// resolveChoice decides a node: the user's pin first, then the node's
// decision, then the default policy. A decision with no choice (an empty pin)
// names nothing and falls through. A target is built under the default
// policy, whatever it says.
func resolveChoice(dec NodeDecision, has bool, policy Policy, target bool) resolution {
	if has && dec.Choice != "" {
		// A pin and a plain decision both hold their choice: a node has one
		// decision, so the pin only marks it for the plugin.
		return resolution{Choice: dec.Choice}
	}
	if target {
		return resolution{Choice: ChoiceBuild}
	}
	switch policy {
	case PolicyBuy:
		return resolution{Choice: ChoiceBuy}
	case PolicyCheapest:
		return resolution{Choice: ChoiceBuild, Fallback: true}
	}
	return resolution{Choice: ChoiceBuild}
}

// decider holds the decisions of a plan.
type decider struct {
	d         *Data
	in        PlanInput
	prices    map[int32]PriceEntry
	decisions map[NodeKey]NodeDecision
	policy    Policy
	targets   map[int32]bool
	// priced holds the nodes the cheapest policy decided by price. A node it
	// bought becomes a leaf of the graph, so notes reads them here.
	priced map[NodeKey]bool
}

func newDecider(d *Data, in PlanInput, snap Snapshots, targets []Target) *decider {
	t := make(map[int32]bool, len(targets))
	for _, x := range targets {
		t[x.TypeID] = true
	}
	return &decider{d: d, in: in, prices: snap.Prices, decisions: in.Decisions,
		policy: in.DefaultPolicy, targets: t, priced: map[NodeKey]bool{}}
}

// resolve decides the manufacturing or reaction node with this key. Under the
// cheapest policy a node with every price it needs is decided by
// cheapestBuys; one without keeps the fallback (built, price_missing).
func (c *decider) resolve(k NodeKey) resolution {
	dec, has := c.decisions[k]
	r := resolveChoice(dec, has, c.policy, c.targets[k.Type])
	if r.Fallback {
		if buy, ok := c.cheapestBuys(k); ok {
			c.priced[k] = true
			if buy {
				return resolution{Choice: ChoiceBuy}
			}
			return resolution{Choice: ChoiceBuild}
		}
	}
	return r
}

// unitPrice is the price cheapest compares for one unit of a type: the unit
// price, or the cheapest ladder step when there is none; false when the
// snapshot has neither.
func (c *decider) unitPrice(typeID int32) (int64, bool) {
	e, ok := c.prices[typeID]
	if !ok {
		return 0, false
	}
	if e.Unit > 0 {
		return e.Unit, true
	}
	best := int64(0)
	for _, s := range e.Ladder {
		if best == 0 || s.Price < best {
			best = s.Price
		}
	}
	return best, best > 0
}

// cheapestBuys compares one run of the node's recipe with buying its output:
// buy = unit(product) x output x 100 against build = sum of N x (100 - ME) x
// unit(input), exact in big.Int (the 100 scales the ME percent). The node is
// bought only when buying is strictly cheaper; a tie builds. ME is the
// blueprint's input level (Blueprints, else the plan's ME), none for a
// reaction. The comparison leaves out job fees, structure and rig bonuses and
// an owned blueprint's snapshot levels: it is a first cut, not the plan's
// cost. ok is false when a price it needs is missing.
func (c *decider) cheapestBuys(k NodeKey) (buy, ok bool) {
	for _, pr := range c.d.Producers(k.Type) {
		if ActivityID(pr.Activity) != k.Activity {
			continue
		}
		out, ok := c.unitPrice(k.Type)
		if !ok {
			return false, false
		}
		me := int64(0)
		if pr.Kind != ProducerReaction {
			me = c.in.ME
			if b, has := c.in.Blueprints[pr.BlueprintID]; has {
				me = b.ME
			}
		}
		build := new(big.Int)
		for _, q := range pr.Inputs {
			u, ok := c.unitPrice(q.Type)
			if !ok {
				return false, false
			}
			t := new(big.Int).Mul(bi(q.N), bi(100-me))
			build.Add(build, t.Mul(t, bi(u)))
		}
		cost := new(big.Int).Mul(bi(out), bi(pr.OutQty))
		cost.Mul(cost, bi(100))
		return cost.Cmp(build) < 0, true
	}
	return false, false
}

// leaf reports whether the node is bought (or stocked) instead of built.
func (c *decider) leaf(k NodeKey) bool { return c.resolve(k).Choice != ChoiceBuild }

// piPolicy is the planetary policy the decision of one product sets, empty
// for none: build plans it, buy and stock buy it.
func piPolicy(dec NodeDecision) PIPolicy {
	switch dec.Choice {
	case ChoiceBuild:
		return PIPlanned
	case ChoiceBuy, ChoiceStock:
		return PIBought
	}
	return ""
}

// notes adds the warnings of the decisions: price_missing for a node the
// cheapest policy built for lack of a price. The warning is blocking: the plan
// may not be the cheapest one. Every node the cheapest policy decided by price,
// bought or built, gets the non-blocking cheapest_price_only: the comparison
// is a first cut (cheapestBuys). A node whose decision is stock is a leaf:
// decideNodes nets it against the stock and buys the rest.
func (c *decider) notes(p *planner) {
	for _, gn := range p.g.Nodes {
		if gn.Kind != KindManufacturing && gn.Kind != KindReaction {
			continue
		}
		if c.resolve(gn.Key()).Fallback {
			p.warns.addNode("price_missing", gn.TypeID, gn.Key(), "", "cheapest has no price to compare; the node is built")
			p.res.Totals.Incomplete = true
		}
	}
	for k := range c.priced {
		p.warns.addNode("cheapest_price_only", k.Type, k, "", "cheapest compared market prices only; it ignores job fees, structure and rig bonuses and owned ME")
	}
}

// decideNodes walks the graph in order and decides each node: the demand of a
// leaf is bought, the others get their jobs from the passes in plan_jobs.go.
// A node the input makes impossible (ruling 1) is blocked instead of failing
// the plan: it keeps its demand but has no jobs, pushes no demand and adds
// nothing to the totals, and it gets one blocking warning. The nodes before
// it are unchanged; the nodes after it see only the demand of the others.
//
// Before a node of a type is decided, its demand is netted once against the
// stock and the WIP (net, spec 10.3); the node builds or buys what is left.
// Invention and copy nodes make blueprint copies, which are not stock. A
// blocked node keeps its netting: the stock it counts is still there.
func (p *planner) decideNodes() {
	for i, gn := range p.g.Nodes {
		dem := p.demand[i]
		pn := PlanNode{Key: gn.Key(), Activity: int8(gn.Activity), TypeID: gn.TypeID, Kind: gn.Kind, Depth: gn.Depth, Demand: dem,
			JobIDs: []string{}, MarketOnly: gn.MarketOnly, RebuildKey: gn.Rebuild}
		left := dem
		if gn.Kind != KindInvention && gn.Kind != KindCopy && dem <= maxDemand {
			left = p.net(gn, &pn, dem)
		}
		jobs, deps, totals := len(p.res.Jobs), len(p.deps), p.res.Totals
		p.undo = p.undo[:0]
		p.cur, p.left[i] = i, left
		if be := p.decideNode(gn, &pn, dem, left); be != nil {
			p.res.Jobs = p.res.Jobs[:jobs]
			p.deps = p.deps[:deps]
			p.res.Totals = totals
			p.rollbackDemand()
			p.takes[i], p.blocked[i] = nil, true
			pn = PlanNode{Key: gn.Key(), Activity: int8(gn.Activity), TypeID: gn.TypeID, Kind: gn.Kind, Depth: gn.Depth, Demand: dem,
				JobIDs: []string{}, MarketOnly: gn.MarketOnly, RebuildKey: gn.Rebuild, Stock: pn.Stock, WIP: pn.WIP}
			p.warns.addNode(be.code, gn.TypeID, gn.Key(), "", be.detail)
			p.res.Totals.Incomplete = true
		}
		p.nodeJobs[i] = pn.JobIDs
		p.res.Nodes = append(p.res.Nodes, pn)
	}
	p.cur = -1
}

// decideNode decides one node, or says why it is blocked: dem is its demand,
// left what the stock and WIP leave of it. A node the graph cut out of a
// recipe cycle is blocked first, then a demand past maxDemand (a leaf too: it
// is not bought).
func (p *planner) decideNode(gn GraphNode, pn *PlanNode, dem, left int64) *blockErr {
	if gn.cycle {
		return block("recipe_cycle", "the recipe of this type needs the type itself (an SDE recipe loop); the node has no job")
	}
	if dem > maxDemand {
		return block("demand_implausible", "the demand %d is over the plausible bound %d; the node is not built or bought",
			dem, int64(maxDemand))
	}
	switch gn.Kind {
	case KindLeaf:
		if left > 0 {
			p.buyAdd(PlanQty{gn.TypeID, left})
		}
	case KindManufacturing, KindReaction:
		return p.produce(gn, pn, left)
	case KindSchematic:
		return p.schematic(gn, pn, left)
	case KindInvention:
		return p.invent(gn, pn, left)
	case KindCopy:
		return p.copyRuns(gn, pn, left)
	}
	return nil
}

// runCap is the most runs one job of a node may carry. A node that would
// need more than maxJobsPerNode jobs is blocked with job_limit.
//
// The caps apply in this order, each only tightening the cap so far: copyCap
// (the runs of one invented copy; 0 for none), the split policy (MaxRuns, then
// Jobs), the thirty-day cap, then maxProductionLimit. The policy is the
// node's own in PlanInput.Splits when it has one, else the plan-wide Split.
//
// runsTotal is the runs of the segment the cap is for; nodeRuns is the runs of
// the whole node (0 for the segment's own), which the Jobs policy divides.
func (p *planner) runCap(gn GraphNode, runsTotal, nodeRuns int64, terms Terms, copyCap int64) (int64, *blockErr) {
	if nodeRuns <= 0 {
		nodeRuns = runsTotal
	}
	pr := gn.Producer
	pol := p.in.Split
	if s, ok := p.in.Splits[gn.Key()]; ok {
		pol = s
	}
	cap := runsTotal
	if cap < 1 {
		cap = 1
	}
	if copyCap > 0 && copyCap < cap {
		cap = copyCap
	}
	if pol.MaxRuns > 0 && pol.MaxRuns < cap {
		cap = pol.MaxRuns
	}
	if pol.Jobs > 0 {
		if jc := ceilDiv64(nodeRuns, pol.Jobs); jc < cap {
			cap = jc
		}
	}
	if pol.ThirtyDays {
		p.rules["thirty_day"] = "thirty-day run cap reads " + RuleThirtyDay
		if s, ok := JobSecondsChecked(1, pr.Time, terms.Time); pr.Time > 0 && ok && s > 0 {
			// With a positive time per run, ThirtyDayCap is !ok only when the
			// cap leaves int64, that is for a near-zero time per run: no
			// finite cap applies, and the node keeps the caps it has.
			if tc, ok := ThirtyDayCap(pr.Time, terms.Time); ok && tc < cap {
				cap = tc
			}
		} else {
			p.warns.addNode("thirty_day_unbounded", gn.TypeID, gn.Key(), "", "zero time per run; no thirty-day cap applied")
		}
	}
	if pol.MaxProductionLimit && pr.MaxRuns > 0 && pr.MaxRuns < cap {
		cap = pr.MaxRuns
	}
	p.rules["time_rounding"] = "job seconds round " + RuleTimeRounding
	if cap < 1 {
		cap = 1
	}
	if n := ceilDiv64(runsTotal, cap); n > maxJobsPerNode {
		return 0, block("job_limit", "the node would need %d jobs, over the limit of %d; the node has no job",
			n, int64(maxJobsPerNode))
	}
	return cap, nil
}
