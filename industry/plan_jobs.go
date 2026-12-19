package industry

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// ruleRigOverlap and ruleRigApplicability are the plan-level rule_unverified
// texts of the rig rules.
const (
	ruleRigOverlap       = "overlapping rigs of one kind combine as set by rigOverlap (multiply, the default, multiplies one factor per rig; sum adds the bonuses; strongest keeps the largest); the in-game rule is not confirmed"
	ruleRigApplicability = "rig applicability follows EVE Ref's reading of the SDE target filters"
)

// facilityTerms is the one place the planner asks for the terms of a job: with
// the skills of the node's character (skillsFor, D4; input.skills under
// inputSkills) and the plan's rig
// overlap setting. It records the rig rules the
// call relied on (rig_applicability when the facility holds a rig, rig_overlap
// when several rigs of one kind applied), which finish() reports once.
func (p *planner) facilityTerms(node NodeKey, typeID int32, act int8, fac Facility, me, te int64) Terms {
	sk := p.in.Skills
	if !p.inputSkills {
		sk = p.skillsFor(node)
	}
	terms := p.d.FacilityTermsOpt(typeID, act, fac, me, te, sk, TermOptions{Overlap: p.in.RigOverlap})
	if fac.StructureTypeID != 0 && len(fac.RigTypeIDs) > 0 {
		p.rules["rig_applicability"] = ruleRigApplicability
	}
	if len(terms.Overlaps) > 0 {
		p.rules["rig_overlap"] = ruleRigOverlap
	}
	return terms
}

// rigGuard blocks a node whose terms hold a rig factor at or below zero
// (Terms.NonPositive): such a factor would give no or negative material or
// time, so the node has no job.
func (p *planner) rigGuard(typeID int32, act int8, terms Terms) *blockErr {
	if len(terms.NonPositive) == 0 {
		return nil
	}
	return block("rig_factor_nonpositive", "%s", p.nonPositiveText(typeID, act, terms.NonPositive)+"; the node has no job")
}

// nonPositiveText names the node and the rigs of a rig factor at or below
// zero; a bonus x security product past int64 gets its own wording.
func (p *planner) nonPositiveText(typeID int32, act int8, nps []RigOverlapNote) string {
	what := "a rig factor at or below zero"
	for _, n := range nps {
		if n.Overflow {
			what = "a rig factor outside the range (0, int64)"
			break
		}
	}
	return fmt.Sprintf("node %d:%d: the rigs (%s) give %s under rigOverlap=%s",
		typeID, act, overlapText(nps), what, p.overlapSetting())
}

// termWarnings adds the warnings of a job's facility terms. The rig_overlap
// warning names the setting that decided the sum.
func (p *planner) termWarnings(terms Terms, node NodeKey) {
	for _, w := range terms.Warnings {
		detail := "from the facility terms"
		if w == warnRigOverlap {
			detail = fmt.Sprintf("several rigs of one kind apply; rigOverlap=%s decides how they combine (UNVERIFIED): %s",
				p.overlapSetting(), overlapText(terms.Overlaps))
		}
		p.warns.addNode(w, node.Type, node, "", detail)
	}
}

// timeSkillsUnsetWarn adds time_skills_unset (info) when the blueprint that
// manufactures the type has TimeSkills and the Levels of the node's skills
// (skillsFor) name none of them:
// the caller most likely forgot Levels, and the job time is then the
// untrained one. Any one level given, even 0, counts as set.
func (p *planner) timeSkillsUnsetWarn(typeID int32, node NodeKey) {
	ts := p.d.mfgTimeSkills(typeID)
	if len(ts) == 0 {
		return
	}
	levels := p.skillsFor(node).Levels
	ids := make([]string, len(ts))
	for i, s := range ts {
		if _, ok := levels[s.Type]; ok {
			return
		}
		ids[i] = strconv.Itoa(int(s.Type))
	}
	p.warns.addNode("time_skills_unset", typeID, node, "",
		"the blueprint's required skills with attribute 1982 ("+strings.Join(ids, ", ")+
			") have no level in skills.levels; their time term is left out")
}

// overlapSetting is the rig overlap in force: the input's, multiply when unset.
func (p *planner) overlapSetting() RigOverlap {
	if p.in.RigOverlap == "" {
		return RigOverlapMultiply
	}
	return p.in.RigOverlap
}

// overlapText lists the overlapping rigs per kind: "material: 5001,5002; time: 5001,5003".
func overlapText(ovs []RigOverlapNote) string {
	parts := make([]string, 0, len(ovs))
	for _, o := range ovs {
		ids := make([]string, len(o.RigTypeIDs))
		for i, id := range o.RigTypeIDs {
			ids[i] = strconv.Itoa(int(id))
		}
		parts = append(parts, o.Kind+": "+strings.Join(ids, ","))
	}
	return strings.Join(parts, "; ")
}

