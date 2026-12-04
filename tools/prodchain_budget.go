package tools

import "eve-cyno.dev/go/data/industry"

// estimateProductionJobs is an upper bound of the jobs industry.Plan would build for in, read from
// the Expand graph g before the plan runs. The graph holds the nodes in processing order (every
// consumer before its inputs) and a producer's inputs per run, but no quantities, so the demand is
// carried here: the target quantity, then for each built node runs = ceil(demand / units per run)
// and each input's demand grows by runs times its quantity per run. Materials are counted at ME 0
// (the plan reduces them) and stock is ignored, so the figure is never below the plan's count. A node
// takes ceil(runs / blueprint maxProductionLimit) jobs (the split policy {maxProductionLimit true});
// a reaction node bought by a decision, and everything below a bought node, adds nothing; with
// policy buy only the target is built. Invention and copy jobs are not counted: the plan's own job
// count is checked again against twice the budget (checkPlanJobs) before anything is rendered.
func estimateProductionJobs(d *industry.Data, in industry.PlanInput, g *industry.Graph) int64 {
	const demandCap = int64(1) << 50 // far past any budget; keeps the sums from overflowing
	demand := map[int32]int64{}
	for _, t := range in.Targets {
		demand[t.TypeID] += t.Quantity
	}
	var jobs int64
	for _, n := range g.Nodes {
		if n.Producer == nil {
			continue
		}
		switch n.Kind {
		case industry.KindManufacturing, industry.KindReaction, industry.KindSchematic:
		default:
			continue
		}
		dem := demand[n.TypeID]
		if dem <= 0 {
			continue
		}
		if dec, ok := in.Decisions[n.Key()]; ok && dec.Choice == industry.ChoiceBuy {
			continue
		}
		isTarget := false
		for _, t := range in.Targets {
			isTarget = isTarget || t.TypeID == n.TypeID
		}
		if in.DefaultPolicy == industry.PolicyBuy && !isTarget {
			continue
		}
		units := n.Producer.OutQty
		if units < 1 {
			units = 1
		}
		runs := (dem + units - 1) / units
		per := runs
		if m := n.Producer.MaxRuns; in.Split.MaxProductionLimit && m > 0 && m < per {
			per = m
		}
		jobs += (runs + per - 1) / per
		for _, q := range n.Producer.Inputs {
			if next := demand[q.Type] + runs*q.N; next < demandCap && runs <= demandCap/max(q.N, 1) {
				demand[q.Type] = next
			} else {
				demand[q.Type] = demandCap
			}
		}
	}
	return jobs
}

// checkPlanJobs refuses a plan with more than twice the budget in jobs, before it is rendered: the
// estimate leaves out invention and copy jobs, so this is the second guard.
func checkPlanJobs(plan *industry.PlanResult) error {
	if n := len(plan.Jobs); n > 2*maxProductionJobs {
		return badRequest("too many jobs for this request; lower runs (the plan has %d jobs, the limit is %d).", n, maxProductionJobs)
	}
	return nil
}
