package industry

import (
	"fmt"
	"sort"
	"strconv"
)

// maxResearchLevel is the highest research level of a blueprint.
const maxResearchLevel = 10

// researchMult is the research table multiplier of a level: 0 for level 0, the
// table entry otherwise. The caller has checked 0 <= level <= len(Levels).
func researchMult(levels []int64, level int64) int64 {
	if level == 0 {
		return 0
	}
	return levels[level-1]
}

// researchNode is the node a research request runs as, for facilityFor:
// the graph has no node for research.
func researchNode(rq ResearchRequest) GraphNode {
	return GraphNode{TypeID: rq.Blueprint, Activity: ActivityID(rq.Activity), Kind: KindResearch}
}

// researchTime is the time of the research of rr from one level to another
// with the plan's facility and skills, and the facility terms it ran with.
// TE of the blueprint does not apply to research. ok is false when the table
// gives no positive step or the seconds leave int64.
func (p *planner) researchTime(rr ResearchRecipe, from, to int64) (int64, Terms, bool) {
	key := rr.Product
	if key == 0 {
		key = rr.BlueprintID
	}
	_, fac := p.facilityFor(GraphNode{TypeID: rr.BlueprintID, Activity: ActivityID(rr.Activity), Kind: KindResearch})
	terms := p.facilityTerms(NodeKey{rr.BlueprintID, ActivityID(rr.Activity)}, key, rr.Activity, fac, 0, 0)
	levels := p.d.ResearchTable().Levels
	if len(levels) == 0 {
		return 0, terms, false
	}
	delta := researchMult(levels, to) - researchMult(levels, from)
	secs, ok := ResearchSeconds(delta, levels[0], rr.Time, terms.Time)
	return secs, terms, ok
}

// researchRef records the reference seconds of a research job (refTime):
// nothing when its node's character does not time it.
func (p *planner) researchRef(id string, rr ResearchRecipe, from, to int64) {
	key := rr.Product
	if key == 0 {
		key = rr.BlueprintID
	}
	_, fac := p.facilityFor(GraphNode{TypeID: rr.BlueprintID, Activity: ActivityID(rr.Activity), Kind: KindResearch})
	rt, ok := p.refTime(NodeKey{rr.BlueprintID, ActivityID(rr.Activity)}, key, rr.Activity, fac, 0, 0)
	levels := p.d.ResearchTable().Levels
	if !ok || len(levels) == 0 {
		return
	}
	delta := researchMult(levels, to) - researchMult(levels, from)
	r, rok := ResearchSeconds(delta, levels[0], rr.Time, rt)
	p.setRef(id, r, rok)
}

// researchProblem checks a request without the pack's recipe and returns the
// reason it is blocked, or "" when it is sound.
func (p *planner) researchProblem(rq ResearchRequest) string {
	switch {
	case rq.Activity != 3 && rq.Activity != 4:
		return fmt.Sprintf("activity %d is neither 3 (TE research) nor 4 (ME research)", rq.Activity)
	case rq.FromLevel < 0 || rq.FromLevel > maxResearchLevel || rq.ToLevel < 0 || rq.ToLevel > maxResearchLevel:
		return fmt.Sprintf("levels %d to %d are outside the range 0..%d", rq.FromLevel, rq.ToLevel, maxResearchLevel)
	case rq.FromLevel >= rq.ToLevel:
		return fmt.Sprintf("fromLevel %d is not below toLevel %d", rq.FromLevel, rq.ToLevel)
	case rq.ToLevel > int64(len(p.d.ResearchTable().Levels)):
		return fmt.Sprintf("level %d is beyond the %d-level research table of the pack",
			rq.ToLevel, len(p.d.ResearchTable().Levels))
	}
	if _, ok := p.d.ResearchRecipe(rq.Blueprint, rq.Activity); !ok {
		return fmt.Sprintf("blueprint %d has no research activity %d in the pack", rq.Blueprint, rq.Activity)
	}
	return ""
}

