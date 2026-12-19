package industry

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
//
// The cheapest policy, and any plan that buys a node it could build, plans in
// two passes (ruling 8). Pass 1 builds every node it can (PI follows the PI
// setting, a market-only type stays bought) and prices the plan bottom-up:
// each node's buildCost and buyCost on the pass-1 demand. A cheapest node buys
// when its buyCost is strictly below its buildCost (cheapestBuy): a tie
// builds, a node with no buyCost builds and one with only a buyCost buys. A
// consumer's buildCost takes each input at the cost that input chose, so the
// inputs are decided before their consumers.
//
// Only a node's own missing value is a fallback (price_missing): a missing
// price of the node, or a missing fee of its jobs or price of an input it
// buys. A node whose buildCost is nil for a cause below it (an input blocked,
// or built without a buildCost) builds without a fallback, so pass 2 reports
// the real cause, as the build policy does. A node blocked in pass 1, or with
// nothing to buy or build, has nothing to compare and no fallback either.
//
// Pass 2 plans again with every decision fixed: the explicit decisions, the
// policy and the pass-1 choices. Its values are the ones reported. A node
// bought in pass 2 is a leaf; its buildCost is its pass-1 buildCost a unit
// times its pass-2 need, rounded half up once. When the pass-2 values would
// flip a pass-1 choice the plan keeps the choice (there is no third pass) and
// warns cheapest_unstable.
type decider struct {
	decisions map[NodeKey]NodeDecision
	policy    Policy
	targets   map[int32]bool
	// pass is 0 for a plan of one pass, else 1 or 2.
	pass int
	// fixed is the pass-1 choice of every manufacturing or reaction node the
	// cheapest policy decided; prior its pass-1 buildCost and need.
	fixed map[NodeKey]pick
	prior map[NodeKey]priorCost
}

// pick is a pass-1 cheapest choice; fallback is set when one of the two
// values was missing, so the plan may not be the cheapest one.
type pick struct {
	buy, fallback bool
}

type priorCost struct {
	build *int64
	left  int64
}

func newDecider(in PlanInput, targets []Target) *decider {
	t := make(map[int32]bool, len(targets))
	for _, x := range targets {
		t[x.TypeID] = true
	}
	return &decider{decisions: in.Decisions, policy: in.DefaultPolicy, targets: t,
		fixed: map[NodeKey]pick{}, prior: map[NodeKey]priorCost{}}
}

// twoPass reports whether the plan can buy a node it could build: the buy or
// cheapest policy, or a decision that buys or stocks a node.
func (c *decider) twoPass() bool {
	if c.policy == PolicyBuy || c.policy == PolicyCheapest {
		return true
	}
	for k, dec := range c.decisions {
		if k.Activity != 0 && (dec.Choice == ChoiceBuy || dec.Choice == ChoiceStock) {
			return true
		}
	}
	return false
}

// resolve decides the manufacturing or reaction node with this key. Under the
// cheapest policy pass 1 builds it (Fallback set) and pass 2 takes the pass-1
// choice; a node pass 1 did not decide builds, with Fallback set.
func (c *decider) resolve(k NodeKey) resolution {
	dec, has := c.decisions[k]
	r := resolveChoice(dec, has, c.policy, c.targets[k.Type])
	if r.Fallback && c.pass == 2 {
		if f, ok := c.fixed[k]; ok {
			if f.buy {
				return resolution{Choice: ChoiceBuy, Fallback: f.fallback}
			}
			return resolution{Choice: ChoiceBuild, Fallback: f.fallback}
		}
	}
	return r
}

// cheapestBuy is the cheapest rule: buy only when buying is strictly cheaper
// than building; a tie builds. With no buyCost the node builds, with only a
// buyCost it buys.
func cheapestBuy(build, buy *int64) bool {
	return buy != nil && (build == nil || *buy < *build)
}

// pass1Buys reports whether pass 1 counts manufacturing or reaction node n as
// bought in its consumers' buildCost: a node its decision or the policy buys,
// or a cheapest node the rule buys. under is set when n's buildCost is nil for
// a cause below it; such a node builds.
func (c *decider) pass1Buys(n PlanNode, under bool) bool {
	r := c.resolve(n.Key)
	if !r.Fallback {
		return r.Choice != ChoiceBuild
	}
	return !under && cheapestBuy(n.BuildCost, n.BuyCost)
}

// fix records the pass-1 choices and costs that pass 2 reads.
func (c *decider) fix(p1 *planner) {
	for i, gn := range p1.g.Nodes {
		if gn.Kind != KindManufacturing && gn.Kind != KindReaction {
			continue
		}
		n := p1.res.Nodes[i]
		k := gn.Key()
		c.prior[k] = priorCost{build: n.BuildCost, left: p1.left[i]}
		if !c.resolve(k).Fallback {
			continue
		}
		if p1.blocked[i] || p1.under[i] || p1.left[i] <= 0 {
			c.fixed[k] = pick{}
			continue
		}
		c.fixed[k] = pick{buy: cheapestBuy(n.BuildCost, n.BuyCost), fallback: n.BuildCost == nil || n.BuyCost == nil}
	}
}

