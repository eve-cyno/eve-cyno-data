package industry

// Decision sources, in the order they are tried.
const (
	sourcePin      = "pin"
	sourceDecision = "decision"
	sourcePolicy   = "policy"
)

// resolution is how one node was decided. Fallback is set when the default
// policy was cheapest and the engine had no price to compare, so it built.
type resolution struct {
	Choice   Choice
	Source   string
	Fallback bool
}

// resolveChoice decides a node: the user's pin first, then the node's
// decision, then the default policy. A decision with no choice (a PI-only
// override, or an empty pin) names nothing and falls through. A target is
// built under the default policy, whatever it says.
func resolveChoice(dec NodeDecision, has bool, policy Policy, target bool) resolution {
	if has && dec.Pinned && dec.Choice != "" {
		return resolution{Choice: dec.Choice, Source: sourcePin}
	}
	if has && dec.Choice != "" {
		return resolution{Choice: dec.Choice, Source: sourceDecision}
	}
	if target {
		return resolution{Choice: ChoiceBuild, Source: sourcePolicy}
	}
	switch policy {
	case PolicyBuy:
		return resolution{Choice: ChoiceBuy, Source: sourcePolicy}
	case PolicyCheapest:
		return resolution{Choice: ChoiceBuild, Source: sourcePolicy, Fallback: true}
	}
	return resolution{Choice: ChoiceBuild, Source: sourcePolicy}
}

// decider holds the decisions of a plan.
type decider struct {
	decisions map[NodeKey]NodeDecision
	policy    Policy
	targets   map[int32]bool
}

func newDecider(in PlanInput, targets []Target) *decider {
	t := make(map[int32]bool, len(targets))
	for _, x := range targets {
		t[x.TypeID] = true
	}
	return &decider{decisions: in.Decisions, policy: in.DefaultPolicy, targets: t}
}

// resolve decides the manufacturing or reaction node with this key.
func (c *decider) resolve(k NodeKey) resolution {
	dec, has := c.decisions[k]
	return resolveChoice(dec, has, c.policy, c.targets[k.Type])
}

// leaf reports whether the node is bought (or stocked) instead of built.
func (c *decider) leaf(k NodeKey) bool { return c.resolve(k).Choice != ChoiceBuild }

// piPolicy is the planetary policy the decision of one product sets, empty
// for none: the PI field wins, then a choice (build plans it, buy and stock
// buy it).
func piPolicy(dec NodeDecision) PIPolicy {
	if dec.PI != "" {
		return dec.PI
	}
	switch dec.Choice {
	case ChoiceBuild:
		return PIPlanned
	case ChoiceBuy, ChoiceStock:
		return PIBought
	}
	return ""
}

// notes adds the warnings of the decisions: price_missing for a node the
// cheapest policy built for lack of a price, stock_not_modeled for a node
// whose decision is stock.
func (c *decider) notes(p *planner) {
	for _, gn := range p.g.Nodes {
		if gn.Kind == KindManufacturing || gn.Kind == KindReaction {
			if c.resolve(gn.Key()).Fallback {
				p.warns.add("price_missing", gn.TypeID, "", "cheapest has no price to compare; the node is built")
			}
		}
	}
	for _, k := range sortedNodeKeys(c.decisions) {
		if c.decisions[k].Choice != ChoiceStock {
			continue
		}
		if _, ok := p.byType[k.Type]; ok {
			p.warns.add("stock_not_modeled", k.Type, "", "stock is not netted yet; the node is bought")
		}
	}
}

// decideNodes walks the graph in order and decides each node: leaves go to the
// buy list, the others get their jobs from the passes in plan_jobs.go.
func (p *planner) decideNodes() error {
	for i, gn := range p.g.Nodes {
		dem := p.demand[i]
		pn := PlanNode{TypeID: gn.TypeID, Kind: gn.Kind, Depth: gn.Depth, Demand: dem,
			JobIDs: []string{}, MarketOnly: gn.MarketOnly}
		switch gn.Kind {
		case KindLeaf:
			if dem > 0 {
				p.res.BuyList = append(p.res.BuyList, BuyItem{gn.TypeID, dem, gn.MarketOnly})
				if gn.MarketOnly {
					p.warns.add("market_only", gn.TypeID, "", "no SDE source; buy on the market")
				}
			}
		case KindManufacturing, KindReaction:
			if err := p.produce(gn, &pn, dem); err != nil {
				return err
			}
		case KindSchematic:
			if err := p.schematic(gn, &pn, dem); err != nil {
				return err
			}
		case KindInvention:
			if err := p.invent(gn, &pn, dem); err != nil {
				return err
			}
		case KindCopy:
			if err := p.copyRuns(gn, &pn, dem); err != nil {
				return err
			}
		}
		p.nodeJobs[i] = pn.JobIDs
		p.res.Nodes = append(p.res.Nodes, pn)
	}
	return nil
}

// runCap is the most runs one job of a node may carry.
func (p *planner) runCap(gn GraphNode, runsTotal int64, terms Terms) (int64, error) {
	pr := gn.Producer
	cap := runsTotal
	if cap < 1 {
		cap = 1
	}
	if p.in.Split.MaxProductionLimit && pr.MaxRuns > 0 && pr.MaxRuns < cap {
		cap = pr.MaxRuns
	}
	if p.in.Split.ThirtyDays {
		p.rules["thirty_day"] = "thirty-day run cap reads " + RuleThirtyDay
		if pr.Time > 0 && JobSeconds(1, pr.Time, terms.Time) > 0 {
			if tc, ok := ThirtyDayCap(pr.Time, terms.Time); ok && tc < cap {
				cap = tc
			}
		} else {
			p.warns.add("thirty_day_unbounded", gn.TypeID, "", "zero time per run; no thirty-day cap applied")
		}
	}
	p.rules["time_rounding"] = "job seconds round " + RuleTimeRounding
	if cap < 1 {
		cap = 1
	}
	if n := ceilDiv64(runsTotal, cap); n > maxJobsPerNode {
		return 0, badf("type %d would need %d jobs, limit %d", gn.TypeID, n, maxJobsPerNode)
	}
	return cap, nil
}