// planResearch plans the opt-in research jobs: one job and one node per
// (blueprint, activity), sorted by blueprint then activity. A request the
// plan cannot carry out gets a blocking research_invalid or research_overflow
// warning and no job; the rest of the plan is not affected. A research job consumes the
// materials of its recipe once (spec 6.3: research is never free); they are
// bought. Nothing waits for a research job.
func (p *planner) planResearch() {
	type planned struct {
		rq   ResearchRequest
		secs int64
		term Terms
	}
	seen := map[researchKey]bool{}
	p.researchAccepted = map[researchKey]ResearchRequest{}
	var out []planned
	for _, rq := range p.in.Research {
		k := researchKey{rq.Blueprint, rq.Activity}
		if why := p.researchProblem(rq); why != "" {
			p.warns.add("research_invalid", rq.Blueprint, "", why)
			p.res.Totals.Incomplete = true
			continue
		}
		if seen[k] {
			p.warns.add("research_invalid", rq.Blueprint, "",
				fmt.Sprintf("research activity %d of blueprint %d is requested twice; the first request stands", rq.Activity, rq.Blueprint))
			p.res.Totals.Incomplete = true
			continue
		}
		seen[k] = true
		p.researchAccepted[k] = rq
		_, fac := p.facilityFor(researchNode(rq))
		if be := p.serviceMissing(rq.Blueprint, rq.Activity, fac); be != nil {
			p.warns.add("service_missing", rq.Blueprint, "", be.detail+"; the research job is not planned")
			p.res.Totals.Incomplete = true
			continue
		}
		rr, _ := p.d.ResearchRecipe(rq.Blueprint, rq.Activity)
		secs, terms, ok := p.researchTime(rr, rq.FromLevel, rq.ToLevel)
		if len(terms.NonPositive) > 0 {
			p.warns.add("rig_factor_nonpositive", rq.Blueprint, "",
				p.nonPositiveText(rq.Blueprint, rq.Activity, terms.NonPositive)+"; the research job is not planned")
			p.res.Totals.Incomplete = true
			continue
		}
		if !ok {
			p.warns.add("research_overflow", rq.Blueprint, "",
				fmt.Sprintf("research activity %d levels %d to %d: the table gives no valid time", rq.Activity, rq.FromLevel, rq.ToLevel))
			p.res.Totals.Incomplete = true
			continue
		}
		out = append(out, planned{rq, secs, terms})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].rq, out[j].rq
		if a.Blueprint != b.Blueprint {
			return a.Blueprint < b.Blueprint
		}
		return a.Activity < b.Activity
	})
	for _, pl := range out {
		rq, mm := pl.rq, pl.term
		id := fmt.Sprintf("%d:%d:%d", rq.Blueprint, rq.Activity, p.firstOrd(rq.Blueprint, ActivityID(rq.Activity)))
		rr, _ := p.d.ResearchRecipe(rq.Blueprint, rq.Activity)
		ins := make([]PlanQty, 0, len(rr.Mats))
		for _, m := range rr.Mats {
			ins = append(ins, PlanQty{m.Type, m.N})
		}
		merged, ok := mergeQty(ins)
		if !ok {
			p.warns.add("int64_overflow", rq.Blueprint, "",
				"the materials of the research job leave int64; the job is not planned")
			p.res.Totals.Incomplete = true
			continue
		}
		job := PlanJob{
			ID: id, TypeID: rq.Blueprint, Activity: rq.Activity, BlueprintTypeID: rq.Blueprint, Runs: 1,
			Facility: p.facilityID(researchNode(rq)),
			Inputs:   merged, Outputs: []PlanQty{},
			Material: mm.MaterialBlock(), Time: mm.TimeBlock(),
			Seconds: pl.secs, Needs: []Need{},
		}
		p.termWarnings(mm, NodeKey{rq.Blueprint, ActivityID(rq.Activity)})
		// The graph has no node for research materials (the nodes are
		// decided before research is planned), so they are bought, also a
		// type the plan makes. Nothing waits on a producer.
		for _, q := range job.Inputs {
			p.buyAdd(q)
		}
		p.researchRef(id, rr, rq.FromLevel, rq.ToLevel)
		p.res.Jobs = append(p.res.Jobs, job)
		rn := PlanNode{
			Key: NodeKey{rq.Blueprint, ActivityID(rq.Activity)}, Activity: rq.Activity, TypeID: rq.Blueprint, Kind: KindResearch, Runs: 1, UnitsPerRun: 1, JobIDs: []string{id},
			Research: &PlanResearchInfo{Activity: rq.Activity, FromLevel: rq.FromLevel, ToLevel: rq.ToLevel},
		}
		p.identify(&rn)
		p.res.Nodes = append(p.res.Nodes, rn)
	}
	if len(out) > 0 {
		p.researchRules(true)
		p.materialsRule()
	}
}

// materialsRule records that research and copy materials are charged once per
// job. No source says whether a research job of several levels costs more.
func (p *planner) materialsRule() {
	p.rules["research_materials"] = "research and copy materials are charged x1 per job, whatever the levels or the runs; " +
		"UNVERIFIED: no source says whether research materials scale per level (open question)"
}

