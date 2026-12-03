package industry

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