// runSeg is a share of the runs of a node that one blueprint makes: an owned
// original or copy, the invented copies, or the assumed blueprint.
type runSeg struct {
	runs, me, te int64
	invented     bool
	// copyRuns is the runs of one invented copy (the SDE quantity plus the
	// decryptor's runs): a job uses one copy, so it carries at most that many.
	// 0 for any other segment.
	copyRuns int64
}

// cutRuns is the runs of each job of a segment under a run cap. An invented
// segment is cut into one chunk per copy first (copyRuns each, the last may be
// short) and the cap applies inside each chunk, so no job spans two copies:
// copies of 4 runs under a cap of 3 give 3, 1, 3, 1.
//
// Known gap: a blueprint item serves one job at a time (analysis 34 line 339,
// spec line 707, pass 6), but M1 has unlimited slots and starts all jobs of one
// copy at once, so the makespan is understated. Owned copies and BPO splits
// already had this gap; invented copies now share it.
func cutRuns(sg runSeg, cap int64) []int64 {
	var out []int64
	for left := sg.runs; left > 0; {
		chunk := left
		if sg.copyRuns > 0 {
			chunk = min64(chunk, sg.copyRuns)
		}
		left -= chunk
		for ; chunk > 0; chunk -= out[len(out)-1] {
			out = append(out, min64(cap, chunk))
		}
	}
	return out
}

// segJobs is len(cutRuns(sg, cap)) without cutting.
func segJobs(sg runSeg, cap int64) int64 {
	if sg.copyRuns <= 0 {
		return ceilDiv64(sg.runs, cap)
	}
	n, ok := mulChecked(sg.runs/sg.copyRuns, ceilDiv64(sg.copyRuns, cap))
	if !ok {
		return maxJobsPerNode + 1 // far past the limit
	}
	return n + ceilDiv64(sg.runs%sg.copyRuns, cap)
}

// inventedCopyRuns is the runs of one invented copy of the blueprint the
// invention node makes: the SDE quantity plus the decryptor's runs.
func (p *planner) inventedCopyRuns(pr *Producer) int64 {
	return pr.OutQty + p.decryptor().Runs
}

// segments cuts the runs of a manufacturing or reaction node by the blueprint
// that makes them. A reaction formula and an owned original make all runs. Else
// the owned copies make what their runs allow, in snapshot order (not
// StockPlaces order), and the
// invented copies (a Tech II node) or the assumed blueprint the rest; the
// assumed blueprint after owned copies gets blueprint_runs_short. There is at
// least one segment. owned says the node uses an owned blueprint.
func (p *planner) segments(gn GraphNode, runsTotal int64) (segs []runSeg, owned bool) {
	bp := gn.Producer.BlueprintID
	var base runSeg
	if gn.Kind == KindReaction {
		base = runSeg{runs: runsTotal}
	} else if o := p.owned[bp]; o != nil && o.bpo != nil {
		me, te := p.levels(bp, o.bpo.ME, o.bpo.TE)
		base, owned = runSeg{runs: runsTotal, me: me, te: te}, true
		if runsTotal > 0 && !p.dry {
			p.frozenOriginal(bp, o.bpo)
		}
	} else {
		left := runsTotal
		if o != nil {
			for _, c := range o.copies {
				if left == 0 {
					break
				}
				me, te := p.levels(bp, c.ME, c.TE)
				segs = append(segs, runSeg{runs: min64(left, c.Runs), me: me, te: te})
				left -= segs[len(segs)-1].runs
				if !p.dry {
					p.frozenCopy(bp, c, segs[len(segs)-1].runs)
				}
			}
		}
		if k, ok := p.invByBP[bp]; ok {
			me, te := p.inventedMETE()
			base = runSeg{runs: left, me: me, te: te, invented: true,
				copyRuns: p.inventedCopyRuns(p.g.Nodes[k].Producer)}
		} else {
			me, te := p.levels(bp, p.in.ME, p.in.TE)
			base = runSeg{runs: left, me: me, te: te}
			if left > 0 && len(segs) > 0 && !p.dry {
				p.warns.addNode("blueprint_runs_short", gn.TypeID, gn.Key(), "",
					fmt.Sprintf("the owned copies of blueprint %d have too few runs; %d runs use an assumed blueprint", bp, left))
			}
		}
		owned = len(segs) > 0
	}
	if base.runs > 0 || len(segs) == 0 {
		// A node with no run keeps one empty segment: its terms, run cap and
		// rules are still read, as before netting.
		segs = append(segs, base)
	}
	return segs, owned
}