// researchRules records the unverified research rules of the plan: the level
// table with its source, and the research SCC surcharge of jobs that are paid.
func (p *planner) researchRules(jobs bool) {
	rt := p.d.ResearchTable()
	p.rules["research_table"] = "research time is base time x (table[to] - table[from]) / table[1], table " +
		fmt.Sprint(rt.Levels) + "; source: " + rt.Source
	if !jobs {
		return
	}
	if f, ok := p.d.Fee("research_scc"); ok {
		p.rules["research_scc"] = "research SCC surcharge " +
			strconv.FormatFloat(float64(f.E4)/100, 'f', -1, 64) + " % (patch " + f.Patch + "); source: " + f.Source
	} else {
		p.rules["research_scc"] = "research SCC surcharge is not in the pack; UNVERIFIED"
	}
}

// suggestResearch lists the ME research that would cut the material of the
// plan's manufacturing jobs, per blueprint, from the owned original's ME (or
// the plan's ME) to the top of the research table. Nothing is applied. Invented blueprints are left out
// (their ME comes from invention), as are blueprints that a research request
// already names and blueprints without an ME research recipe.
func (p *planner) suggestResearch() {
	levels := p.d.ResearchTable().Levels
	top := int64(len(levels))
	if top > maxResearchLevel {
		top = maxResearchLevel
	}
	asked := map[int32]bool{}
	for _, rq := range p.in.Research {
		if rq.Activity == 4 {
			asked[rq.Blueprint] = true
		}
	}
	done := map[int32]bool{}
	jobAt := map[string][]int{} // job id -> indexes into p.res.Jobs, built once
	for ji, j := range p.res.Jobs {
		jobAt[j.ID] = append(jobAt[j.ID], ji)
	}
	for i, gn := range p.g.Nodes {
		pn := p.res.Nodes[i]
		if gn.Kind != KindManufacturing || len(pn.JobIDs) == 0 || gn.Producer.Activity != 1 {
			continue
		}
		bp := gn.Producer.BlueprintID
		from, src := p.in.ME, "assumed"
		if o := p.owned[bp]; o != nil {
			if o.bpo == nil {
				continue // copies only: a copy cannot be researched
			}
			from, _ = p.levels(bp, o.bpo.ME, o.bpo.TE)
			src = "owned"
		}
		if _, invented := p.invByBP[bp]; invented || asked[bp] || done[bp] || from >= top {
			continue
		}
		rr, ok := p.d.ResearchRecipe(bp, 4)
		if !ok {
			continue
		}
		saved := p.materialSaved(i, top, jobAt)
		if len(saved) == 0 {
			continue
		}
		secs, terms, ok := p.researchTime(rr, from, top)
		if !ok || len(terms.NonPositive) > 0 || secs <= 0 {
			continue // no valid research time (rig factor at or below zero): nothing to suggest
		}
		done[bp] = true
		p.res.Suggestions = append(p.res.Suggestions, PlanSuggestion{
			Kind: "me_research", BlueprintTypeID: bp, Activity: 4, Source: src,
			FromLevel: from, ToLevel: top, Seconds: secs, MaterialSaved: saved,
		})
	}
	sort.Slice(p.res.Suggestions, func(i, j int) bool {
		return p.res.Suggestions[i].BlueprintTypeID < p.res.Suggestions[j].BlueprintTypeID
	})
	if len(p.res.Suggestions) > 0 {
		p.researchRules(false)
	}
}

// materialSaved is the material the jobs of graph node i would save at ME
// level, by type, over what they use now. Types with no saving are left out.
// jobAt maps a job id to its indexes in p.res.Jobs, so no node scans all jobs.
func (p *planner) materialSaved(i int, level int64, jobAt map[string][]int) []PlanQty {
	gn := p.g.Nodes[i]
	_, fac := p.facilityFor(gn)
	terms := p.facilityTerms(gn.Key(), gn.TypeID, 1, fac, level, p.in.TE)
	if len(terms.NonPositive) > 0 {
		return nil // the node is blocked (rig_factor_nonpositive) and has no job
	}
	mm := terms.Material
	cur := map[int32]int64{}
	var better []PlanQty
	for _, id := range p.res.Nodes[i].JobIDs {
		for _, ji := range jobAt[id] {
			j := p.res.Jobs[ji]
			for _, q := range j.Inputs {
				s, ok := addChecked(cur[q.TypeID], q.Quantity)
				if !ok {
					return nil // no saving is stated for a sum past int64
				}
				cur[q.TypeID] = s
			}
			for _, q := range gn.Producer.Inputs {
				if rq, ok := RequiredMaterialChecked(j.Runs, q.N, mm); ok {
					better = append(better, PlanQty{q.Type, rq})
				}
			}
		}
	}
	merged, ok := mergeQty(better)
	if !ok {
		return nil
	}
	var out []PlanQty
	for _, b := range merged {
		if d := cur[b.TypeID] - b.Quantity; d > 0 {
			out = append(out, PlanQty{b.TypeID, d})
		}
	}
	return out
}