// leaf reports whether the node is bought (or stocked) instead of built. Pass
// 1 builds every node.
func (c *decider) leaf(k NodeKey) bool {
	if c.pass == 1 {
		return false
	}
	return c.resolve(k).Choice != ChoiceBuild
}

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
// cheapest policy decided without both values to compare (built for lack of a
// price, or bought for lack of a build cost). The warning is blocking: the
// plan may not be the cheapest one. A node pass 2 buys is a leaf that names
// its producer in Rebuild. A node whose decision is stock is a leaf:
// decideNodes nets it against the stock and buys the rest.
func (c *decider) notes(p *planner) {
	for _, gn := range p.g.Nodes {
		k := gn.Key()
		switch {
		case gn.Kind == KindManufacturing || gn.Kind == KindReaction:
		case gn.Kind == KindLeaf && gn.Rebuild != nil && gn.Rebuild.Activity != 0:
			k = *gn.Rebuild
		default:
			continue
		}
		r := c.resolve(k)
		if !r.Fallback {
			continue
		}
		detail := "cheapest has no price to compare; the node is built"
		if r.Choice != ChoiceBuild {
			detail = "cheapest has no build cost to compare (a price or fee is missing); the node is bought"
		}
		p.warns.addNode("price_missing", gn.TypeID, k, "", detail)
		p.res.Totals.Incomplete = true
	}
}

// decideNodes walks the graph in order and decides each node: the demand of a
// leaf is bought, the others get their jobs from the passes in plan_jobs.go.
// A node the input makes impossible (ruling 1) is blocked instead of failing
// the plan: it keeps its demand but has no jobs, pushes no demand and adds
// nothing to the totals, and it gets one blocking warning. A placement block
// (the place is wrong, the step is possible: reaction_highsec,
// supercap_requires_sotiyo, capital_requires_35881,
// facility_activity_unsupported, service_missing) is the exception: the node
// has no job, but its inputs keep the demand produce counted for them with
// the terms of the place that cannot build it (F1-E, engine 2.6.0). The nodes before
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
		p.identify(&pn)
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
			if be.keepInputs {
				p.undo = p.undo[:0] // the inputs keep their demand
			} else {
				p.rollbackDemand()
			}
			p.takes[i], p.blocked[i] = nil, true
			pn = PlanNode{Key: gn.Key(), Activity: int8(gn.Activity), TypeID: gn.TypeID, Kind: gn.Kind, Depth: gn.Depth, Demand: dem,
				JobIDs: []string{}, MarketOnly: gn.MarketOnly, RebuildKey: gn.Rebuild, Stock: pn.Stock, WIP: pn.WIP}
			p.identify(&pn)
			p.warns.addNode(be.code, gn.TypeID, gn.Key(), "", be.detail)
			p.res.Totals.Incomplete = true
		}
		p.nodeJobs[i] = pn.JobIDs
		p.res.Nodes = append(p.res.Nodes, pn)
	}
	p.cur = -1
}

// identify fills the name, group and category of a node from the pack's type
// row (the source of Search), and its C8 stage from its kind, depth, group
// and category under the plan-global PI policy (stageOf).
func (p *planner) identify(pn *PlanNode) {
	if t, ok := p.d.Type(pn.TypeID); ok {
		pn.Name, pn.GroupID, pn.CategoryID = t.Name, t.Group, t.Category
	}
	pn.Stage = stageOf(pn, p.in.PI)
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
		// A split (NodeDecision.BuyQuantity) buys part of what is left and
		// produces the rest.
		// The buy lands only when the production succeeds: a blocked node
		// keeps nothing (decideNodes does not restore the buy list).
		b := min(p.splitQty(gn), left)
		if be := p.produce(gn, pn, left-b); be != nil {
			return be
		}
		if b > 0 {
			p.buyAdd(PlanQty{gn.TypeID, b})
			pn.Bought = b
		}
		return nil
	case KindSchematic:
		return p.schematic(gn, pn, left)
	case KindInvention:
		return p.invent(gn, pn, left)
	case KindCopy:
		return p.copyRuns(gn, pn, left)
	}
	return nil
}

// splitQty is the NodeDecision.BuyQuantity a node applies: 0 for no split, and
// 0 for a node that is bought whole. In pass 1 every node builds, so a node
// its decision or the policy buys (not a cheapest candidate) ignores the
// split there too: no reported cost of a bought node reads the split.
func (p *planner) splitQty(gn GraphNode) int64 {
	k := gn.Key()
	b := p.in.Decisions[k].BuyQuantity
	if b <= 0 || (p.dc != nil && p.dc.pass == 1 && p.dc.resolve(k).Choice != ChoiceBuild) {
		return 0
	}
	return b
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
// fixed, when positive, is a frozen cap (PlanFrozen.RunCaps) that replaces
// the derived one; the job limit still applies to it.
func (p *planner) runCap(gn GraphNode, runsTotal, nodeRuns int64, terms Terms, copyCap, fixed int64) (int64, *blockErr) {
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
		} else if !p.dry {
			p.warns.addNode("thirty_day_unbounded", gn.TypeID, gn.Key(), "", "zero time per run; no thirty-day cap applied")
		}
	}
	if pol.MaxProductionLimit && pr.MaxRuns > 0 && pr.MaxRuns < cap {
		cap = pr.MaxRuns
	}
	p.rules["time_rounding"] = "job seconds round " + RuleTimeRounding
	if fixed > 0 {
		cap = fixed
	}
	if cap < 1 {
		cap = 1
	}
	if n := ceilDiv64(runsTotal, cap); n > maxJobsPerNode {
		return 0, block("job_limit", "the node would need %d jobs, over the limit of %d; the node has no job",
			n, int64(maxJobsPerNode))
	}
	return cap, nil
}