// produce plans a manufacturing or reaction node: the runs by blueprint
// (segments), then for each its facility terms, run split and one PlanJob per
// cut. The job ordinals run on across the segments, and maxJobsPerNode bounds
// the jobs of all segments together: a node past it is blocked with job_limit.
//
// A placement block (validate: the place is wrong, the step is possible) has no
// job but keeps its inputs' demand: produce goes on in dry mode (p.dry) with
// the terms of the place that cannot build the node. Dry mode counts the
// inputs (and the invention demand of a Tech II node) through the same
// quantity math, but adds no job, total, node warning (skillsFor and runCap
// stay silent too), frozen entry or reference time; the deps rows it adds are
// cut by decideNodes; the plan-wide rules it reaches stay in p.rules. A block
// that fires later in dry mode (rig_factor_nonpositive, job_limit,
// int64_overflow, a demand overflow) wins and the node rolls back in full. The
// placement block comes back with keepInputs set, so decideNodes keeps the
// demand.
func (p *planner) produce(gn GraphNode, pn *PlanNode, dem int64) *blockErr {
	pr := gn.Producer
	runsTotal := ceilDiv64(dem, pr.OutQty)
	act := int8(1)
	if gn.Kind == KindReaction {
		act = 11
	}
	facID, fac := p.facilityFor(gn)
	// The placement rules judge a job that exists: a node with no run (stocked,
	// or the child of a blocked node) is not blocked by them. A placement
	// block keeps the demand of the node's inputs (F1-E): produce goes on in
	// dry mode, which counts the inputs with the terms of the place that
	// cannot build the node but plans no job, deps row, total or warning of
	// the node. The block is returned at the end with keepInputs set; any
	// block that fires on the way wins and rolls the node back in full.
	var placement *blockErr
	if runsTotal > 0 {
		if be := p.validate(gn, act, fac); be != nil {
			placement = be
			be.keepInputs = true
			p.dry = true
			defer func() { p.dry = false }()
		}
	}
	segs, owned := p.segments(gn, runsTotal)
	terms := make([]Terms, len(segs))
	caps := make([]int64, len(segs))
	fixed := p.frozenCaps(gn.Key(), len(segs))
	var jobs int64
	for si, sg := range segs {
		terms[si] = p.facilityTerms(gn.Key(), gn.TypeID, act, fac, sg.me, sg.te)
		if runsTotal > 0 {
			if be := p.rigGuard(gn.TypeID, act, terms[si]); be != nil {
				return be
			}
		}
		if si == 0 && !p.dry {
			p.termWarnings(terms[0], gn.Key())
			if len(fac.RigTypeIDs) > 0 && len(terms[0].RigTypeIDs) == 0 {
				p.noRigWarn(gn.TypeID, act, fac)
			}
		}
		var be *blockErr
		var fix int64
		if fixed != nil {
			fix = fixed[si]
		}
		if caps[si], be = p.runCap(gn, sg.runs, runsTotal, terms[si], sg.copyRuns, fix); be != nil {
			return be
		}
		// Owned copies are one segment each, so the limit counts the jobs of
		// all segments. Each segment is within the limit, so the sum stays far
		// inside int64; the count stops at the first segment past the limit.
		if jobs += segJobs(sg, caps[si]); jobs > maxJobsPerNode {
			return block("job_limit", "the node would need at least %d jobs, over the limit of %d; the node has no job",
				jobs, int64(maxJobsPerNode))
		}
	}
	produced, ok := mulChecked(runsTotal, pr.OutQty)
	if !ok {
		return block("int64_overflow", "the units produced leave int64; the node has no job")
	}
	pn.Runs, pn.UnitsPerRun = runsTotal, pr.OutQty
	pn.Produced = produced
	pn.Surplus = produced - dem
	first := segs[0]
	me64, te64 := first.me, first.te
	pn.ME, pn.TE = &me64, &te64
	if owned && runsTotal > 0 {
		pn.Blueprint = &PlanBlueprint{TypeID: pr.BlueprintID, Source: "owned", ME: first.me, TE: first.te}
	}
	var inventedRuns int64
	ord := p.firstOrd(gn.TypeID, ActivityID(act))
	for si, sg := range segs {
		if sg.invented {
			inventedRuns = sg.runs
		}
		cap, mm, tt := caps[si], terms[si].Material, terms[si]
		for _, jr := range cutRuns(sg, cap) {
			// jr <= runsTotal, and runsTotal*OutQty was checked earlier in produce,
			// so this product cannot overflow and ok is not needed.
			out, _ := mulChecked(jr, pr.OutQty)
			secs, ok := JobSecondsChecked(jr, pr.Time, tt.Time)
			if !ok {
				return block("int64_overflow", "the seconds of one job leave int64; the node has no job")
			}
			job := PlanJob{
				ID: fmt.Sprintf("%d:%d:%d", gn.TypeID, act, ord), TypeID: gn.TypeID, Activity: act,
				BlueprintTypeID: pr.BlueprintID, Runs: jr, ME: sg.me, TE: sg.te, Facility: facID,
				Outputs:  []PlanQty{{gn.TypeID, out}},
				Material: tt.MaterialBlock(), Time: tt.TimeBlock(),
				Seconds: secs, Needs: []Need{},
			}
			var ins []PlanQty
			for _, q := range pr.Inputs {
				rq, ok := RequiredMaterialChecked(jr, q.N, mm)
				if !ok {
					return block("int64_overflow", "the quantity of input %d of one job leaves int64; the node has no job", q.Type)
				}
				ins = append(ins, PlanQty{q.Type, rq})
			}
			var inv int32
			if sg.invented {
				inv = pr.BlueprintID
			}
			if be := p.addInputs(&job, ins, inv); be != nil {
				return be
			}
			if p.dry {
				// Inputs counted, no job. Without this, setRef would write a
				// reference time (refSecs, read by assist and the slots) for a
				// job ID that does not exist.
				continue
			}
			if rt, ok := p.refTime(gn.Key(), gn.TypeID, act, fac, sg.me, sg.te); ok {
				r, rok := JobSecondsChecked(jr, pr.Time, rt)
				p.setRef(job.ID, r, rok)
			}
			p.res.Jobs = append(p.res.Jobs, job)
			pn.JobIDs = append(pn.JobIDs, job.ID)
			// The runs of all jobs sum to runsTotal, so only the plan-wide total
			// can leave int64.
			tot := &p.res.Totals.ManufacturingRuns
			if gn.Kind == KindReaction {
				tot = &p.res.Totals.ReactionRuns
			}
			s, ok := addChecked(*tot, jr)
			if !ok {
				return block("int64_overflow", "the run total of the plan leaves int64; the node has no job")
			}
			*tot = s
			ord++
		}
	}
	if inventedRuns > 0 {
		if be := p.addDemand(p.invByBP[pr.BlueprintID], inventedRuns, fmt.Sprintf("the invented blueprint %d", pr.BlueprintID)); be != nil {
			return be
		}
	}
	// Only a node whose jobs survive every blocking check gets the info
	// warning: a blocked node plans no job, so no job time is left untrained.
	if p.dry {
		return placement
	}
	if act == 1 && runsTotal > 0 {
		p.timeSkillsUnsetWarn(gn.TypeID, gn.Key())
	}
	if p.fz != nil && runsTotal > 0 {
		p.fz.RunCaps[gn.Key()] = caps
	}
	return nil
}

