package tools

import (
	"fmt"
	"strings"

	"eve-cyno.dev/go/data/industry"
)

// jobCostBase is the weight of one job beside its input lines in the request cost: a job allocates its
// record, its dependency row and its schedule entry whatever it consumes.
const jobCostBase = 8

// productionEstimate is the upper bound of a plan read from the Expand graph before the plan runs:
// Jobs is the number of jobs, Cost the same jobs weighted by what each one costs to plan (jobCostBase
// plus its input lines). Planning one job allocates in proportion to its input lines, so Cost, not
// Jobs, bounds the memory of a request.
type productionEstimate struct{ Jobs, Cost int64 }

// estimateProductionJobs is an upper bound of the jobs (and their weight) industry.Plan would build for
// in, read from the Expand graph g before the plan runs. The graph holds the nodes in processing
// order (every consumer before its inputs) and a producer's inputs per run, but no quantities, so the
// demand is carried here: the target quantity, then for each built node runs = ceil(demand / units
// per run) and each input's demand grows by runs times its quantity per run. Materials are counted at
// ME 0 (the plan reduces them) and stock is ignored, so the figure is never below the plan's count. A
// node takes ceil(runs / cap) jobs, the cap being the blueprint maxProductionLimit (the split policy
// {maxProductionLimit true}) and, for a node whose blueprint is invented, the runs of one invented
// copy; a reaction node bought by a decision, and everything below a bought node, adds nothing; with
// policy buy only the target is built. With invention on, an invented node adds its invention jobs
// (the expected attempts, or the confidence count when one is asked for, split by the copy limit)
// and as many copy jobs, and their inputs add demand. Under a two-pass plan (the buy or cheapest policy, or a
// bought reaction) the cost also counts pass 1, which builds the whole chain: that, not the final job
// count, is what the memory follows.
func estimateProductionJobs(d *industry.Data, in industry.PlanInput, g *industry.Graph) productionEstimate {
	est := estimateBuild(d, in, g, false)
	if twoPass(in) {
		// Pass 1 builds every node it can (ignoring decisions and the policy), and pass 2 plans
		// again: the work is both passes, the plan is pass 2.
		est.Cost += estimateBuild(d, in, g, true).Cost
	}
	return est
}

// twoPass mirrors the engine's rule: the buy or cheapest policy, or a decision that buys or stocks a
// node with an activity, plans in two passes.
func twoPass(in industry.PlanInput) bool {
	if in.DefaultPolicy == industry.PolicyBuy || in.DefaultPolicy == industry.PolicyCheapest {
		return true
	}
	for k, dec := range in.Decisions {
		if k.Activity != 0 && (dec.Choice == industry.ChoiceBuy || dec.Choice == industry.ChoiceStock) {
			return true
		}
	}
	return false
}

