package industry

import "strconv"

// insideJobs is what each unmatched running row consumes (plan 3.4): a job
// running inside the project's nodes that no plan job claims, so its inputs
// already left the stock. unmatched is matchJobs' list (ascending job ids,
// counted rows only: an uncounted corporation row never reaches it); rows are
// the call's job rows. Each row's inputs come from the blueprint's recipe for
// the row's activity, its runs and its ME (0 when nil), with Plan's material
// rules and no facility bonus, so every entry is marked Estimate. A row whose
// blueprint or recipe is not in the pack is listed with empty inputs and the
// info estimate_inputs. Never nil.
func insideJobs(d *Data, rows []TrackJob, unmatched []int64) ([]TrackInside, []PlanWarning) {
	byID := make(map[int64]*TrackJob, len(rows))
	for i := range rows {
		byID[rows[i].JobID] = &rows[i]
	}
	warns := warnSet{}
	out := make([]TrackInside, 0, len(unmatched))
	for _, id := range unmatched {
		r, ok := byID[id]
		var ins []PlanQty // nil when !ok
		var perRun bool
		if ok {
			ins, perRun, ok = insideInputs(d, r)
		}
		switch {
		case !ok:
			warns.add("estimate_inputs", 0, "", "job "+strconv.FormatInt(id, 10))
		case r.Runs == nil && perRun:
			// Rows carry runs; with none, inputs charged per run are counted
			// for 0 runs, which is no estimate of what the job holds.
			// Research and copy charge once per job, so their runs do not
			// matter.
			warns.add("estimate_inputs", 0, "", "job "+strconv.FormatInt(id, 10)+" has no runs")
		}
		out = append(out, TrackInside{ESIJobID: id, Inputs: nonNil(ins), Estimate: true})
	}
	var ws []PlanWarning
	if len(warns) > 0 {
		ws = warns.sorted()
	}
	return out, ws
}

// insideInputs is one row's estimated inputs, merged by type, with no zero
// quantity; false when the pack has no recipe for it (or a quantity leaves
// int64). perRun is whether the quantities scale with the row's runs.
// Per activity, as Plan charges them:
//   - manufacturing: RequiredMaterial per input, with the row's runs and ME
//     and no facility bonus;
//   - reaction: the same with ME 0, as Plan has no material bonus for
//     reactions (NoBonus); a reaction row's ME is ignored;
//   - invention: runs x the SDE quantity per input, the Tech I blueprint
//     itself left out (its copy is in the job); an inventor with no copy
//     recipe (a relic) is consumed by each attempt, runs of it; the
//     decryptor is not on the row, so it is not counted (UNVERIFIED: ESI
//     does not say which one);
//   - TE and ME research and copy: the activity's materials once per job.
func insideInputs(d *Data, r *TrackJob) (ins []PlanQty, perRun, ok bool) {
	ins, perRun, ok = insideRecipe(d, r)
	if !ok {
		return nil, false, false
	}
	merged, ok := mergeQty(ins)
	if !ok {
		return nil, false, false
	}
	out := merged[:0]
	for _, q := range merged {
		if q.Quantity != 0 {
			out = append(out, q)
		}
	}
	return out, perRun, true
}

// insideRecipe is insideInputs before merging: the row's recipe quantities.
func insideRecipe(d *Data, r *TrackJob) ([]PlanQty, bool, bool) {
	act, ok := ActivityFromESI(r.Activity)
	if !ok || r.BlueprintTypeID == nil || r.ProductTypeID == nil {
		return nil, false, false
	}
	bp, prod := *r.BlueprintTypeID, *r.ProductTypeID
	runs, me := derefOr(r.Runs, 0), derefOr(r.ME, 0)
	var ins []PlanQty
	switch act {
	case 1, 11:
		pr, found := producerOf(d.Producers(prod), bp, act)
		if !found {
			return nil, false, false
		}
		if act == 11 {
			me = 0
		}
		mm := MaterialModifier{ME: me, StructureE4: NoBonus.StructureE4}
		for _, q := range pr.Inputs {
			n, ok := RequiredMaterialChecked(runs, q.N, mm)
			if !ok {
				return nil, false, false
			}
			ins = append(ins, PlanQty{q.Type, n})
		}
		return ins, true, true
	case 8:
		pr, found := producerOf(d.Inventors(prod), bp, act)
		if !found {
			return nil, false, false
		}
		for _, q := range pr.Inputs {
			if q.Type == bp {
				continue
			}
			n, ok := mulChecked(runs, q.N)
			if !ok {
				return nil, false, false
			}
			ins = append(ins, PlanQty{q.Type, n})
		}
		if _, hasCopy := d.CopyRecipe(bp); !hasCopy {
			ins = append(ins, PlanQty{bp, runs})
		}
		return ins, true, true
	case 3, 4:
		rr, found := d.ResearchRecipe(bp, act)
		if !found {
			return nil, false, false
		}
		return qtyList(rr.Mats), false, true
	case 5:
		cr, found := d.CopyRecipe(bp)
		if !found {
			return nil, false, false
		}
		return qtyList(cr.Mats), false, true
	}
	return nil, false, false
}

// producerOf is the recipe of a blueprint and activity among a type's
// producers.
func producerOf(l []Producer, bp int32, act int8) (Producer, bool) {
	for _, p := range l {
		if p.BlueprintID == bp && p.Activity == act {
			return p, true
		}
	}
	return Producer{}, false
}

// qtyList is a recipe's materials as plan quantities.
func qtyList(l []Qty) []PlanQty {
	out := make([]PlanQty, 0, len(l))
	for _, q := range l {
		out = append(out, PlanQty{q.Type, q.N})
	}
	return out
}