// schematic plans a planetary schematic node: one job of all its cycles.
// Cycles are ceil(demand / output per cycle), rounded once for the whole
// node; each input demand is cycles x its quantity per cycle. A product that
// leaves int64 gives the node a blocking int64_overflow warning, no job and no
// demand on its inputs (ruling 1).
func (p *planner) schematic(gn GraphNode, pn *PlanNode, dem int64) *blockErr {
	pr := gn.Producer
	if dem <= 0 {
		return nil
	}
	cycles := ceilDiv64(dem, pr.OutQty)
	produced, ok := mulChecked(cycles, pr.OutQty)
	seconds, ok2 := mulChecked(cycles, pr.Time)
	ins := make([]PlanQty, 0, len(pr.Inputs))
	for _, q := range pr.Inputs {
		n, ok3 := mulChecked(cycles, q.N)
		ok = ok && ok3
		ins = append(ins, PlanQty{q.Type, n})
	}
	total, ok4 := addChecked(p.res.Totals.SchematicCycles, cycles)
	if !ok || !ok2 || !ok4 {
		return block("int64_overflow", "the schematic cycles or their inputs leave int64; the node has no job")
	}
	pn.Runs, pn.UnitsPerRun = cycles, pr.OutQty
	pn.Produced = produced
	pn.Surplus = produced - dem
	job := PlanJob{
		ID: fmt.Sprintf("%d:0:%d", gn.TypeID, p.firstOrd(gn.TypeID, 0)), TypeID: gn.TypeID, Activity: 0,
		BlueprintTypeID: pr.BlueprintID, Runs: cycles,
		Outputs:  []PlanQty{{gn.TypeID, produced}},
		Material: noFacilityTerms.MaterialBlock(), Time: noFacilityTerms.TimeBlock(),
		Seconds: seconds, Needs: []Need{},
	}
	if be := p.addInputs(&job, ins, 0); be != nil {
		return be
	}
	p.res.Jobs = append(p.res.Jobs, job)
	pn.JobIDs = append(pn.JobIDs, job.ID)
	p.res.Totals.SchematicCycles = total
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
// product_pick_default is added only when one invented blueprint has several
// inventors (for example a relic and a blueprint) and Invention.Products names
// none of them; the default is the inventor with the lowest id.
func (p *planner) invent(gn GraphNode, pn *PlanNode, dem int64) *blockErr {
	if dem <= 0 {
		// Owned copies or stock meet the Tech II demand: nothing to invent.
		return nil
	}
	in := p.in
	pr := gn.Producer
	dc := p.decryptor()
	if _, defaulted, _ := p.d.PickInventor(gn.TypeID, in.Invention.Products); defaulted {
		p.warns.addNode("product_pick_default", gn.TypeID, gn.Key(), "",
			"several inventors (blueprints or relics) can invent this blueprint and none was picked; the inventor with the lowest id is used")
	}
	runsPerCopy := p.inventedCopyRuns(pr)
	copies := ceilDiv64(dem, runsPerCopy)
	num, den := InventionProbability(pr.ProbE4, in.Invention.Science1, in.Invention.Science2,
		in.Invention.Encryption, dc.ProbE4)
	rule := "expected"
	if in.Invention.ConfidenceE4 > 0 {
		rule = "confidence"
	}
	var attempts int64
	fa, frozen := p.frozenAttempts(gn.Key())
	if frozen {
		// The revision's attempts stand, whatever the live skills give.
		attempts = fa
		if num <= 0 {
			p.warns.addNode("invention_probability_zero", gn.TypeID, gn.Key(), "", "success probability is zero; the frozen attempts are kept")
			p.res.Totals.Incomplete = true
		}
	} else if num > 0 {
		if rule == "confidence" {
			var why string
			attempts, why = attemptsForConfidence(copies, num, den, int64(in.Invention.ConfidenceE4))
			if why != "" && copies > 0 {
				return block("confidence_unreachable", "invention attempts at confidence %d/10000 for %d copies: %s; the node has no job",
					in.Invention.ConfidenceE4, copies, why)
			}
		} else {
			var ok bool
			attempts, ok = Attempts(copies, num, den)
			if !ok && copies > 0 {
				return block("int64_overflow", "the invention attempts leave int64; the node has no job")
			}
		}
	} else {
		p.warns.addNode("invention_probability_zero", gn.TypeID, gn.Key(), "", "success probability is zero; attempts left at 0")
		// The T2 node that needs this blueprint still plans and buys, so the
		// totals do not describe a buildable plan.
		p.res.Totals.Incomplete = true
	}
	if rule == "confidence" {
		p.rules["invention_attempts"] = "invention attempts are the least n with P(at least copies successes) >= the confidence"
	} else {
		p.rules["invention_attempts"] = "invention attempts are ceil(copies/P) rounded once"
	}
	facID, fac := p.facilityFor(gn)
	if be := p.serviceMissing(gn.TypeID, 8, fac); be != nil {
		return be
	}
	terms := p.facilityTerms(gn.Key(), gn.TypeID, 8, fac, 0, 0)
	if be := p.rigGuard(gn.TypeID, 8, terms); be != nil {
		return be
	}
	p.termWarnings(terms, gn.Key())
	produced, ok := mulChecked(copies, runsPerCopy)
	if !ok {
		return block("int64_overflow", "the invented runs leave int64; the node has no job")
	}
	pn.Runs, pn.UnitsPerRun = attempts, runsPerCopy
	pn.Produced = produced
	pn.Surplus = pn.Produced - dem
	if attempts == 0 {
		// No attempt runs (probability zero), so nothing is made and nothing
		// is left over; the invention_probability_zero warning says why.
		pn.Produced, pn.Surplus = 0, 0
	}
	pn.Invention = &PlanInventionInfo{ProbNum: num, ProbDen: den, Copies: copies, Attempts: attempts}
	// One invention job per Tech I copy: this node splits its attempts into
	// copies of at most the blueprint's copy limit and records the sizes in
	// copySizes, in job order. The copy node cuts exactly those sizes, so each
	// job consumes one copy with as many runs as it has attempts, also when
	// several T2 blueprints share one inventor. An inventor with no copy
	// recipe (a relic) is consumed by each attempt instead.
	cr, hasCopy := p.d.CopyRecipe(pr.BlueprintID)
	if !hasCopy {
		p.warns.addNode("copy_recipe_missing", pr.BlueprintID, gn.Key(), "",
			"the pack has no copy activity for this inventor (a relic, for example); each attempt consumes one of it")
	}
	if cr.MaxRuns > 0 {
		if n := ceilDiv64(attempts, cr.MaxRuns); n > maxJobsPerNode {
			return block("job_limit", "the node would need %d jobs, over the limit of %d; the node has no job",
				n, int64(maxJobsPerNode))
		}
	}
	sizes := splitBalanced(attempts, cr.MaxRuns)
	if len(sizes) == 0 {
		sizes = []int64{0}
	}
	copyIdx, copyNode := p.copyByBP[pr.BlueprintID]
	offset := len(p.copySizes[pr.BlueprintID])
	feedsCopy := copyNode && hasCopy && attempts > 0
	if feedsCopy {
		if be := p.addDemand(copyIdx, attempts, fmt.Sprintf("copies of blueprint %d", pr.BlueprintID)); be != nil {
			return be
		}
	}
	for i, runs := range sizes {
		// runs <= attempts and runs x runsPerCopy is the most this job yields;
		// a copy limit keeps it small, but nothing in the pack promises one.
		out, ok := mulChecked(runs, runsPerCopy)
		secs, ok2 := JobSecondsChecked(runs, pr.Time, terms.Time)
		if !ok || !ok2 {
			return block("int64_overflow", "the yield or seconds of one invention job leave int64; the node has no job")
		}
		job := PlanJob{
			ID: fmt.Sprintf("%d:8:%d", gn.TypeID, p.firstOrd(gn.TypeID, 8)+int64(i)), TypeID: gn.TypeID, Activity: 8,
			BlueprintTypeID: pr.BlueprintID, Runs: runs, Facility: facID,
			Outputs:  []PlanQty{{gn.TypeID, out}},
			Material: terms.MaterialBlock(), Time: terms.TimeBlock(),
			Seconds: secs, Needs: []Need{},
			AttemptsRule: rule, ConfidenceE4: in.Invention.ConfidenceE4,
		}
		var ins []PlanQty
		for _, q := range pr.Inputs {
			if q.Type == pr.BlueprintID {
				continue // the Tech I original is consumed by the copy, not listed
			}
			n, ok := mulChecked(runs, q.N)
			if !ok {
				return block("int64_overflow", "the quantity of input %d of one invention job leaves int64; the node has no job", q.Type)
			}
			ins = append(ins, PlanQty{q.Type, n})
		}
		if !hasCopy && runs > 0 {
			ins = append(ins, PlanQty{pr.BlueprintID, runs})
		}
		if in.Invention.DecryptorTypeID != 0 {
			ins = append(ins, PlanQty{in.Invention.DecryptorTypeID, runs})
		}
		if be := p.addInputs(&job, ins, 0); be != nil {
			return be
		}
		if copyNode && hasCopy && runs > 0 {
			p.deps[len(p.deps)-1].after = &afterRef{bp: pr.BlueprintID, idx: offset + i}
		}
		if rt, ok := p.refTime(gn.Key(), gn.TypeID, 8, fac, 0, 0); ok {
			r, rok := JobSecondsChecked(runs, pr.Time, rt)
			p.setRef(job.ID, r, rok)
		}
		p.res.Jobs = append(p.res.Jobs, job)
		pn.JobIDs = append(pn.JobIDs, job.ID)
	}
	total, ok := addChecked(p.res.Totals.InventionAttempts, attempts)
	if !ok {
		return block("int64_overflow", "the invention attempts of the plan leave int64; the node has no job")
	}
	p.res.Totals.InventionAttempts = total
	// The copy node cuts these sizes; they are recorded last, when the node
	// can no longer be blocked, so a blocked node leaves no copy behind.
	if feedsCopy {
		p.copySizes[pr.BlueprintID] = append(p.copySizes[pr.BlueprintID], sizes...)
	}
	if p.fz != nil {
		p.fz.Attempts[gn.Key()] = attempts
	}
	return nil
}

// splitBalanced cuts runs into n = ceil(runs / max) parts as equal as
// possible, larger first. A max below 1 means no limit: one part. Zero runs
// give no part.
func splitBalanced(runs, max int64) []int64 {
	if runs < 1 {
		return nil
	}
	n := int64(1)
	if max > 0 {
		n = ceilDiv64(runs, max)
	}
	out := make([]int64, n)
	for i := range out {
		out[i] = runs / n
		if int64(i) < runs%n {
			out[i]++
		}
	}
	return out
}

// copyRuns plans a copy node: the copy runs the invention jobs demand, cut
// into copies of at most the blueprint's copy limit, one copy job each. The
// Tech I original is a blueprint requirement, never a buy line; the copy
// materials are inputs of each job. An original the snapshots list at a stock
// place is the owned one (its ME and TE, or the input's override); else it is
// assumed, with blueprint_assumed.
func (p *planner) copyRuns(gn GraphNode, pn *PlanNode, dem int64) *blockErr {
	if dem <= 0 {
		return nil
	}
	if o := p.owned[gn.TypeID]; o != nil && o.bpo != nil {
		me, te := p.levels(gn.TypeID, o.bpo.ME, o.bpo.TE)
		pn.Blueprint = &PlanBlueprint{TypeID: gn.TypeID, Source: "owned", ME: me, TE: te}
		p.frozenOriginal(gn.TypeID, o.bpo)
	} else {
		pn.Blueprint = &PlanBlueprint{TypeID: gn.TypeID, Source: "assumed"}
		p.warns.addNode("blueprint_assumed", gn.TypeID, gn.Key(), "",
			"no blueprint snapshot lists this Tech I original; it is assumed owned at ME 0 TE 0 and costs nothing in the totals")
	}
	cr, ok := p.d.CopyRecipe(gn.TypeID)
	if !ok {
		return nil // Expand makes no copy node without a copy recipe; invent warns
	}
	key := cr.Product
	if key == 0 {
		key = gn.TypeID
	}
	facID, fac := p.facilityFor(gn)
	if be := p.serviceMissing(gn.TypeID, 5, fac); be != nil {
		return be
	}
	terms := p.facilityTerms(gn.Key(), key, 5, fac, 0, 0)
	if be := p.rigGuard(gn.TypeID, 5, terms); be != nil {
		return be
	}
	p.termWarnings(terms, gn.Key())
	pn.Runs, pn.UnitsPerRun, pn.Produced = dem, 1, dem
	// The copies are the sizes of the invention jobs that consume them, so
	// each job has one copy of its own runs.
	if n := len(p.copySizes[gn.TypeID]); n > maxJobsPerNode {
		return block("job_limit", "the node would need %d jobs, over the limit of %d; the node has no job",
			n, int64(maxJobsPerNode))
	}
	for i, runs := range p.copySizes[gn.TypeID] {
		secs, ok := JobSecondsChecked(runs, cr.Time, terms.Time)
		if !ok {
			return block("int64_overflow", "the seconds of one copy job leave int64; the node has no job")
		}
		job := PlanJob{
			ID: fmt.Sprintf("%d:5:%d", gn.TypeID, p.firstOrd(gn.TypeID, 5)+int64(i)), TypeID: gn.TypeID, Activity: 5,
			BlueprintTypeID: gn.TypeID, Runs: runs, Facility: facID,
			Outputs:  []PlanQty{{gn.TypeID, 1}},
			Material: terms.MaterialBlock(), Time: terms.TimeBlock(),
			Seconds: secs, Needs: []Need{},
		}
		// The copy materials are charged once per job, whatever its runs. The
		// graph gives each of them a node after this one, so they add demand
		// like any other input and are bought (or built) with the rest of it.
		ins := make([]PlanQty, 0, len(cr.Mats))
		for _, m := range cr.Mats {
			ins = append(ins, PlanQty{m.Type, m.N})
		}
		if be := p.addInputs(&job, ins, 0); be != nil {
			return be
		}
		p.materialsRule()
		if rt, ok := p.refTime(gn.Key(), key, 5, fac, 0, 0); ok {
			r, rok := JobSecondsChecked(runs, cr.Time, rt)
			p.setRef(job.ID, r, rok)
		}
		p.res.Jobs = append(p.res.Jobs, job)
		pn.JobIDs = append(pn.JobIDs, job.ID)
	}
	return nil
}

// feed is the cumulative output of one producer node, handed out to its
// consumers in job order. take(n) gives the next consumer job n units after
// stock and returns the index of the last producer job it needs, or -1 when
// stock covers it (or n is 0, or the node has no job). The pointer only moves
// forward, so a node costs one pass over its jobs however many consume it.
type feed struct {
	out   []int64 // cumulative output after each producer job
	stock int64
	cum   int64 // cumulative need so far
	at    int
	last  int64 // the part of the last take that came from producer jobs
}

// newFeed makes the feed of a producer node from the output of each of its
// jobs. A cumulative sum past int64 stops at the maximum.
func newFeed(outs []int64, stock int64) *feed {
	f := &feed{out: make([]int64, len(outs)), stock: stock}
	var s int64
	for i, o := range outs {
		var ok bool
		if s, ok = addChecked(s, o); !ok {
			s = math.MaxInt64
		}
		f.out[i] = s
	}
	return f
}

func (f *feed) take(n int64) int {
	if len(f.out) == 0 || n <= 0 {
		return -1
	}
	var ok bool
	if f.cum, ok = addChecked(f.cum, n); !ok {
		f.cum = math.MaxInt64
	}
	prev := f.cum - n
	if f.cum == math.MaxInt64 {
		prev = f.cum
	}
	need := f.cum - f.stock
	f.last = 0
	if need <= 0 {
		return -1
	}
	f.last = need - max64(prev-f.stock, 0)
	for f.at < len(f.out)-1 && f.out[f.at] < need {
		f.at++
	}
	return f.at
}

// linkJobs gives every job its Needs and makes the haul list. The jobs are
// visited in job order, and each input node hands its stock, then its output,
// to them in that order (see Need); the hauler moves the stock each job takes
// to the job's facility. A job that takes WIP units that are not there yet
// (WIPEntry.ReadyAt) gets that time as its earliest start (p.ready).
func (p *planner) linkJobs() {
	h := &hauler{p: p, at: map[int32]int{}, lines: map[haulKey]int64{}}
	p.ready = make([]int64, len(p.res.Jobs))
	defer func() { p.res.HaulList = h.list() }()
	var jobAt map[string]int
	feeds := map[int]*feed{}
	feedOf := func(k int) *feed {
		if f, ok := feeds[k]; ok {
			return f
		}
		if jobAt == nil {
			jobAt = make(map[string]int, len(p.res.Jobs))
			for i, j := range p.res.Jobs {
				jobAt[j.ID] = i
			}
		}
		node := p.g.Nodes[k]
		outs := make([]int64, 0, len(p.nodeJobs[k]))
		for _, id := range p.nodeJobs[k] {
			var o int64
			for _, q := range p.res.Jobs[jobAt[id]].Outputs {
				if q.TypeID == node.TypeID {
					o += q.Quantity
				}
			}
			outs = append(outs, o)
		}
		f := newFeed(outs, p.stock[node.TypeID])
		feeds[k] = f
		return f
	}
	for _, r := range p.deps {
		job := &p.res.Jobs[r.job]
		got := map[NodeKey]int{}
		if r.after != nil {
			// A blocked copy node has no jobs: the invention job then waits
			// for nothing that is planned.
			if k, ok := p.copyByBP[r.after.bp]; ok && r.after.idx < len(p.nodeJobs[k]) {
				got[p.g.Nodes[k].Key()] = r.after.idx
			}
		}
		for _, q := range job.Inputs {
			p.ready[r.job] = max64(p.ready[r.job], h.take(q.TypeID, q.Quantity, p.placeOf(*job)))
			if k, ok := p.byType[q.TypeID]; ok {
				f := feedOf(k)
				if t := f.take(q.Quantity); t >= 0 {
					got[p.g.Nodes[k].Key()] = t
					if t < len(p.nodeJobs[k]) {
						h.jobOutput(q.TypeID, p.res.Jobs[jobAt[p.nodeJobs[k][t]]].Facility, job.Facility, f.last)
					}
				}
			}
		}
		if r.inv != 0 {
			// An invention succeeds only by chance and the node is sized to
			// all its attempts, so a consumer waits for the last invention
			// job. The maximum yield is not allocated (it would be optimistic).
			k := p.invByBP[r.inv]
			if n := len(p.nodeJobs[k]); n > 0 && job.Runs > 0 {
				got[p.g.Nodes[k].Key()] = n - 1
			}
		}
		keys := make([]NodeKey, 0, len(got))
		for k := range got {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].Type != keys[j].Type {
				return keys[i].Type < keys[j].Type
			}
			return keys[i].Activity < keys[j].Activity
		})
		for _, k := range keys {
			b, _ := k.MarshalText()
			job.Needs = append(job.Needs, Need{Node: string(b), Through: got[k]})
		}
	}
}

// noFacilityTerms are the terms of a job with no facility (the PI schematic
// job): neutral structure and security, no rig, no skill.
var noFacilityTerms = Terms{
	Material:     MaterialModifier{StructureE4: 10000},
	Time:         TimeModifier{StructureE4: 10000},
	MaterialRigs: noRigSet, TimeRigs: noRigSet, Overlap: RigOverlapMultiply,
}