// estimateBuild is one pass of the estimate; full builds every node whatever the decisions and the
// policy say (pass 1 of a two-pass plan).
func estimateBuild(d *industry.Data, in industry.PlanInput, g *industry.Graph, full bool) productionEstimate {
	const demandCap = int64(1) << 50 // far past any budget; keeps the sums from overflowing
	demand := map[int32]int64{}
	for _, t := range in.Targets {
		demand[t.TypeID] += t.Quantity
	}
	addDemand := func(typ int32, runs, n int64) {
		if next := demand[typ] + runs*n; next < demandCap && runs <= demandCap/max(n, 1) {
			demand[typ] = next
		} else {
			demand[typ] = demandCap
		}
	}
	invented := map[int32]industry.GraphNode{} // invention nodes by the T2 blueprint
	for _, n := range g.Nodes {
		if n.Kind == industry.KindInvention && n.Producer != nil {
			invented[n.TypeID] = n
		}
	}
	var dec industry.Decryptor
	dec.ProbE4 = 10_000
	for _, c := range d.Decryptors() {
		if c.Type == in.Invention.DecryptorTypeID && c.Type != 0 {
			dec = c
		}
	}
	invRuns := map[int32]int64{} // runs wanted of each invented blueprint
	var est productionEstimate
	for _, n := range g.Nodes {
		if n.Producer == nil {
			continue
		}
		if n.Kind == industry.KindInvention {
			runs := invRuns[n.TypeID]
			if runs <= 0 {
				continue
			}
			est.add(inventionJobs(d, in, dec, n, runs, addDemand))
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
		if choice, ok := in.Decisions[n.Key()]; ok && !full && choice.Choice == industry.ChoiceBuy {
			continue
		}
		isTarget := false
		for _, t := range in.Targets {
			isTarget = isTarget || t.TypeID == n.TypeID
		}
		if in.DefaultPolicy == industry.PolicyBuy && !isTarget && !full {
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
		jobs := (runs + per - 1) / per
		if inv, ok := invented[n.Producer.BlueprintID]; ok && n.Kind == industry.KindManufacturing {
			invRuns[n.Producer.BlueprintID] += runs
			if c := inv.Producer.OutQty + dec.Runs; c > 0 {
				// The engine cuts the runs into invented copies first, then each copy by the cap
				// (industry segJobs): a copy of 11 runs under a cap of 10 is two jobs.
				if c < per {
					per = c
				}
				jobs = (runs/c)*((c+per-1)/per) + (runs%c+per-1)/per
			}
		}
		est.Jobs += jobs
		est.Cost += jobs * (jobCostBase + int64(len(n.Producer.Inputs)))
		for _, q := range n.Producer.Inputs {
			addDemand(q.Type, runs, q.N)
		}
	}
	return est
}

func (e *productionEstimate) add(o productionEstimate) { e.Jobs += o.Jobs; e.Cost += o.Cost }

// inventionJobs is the invention and copy jobs of one invented blueprint wanted for runs runs, and
// adds the demand of their inputs through addDemand. The attempts are the expected count (or the
// confidence one, when asked for); a probability of zero or a confidence nobody reaches plans none.
func inventionJobs(d *industry.Data, in industry.PlanInput, dec industry.Decryptor, n industry.GraphNode, runs int64,
	addDemand func(typ int32, runs, n int64)) productionEstimate {
	pr := n.Producer
	perCopy := pr.OutQty + dec.Runs
	if perCopy < 1 {
		perCopy = 1
	}
	copies := (runs + perCopy - 1) / perCopy
	num, den := industry.InventionProbability(pr.ProbE4, in.Invention.Science1, in.Invention.Science2,
		in.Invention.Encryption, dec.ProbE4)
	if num <= 0 {
		return productionEstimate{}
	}
	attempts, ok := industry.Attempts(copies, num, den)
	if c := int64(in.Invention.ConfidenceE4); c > 0 {
		attempts, ok = industry.AttemptsForConfidence(copies, num, den, c)
	}
	if !ok || attempts <= 0 {
		return productionEstimate{}
	}
	cr, hasCopy := d.CopyRecipe(pr.BlueprintID)
	invJobs := int64(1)
	if cr.MaxRuns > 0 {
		invJobs = (attempts + cr.MaxRuns - 1) / cr.MaxRuns
	}
	// An invention job lists the inventor's inputs, the inventor itself when it has no copy activity
	// (a Tech III relic, consumed by each attempt) and the decryptor (industry inventionJobs).
	lines := int64(len(pr.Inputs))
	for _, q := range pr.Inputs {
		addDemand(q.Type, attempts, q.N)
	}
	if !hasCopy {
		lines++
		addDemand(pr.BlueprintID, attempts, 1)
	}
	if in.Invention.DecryptorTypeID != 0 {
		lines++
		addDemand(in.Invention.DecryptorTypeID, attempts, 1)
	}
	est := productionEstimate{Jobs: invJobs, Cost: invJobs * (jobCostBase + lines)}
	if hasCopy {
		est.Jobs += invJobs
		est.Cost += invJobs * (jobCostBase + int64(len(cr.Mats)))
		for _, q := range cr.Mats {
			addDemand(q.Type, attempts, q.N)
		}
	}
	return est
}

// planCost is the weight of the jobs a plan holds, the figure estimateProductionJobs bounds.
func planCost(plan *industry.PlanResult) (jobs, cost int64) {
	for _, j := range plan.Jobs {
		cost += jobCostBase + int64(len(j.Inputs))
	}
	return int64(len(plan.Jobs)), cost
}

// checkPlanJobs is the second guard, on the plan itself before it is rendered. The estimate is an
// upper bound, so a plan over the budget means the estimate is wrong; the same limits apply (a plan
// exactly at the limit passes, as for the estimate).
func checkPlanJobs(plan *industry.PlanResult) error {
	n, cost := planCost(plan)
	return overBudget(productionEstimate{Jobs: n, Cost: cost}, "planned")
}

// overBudget is the bad_request for figures over the budget, or nil: it names each limit they are
// over (the job count, the cost or both), so the answer says which one to bring down. source says
// where the figures come from: "estimated" before the plan, "planned" after it.
func overBudget(e productionEstimate, source string) error {
	var over []string
	if e.Jobs > maxProductionJobs {
		over = append(over, fmt.Sprintf("%s %d jobs, job limit %d", source, e.Jobs, maxProductionJobs))
	}
	if e.Cost > maxProductionCost {
		over = append(over, fmt.Sprintf("%s cost %d, cost limit %d", source, e.Cost, maxProductionCost))
	}
	if len(over) == 0 {
		return nil
	}
	return badRequest("too many jobs for this request; lower runs (%s).", strings.Join(over, "; "))
}
