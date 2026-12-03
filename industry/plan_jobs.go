package industry

import (
	"fmt"
	"sort"
)

// produce plans a manufacturing or reaction node: facility terms, run split
// and one PlanJob per cut.
func (p *planner) produce(gn GraphNode, pn *PlanNode, dem int64) error {
	in := p.in
	pr := gn.Producer
	runsTotal := ceilDiv64(dem, pr.OutQty)
	act, fac := int8(1), in.Manufacturing
	me, te := in.ME, in.TE
	if gn.Kind == KindReaction {
		act, fac, me, te = 11, in.Reactions, 0, 0
	}
	invIdx, invented := -1, false
	if gn.Kind == KindManufacturing {
		if k, ok := p.invByBP[pr.BlueprintID]; ok {
			invIdx, invented = k, true
			me, te = p.inventedMETE()
		}
	}
	terms := p.d.FacilityTerms(gn.TypeID, act, fac, me, te, in.Skills)
	for _, w := range terms.Warnings {
		p.warns.add(w, gn.TypeID, "", "from the facility terms")
	}
	if len(fac.RigTypeIDs) > 0 && len(terms.RigTypeIDs) == 0 {
		p.warns.add("no_rig", gn.TypeID, "", "no installed rig applies to this product")
	}
	cap, err := p.runCap(gn, runsTotal, terms)
	if err != nil {
		return err
	}
	mm := terms.Material
	pn.Runs, pn.UnitsPerRun = runsTotal, pr.OutQty
	pn.Produced = runsTotal * pr.OutQty
	pn.Surplus = pn.Produced - dem
	me64, te64 := me, te
	pn.ME, pn.TE = &me64, &te64
	left := runsTotal
	for ord := int64(1); left > 0; ord++ {
		jr := cap
		if left < jr {
			jr = left
		}
		left -= jr
		job := PlanJob{
			ID: fmt.Sprintf("%d:%d:%d", gn.TypeID, act, ord), TypeID: gn.TypeID, Activity: act,
			BlueprintTypeID: pr.BlueprintID, Runs: jr, ME: me, TE: te,
			Outputs: []PlanQty{{gn.TypeID, jr * pr.OutQty}},
			Modifier: PlanModifier{ME: mm.ME, StructureE4: mm.StructureE4, RigE4: mm.RigE4,
				SecurityE4: mm.SecurityE4, RigTypeIDs: append([]int32{}, terms.RigTypeIDs...)},
			Seconds: JobSeconds(jr, pr.Time, terms.Time), DependsOn: []string{},
		}
		var ins []PlanQty
		for _, q := range pr.Inputs {
			rq, ok := RequiredMaterialChecked(jr, q.N, mm)
			if !ok {
				return badf("type %d input %d quantity leaves int64", gn.TypeID, q.Type)
			}
			ins = append(ins, PlanQty{q.Type, rq})
		}
		var inv int32
		if invented {
			inv = pr.BlueprintID
		}
		if err := p.addInputs(&job, ins, inv); err != nil {
			return err
		}
		p.res.Jobs = append(p.res.Jobs, job)
		pn.JobIDs = append(pn.JobIDs, job.ID)
		if gn.Kind == KindReaction {
			p.res.Totals.ReactionRuns += jr
		} else {
			p.res.Totals.ManufacturingRuns += jr
		}
	}
	if invented {
		p.demand[invIdx] += runsTotal
	}
	return nil
}

// schematic plans a planetary schematic node: one job of all its cycles.
func (p *planner) schematic(gn GraphNode, pn *PlanNode, dem int64) error {
	pr := gn.Producer
	cycles := ceilDiv64(dem, pr.OutQty)
	pn.Runs, pn.UnitsPerRun = cycles, pr.OutQty
	pn.Produced = cycles * pr.OutQty
	pn.Surplus = pn.Produced - dem
	job := PlanJob{
		ID: fmt.Sprintf("%d:0:1", gn.TypeID), TypeID: gn.TypeID, Activity: 0,
		BlueprintTypeID: pr.BlueprintID, Runs: cycles,
		Outputs:  []PlanQty{{gn.TypeID, pn.Produced}},
		Modifier: PlanModifier{StructureE4: 10000, SecurityE4: 10000, RigTypeIDs: []int32{}},
		Seconds:  cycles * pr.Time, DependsOn: []string{},
	}
	var ins []PlanQty
	for _, q := range pr.Inputs {
		ins = append(ins, PlanQty{q.Type, cycles * q.N})
	}
	if err := p.addInputs(&job, ins, 0); err != nil {
		return err
	}
	p.res.Jobs = append(p.res.Jobs, job)
	pn.JobIDs = append(pn.JobIDs, job.ID)
	p.res.Totals.SchematicCycles += cycles
	return nil
}

// decryptor is the decryptor of the input; the zero Decryptor is "none" with
// a probability multiplier of 1 (10000). Plan has checked that it exists.
func (p *planner) decryptor() Decryptor {
	id := p.in.Invention.DecryptorTypeID
	for _, dc := range p.d.Decryptors() {
		if dc.Type == id && id != 0 {
			return dc
		}
	}
	return Decryptor{ProbE4: 10000}
}

