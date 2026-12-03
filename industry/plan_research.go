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

// researchTime is the time of the research of rr from one level to another
// with the plan's facility and skills, and the facility terms it ran with.
// TE of the blueprint does not apply to research. ok is false when the table
// gives no positive step or the seconds leave int64.
func (p *planner) researchTime(rr ResearchRecipe, from, to int64) (int64, Terms, bool) {
	key := rr.Product
	if key == 0 {
		key = rr.BlueprintID
	}
	terms := p.d.FacilityTerms(key, rr.Activity, p.in.Manufacturing, 0, 0, p.in.Skills)
	levels := p.d.ResearchTable().Levels
	if len(levels) == 0 {
		return 0, terms, false
	}
	delta := researchMult(levels, to) - researchMult(levels, from)
	secs, ok := ResearchSeconds(delta, levels[0], rr.Time, terms.Time)
	return secs, terms, ok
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
	var out []planned
	for _, rq := range p.in.Research {
		k := researchKey{rq.Blueprint, rq.Activity}
		if why := p.researchProblem(rq); why != "" {
			p.warns.addBlocking("research_invalid", rq.Blueprint, "", why)
			continue
		}
		if seen[k] {
			p.warns.addBlocking("research_invalid", rq.Blueprint, "",
				fmt.Sprintf("research activity %d of blueprint %d is requested twice; the first request stands", rq.Activity, rq.Blueprint))
			continue
		}
		seen[k] = true
		rr, _ := p.d.ResearchRecipe(rq.Blueprint, rq.Activity)
		secs, terms, ok := p.researchTime(rr, rq.FromLevel, rq.ToLevel)
		if !ok {
			p.warns.addBlocking("research_overflow", rq.Blueprint, "",
				fmt.Sprintf("research activity %d levels %d to %d: the table gives no valid time", rq.Activity, rq.FromLevel, rq.ToLevel))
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
		id := fmt.Sprintf("%d:%d:1", rq.Blueprint, rq.Activity)
		rr, _ := p.d.ResearchRecipe(rq.Blueprint, rq.Activity)
		ins := make([]PlanQty, 0, len(rr.Mats))
		for _, m := range rr.Mats {
			ins = append(ins, PlanQty{m.Type, m.N})
		}
		job := PlanJob{
			ID: id, TypeID: rq.Blueprint, Activity: rq.Activity, BlueprintTypeID: rq.Blueprint, Runs: 1,
			Inputs: mergeQty(ins), Outputs: []PlanQty{},
			Modifier: PlanModifier{StructureE4: mm.Time.StructureE4, RigE4: mm.Time.RigE4,
				SecurityE4: mm.Time.SecurityE4, RigTypeIDs: append([]int32{}, mm.RigTypeIDs...)},
			Seconds: pl.secs, DependsOn: []string{},
		}
		for _, w := range mm.Warnings {
			p.warns.add(w, rq.Blueprint, "", "from the facility terms")
		}
		p.buyJobMaterials(job.Inputs)
		p.res.Jobs = append(p.res.Jobs, job)
		p.res.Nodes = append(p.res.Nodes, PlanNode{
			TypeID: rq.Blueprint, Kind: KindResearch, Runs: 1, UnitsPerRun: 1, JobIDs: []string{id},
			Research: &PlanResearchInfo{Activity: rq.Activity, FromLevel: rq.FromLevel, ToLevel: rq.ToLevel},
		})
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

// buyJobMaterials adds the materials of a research or copy job to the buy
// list. The graph has no node for them (Expand follows manufacturing,
// reaction and invention inputs), and the nodes are decided before these jobs
// are planned, so a type the plan also makes is bought for the job all the
// same. Nothing waits on a producer: the plan did not size one for them. A
// market-only type is flagged and warned like a leaf. A quantity that leaves
// int64 gives a blocking int64_overflow warning and is not added.
func (p *planner) buyJobMaterials(ins []PlanQty) {
	for _, q := range ins {
		found := false
		for i := range p.res.BuyList {
			if p.res.BuyList[i].TypeID != q.TypeID {
				continue
			}
			found = true
			sum, ok := addChecked(p.res.BuyList[i].Quantity, q.Quantity)
			if !ok {
				p.warns.addBlocking("int64_overflow", q.TypeID, "",
					"the research or copy materials leave int64; they are not added to the buy list")
				break
			}
			p.res.BuyList[i].Quantity = sum
			break
		}
		if found {
			continue
		}
		mo := p.d.IsMarketOnly(q.TypeID)
		p.res.BuyList = append(p.res.BuyList, BuyItem{TypeID: q.TypeID, Quantity: q.Quantity, MarketOnly: mo})
		if mo {
			p.warns.add("market_only", q.TypeID, "", "no SDE source; buy on the market")
		}
	}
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
// plan's manufacturing jobs, per blueprint, from the plan's ME to the top of
// the research table. Nothing is applied. Invented blueprints are left out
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
	for i, gn := range p.g.Nodes {
		pn := p.res.Nodes[i]
		if gn.Kind != KindManufacturing || len(pn.JobIDs) == 0 || gn.Producer.Activity != 1 {
			continue
		}
		bp := gn.Producer.BlueprintID
		if _, invented := p.invByBP[bp]; invented || asked[bp] || done[bp] || p.in.ME >= top {
			continue
		}
		rr, ok := p.d.ResearchRecipe(bp, 4)
		if !ok {
			continue
		}
		saved := p.materialSaved(i, top)
		if len(saved) == 0 {
			continue
		}
		secs, _, ok := p.researchTime(rr, p.in.ME, top)
		if !ok {
			continue
		}
		done[bp] = true
		p.res.Suggestions = append(p.res.Suggestions, PlanSuggestion{
			Kind: "me_research", BlueprintTypeID: bp, Activity: 4, Source: "assumed",
			FromLevel: p.in.ME, ToLevel: top, Seconds: secs, MaterialSaved: saved,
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
func (p *planner) materialSaved(i int, level int64) []PlanQty {
	gn := p.g.Nodes[i]
	mm := p.d.FacilityTerms(gn.TypeID, 1, p.in.Manufacturing, level, p.in.TE, p.in.Skills).Material
	cur := map[int32]int64{}
	var better []PlanQty
	for _, id := range p.res.Nodes[i].JobIDs {
		for _, j := range p.res.Jobs {
			if j.ID != id {
				continue
			}
			for _, q := range j.Inputs {
				cur[q.TypeID] += q.Quantity
			}
			for _, q := range gn.Producer.Inputs {
				if rq, ok := RequiredMaterialChecked(j.Runs, q.N, mm); ok {
					better = append(better, PlanQty{q.Type, rq})
				}
			}
		}
	}
	var out []PlanQty
	for _, b := range mergeQty(better) {
		if d := cur[b.TypeID] - b.Quantity; d > 0 {
			out = append(out, PlanQty{b.TypeID, d})
		}
	}
	return out
}