// inventedMETE is the ME and TE of an invented copy: 2 and 4 changed by the
// decryptor.
func (p *planner) inventedMETE() (me, te int64) {
	dc := p.decryptor()
	return 2 + dc.ME, 4 + dc.TE
}

// invent plans an invention node: the attempts it takes to get the copies.
// Each success is a copy of OutQty + decryptor runs runs of the T2 blueprint.
func (p *planner) invent(gn GraphNode, pn *PlanNode, dem int64) error {
	in := p.in
	pr := gn.Producer
	dc := p.decryptor()
	if _, defaulted, _ := p.d.PickInventor(gn.TypeID, in.Invention.Products); defaulted {
		p.warns.add("product_pick_default", gn.TypeID, "",
			"several Tech I blueprints invent this blueprint and none was picked; the lowest blueprint id is used")
	}
	runsPerCopy := pr.OutQty + dc.Runs
	copies := ceilDiv64(dem, runsPerCopy)
	num, den := InventionProbability(pr.ProbE4, in.Invention.Science1, in.Invention.Science2,
		in.Invention.Encryption, dc.ProbE4)
	rule := "expected"
	if in.Invention.ConfidenceE4 > 0 {
		rule = "confidence"
	}
	var attempts int64
	if num > 0 {
		var ok bool
		if rule == "confidence" {
			attempts, ok = AttemptsForConfidence(copies, num, den, int64(in.Invention.ConfidenceE4))
		} else {
			attempts, ok = Attempts(copies, num, den)
		}
		if !ok && copies > 0 {
			return badf("type %d invention attempts are out of range", gn.TypeID)
		}
	} else {
		p.warns.add("invention_probability_zero", gn.TypeID, "", "success probability is zero; attempts left at 0")
	}
	if rule == "confidence" {
		p.rules["invention_attempts"] = "invention attempts are the least n with P(at least copies successes) >= the confidence"
	} else {
		p.rules["invention_attempts"] = "invention attempts are ceil(copies/P) rounded once"
	}
	terms := p.d.FacilityTerms(gn.TypeID, 8, in.Manufacturing, 0, 0, in.Skills)
	for _, w := range terms.Warnings {
		p.warns.add(w, gn.TypeID, "", "from the facility terms")
	}
	produced, ok := mulChecked(copies, runsPerCopy)
	if !ok {
		return badf("type %d invented runs leave int64", gn.TypeID)
	}
	pn.Runs, pn.UnitsPerRun = attempts, runsPerCopy
	pn.Produced = produced
	pn.Surplus = pn.Produced - dem
	pn.Invention = &PlanInventionInfo{ProbNum: num, ProbDen: den, Copies: copies, Attempts: attempts}
	job := PlanJob{
		ID: fmt.Sprintf("%d:8:1", gn.TypeID), TypeID: gn.TypeID, Activity: 8,
		BlueprintTypeID: pr.BlueprintID, Runs: attempts,
		Outputs: []PlanQty{{gn.TypeID, pn.Produced}},
		Modifier: PlanModifier{StructureE4: terms.Time.StructureE4, RigE4: terms.Time.RigE4,
			SecurityE4: terms.Time.SecurityE4, RigTypeIDs: append([]int32{}, terms.RigTypeIDs...)},
		Seconds: JobSeconds(attempts, pr.Time, terms.Time), DependsOn: []string{},
		AttemptsRule: rule, ConfidenceE4: in.Invention.ConfidenceE4,
	}
	ins := []PlanQty{{pr.BlueprintID, attempts}}
	for _, q := range pr.Inputs {
		n, ok := mulChecked(attempts, q.N)
		if !ok {
			return badf("type %d invention input %d quantity leaves int64", gn.TypeID, q.Type)
		}
		ins = append(ins, PlanQty{q.Type, n})
	}
	if in.Invention.DecryptorTypeID != 0 {
		ins = append(ins, PlanQty{in.Invention.DecryptorTypeID, attempts})
	}
	if err := p.addInputs(&job, ins, 0); err != nil {
		return err
	}
	p.res.Jobs = append(p.res.Jobs, job)
	pn.JobIDs = append(pn.JobIDs, job.ID)
	p.res.Totals.InventionAttempts += attempts
	return nil
}

// linkJobs fills DependsOn of every job from the jobs of its input nodes.
func (p *planner) linkJobs() {
	for _, r := range p.deps {
		set := map[string]bool{}
		for _, t := range r.inputs {
			if k, ok := p.byType[t]; ok {
				for _, id := range p.nodeJobs[k] {
					set[id] = true
				}
			}
		}
		if r.inv != 0 {
			for _, id := range p.nodeJobs[p.invByBP[r.inv]] {
				set[id] = true
			}
		}
		deps := make([]string, 0, len(set))
		for id := range set {
			deps = append(deps, id)
		}
		sort.Strings(deps)
		p.res.Jobs[r.job].DependsOn = deps
	}
}
